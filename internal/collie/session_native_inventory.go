package collie

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const nativeArchivePath = "/api/node/native-archives"
const nodeNativeArchivesHeader = "X-Collie-Native-Archives"
const nativeArchiveTTL = 20 * time.Second
const nativeArchivePageSize = 200

type nativeArchiveInventory struct {
	sync.Mutex
	at         time.Time
	refreshing bool
}

type nativeArchiveIndex struct {
	sync.Mutex
	at   time.Time
	rows []nativeArchive
}

type nativeArchives struct {
	Sessions []nativeArchive `json:"sessions"`
	Next     int             `json:"next,omitempty"`
	Version  int64           `json:"version"`
}

type nativeArchive struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Title   string `json:"title"`
	Cwd     string `json:"cwd"`
	Surface string `json:"surface,omitempty"`
	At      int64  `json:"at"`
}

func (s *Server) nodeNativeArchives(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	start, stamp := 0, int64(0)
	if q.Get("start") != "" {
		var err error
		start, err = strconv.Atoi(q.Get("start"))
		if err != nil || start < 0 {
			writeJSON(w, 400, map[string]string{"error": "无效的分页位置"})
			return
		}
		stamp, err = strconv.ParseInt(q.Get("version"), 10, 64)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": "无效的归档版本"})
			return
		}
	}
	index := &s.nativeIndex
	index.Lock()
	defer index.Unlock()
	if time.Since(index.at) >= nativeArchiveTTL {
		list, err := s.readNativeArchives(r.Context())
		if err != nil {
			writeLifecycleError(w, err)
			return
		}
		index.rows, index.at = list, time.Now()
	}
	if stamp != 0 && stamp != index.at.UnixNano() || start > len(index.rows) {
		writeJSON(w, 409, map[string]string{"error": "归档列表已更新"})
		return
	}
	end := min(start+nativeArchivePageSize, len(index.rows))
	page := nativeArchives{Sessions: index.rows[start:end], Version: index.at.UnixNano()}
	if end < len(index.rows) {
		page.Next = end
	}
	writeJSON(w, 200, page)
}

func (s *Server) readNativeArchives(ctx context.Context) ([]nativeArchive, error) {
	list, err := s.readCodexArchives(ctx)
	if err != nil {
		return nil, err
	}
	for _, root := range slices.Compact([]string{s.agyCLIHome(), filepath.Join(s.home, ".gemini", "antigravity")}) {
		entries, err := readAgyArchives(ctx, root)
		if err != nil {
			return nil, err
		}
		list = append(list, entries...)
	}
	return list, nil
}

func archiveReadDB(path string) (*sql.DB, error) {
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(500)"}
	return sql.Open("sqlite", dsn.String())
}

func archiveColumns(ctx context.Context, db *sql.DB, query string) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		cols[name] = true
	}
	return cols, rows.Err()
}

