package collie

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShowWorkerActivity(t *testing.T) {
	sp, _, call := newPendingTestEnv(t)
	const session = "show-fixture"
	now := time.Now().Truncate(time.Minute)
	updated := now.Add(-2 * time.Minute)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(sp.dir, "claude"))
	dir := filepath.Join(claudeRoot(sp.dir), "projects", "test")
	must(t, os.MkdirAll(dir, 0o700))
	path := filepath.Join(dir, session+".jsonl")
	const log = `{"type":"user","message":{"content":"Verify the release"}}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"TodoWrite","input":{"todos":[{"content":"Read the spec","status":"completed"},{"content":"Verify the release","status":"in_progress"},{"content":"Report the result","status":"pending"}]}}]}}
`
	must(t, os.WriteFile(path, []byte(log), 0o600))
	must(t, os.Chtimes(path, updated, updated))
	worker := &Worker{Name: "show-fixture", Kind: "claude", Session: session, Status: "working",
		CreatedAt: now.Add(-time.Hour), ReportAt: now.Add(-10 * time.Minute), LastReport: "Read the spec",
		Thread: mainThread, PaneID: "p1", Task: "Verify the release"}
	sp.st.Workers[worker.Name] = worker
	node := &Server{node: true, home: sp.dir}
	ts := httptest.NewServer(http.HandlerFunc(node.getTranscript))
	t.Cleanup(ts.Close)
	_, offset := updated.Zone()
	nodeZone := time.FixedZone("node", offset+2*60*60)
	remoteZone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, transcriptActivity{
			UpdatedAt: updated.In(nodeZone),
			Plan:      []planStep{{Text: "Read the spec", Status: "completed"}, {Text: "Verify the release", Status: "in_progress"}, {Text: "Report the result", Status: "pending"}},
		})
	}))
	t.Cleanup(remoteZone.Close)
	sp.s.herdr = &Herdr{remote: map[string]*Machine{
		"node":       {Online: true, client: &http.Client{Transport: rewriteHost{strings.TrimPrefix(ts.URL, "http://")}}},
		"other-zone": {Online: true, client: &http.Client{Transport: rewriteHost{strings.TrimPrefix(remoteZone.URL, "http://")}}},
	}}

	for _, tc := range []struct {
		name, machine string
		last          time.Time
		progress      string
	}{
		{"local", "", updated, "1/3 steps complete · Verify the release"},
		{"remote", "node", updated, "1/3 steps complete · Verify the release"},
		{"remote timezone", "other-zone", updated, "1/3 steps complete · Verify the release"},
		{"offline", "missing-node", worker.ReportAt, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker.Machine = tc.machine
			rec := call("GET", "/api/super/show/"+worker.Name, nil)
			out := rec.Body.String()
			if rec.Code != http.StatusOK || !strings.Contains(out, "last active: "+tc.last.Local().Format("01-02 15:04")) ||
				!strings.Contains(out, "last report ("+worker.ReportAt.Format("01-02 15:04")+"):\nRead the spec") ||
				!strings.Contains(out, "terminal: herdr pane read p1") {
				t.Fatal(out)
			}
			if got := strings.Contains(out, "progress: "); got != (tc.progress != "") ||
				got && !strings.Contains(out, "progress: "+tc.progress) {
				t.Fatal(out)
			}
		})
	}

	t.Run("canceled cold plan scan keeps activity", func(t *testing.T) {
		worker.Machine = ""
		must(t, os.WriteFile(path, []byte(log+longPlanTestTail(maxMessages)), 0o600))
		must(t, os.Chtimes(path, updated, updated))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		got := sp.workerShowTranscript(ctx, *worker)
		if !got.UpdatedAt.Equal(updated) || len(got.Plan) != 0 {
			t.Fatalf("activity after canceled plan scan: %+v", got)
		}
	})
}
