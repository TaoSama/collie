package collie

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRecoverStartingRejectsForeignPaneAndAmbiguousCandidates(t *testing.T) {
	t.Run("early-bound pane hijacked by manual codex is not renamed or claimed", func(t *testing.T) {
		f := newFakeHerdr(t)
		f.ws["w1"] = "orphan-claude"
		f.panes["w1:p1"] = &fakePane{ws: "w1", kind: "codex", status: "idle", screen: workerIdleScreen("codex")}
		sp := newRouterTestSuper(t, f)
		f.ws["r"] = routerName
		f.panes["r:p1"] = &fakePane{ws: "r", name: routerName, kind: "claude", status: "working", cwd: sp.routerDir(), sim: true}
		w := &Worker{
			Name:        "orphan-claude",
			Kind:        "claude",
			Thread:      mainThread,
			Cwd:         sp.s.home,
			Status:      "starting",
			PaneID:      "w1:p1",
			WorkspaceID: "w1",
			CreatedAt:   time.Now().Add(-time.Minute),
		}
		sp.st.Workers[w.Name] = w
		tr := sp.Ingest("system", mainThread, routerName, "secret claude task", "", w.Name, w.Name)
		tr.Receipt = &deliveryReceipt{Target: w.Name, State: "launching"}
		sp.startingRecoveryPending = true

		sp.recoverStartingWorkers(t.Context())
		sp.tick(t.Context())

		if f.count("agent.rename") != 0 || f.count("pane.close") != 0 {
			t.Fatalf("foreign codex pane was touched: rename=%d close=%d", f.count("agent.rename"), f.count("pane.close"))
		}
		f.mu.Lock()
		codexPane := f.panes["w1:p1"]
		f.mu.Unlock()
		if codexPane == nil || codexPane.name != "" || codexPane.kind != "codex" || len(codexPane.said) != 0 {
			t.Fatalf("manual codex pane corrupted or received worker event: %+v", codexPane)
		}
		sp.mu.Lock()
		status, ended, pane, ws := w.Status, w.Ended, w.PaneID, w.WorkspaceID
		sp.mu.Unlock()
		if status != "failed" || !ended || pane != "" || ws != "" {
			t.Fatalf("hijacked orphan did not fail cleanly: status=%q ended=%v pane=%q ws=%q", status, ended, pane, ws)
		}
	})

	t.Run("workspace with multiple ambiguous panes preserves scene", func(t *testing.T) {
		f := newFakeHerdr(t)
		f.ws["w2"] = "ambig-ws"
		f.panes["w2:p1"] = &fakePane{ws: "w2", kind: "claude", status: "idle"}
		f.panes["w2:p2"] = &fakePane{ws: "w2", kind: "claude", status: "idle"}
		sp := newRouterTestSuper(t, f)
		w := &Worker{
			Name:        "ambig-ws",
			Kind:        "claude",
			Thread:      mainThread,
			Status:      "starting",
			WorkspaceID: "w2",
			CreatedAt:   time.Now().Add(-time.Minute),
		}
		sp.st.Workers[w.Name] = w
		sp.startingRecoveryPending = true

		sp.recoverStartingWorkers(t.Context())

		if f.count("agent.rename") != 0 || f.count("pane.close") != 0 {
			t.Fatalf("ambiguous workspace was modified: rename=%d close=%d", f.count("agent.rename"), f.count("pane.close"))
		}
		if w.Status != "failed" || !w.Ended || w.PaneID != "" {
			t.Fatalf("ambiguous workspace worker = status=%q ended=%v pane=%q", w.Status, w.Ended, w.PaneID)
		}
	})

	t.Run("label fallback rejects unrelated shell without ownership evidence", func(t *testing.T) {
		f := newFakeHerdr(t)
		f.ws["w-other"] = "orphan-lbl"
		f.panes["w-other:p1"] = &fakePane{ws: "w-other", cwd: "/unrelated/dir", status: "unknown"}
		sp := newRouterTestSuper(t, f)
		w := &Worker{
			Name:      "orphan-lbl",
			Kind:      "claude",
			Thread:    mainThread,
			Cwd:       filepath.Join(sp.s.home, "my-project"),
			Status:    "starting",
			CreatedAt: time.Now().Add(-3 * time.Minute),
		}
		sp.st.Workers[w.Name] = w
		sp.startingRecoveryPending = true

		sp.recoverStartingWorkers(t.Context())

		if f.count("agent.rename") != 0 || f.count("pane.close") != 0 {
			t.Fatalf("unrelated workspace touched: rename=%d close=%d", f.count("agent.rename"), f.count("pane.close"))
		}
		if w.Status != "failed" || !w.Ended || w.PaneID != "" {
			t.Fatalf("worker unexpectedly claimed unrelated workspace: %+v", w)
		}
	})
}

