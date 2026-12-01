package collie

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func lifecycleFixture(t *testing.T) *Server {
	t.Helper()
	db, err := openDB(filepath.Join(t.TempDir(), "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	s := &Server{home: t.TempDir(), sup: &Super{db: db}}
	t.Setenv("CODEX_HOME", filepath.Join(s.home, ".codex"))
	return s
}

func lifecyclePage(t *testing.T, s *Server, group, kind, before string) ([]sessionLifecycle, string) {
	t.Helper()
	query := url.Values{"group": {group}, "kind": {kind}, "before": {before}}
	w := httptest.NewRecorder()
	s.listLifecycle(w, httptest.NewRequest(http.MethodGet, sessionLifecyclePath+"?"+query.Encode(), nil))
	if w.Code != http.StatusOK {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	var result struct {
		Sessions []sessionLifecycle `json:"sessions"`
		Next     string             `json:"next"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result.Sessions, result.Next
}

func TestLifecyclePagesAndVersionedManualArchive(t *testing.T) {
	s := lifecycleFixture(t)
	now := time.Now()
	for i := 0; i < 23; i++ {
		s.recordStopped(&Ended{Kind: "codex", Session: fmt.Sprintf("s%d", i), Ended: now.Add(time.Duration(i) * time.Second)})
	}
	s.recordStopped(&Ended{Kind: "claude", Session: "other", Ended: now})
	page, cursor := lifecyclePage(t, s, "stopped", "codex", "")
	tail, next := lifecyclePage(t, s, "stopped", "codex", cursor)
	if len(page) != 20 || len(tail) != 3 || next != "" || page[0].Session != "s22" || tail[2].Session != "s0" {
		t.Fatalf("pages: %d and %d, next %q", len(page), len(tail), next)
	}

	mark := func(body string, status int) {
		t.Helper()
		w := httptest.NewRecorder()
		s.setMark(w, httptest.NewRequest(http.MethodPost, "/api/marks", strings.NewReader(body)))
		if w.Code != status {
			t.Fatalf("setMark: %d %s", w.Code, w.Body)
		}
	}
	mark(`{"key":"|codex|s22","collie_archived":true,"archive":{"name":"Session title"}}`, http.StatusOK)
	mark(`{"key":"|claude|manual-only","collie_archived":true,"archive":{"name":"Before stopping","cwd":"/work"}}`, http.StatusOK)
	archived, _ := lifecyclePage(t, s, "archived", "", "")
	if len(archived) != 2 {
		t.Fatalf("archived: %+v", archived)
	}
	var row sessionLifecycle
	for _, current := range archived {
		if current.Session == "s22" {
			row = current
		}
	}
	if row.ID != page[0].ID || row.StoppedAt.IsZero() || row.ArchivedAt.IsZero() {
		t.Fatalf("archive lost stable identity or stopped origin: %+v", row)
	}
	mark(`{"key":"|codex|s22","collie_archived":true}`, http.StatusOK)
	mark(fmt.Sprintf(`{"key":"|codex|s22","collie_archived":false,"expected_version":%d}`, row.Version), http.StatusConflict)
	mark(fmt.Sprintf(`{"key":"|codex|s22","collie_archived":false,"expected_version":%d}`, row.Version+1), http.StatusOK)
	page, _ = lifecyclePage(t, s, "stopped", "codex", "")
	if page[0].ID != row.ID {
		t.Fatalf("restored record changed identity: %+v", page[0])
	}

	s.recordSessionRunning("codex", "", "s22")
	page, _ = lifecyclePage(t, s, "stopped", "codex", "")
	if page[0].ID == row.ID {
		t.Fatal("live session remained stopped")
	}
}

func TestCodexNativeArchiveListsAndReadsRollout(t *testing.T) {
	s := lifecycleFixture(t)
	const id = "38d7f3d4-6dda-405f-9712-31eaed874f33"
	archive := filepath.Join(s.codexHome(), "archived_sessions")
	if err := os.MkdirAll(archive, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(archive, "rollout-2026-10-30T15-01-03-"+id+".jsonl")
	if err := os.WriteFile(path, []byte("{\"type\":\"event_msg\",\"payload\":{\"type\":\"agent_message\",\"message\":\"A response\"}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rows, _ := lifecyclePage(t, s, "archived", "", "")
	if len(rows) != 1 || rows[0].Session != id || rows[0].NativeAt.IsZero() || !rows[0].ArchivedAt.IsZero() {
		t.Fatalf("native archive list: %+v", rows)
	}
	got, format := s.findTranscript("codex", "id", id, "", "")
	if got != path || format != "codex" {
		t.Fatalf("archived transcript lookup: %q, %q", got, format)
	}
	if err := s.saveNativeArchiveSnapshot(t.Context(), nativeArchiveSnapshot{}); err != nil {
		t.Fatal(err)
	}
	rows, _ = lifecyclePage(t, s, "archived", "", "")
	if len(rows) != 0 {
		t.Fatalf("native archive remained after a fresh empty snapshot: %+v", rows)
	}
}

func TestLifecycleMigratesExistingMarksAndHistory(t *testing.T) {
	s := lifecycleFixture(t)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	marks := fmt.Sprintf(`{"|claude|old":{"collie_archived":true,"unread":true,"at":%q,"archive":{"name":"Old archive"}}}`, now)
	history := fmt.Sprintf(`[{"id":"old-random","kind":"claude","session":"stopped","ended":%q}]`, now)
	if _, err := s.sup.db.Exec(`DELETE FROM kv WHERE k='session_lifecycle_migrated';
		INSERT INTO kv (k,v) VALUES('session_marks',?),('ended_sessions',?)`, marks, history); err != nil {
		t.Fatal(err)
	}
	if err := migrateSessionLifecycle(s.sup.db); err != nil {
		t.Fatal(err)
	}
	if err := migrateSessionLifecycle(s.sup.db); err != nil {
		t.Fatal(err)
	}
	archived, _ := lifecyclePage(t, s, "archived", "", "")
	stopped, _ := lifecyclePage(t, s, "stopped", "", "")
	if len(archived) != 1 || archived[0].Title != "Old archive" || len(stopped) != 1 || stopped[0].ID == "old-random" {
		t.Fatalf("migration: %v %v", archived, stopped)
	}
}