func (s *Server) readCodexArchives(ctx context.Context) ([]nativeArchive, error) {
	path := s.codexStateDB()
	if path == "" {
		return s.legacyCodexArchives(ctx)
	}
	db, err := archiveReadDB(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	cols, err := archiveColumns(ctx, db, `SELECT name FROM pragma_table_info('threads')`)
	if err != nil {
		return nil, err
	}
	if !cols["id"] || !cols["archived"] {
		return s.legacyCodexArchives(ctx)
	}
	names := []string{}
	for _, col := range []string{"name", "title", "first_user_message"} {
		if cols[col] {
			names = append(names, "NULLIF("+col+", '')")
		}
	}
	title := "''"
	if len(names) > 0 {
		title = "COALESCE(" + strings.Join(names, ",") + ",'')"
	}
	cwd, stamp := "''", "1"
	if cols["cwd"] {
		cwd = "COALESCE(cwd,'')"
	}
	for _, col := range []string{"updated_at", "updated_at_ms", "archived_at", "archived_at_ms"} {
		if cols[col] {
			expr := col
			if !strings.HasSuffix(col, "_ms") {
				expr += "*1000"
			}
			stamp = "COALESCE(NULLIF(" + expr + ",0)," + stamp + ")"
		}
	}
	rows, err := db.QueryContext(ctx, `SELECT id,`+title+`,`+cwd+`,`+stamp+` FROM threads WHERE archived=1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []nativeArchive
	for rows.Next() {
		a := nativeArchive{Kind: "codex", Surface: surfaceCLI}
		if err := rows.Scan(&a.ID, &a.Title, &a.Cwd, &a.At); err != nil {
			return nil, err
		}
		if s.isWorkbenchRouterDir(a.Cwd) || isWBAskPrompt(a.Title) {
			continue
		}
		a.Title = messageTitle(a.Title)
		if validLifecycleSession(a.ID) {
			list = append(list, a)
		}
	}
	return list, rows.Err()
}

var archivedRolloutName = regexp.MustCompile(`^rollout-.*-([0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12})\.jsonl(?:\.zst)?$`)

func (s *Server) legacyCodexArchives(ctx context.Context) ([]nativeArchive, error) {
	root := filepath.Join(s.codexHome(), "archived_sessions")
	var list []nativeArchive
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		id := archivedRolloutName.FindStringSubmatch(d.Name())
		if len(id) == 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			list = append(list, nativeArchive{Kind: "codex", ID: id[1], At: info.ModTime().UnixMilli(), Surface: surfaceCLI})
		}
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return list, err
}

func readAgyArchives(ctx context.Context, root string) ([]nativeArchive, error) {
	path := filepath.Join(root, "conversation_summaries.db")
	if !isFile(path) {
		return nil, nil
	}
	db, err := archiveReadDB(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	cols, err := archiveColumns(ctx, db, `SELECT name FROM pragma_table_info('conversations_fts')`)
	if err != nil || !cols["archived"] {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, agyArchivedSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []nativeArchive
	for rows.Next() {
		a := nativeArchive{Kind: "agy", Surface: surfaceCLI, At: 1}
		if err := rows.Scan(&a.ID); err != nil {
			return nil, err
		}
		if !validLifecycleSession(a.ID) {
			continue
		}
		if fi, err := os.Stat(filepath.Join(root, "conversations", a.ID+".db")); err == nil {
			a.At = fi.ModTime().UnixMilli()
		}
		list = append(list, a)
	}
	return list, rows.Err()
}

type nativeArchiveSnapshot struct {
	machine string
	rows    []nativeArchive
	err     error
}

func (s *Server) refreshNativeArchiveInventory(parent context.Context) {
	cache := &s.nativeInventory
	cache.Lock()
	if cache.refreshing || time.Since(cache.at) < nativeArchiveTTL {
		cache.Unlock()
		return
	}
	cache.refreshing = true
	cache.Unlock()
	defer func() {
		cache.Lock()
		cache.at, cache.refreshing = time.Now(), false
		cache.Unlock()
	}()
	var machines []string
	if s.herdr != nil {
		s.herdr.mu.RLock()
		for id, machine := range s.herdr.remote {
			if machine.Online && machine.nativeArchives {
				machines = append(machines, id)
			}
		}
		s.herdr.mu.RUnlock()
	}
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	replies := make(chan nativeArchiveSnapshot, len(machines)+1)
	go func() {
		rows, err := s.readNativeArchives(ctx)
		replies <- nativeArchiveSnapshot{rows: rows, err: err}
	}()
	for _, m := range machines {
		go func(machine string) {
			client, err := s.herdr.Client(machine)
			var rows []nativeArchive
			if err == nil {
				rows, err = fetchNodeArchives(ctx, client)
			}
			replies <- nativeArchiveSnapshot{machine: machine, rows: rows, err: err}
		}(m)
	}
	for range len(machines) + 1 {
		select {
		case <-ctx.Done():
			return
		case snap := <-replies:
			var status *nodeStatusError
			if errors.As(snap.err, &status) && status.Code == http.StatusNotFound {
				continue
			}
			if snap.err != nil {
				log.Printf("read native archives on %q: %v", snap.machine, snap.err)
				continue
			}
			if err := s.saveNativeArchiveSnapshot(ctx, snap); err != nil {
				log.Printf("save native archives on %q: %v", snap.machine, err)
			}
		}
	}
}

func (s *Server) saveNativeArchiveSnapshot(ctx context.Context, snap nativeArchiveSnapshot) error {
	tx, err := s.sup.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	seen := map[string]int64{}
	rows, err := tx.QueryContext(ctx, `SELECT key,native FROM session_lifecycle WHERE machine=? AND native>0`, snap.machine)
	if err != nil {
		return err
	}
	for rows.Next() {
		var key string
		var stamp int64
		if err := rows.Scan(&key, &stamp); err != nil {
			rows.Close()
			return err
		}
		seen[key] = stamp
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	changed := false
	inventory := map[string]nativeArchive{}
	for _, a := range snap.rows {
		key := sessionKey(snap.machine, a.Kind, a.ID)
		if earlier, ok := inventory[key]; !ok || earlier.At < a.At {
			inventory[key] = a
		}
	}
	for key, a := range inventory {
		if !hasOwnArchive(a.Kind) || !validLifecycleSession(a.ID) {
			continue
		}
		oldAt := seen[key]
		delete(seen, key)
		if oldAt == max(1, a.At) {
			continue
		}
		changed = true
		_, err := tx.ExecContext(ctx, `INSERT INTO session_lifecycle (key,id,machine,kind,session,title,cwd,surface,native)
			VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(key) DO UPDATE SET native=excluded.native,
			title=COALESCE(NULLIF(excluded.title,''),title),cwd=COALESCE(NULLIF(excluded.cwd,''),cwd),
			surface=COALESCE(NULLIF(excluded.surface,''),surface)`,
			key, lifecycleID(key), snap.machine, a.Kind, a.ID, a.Title, a.Cwd, a.Surface, max(1, a.At))
		if err != nil {
			return fmt.Errorf("insert native archive: %w", err)
		}
	}
	for key := range seen {
		if _, err := tx.ExecContext(ctx, `UPDATE session_lifecycle SET native=0 WHERE key=?`, key); err != nil {
			return err
		}
		changed = true
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if changed {
		s.lifecycleVersion.Add(1)
	}
	return nil
}

func fetchNodeArchives(ctx context.Context, client *http.Client) ([]nativeArchive, error) {
	var out []nativeArchive
	path := nativeArchivePath
	for {
		var page nativeArchives
		if err := nodeJSON(ctx, client, http.MethodGet, path, nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Sessions...)
		if page.Next == 0 {
			return out, nil
		}
		if page.Next != len(out) || page.Version <= 0 {
			return nil, errors.New("invalid native archive page")
		}
		path = fmt.Sprintf("%s?start=%d&version=%d", nativeArchivePath, page.Next, page.Version)
	}
}
