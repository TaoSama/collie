package collie

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAutoArchiveDelayAndUndo(t *testing.T) {
	s := lifecycleFixture(t)
	s.sup.st = defaultState()
	c := autoArchiveCandidate{
		Key: "|claude|sample", Kind: "claude", Session: "sample", Cwd: "/project",
	}
	stopped := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	c.Stopped = stopped.UnixMilli()
	s.recordStopped(&Ended{Kind: c.Kind, Session: c.Session, Cwd: c.Cwd, Ended: stopped})
	safe := autoArchiveResult{Safe: true, ActivityAt: c.Stopped}
	apply := func(now time.Time, evidence autoArchiveResult) {
		t.Helper()
		if err := s.applyAutoArchiveCheck(t.Context(), c, evidence, now); err != nil {
			t.Fatal(err)
		}
	}
	read := func(group string) []sessionLifecycle {
		t.Helper()
		rows, _ := lifecyclePage(t, s, group, "", "")
		return rows
	}
	apply(stopped, safe)
	if len(read("archived")) != 0 {
		t.Fatal("the default-off setting archived a session")
	}
	if err := s.sup.db.QueryRow(`SELECT count(*) FROM session_auto_archive`).Scan(&c.Verified); err != nil || c.Verified != 0 {
		t.Fatalf("default-off setting started a timer: %d %v", c.Verified, err)
	}
	s.sup.st.Settings.AutoArchive = true
	apply(stopped, safe)
	c.Verified = stopped.UnixMilli()
	apply(stopped.Add(24*time.Hour-time.Second), safe)
	if len(read("archived")) != 0 {
		t.Fatal("archived before the default delay")
	}

	// An inconclusive probe at the deadline clears the previous timer.
	apply(stopped.Add(24*time.Hour), autoArchiveResult{})
	if len(read("archived")) != 0 {
		t.Fatal("archived when the machine was unconfirmed")
	}
	c.Verified = 0
	recovered := stopped.Add(25 * time.Hour)
	apply(recovered, safe)
	c.Verified = recovered.UnixMilli()
	// Transcript activity between probes restarts the delay.
	safe.ActivityAt = recovered.Add(2 * time.Hour).UnixMilli()
	apply(recovered.Add(24*time.Hour), safe)
	if len(read("archived")) != 0 {
		t.Fatal("archived despite newer transcript activity")
	}
	c.Verified = safe.ActivityAt
	apply(recovered.Add(26*time.Hour), safe)
	rows := read("archived")
	if len(rows) != 1 || rows[0].AutoReason != "stopped" {
		t.Fatalf("archive after the new deadline: %+v", rows)
	}

	w := httptest.NewRecorder()
	body, err := json.Marshal(map[string]any{
		"key": c.Key, "collie_archived": false, "expected_version": rows[0].Version,
	})
	if err != nil {
		t.Fatal(err)
	}
	s.setMark(w, httptest.NewRequest(http.MethodPost, "/api/marks", strings.NewReader(string(body))))
	if w.Code != http.StatusOK || len(read("stopped")) != 1 {
		t.Fatalf("undo: %d %s", w.Code, w.Body)
	}
	var after string
	if err := s.scanAutoArchives(t.Context(), &after, recovered.Add(50*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if len(read("archived")) != 0 {
		t.Fatal("automatically archived the same stopped session after undo")
	}
}

func TestAutoArchiveClosedTaskWaitsForStopAndDelay(t *testing.T) {
	s := lifecycleFixture(t)
	s.sup.st = defaultState()
	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	stopped := base.Add(2 * time.Hour)
	w := &Worker{Name: "worker", Kind: "claude", Session: "sample", CreatedAt: base}
	s.sup.st.Workers = map[string]*Worker{w.Name: w}
	task := &TaskFollowup{Worker: w.Name, WorkerCreated: w.CreatedAt, ClosedAt: base.Add(time.Hour)}
	s.sup.st.TaskFollowups = map[string]*TaskFollowup{"tasks/sample.md": task}
	s.sup.st.Settings = Settings{AutoArchive: true, AutoArchiveHours: 1}
	var after string
	if err := s.scanAutoArchives(t.Context(), &after, stopped); err != nil {
		t.Fatal(err)
	}
	c := autoArchiveCandidate{
		Key: "|claude|sample", Kind: "claude", Session: w.Session, Stopped: stopped.UnixMilli(),
		Verified: stopped.UnixMilli(),
	}
	s.recordStopped(&Ended{Kind: c.Kind, Session: c.Session, Ended: stopped})
	apply := func(now time.Time) []sessionLifecycle {
		t.Helper()
		if err := s.applyAutoArchiveCheck(t.Context(), c, autoArchiveResult{Safe: true, ActivityAt: c.Stopped}, now); err != nil {
			t.Fatal(err)
		}
		rows, _ := lifecyclePage(t, s, "archived", "", "")
		return rows
	}
	if rows := apply(stopped.Add(2 * time.Hour)); len(rows) != 0 {
		t.Fatalf("worker still active: %+v", rows)
	}
	w.Ended = true
	if rows := apply(stopped.Add(59 * time.Minute)); len(rows) != 0 {
		t.Fatalf("archived before the stop delay: %+v", rows)
	}
	if rows := apply(stopped.Add(time.Hour)); len(rows) != 1 || rows[0].AutoReason != "task_closed" {
		t.Fatalf("archive for a closed task: %+v", rows)
	}
}

func TestAutoArchiveChecksOnlyTheTargetNativeSession(t *testing.T) {
	s := lifecycleFixture(t)
	check := autoArchiveCheck{Kind: "codex", Session: "this-session"}
	root := s.codexHome()
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	active := filepath.Join(root, "sessions", "rollout-this-session.jsonl")
	native := filepath.Join(root, "archived_sessions", "rollout-this-session.jsonl")
	if s.autoArchiveNativeClear(t.Context(), check, native) {
		t.Fatal("an archived rollout was treated as eligible")
	}
	index := filepath.Join(root, "state_5.sqlite")
	db, err := sql.Open("sqlite", index)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	_, err = db.Exec(`CREATE TABLE threads(id TEXT PRIMARY KEY, archived INTEGER);
		INSERT INTO threads VALUES('this-session',0),('other-session',1)`)
	if err != nil {
		t.Fatal(err)
	}
	if !s.autoArchiveNativeClear(t.Context(), check, active) {
		t.Fatal("a different native archive made the session ineligible")
	}
	if _, err := db.Exec(`UPDATE threads SET archived=1 WHERE id='this-session'`); err != nil {
		t.Fatal(err)
	}
	if s.autoArchiveNativeClear(t.Context(), check, active) {
		t.Fatal("native archived flag was ignored")
	}
	if _, err := db.Exec(`DROP TABLE threads`); err != nil {
		t.Fatal(err)
	}
	if s.autoArchiveNativeClear(t.Context(), check, active) {
		t.Fatal("unreadable native metadata was treated as safe")
	}
	if !s.nativeInventory.at.IsZero() {
		t.Fatal("targeted check refreshed the sidebar inventory")
	}
}
