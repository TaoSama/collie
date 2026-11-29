package collie

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestWorkerBlockedEventNamesItsNativeDecision(t *testing.T) {
	sp, herdr, worker, _ := decisionTestSuper(t)
	sp.st.Settings.Paused = true
	for range 2 {
		sp.tick(t.Context())
	}
	entry := sp.lastAskLocked(worker.PaneID)
	if entry == nil || len(sp.st.Entries) != 1 || len(sp.notifyBuf) != 1 || len(sp.st.Triggers) != 1 {
		t.Fatalf("already-blocked worker should create one card, notice and event: entries=%v notices=%v triggers=%v",
			sp.st.Entries, sp.notifyBuf, sp.st.Triggers)
	}
	event := sp.st.Triggers[0]
	if event.Source != "worker" || event.Ref != worker.Name || !strings.Contains(event.Text, "decision entry "+entry.ID) {
		t.Fatalf("blocked event lacks the live decision %s: %+v", entry.ID, event)
	}

	herdr.panes[worker.PaneID].screen = strings.Replace(testDialog, "Do you want to proceed?", "Allow the next command?", 1)
	sp.tick(t.Context())
	if next := sp.lastAskLocked(worker.PaneID); next == nil || next.ID == entry.ID || len(sp.st.Triggers) != 2 || entry.Ask.Done == nil {
		t.Fatalf("the next dialog should replace the old decision: %v → %v, triggers=%v", entry, next, sp.st.Triggers)
	}
}

func TestWorkerAutoTrustDoesNotCreateADecisionOrBlockedEvent(t *testing.T) {
	sp, herdr, worker, _ := decisionTestSuper(t)
	sp.st.Settings.Paused = true
	p := herdr.panes[worker.PaneID]
	worker.Cwd = "/workspaces/project"
	p.screen = readDialogFixture(t, "claude-folder-trust")
	p.onKeys = func(_ []string) { p.screen = codexHooksReview }

	sp.tick(t.Context())

	if worker.Status != "idle" || len(sp.st.Triggers) != 0 || len(sp.st.Entries) != 0 || len(sp.notifyBuf) != 0 ||
		!slices.Equal(p.sentKeys, []string{"down", "enter"}) {
		t.Fatalf("auto-trust should stay quiet: status=%s, triggers=%v, entries=%v, notices=%v, keys=%v",
			worker.Status, sp.st.Triggers, sp.st.Entries, sp.notifyBuf, p.sentKeys)
	}

	sp.lastAnswer[worker.PaneID] = time.Now().Add(-dialogRedraw)
	sp.tick(t.Context())
	sp.tick(t.Context())
	if next := sp.lastAskLocked(worker.PaneID); next == nil || len(sp.st.Triggers) != 1 ||
		!slices.Equal(next.Ask.Choices, []string{"Review hooks", "Trust all and continue"}) || len(p.sentKeys) != 2 {
		t.Fatalf("hooks immediately after trust should surface once: %v, triggers=%v, keys=%v", next, sp.st.Triggers, p.sentKeys)
	}
}

func TestWorkerAutoTrustRechecksRemoteDialog(t *testing.T) {
	sp, f, worker, _ := decisionTestSuper(t)
	p := f.panes[worker.PaneID]
	p.screen = strings.Replace(readDialogFixture(t, "claude-folder-trust"), "/workspaces/project", "~/project", 1)
	node := sp.s.NodeRoutes()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/decide") {
			f.mu.Lock()
			p.screen = codexHooksReview
			f.mu.Unlock()
		}
		node.ServeHTTP(w, r)
	})
	h, machine := remoteNode(t, f, handler, true)
	machine.Home = "/Users/remote"
	sp.s.herdr = h
	worker.PaneID, worker.Cwd = join(worker.PaneID, machine.ID), "/Users/remote/project"
	sp.workerSettled(t.Context(), worker, true)
	if len(p.sentKeys) != 0 || len(sp.st.Entries) != 0 {
		t.Fatalf("stale trust snapshot applied: keys=%v, entries=%v", p.sentKeys, sp.st.Entries)
	}
	sp.workerSettled(t.Context(), worker, true)
	if entry := sp.lastAskLocked(worker.PaneID); entry == nil || len(p.sentKeys) != 0 {
		t.Fatalf("replacement did not surface: entry=%v, keys=%v", entry, p.sentKeys)
	}
}

const codexHooksReview = `Hooks need review
 1 hook is new or changed.
 Hooks can run outside the sandbox after you trust them.
› 1. Review hooks
  2. Trust all and continue`
