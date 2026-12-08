package collie

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strconv"
	"strings"

	_ "modernc.org/sqlite"
)

// SQLite (WAL) is the source of truth for the super-agent: the trigger inbox,
// threads, workers, conversation, timers and settings (in ~/.collie/herd.db). The process keeps a
// recent working set in memory and upserts it back; history stays in the DB.

const schema = `
PRAGMA journal_mode=WAL;
PRAGMA synchronous=NORMAL;
CREATE TABLE IF NOT EXISTS kv       (k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS triggers (id TEXT PRIMARY KEY, n INTEGER NOT NULL, at INTEGER NOT NULL,
                                     status TEXT NOT NULL, source TEXT NOT NULL, thread TEXT NOT NULL, data TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS triggers_status ON triggers(status);
CREATE INDEX IF NOT EXISTS triggers_thread ON triggers(thread, n);
CREATE TABLE IF NOT EXISTS threads  (id TEXT PRIMARY KEY, last_at INTEGER NOT NULL, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS workers  (name TEXT PRIMARY KEY, created_at INTEGER NOT NULL, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS entries  (id TEXT PRIMARY KEY, n INTEGER NOT NULL, at INTEGER NOT NULL, thread TEXT NOT NULL, data TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS entries_thread ON entries(thread, n);
CREATE INDEX IF NOT EXISTS entries_client_id ON entries(data->>'client_id')
    WHERE data->>'client_id' IS NOT NULL;
CREATE INDEX IF NOT EXISTS entries_topic ON entries(data->>'topic', n)
    WHERE data->>'topic' IS NOT NULL;
CREATE INDEX IF NOT EXISTS entries_reply_at ON entries(at)
    WHERE data->>'role' = 'user' AND data->>'$.re.entry' IS NOT NULL;
CREATE INDEX IF NOT EXISTS entries_re_entry ON entries(data->>'$.re.entry', n)
    WHERE data->>'$.re.entry' IS NOT NULL;
CREATE INDEX IF NOT EXISTS entries_decision_done_at ON entries(unixepoch(data->>'$.ask.done.at'))
    WHERE unixepoch(data->>'$.ask.done.at') IS NOT NULL;
CREATE INDEX IF NOT EXISTS entries_conv_n ON entries(n)
    WHERE json_valid(data)
      AND data->>'role' IN ('user', 'collie')
      AND COALESCE(json_extract(data, '$.removed'), 0) = 0
      AND thread != 'workbench:asks'
      AND trim(COALESCE(data->>'text', '')) != '';
CREATE TABLE IF NOT EXISTS task_followups (path TEXT PRIMARY KEY, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS timers   (id TEXT PRIMARY KEY, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS push_subs (endpoint TEXT PRIMARY KEY, device TEXT NOT NULL, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS apns_tokens (id TEXT PRIMARY KEY, device TEXT NOT NULL, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS ext_convs  (id TEXT PRIMARY KEY, ext TEXT NOT NULL, last_at INTEGER NOT NULL, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS ext_msgs   (conv TEXT NOT NULL, id TEXT NOT NULL, at INTEGER NOT NULL, data TEXT NOT NULL, PRIMARY KEY (conv, id));
CREATE TABLE IF NOT EXISTS lark_doc_floors (
 doc TEXT NOT NULL, comment TEXT NOT NULL, reply TEXT NOT NULL,
 trigger TEXT NOT NULL DEFAULT '', outref TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(doc, comment, reply)
);
CREATE INDEX IF NOT EXISTS lark_doc_floor_trigger ON lark_doc_floors(trigger) WHERE trigger != '';
CREATE TABLE IF NOT EXISTS ext_outbox (ref TEXT PRIMARY KEY, conv TEXT NOT NULL, at INTEGER NOT NULL, state TEXT NOT NULL, data TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS ext_outbox_conv ON ext_outbox(conv, at);
CREATE INDEX IF NOT EXISTS ext_outbox_state ON ext_outbox(state, at);
CREATE INDEX IF NOT EXISTS ext_msgs_at ON ext_msgs(conv, at);
CREATE TABLE IF NOT EXISTS ext_audit  (at INTEGER NOT NULL, ext TEXT NOT NULL, action TEXT NOT NULL, ms INTEGER NOT NULL, ok INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS wb_asks (
    id TEXT PRIMARY KEY, owner BLOB NOT NULL, client_id TEXT NOT NULL, trigger_id TEXT NOT NULL UNIQUE,
    reply_ref TEXT NOT NULL UNIQUE, question TEXT NOT NULL, module_title TEXT NOT NULL, summary TEXT NOT NULL,
    UNIQUE (owner, client_id)
);
CREATE TABLE IF NOT EXISTS wb_ask_replies (
    seq INTEGER PRIMARY KEY, ask_id TEXT NOT NULL, at INTEGER NOT NULL, text TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS wb_ask_replies_ask_seq ON wb_ask_replies(ask_id, seq);
CREATE TABLE IF NOT EXISTS pane_seen (
    pane TEXT PRIMARY KEY,
    session TEXT NOT NULL DEFAULT '',
    completion_seq INTEGER NOT NULL DEFAULT 0,
    done INTEGER NOT NULL DEFAULT 0,
    done_since INTEGER NOT NULL DEFAULT 0,
    seen INTEGER NOT NULL DEFAULT 0,
    seen_at INTEGER NOT NULL DEFAULT 0,
    first_seen_at INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS topic_colors (
    topic TEXT PRIMARY KEY,
    color INTEGER NOT NULL,
    created_at INTEGER NOT NULL DEFAULT 0
);
`

func openDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema + sessionLifecycleSchema + autoArchiveSchema + leaderSchema + managedWorktreeSchema + extWatchSchema); err != nil {
		return nil, err
	}
	if err := migrateSessionLifecycle(db); err != nil {
		db.Close()
		return nil, err
	}
	if err := migratePaneSeen(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func migratePaneSeen(db *sql.DB) error {
	var has int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('pane_seen') WHERE name='first_seen_at'`).Scan(&has); err != nil {
		return err
	}
	if has == 0 {
		if _, err := db.Exec(`ALTER TABLE pane_seen ADD COLUMN first_seen_at INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	return nil
}

func idNum(id string) int64 {
	n, _ := strconv.ParseInt(strings.TrimLeft(id, "abcdefghijklmnopqrstuvwxyz"), 10, 64)
	return n
}

type rowQuerier interface {
	Query(string, ...any) (*sql.Rows, error)
}

func loadRows[T any](db rowQuerier, q string, into func(*T), args ...any) error {
	rows, err := db.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return err
		}
		v := new(T)
		if json.Unmarshal([]byte(data), v) == nil {
			into(v)
		}
	}
	return rows.Err()
}

func loadState(db *sql.DB) (*State, error) {
	st := defaultState()
	kv := map[string]string{}
	rows, err := db.Query(`SELECT k, v FROM kv`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k, v string
		rows.Scan(&k, &v)
		kv[k] = v
	}
	rows.Close()
	if v, ok := kv["seq"]; ok {
		st.Seq, _ = strconv.Atoi(v)
	}
	if v, ok := kv["settings"]; ok {
		json.Unmarshal([]byte(v), &st.Settings)
		st.Settings.migrateReply()
		st.Settings.WorkerTitle = normalizeWorkerTitle(st.Settings.WorkerTitle)
	}
	if raw := kv["retired_routers"]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &st.retiredRouters); err != nil {
			return nil, fmt.Errorf("load retired Routers: %w", err)
		}
	}
	if v, ok := kv["policies"]; ok {
		json.Unmarshal([]byte(v), &st.Policies)
	}
	if v, ok := kv["dismissed"]; ok {
		var ids []string
		if json.Unmarshal([]byte(v), &ids) == nil {
			for _, id := range ids {
				if id != "" {
					st.Dismissed[id] = true
				}
			}
		}
	}
	if v, ok := kv["pinned"]; ok {
		var ids []string
		if json.Unmarshal([]byte(v), &ids) == nil {
			seenPin := map[string]bool{}
			for _, id := range ids {
				id = strings.TrimSpace(id)
				if id != "" && !seenPin[id] {
					seenPin[id] = true
					st.Pinned = append(st.Pinned, id)
				}
			}
			if n := len(st.Pinned); n > maxPinned {
				st.Pinned = append([]string(nil), st.Pinned[n-maxPinned:]...)
			}
		}
	}

	if v, ok := kv["held"]; ok {
		if err := json.Unmarshal([]byte(v), &st.Held); err != nil {
			log.Printf("load held pending: %v", err)
		}
	}
	if v, ok := kv["reminded_at"]; ok {
		if err := json.Unmarshal([]byte(v), &st.RemindedAt); err != nil {
			log.Printf("load reminder time: %v", err)
		}
	}

	// Keep the pending queue and the receipts attached to recent chat entries.
	if err := loadRows(db, `SELECT data FROM triggers
		WHERE status = 'queued' OR id IN (SELECT id FROM triggers ORDER BY n DESC LIMIT ?)
        OR id IN (
            SELECT COALESCE(data->>'trigger_id', CASE WHEN data->>'role' = 'user' THEN 't' || (n + 1) END)
            FROM (SELECT data, n FROM entries ORDER BY n DESC LIMIT ?)
        )
		ORDER BY n`, func(t *Trigger) { st.Triggers = append(st.Triggers, t) }, keepTriggers, superSnapshotEntries); err != nil {
		return nil, err
	}
	loadRows(db, `SELECT data FROM (SELECT data, n FROM entries ORDER BY n DESC LIMIT ?) ORDER BY n`, func(e *Entry) { st.Entries = append(st.Entries, e) }, keepEntries)
	// A subscribed thread still affects routing after its recent activity ages out.
	const keepThreads = 500
	if err := loadRows(db, `SELECT data FROM threads
		WHERE id IN (SELECT id FROM threads ORDER BY last_at DESC LIMIT ?)
		OR CASE WHEN json_valid(data) THEN json_array_length(data, '$.subscribers') > 0 END`,
		func(t *Thread) { st.Threads[t.ID] = t }, keepThreads); err != nil {
		return nil, err
	}
	loadRows(db, `SELECT data FROM workers`, func(w *Worker) { st.Workers[w.Name] = w })
	loadRows(db, `SELECT data FROM timers`, func(t *Timer) {
		if t.WakeOn != nil && t.WakeOn.Regex != "" {
			if re, err := regexp.Compile(t.WakeOn.Regex); err == nil {
				t.wakeOnRe = re
			}
		}
		st.Timers = append(st.Timers, t)
	})
	st.TaskFollowups = map[string]*TaskFollowup{}
	if err := loadRows(db, `SELECT data FROM task_followups`, func(task *TaskFollowup) {
		st.TaskFollowups[task.Path] = task
	}); err != nil {
		return nil, err
	}
	if st.ManagedWorktrees, err = loadManagedWorktrees(db); err != nil {
		return nil, err
	}
	return st, nil
}

