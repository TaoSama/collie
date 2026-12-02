package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func reviewLeaderSetup(t *testing.T, sp *Super) {
	t.Helper()
	book, err := loadLeaderBook(sp.db)
	if err != nil {
		t.Fatal(err)
	}
	sp.leaders = book
}

func TestLeaderWebPushDecisionHasOneDurableOutcome(t *testing.T) {
	sp, db, call := newPendingTestEnv(t)
	reviewLeaderSetup(t, sp)
	post := func(route string, body any, want int) {
		t.Helper()
		response := call("POST", "/api/super/"+route, body)
		if response.Code != want {
			t.Fatalf("%s: got %d, want %d (%s)", route, response.Code, want, response.Body)
		}
	}
	root := addLeaderTreeRun(t, sp, "root", "")
	if err := sp.newLeaderDecisionLocked(root, nil, "blocked", "确认后续操作", leaderProceed); err != nil {
		t.Fatal(err)
	}
	entry := sp.leaders.runs[root.ID].Decision
	if d := sp.decisionLocked(entry); d.Status != decisionOpen {
		t.Fatalf("pending decision: %+v", d)
	}
	post("dismiss", map[string]string{"id": entry}, http.StatusConflict)
	if pending := sp.pendingLocked(time.Now()); len(pending) != 1 || !pending[0].RequireChoice {
		t.Fatalf("pending options: %+v", pending)
	}
	mux := http.NewServeMux()
	sp.s.auths = newAuth(db, sp.s.token)
	machineToken := "fixture-machine"
	sp.s.auths.devices[hashToken(machineToken)] = &Device{ID: "fixture", Kind: "machine"}
	sp.s.superRoutes(mux)
	req := httptest.NewRequest("POST", "/api/super/decide", bytes.NewBufferString(fmt.Sprintf(`{"id":%q,"choice":%q}`, entry, leaderProceed)))
	req.Header.Set("Authorization", "Bearer "+machineToken)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, req)
	if response.Code != http.StatusForbidden {
		t.Fatalf("machine can answer: %d", response.Code)
	}

	post("decide", map[string]string{"id": entry, "choice": "invalid"}, http.StatusUnprocessableEntity)
	post("decide", map[string]string{"id": entry, "choice": leaderProceed}, http.StatusOK)
	post("say", map[string]string{"text": leaderProceed, "re": entry}, http.StatusConflict)
	if len(sp.st.Triggers) != 0 || len(sp.pendingLocked(time.Now())) != 0 || sp.leaders.runs[root.ID].Decision != "" {
		t.Fatal("decision reached Router or stayed pending")
	}
	sp.st.Entries = nil
	reviewLeaderSetup(t, sp)
	if d := sp.decisionLocked(entry); d.Status != decisionDone || d.Answer == nil || d.Answer.Choice != leaderProceed {
		t.Fatalf("lost persisted decision: %+v", d)
	}
	if err := sp.newLeaderDecisionLocked(sp.leaders.runs[root.ID], nil, "blocked", "再次确认", leaderProceed); err != nil {
		t.Fatal(err)
	}
	pendingID := sp.leaders.runs[root.ID].Decision
	post("leaders/root/stop", nil, http.StatusAccepted)
	if d := sp.decisionLocked(pendingID); d.Status != decisionGone {
		t.Fatalf("stopped decision stayed open: %+v", d)
	}
	post("decide", map[string]string{"id": pendingID, "choice": leaderProceed}, http.StatusConflict)
}

func TestLeaderResolveRemoteHomeAndAliasFailure(t *testing.T) {
	sp := newRouterTestSuper(t, newFakeHerdr(t))
	remoteHome := t.TempDir()
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/aliases":
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		case "/api/dirs":
			if r.URL.Query().Get("path") != "" {
				t.Error("used local worker directory on a remote machine")
			}
			writeJSON(w, 200, map[string]string{"path": remoteHome})
		default:
			http.NotFound(w, r)
		}
	}))
	defer node.Close()
	address, err := url.Parse(node.URL)
	if err != nil {
		t.Fatal(err)
	}
	sp.s.herdr.attach(&Machine{ID: "remote", Name: "laptop", Online: true, Home: remoteHome,
		Agents: []string{"claude"}, client: &http.Client{Transport: rewriteHost{address.Host}}})
	st := sp.st.Settings
	st.WorkerKind, st.WorkerCwd = "claude", filepath.Join(sp.dir, "local-only")
	command := "fix build on laptop"
	got, err := sp.s.resolveLeader(t.Context(), st, "/goal", command, "", "/goal "+command)
	if err != nil || got.Cwd != remoteHome || got.Title != command || got.Alias != "" {
		t.Fatalf("remote resolution: %+v, %v", got, err)
	}
	if _, _, err := leaderSchedule("5m    "); err == nil {
		t.Fatal("accepted whitespace-only schedule")
	}
}

func TestLeaderReportCompletesUnconfirmedActiveRuns(t *testing.T) {
	sp, _, _ := newPendingTestEnv(t)
	reviewLeaderSetup(t, sp)
	for _, state := range []string{"running", "activating", "uncertain"} {
		run := addLeaderTreeRun(t, sp, state, "")
		run.State = state
		if err := sp.leaderReportLocked(run, leaderOp{Actor: run.ID, Request: "done"}, "DONE: verified three files"); err != nil {
			t.Fatal(err)
		}
		if sp.leaders.runs[run.ID].State != "completed" {
			t.Fatalf("DONE was dropped in %s", state)
		}
	}
}

