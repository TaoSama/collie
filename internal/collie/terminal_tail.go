package collie

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"
)

// A stopped or hibernated worker pane is destroyed, but its last screen is
// worth keeping: CLI crashes and auth failures often never reach the JSONL
// transcript. Tails are stored as plain text keyed by the same session key as
// session_lifecycle, so they survive hub restarts and follow the history.

const (
	terminalTailMaxLines = 200
	terminalTailMaxBytes = 64 * 1024
	// A stop whose Ended record is picked up asynchronously must not have its
	// freshly captured tail pruned before the history record exists.
	terminalTailPruneGrace = time.Hour

	terminalTailReasonHibernated = "hibernated"
	terminalTailReasonStopped    = "stopped"
)

type terminalTail struct {
	Text       string
	CapturedAt time.Time
	Reason     string
	Lines      int
}

// captureTerminalTail reads the pane's recent plain-text scrollback (ANSI
// sequences stripped by herdr), bounded to the last terminalTailMaxLines
// lines and terminalTailMaxBytes bytes. Empty output is not an error.
func (s *Server) captureTerminalTail(ctx context.Context, pane string) (string, int, error) {
	if pane == "" {
		return "", 0, nil
	}
	res, err := s.herdr.Read(ctx, pane, "recent_unwrapped", "text", terminalTailMaxLines)
	if err != nil {
		return "", 0, err
	}
	text := strings.TrimRight(res.Text, "\n")
	if text == "" {
		return "", 0, nil
	}
	if len(text) > terminalTailMaxBytes {
		text = clipBytes(text, terminalTailMaxBytes)
	}
	return text, strings.Count(text, "\n") + 1, nil
}

func terminalTailKey(machine, kind, session string) (string, bool) {
	external := externalKinds[kind]
	if external == "" || !validLifecycleSession(session) {
		return "", false
	}
	return sessionKey(machine, external, session), true
}

func (s *Server) saveTerminalTail(key, text, reason string, lines int, at time.Time) error {
	if s.sup == nil || key == "" || text == "" {
		return nil
	}
	_, err := s.sup.db.Exec(`INSERT INTO terminal_tails(session_key,text,captured_at,reason,lines)
		VALUES (?,?,?,?,?)
		ON CONFLICT(session_key) DO UPDATE SET text=excluded.text, captured_at=excluded.captured_at,
			reason=excluded.reason, lines=excluded.lines`,
		key, text, at.UnixMilli(), reason, lines)
	return err
}

func (s *Server) loadTerminalTail(key string) (*terminalTail, error) {
	if s.sup == nil || key == "" {
		return nil, nil
	}
	var t terminalTail
	var capturedMS int64
	err := s.sup.db.QueryRow(
		`SELECT text,captured_at,reason,lines FROM terminal_tails WHERE session_key=?`, key,
	).Scan(&t.Text, &capturedMS, &t.Reason, &t.Lines)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t.CapturedAt = time.UnixMilli(capturedMS)
	return &t, nil
}

type terminalTailMeta struct {
	CapturedAt time.Time
	Reason     string
	Lines      int
}

// terminalTailMetas returns lightweight tail metadata for the given session
// keys so history list responses never carry the tail text itself.
func (s *Server) terminalTailMetas(keys []string) map[string]terminalTailMeta {
	out := map[string]terminalTailMeta{}
	if s.sup == nil || len(keys) == 0 {
		return out
	}
	placeholders := strings.Repeat("?,", len(keys)-1) + "?"
	args := make([]any, len(keys))
	for i, k := range keys {
		args[i] = k
	}
	rows, err := s.sup.db.Query(
		`SELECT session_key,captured_at,reason,lines FROM terminal_tails WHERE session_key IN (`+placeholders+`)`,
		args...,
	)
	if err != nil {
		log.Printf("read terminal tail metadata: %v", err)
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var key, reason string
		var capturedMS int64
		var lines int
		if err := rows.Scan(&key, &capturedMS, &reason, &lines); err != nil {
			log.Printf("scan terminal tail metadata: %v", err)
			return out
		}
		out[key] = terminalTailMeta{CapturedAt: time.UnixMilli(capturedMS), Reason: reason, Lines: lines}
	}
	return out
}

func (s *Server) deleteTerminalTail(key string) {
	if s.sup == nil || key == "" {
		return
	}
	if _, err := s.sup.db.Exec(`DELETE FROM terminal_tails WHERE session_key=?`, key); err != nil {
		log.Printf("delete terminal tail: %v", err)
	}
}

// pruneTerminalTails drops tails whose session has no record in either history
// store. Tails inside the grace window are always kept: a manual stop writes
// its tail before the asynchronous Ended record exists.
func (s *Server) pruneTerminalTails(ended []*Ended) {
	if s.sup == nil {
		return
	}
	keep := map[string]bool{}
	rows, err := s.sup.db.Query(`SELECT DISTINCT key FROM session_lifecycle`)
	if err != nil {
		log.Printf("prune terminal tails: %v", err)
		return
	}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return
		}
		keep[k] = true
	}
	rows.Close()
	for _, e := range ended {
		if k, ok := terminalTailKey(e.Machine, e.Kind, e.Session); ok {
			keep[k] = true
		}
	}
	cutoff := time.Now().Add(-terminalTailPruneGrace).UnixMilli()
	if len(keep) == 0 {
		if _, err := s.sup.db.Exec(`DELETE FROM terminal_tails WHERE captured_at < ?`, cutoff); err != nil {
			log.Printf("prune terminal tails: %v", err)
		}
		return
	}
	keys := make([]any, 0, len(keep)+1)
	placeholders := make([]string, 0, len(keep))
	for k := range keep {
		keys = append(keys, k)
		placeholders = append(placeholders, "?")
	}
	keys = append(keys, cutoff)
	if _, err := s.sup.db.Exec(
		`DELETE FROM terminal_tails WHERE session_key NOT IN (`+strings.Join(placeholders, ",")+
			`) AND captured_at < ?`,
		keys...,
	); err != nil {
		log.Printf("prune terminal tails: %v", err)
	}
}

// terminalTailForHistoryID resolves a tail for either a session_lifecycle id
// ("s-…") or an ended_sessions record id.
func (s *Server) terminalTailForHistoryID(id string) (*terminalTail, error) {
	var key string
	err := s.sup.db.QueryRow(`SELECT key FROM session_lifecycle WHERE id=?`, id).Scan(&key)
	if err == nil {
		return s.loadTerminalTail(key)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	history.Lock()
	s.loadHistory()
	for _, e := range history.list {
		if e.ID == id {
			k, ok := terminalTailKey(e.Machine, e.Kind, e.Session)
			history.Unlock()
			if !ok {
				return nil, nil
			}
			return s.loadTerminalTail(k)
		}
	}
	history.Unlock()
	return nil, nil
}

func (s *Server) getHistoryTail(w http.ResponseWriter, r *http.Request) {
	tail, err := s.terminalTailForHistoryID(r.PathValue("id"))
	if err != nil {
		writeLifecycleError(w, err)
		return
	}
	if tail == nil {
		writeJSON(w, 404, map[string]string{"error": "未留存回收前尾屏"})
		return
	}
	writeJSON(w, 200, map[string]any{
		"text":        tail.Text,
		"captured_at": tail.CapturedAt,
		"reason":      tail.Reason,
		"lines":       tail.Lines,
	})
}
