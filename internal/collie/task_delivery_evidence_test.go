package collie

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDeliveryEvidenceKeepsOldBytesAndReadsDiffFromRepository(t *testing.T) {
	sp, _, call := newPendingTestEnv(t)
	root := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(root, "claude"))
	dir := filepath.Join(root, "repo")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		output, err := deliveryGit(context.Background(), dir, args...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return output
	}
	git("init", "-b", "main")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.com")
	git("config", "commit.gpgsign", "false")
	put := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	baseAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	commit := func(text string, at time.Time) string {
		t.Helper()
		t.Setenv("GIT_AUTHOR_DATE", at.Format(time.RFC3339))
		t.Setenv("GIT_COMMITTER_DATE", at.Format(time.RFC3339))
		put(filepath.Join(dir, "logic.txt"), text+"\n")
		git("add", "logic.txt")
		git("commit", "-m", text)
		return git("rev-parse", "HEAD")
	}
	base := commit("base", baseAt)
	session := filepath.Join(root, "claude/projects/project/bound.jsonl")
	log := "{\"type\":\"user\",\"message\":{\"content\":\"start\"}}\n"
	put(session, log)
	const taskPath = "tasks/delivery.md"
	put(filepath.Join(sp.memDir(), taskPath), "# Delivery verification\n")
	sp.st.Workers["worker"] = &Worker{Name: "worker", Cwd: alias, Kind: "claude", Session: "bound",
		FirstSession: "bound", Thread: mainThread, CreatedAt: baseAt, Status: "working"}
	if r := call("POST", "/api/super/task", TaskUpdate{Action: "start", Path: taskPath, Worker: "worker"}); r.Code != 200 {
		t.Fatalf("start: %d %s", r.Code, r.Body)
	}
	report := filepath.Join(dir, "review-report.md")
	observe := func(text string, when time.Time) {
		t.Helper()
		put(report, text)
		if err := os.Chtimes(report, when, when); err != nil {
			t.Fatal(err)
		}
		row, err := json.Marshal(map[string]any{"type": "assistant", "timestamp": when.Add(time.Second),
			"message": map[string]string{"content": "[Review](review-report.md)"}})
		if err != nil {
			t.Fatal(err)
		}
		log += string(row) + "\n"
		put(session, log)
	}
	draw := func() taskDelivery {
		t.Helper()
		r := call("GET", "/api/super/task/delivery?path="+taskPath, nil)
		var got taskDelivery
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &got) != nil {
			t.Fatalf("drawer: %d %s", r.Code, r.Body)
		}
		return got
	}
	diff := func(head, line string) {
		t.Helper()
		r := call("GET", "/api/super/task/delivery/diff?path="+taskPath, nil)
		var got deliveryDiff
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &got) != nil || got.Change == nil ||
			got.Change.Base != base || got.Change.Head != head || !strings.Contains(got.Patch, line) || strings.Contains(got.Patch, "review-report.md") {
			t.Fatalf("diff: %d %s", r.Code, r.Body)
		}
	}
	first := commit("first revision", baseAt.Add(time.Hour))
	observe("first report", baseAt.Add(time.Hour+time.Minute))
	sp.mu.Lock()
	jobs := sp.deliveryEvidenceJobsLocked(sp.st.Workers["worker"])
	sp.mu.Unlock()
	if len(jobs) != 1 {
		t.Fatalf("expected one evidence job, got %d", len(jobs))
	}
	sp.captureWorkerDeliveryEvidence(context.Background(), jobs[0], time.Now())
	var stored string
	if err := sp.db.QueryRow("SELECT v FROM kv WHERE k=?", "task-delivery-evidence:"+taskPath).Scan(&stored); err != nil || !strings.Contains(stored, first) {
		t.Fatalf("evidence saved before opening the drawer: %q, %v", stored, err)
	}
	a := draw()
	if a.Change == nil || a.Head != first || len(a.Artifacts) != 1 || a.Artifacts[0].Version != first || a.Artifacts[0].Old {
		t.Fatalf("first observation: %+v", a)
	}
	diff(first, "+first revision")

	second := commit("second revision", baseAt.Add(2*time.Hour))
	b := draw()
	if len(b.Artifacts) != 2 || b.Artifacts[0].Version != "" || b.Artifacts[1].Version != first || !b.Artifacts[1].Old {
		t.Fatalf("a stale report was stamped against the new checkout: %+v", b.Artifacts)
	}
	observe("second report", baseAt.Add(2*time.Hour+time.Minute))
	c := draw()
	if len(c.Artifacts) != 2 || c.Artifacts[0].Version != second || c.Artifacts[0].Old ||
		c.Artifacts[1].Version != first || !c.Artifacts[1].Old || c.Artifacts[0].Digest == c.Artifacts[1].Digest {
		t.Fatalf("history: %+v", c.Artifacts)
	}
	for i, expected := range []string{"second report", "first report"} {
		raw, err := os.ReadFile(c.Artifacts[i].Snapshot)
		if err != nil || string(raw) != expected {
			t.Fatalf("snapshot %d: %q (%v)", i, raw, err)
		}
	}
	diff(second, "+second revision")

	put(filepath.Join(dir, "logic.txt"), "dirty")
	observe("unstamped report", baseAt.Add(3*time.Hour))
	d := draw()
	if len(d.Artifacts) != 3 || d.Artifacts[0].Version != "" || !d.Artifacts[1].Old || !d.Artifacts[2].Old {
		t.Fatalf("dirty checkout: %+v", d.Artifacts)
	}
}

func TestDeliveryDiffEndpointDoesNotUseLegacyNodeRoute(t *testing.T) {
	node := &Server{node: true}
	handler := node.NodeRoutes()
	for path, want := range map[string]string{nodeTaskDeliveryPath: `{"status":"unknown","version":0}`, nodeTaskDeliveryDiffPath: `{}`} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", path, strings.NewReader("{}"))
		handler.ServeHTTP(rec, req)
		if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != want {
			t.Fatalf("%s = %d %s, want %s", path, rec.Code, rec.Body, want)
		}
	}
}