func TestLeaderSnapshotBoundsHistoryWithoutLosingCounts(t *testing.T) {
	sp, _, call := newPendingTestEnv(t)
	reviewLeaderSetup(t, sp)
	root := addLeaderTreeRun(t, sp, "root", "")
	for i := range leaderRecentTerminalLimit + 3 {
		child := addLeaderTreeRun(t, sp, fmt.Sprintf("child-%d", i), root.ID)
		child.State = "completed"
		if err := sp.saveLeaderLocked(&child, nil); err != nil {
			t.Fatal(err)
		}
	}
	views := sp.leaderViewsLocked()
	if len(views) != leaderRecentTerminalLimit+1 || views[len(views)-1].Children.Completed != leaderRecentTerminalLimit+3 {
		t.Fatalf("bounded view: %+v", views)
	}
	got := call("GET", "/api/super/leaders/root", nil)
	var snapshot struct{ Children []leaderView }
	if got.Code != 200 || json.Unmarshal(got.Body.Bytes(), &snapshot) != nil || len(snapshot.Children) != leaderRecentTerminalLimit+3 {
		t.Fatalf("history snapshot: %d %s", got.Code, got.Body)
	}
}

func TestLeaderLoopStopRetriesAndConverges(t *testing.T) {
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	reviewLeaderSetup(t, sp)
	run := addLeaderTreeRun(t, sp, "loop", "")
	run.State, run.Primitive, run.SentAt = "stopping", "/loop", time.Now()
	pane := f.add("wloop", run.Name, run.Name, "claude", "/")
	f.panes[pane].screen = "──────────────\n❯\n──────────────\n"
	f.promptError = &HerdrError{Code: "agent_blocked"}
	if err := sp.saveLeaderLocked(&run, nil); err != nil {
		t.Fatal(err)
	}
	sp.closeLeader(t.Context(), run)
	run = sp.leaders.runs[run.ID]
	if run.CancelSent || run.CancelAttempt.IsZero() || run.State != "stopping" {
		t.Fatalf("failed attempt persisted as sent: %+v", run)
	}
	sp.closeLeader(t.Context(), run)
	if f.count("agent.prompt") != 1 {
		t.Fatal("cancellation did not back off")
	}
	run.CancelAttempt = time.Now().Add(-leaderStopRetry)
	if err := sp.saveLeaderLocked(&run, nil); err != nil {
		t.Fatal(err)
	}
	sp.closeLeader(t.Context(), run)
	if f.count("agent.prompt") != 2 {
		t.Fatal("cancellation did not retry")
	}
	run = sp.leaders.runs[run.ID]
	run.CancelStarted = time.Now().Add(-leaderStopWindow)
	if err := sp.saveLeaderLocked(&run, nil); err != nil {
		t.Fatal(err)
	}
	sp.closeLeader(t.Context(), run)
	run = sp.leaders.runs[run.ID]
	if run.State != "stopped" || run.Evidence != leaderStopUnconfirmed || f.count("workspace.close") != 1 {
		t.Fatalf("did not converge after timeout: %+v", run)
	}
	run.State = "stopping"
	if err := sp.saveLeaderLocked(&run, nil); err != nil {
		t.Fatal(err)
	}
	sp.closeLeader(t.Context(), run)
	if sp.leaders.runs[run.ID].State != "stopped" {
		t.Fatal("missing workspace stayed in stopping")
	}
	for _, prefix := range []string{"⎿", "⏺"} {
		if !leaderLoopCancelled.MatchString(prefix+" Pending wakeup cancelled") ||
			leaderNativeEvidence(leaderRun{Primitive: "/loop"}, prefix+" Scheduled task abcd") != 1 ||
			leaderNativeEvidence(leaderRun{Primitive: "/goal"}, prefix+" Goal set: ready") != 1 {
			t.Errorf("did not recognize terminal prefix %s", prefix)
		}
	}
}

func TestLeaderFailedLaunchCleansWorkspaceAndKeepsError(t *testing.T) {
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	reviewLeaderSetup(t, sp)
	root := addLeaderTreeRun(t, sp, "root", "")
	child := addLeaderTreeRun(t, sp, "leaf", root.ID)
	child.Evidence = leaderLaunchError(fmt.Errorf("native launcher rejected fixture flag"))
	child.Workspace = "wleaf"
	f.add(child.Workspace, child.Name, child.Name, "claude", "/")
	sp.cleanFailedLeader(context.Background(), child)
	got := sp.leaders.runs[child.ID]
	if got.State != "failed" || got.Pane != "" || got.Workspace != "" || !strings.Contains(got.Evidence, "fixture flag") ||
		sp.leaderSizeLocked(root.ID) != 0 || f.count("workspace.close") != 1 {
		t.Fatalf("launch did not clean up: %+v", got)
	}
}

func TestLeaderReadyTimeoutCleansUnusablePane(t *testing.T) {
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	reviewLeaderSetup(t, sp)
	run := addLeaderTreeRun(t, sp, "ready", "")
	run.State, run.Workspace, run.ReadyAt = "ready", "wready", time.Now().Add(-leaderReadyWindow)
	f.add(run.Workspace, run.Name, run.Name, "claude", "/")
	if err := sp.saveLeaderLocked(&run, nil); err != nil {
		t.Fatal(err)
	}
	sp.activateLeader(t.Context(), run)
	failed := sp.leaders.runs[run.ID]
	if failed.State != "failed" || !strings.Contains(failed.Evidence, "超时") || f.count("agent.prompt") != 0 || f.count("workspace.close") != 1 {
		t.Fatalf("ready timeout: %+v", failed)
	}
}