// saveState upserts the in-memory working set in one transaction.
func saveState(db *sql.DB, st *State, deletedTimers []string) error {
	return saveStateWithKV(db, st, deletedTimers, nil)
}

// saveStateWithKV upserts state and any extra kv entries in one atomic transaction.
func saveStateWithKV(db *sql.DB, st *State, deletedTimers []string, extraKV map[string]string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	put := func(q string, args ...any) {
		if err == nil {
			_, err = tx.Exec(q, args...)
		}
	}
	js := func(v any) string { b, _ := json.Marshal(v); return string(b) }

	err = writeStateSeq(tx, st.Seq)
	put(`INSERT INTO kv(k,v) VALUES('settings',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, js(st.Settings))
	put(`INSERT INTO kv(k,v) VALUES('retired_routers',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, js(st.retiredRouters))
	put(`INSERT INTO kv(k,v) VALUES('policies',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, js(st.Policies))
	dismissed := make([]string, 0, len(st.Dismissed))
	for id, on := range st.Dismissed {
		if on && id != "" {
			dismissed = append(dismissed, id)
		}
	}
	sort.Slice(dismissed, func(i, j int) bool {
		ni, nj := idNum(dismissed[i]), idNum(dismissed[j])
		if ni != nj {
			return ni < nj
		}
		return dismissed[i] < dismissed[j]
	})
	put(`INSERT INTO kv(k,v) VALUES('dismissed',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, js(dismissed))
	pinned := st.Pinned
	if pinned == nil {
		pinned = []string{}
	}
	if len(pinned) > maxPinned {
		pinned = pinned[len(pinned)-maxPinned:]
	}
	put(`INSERT INTO kv(k,v) VALUES('pinned',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, js(pinned))
	held := st.Held
	if held == nil {
		held = []string{}
	}
	put(`INSERT INTO kv(k,v) VALUES('held',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, js(held))
	put(`INSERT INTO kv(k,v) VALUES('reminded_at',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, js(st.RemindedAt))
	if len(extraKV) > 0 {
		keys := make([]string, 0, len(extraKV))
		for k := range extraKV {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if extraKV[k] == "" {
				put(`DELETE FROM kv WHERE k=?`, k)
			} else {
				put(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, k, extraKV[k])
			}
		}
	}
	for _, t := range st.Triggers {
		if err == nil {
			err = writeTrigger(tx, t)
		}
	}
	for _, th := range st.Threads {
		if err == nil {
			err = writeThread(tx, th)
		}
	}
	for _, w := range st.Workers {
		if err == nil {
			err = writeWorker(tx, w)
		}
	}
	for _, wt := range st.ManagedWorktrees {
		if err == nil {
			err = writeManagedWorktree(tx, wt)
		}
	}
	for _, e := range st.Entries {
		if err == nil {
			err = writeEntry(tx, e)
		}
	}
	for _, t := range st.Timers {
		put(`INSERT INTO timers(id,data) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data`, t.ID, js(t))
	}
	for _, id := range deletedTimers {
		put(`DELETE FROM timers WHERE id=?`, id)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// threadHistory reads older triggers of a thread straight from the DB, for
// recall beyond the in-memory working set.
func threadHistory(db *sql.DB, thread string, before int64, limit int) ([]*Trigger, error) {
	var out []*Trigger
	err := loadRows(db, `SELECT data FROM triggers WHERE thread = ? AND n < ? ORDER BY n DESC LIMIT ?`,
		func(t *Trigger) { out = append(out, t) }, thread, before, limit)
	return out, err
}

// mainEntryPage seeks directly into each main-chat index range. The empty
// thread is the legacy representation of chat:main.
func mainEntryPage(db *sql.DB, cursor int64, newer, inclusive bool, limit int) ([]*Entry, error) {
	direction := "DESC"
	op := "<"
	if newer {
		direction, op = "ASC", ">"
		if inclusive {
			op = ">="
		}
	}
	seek := "SELECT data, n FROM entries WHERE thread = ? AND n " + op + " ? ORDER BY n " + direction + " LIMIT ?"
	query := "SELECT data FROM (SELECT * FROM (" + seek + ") UNION ALL SELECT * FROM (" + seek + ")) ORDER BY n " + direction + " LIMIT ?"
	entries := make([]*Entry, 0, limit)
	err := loadRows(db, query, func(e *Entry) { entries = append(entries, e) }, mainThread, cursor, limit, "", cursor, limit, limit)
	return entries, err
}

// threadEntries reads all stored entries of a thread from SQLite, newest first.
func threadEntries(db *sql.DB, thread string) []*Entry {
	var out []*Entry
	loadRows(db, `SELECT data FROM entries WHERE (thread = ? OR (? = 'chat:main' AND thread = '')) ORDER BY n DESC`,
		func(e *Entry) { out = append(out, e) }, thread, thread)
	return out
}

// loadAgentRuns restores the models agents were started with (Herdr.runs).
func loadAgentRuns(db *sql.DB, h *Herdr) {
	m := map[string][2]string{}
	var raw string
	if db.QueryRow(`SELECT v FROM kv WHERE k='agent_runs'`).Scan(&raw) == nil {
		json.Unmarshal([]byte(raw), &m)
	}
	h.LoadRuns(m, func(m map[string][2]string) {
		b, _ := json.Marshal(m)
		if _, err := db.Exec(`INSERT INTO kv(k,v) VALUES('agent_runs',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b)); err != nil {
			log.Printf("save agent runs: %v", err)
		}
	})
}

// loadAgentNames restores the names Collie gave its agents (see Herdr.named)
// and keeps them saved in the kv table.
func loadAgentNames(db *sql.DB, h *Herdr) {
	m := map[string]string{}
	var raw string
	if db.QueryRow(`SELECT v FROM kv WHERE k='agent_names'`).Scan(&raw) == nil {
		json.Unmarshal([]byte(raw), &m)
	}
	h.LoadNames(m, func(m map[string]string) {
		b, _ := json.Marshal(m)
		if _, err := db.Exec(`INSERT INTO kv(k,v) VALUES('agent_names',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b)); err != nil {
			log.Printf("save agent names: %v", err)
		}
	})
}