func TestRecoverStartingDefersOnRemotePartialListFailure(t *testing.T) {
	remote := newFakeHerdr(t)
	remote.ws["w1"] = "rem-partial"
	remote.panes["w1:p1"] = &fakePane{ws: "w1", status: "unknown", screen: "$"}

	h, m := remoteNode(t, remote, http.NotFoundHandler(), true)
	var failWSAndPane atomic.Bool
	failWSAndPane.Store(true)
	m.conn.dial = interceptHerdrDial(remote.dial, func(method string, _ map[string]any) error {
		if failWSAndPane.Load() && (method == "workspace.list" || method == "pane.list") {
			return errors.New("simulated remote partial disconnect")
		}
		return nil
	})

	s := &Server{herdr: h, home: t.TempDir()}
	sp, err := newSuper(s, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.sup = sp

	w := &Worker{
		Name:        "rem-partial",
		Kind:        "claude",
		Machine:     m.ID,
		Thread:      mainThread,
		Status:      "starting",
		PaneID:      join("w1:p1", m.ID),
		WorkspaceID: join("w1", m.ID),
		CreatedAt:   time.Now().Add(-time.Minute),
	}
	sp.st.Workers[w.Name] = w
	sp.startingRecoveryPending = true

	// Remote agent.list returns empty agents cleanly while workspace.list and
	// pane.list fail on remote (local answers all three so aggregate calls pass).
	sp.recoverStartingWorkers(t.Context())
	if w.Status != "starting" || w.Ended || !sp.hasStartingRecoveryPending() {
		t.Fatalf("partial remote list failure falsely terminated worker: status=%q ended=%v pending=%v",
			w.Status, w.Ended, sp.hasStartingRecoveryPending())
	}

	// Once remote lists recover and the Claude agent comes up, recovery adopts it.
	remote.mu.Lock()
	remote.panes["w1:p1"].kind = "claude"
	remote.panes["w1:p1"].status = "idle"
	remote.panes["w1:p1"].screen = workerIdleScreen("claude")
	remote.mu.Unlock()
	failWSAndPane.Store(false)

	sp.recoverStartingWorkers(t.Context())
	if w.Status != "idle" || w.Ended || w.PaneID != join("w1:p1", m.ID) || sp.hasStartingRecoveryPending() {
		t.Fatalf("remote worker did not recover after partial outage healed: status=%q ended=%v pane=%q pending=%v",
			w.Status, w.Ended, w.PaneID, sp.hasStartingRecoveryPending())
	}
}

func TestRecoverMainThreadReceiptOrphanBeforeEarlyBindingFlushed(t *testing.T) {
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	f.ws["w1"] = "main-orphan"
	f.panes["w1:p1"] = &fakePane{
		ws:     "w1",
		kind:   "claude",
		status: "idle",
		cwd:    sp.s.home,
		screen: workerIdleScreen("claude"),
		sim:    true,
	}

	w := &Worker{
		Name:      "main-orphan",
		Kind:      "claude",
		Thread:    mainThread,
		Cwd:       sp.s.home,
		Status:    "starting",
		CreatedAt: time.Now().Add(-10 * time.Second),
	}
	sp.st.Workers[w.Name] = w
	tr := sp.Ingest("system", mainThread, routerName, "deliver after restart recovery", "", w.Name, w.Name)
	tr.Receipt = &deliveryReceipt{Target: w.Name, State: "launching"}

	// Follow the exact hub startup sequence from newSuper -> Run.
	sp.recoverReceiptLaunches()
	sp.startingRecoveryPending = sp.hasOrphanStartingWorkersLocked()
	if w.Status != "starting" || tr.Receipt.State != "launching" || !sp.startingRecoveryPending {
		t.Fatalf("recoverReceiptLaunches excluded main-thread worker from recovery: status=%q receipt=%q pending=%v",
			w.Status, tr.Receipt.State, sp.startingRecoveryPending)
	}

	sp.recoverStartingWorkers(t.Context())
	if w.Status != "idle" || w.PaneID != "w1:p1" || w.WorkspaceID != "w1" || tr.Receipt.State != "" {
		t.Fatalf("main-thread orphan did not recover via label fallback: status=%q pane=%q ws=%q receipt=%q",
			w.Status, w.PaneID, w.WorkspaceID, tr.Receipt.State)
	}

	sp.tick(t.Context())
	f.mu.Lock()
	said := append([]string{}, f.panes["w1:p1"].said...)
	f.mu.Unlock()
	if len(said) != 1 || !strings.Contains(said[0], tr.Text) {
		t.Fatalf("queued main-thread brief was not delivered to recovered worker: %q", said)
	}
}
