package collie

import (
	"bytes"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestStoppedWorkerStaysStoppedAfterReload(t *testing.T) {
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	w := &Worker{
		Name: "w1", Kind: "claude", Thread: mainThread, Cwd: sp.s.home, Status: "idle",
		WorkspaceID: "w-old", Session: "original-session", ResumeAt: time.Now().Add(-time.Minute),
		Resumed: 2, RuntimeError: true, resumeSending: true,
	}
	w.PaneID = f.add(w.WorkspaceID, w.Name, w.Name, w.Kind, w.Cwd)
	sp.st.Workers[w.Name] = w
	th := sp.threadLocked(mainThread)
	th.Subscribers = []string{w.Name, "other"}
	single := sp.ingestLocked("system", mainThread, routerName, "old task", "", w.Name, "")
	shared := sp.ingestLocked("system", mainThread, routerName, "shared task", "", w.Name, "")
	shared.Targets = append(shared.Targets, "other")
	tracked := sp.ingestLocked("router", mainThread, routerName, "old tracked task", "", w.Name, "")
	tracked.Receipt = &deliveryReceipt{Target: w.Name}
	oldPane, oldWorkspace := w.PaneID, w.WorkspaceID

	for range 2 {
		if err := sp.s.stopWorker(t.Context(), w.Name); err != nil {
			t.Fatal(err)
		}
	}
	if w.resumeSending {
		t.Fatal("stop left the automatic retry marked as sending")
	}
	if f.count("pane.send_keys") != 1 || f.count("workspace.close") != 1 {
		t.Fatal("repeated stop interrupted or closed the pane again")
	}
	st, err := loadState(sp.db)
	if err != nil {
		t.Fatal(err)
	}
	sp.st = st
	w = st.Workers[w.Name]
	if w.PaneID != "" || w.WorkspaceID != "" || w.Resumed != 0 || !w.ResumeAt.IsZero() || w.RuntimeError {
		t.Fatalf("stopped worker still has pane or retry state: %+v", w)
	}
	if got := st.Threads[mainThread].Subscribers; !slices.Equal(got, []string{"other"}) {
		t.Fatalf("subscribers after stop: %v", got)
	}
	if got := st.trigger(single.ID); got.Status != "ignored" || len(got.Targets) != 0 {
		t.Fatalf("queued task after stop: %+v", got)
	}
	if got := st.trigger(shared.ID); got.Status != "queued" || !slices.Equal(got.Targets, []string{"other"}) {
		t.Fatalf("shared task after stop: %+v", got)
	}
	if got := st.trigger(tracked.ID); got.Status != "failed" || len(got.Targets) != 0 || got.Receipt.State != "failed" || got.Receipt.RoutedBack {
		t.Fatalf("queued receipt after stop: %+v, receipt %+v", got, got.Receipt)
	}

	f.mu.Lock()
	restoredPane := f.add(oldWorkspace, w.Name, w.Name, w.Kind, w.Cwd)
	f.mu.Unlock()
	if restoredPane != oldPane {
		t.Fatalf("restored pane = %s, want %s", restoredPane, oldPane)
	}
	sp.tick(t.Context())
	if !w.Stopped || !w.Ended || w.Status != "gone" || w.PaneID != "" {
		t.Fatalf("restored pane brought the worker back: %+v", w)
	}
	if heard := routerHeard(sp); len(heard) != 0 {
		t.Fatalf("Router received a worker event after stop: %q", heard)
	}
	if events := chatEvents(sp); strings.Count(events, "w1 已停止") != 1 || strings.Contains(events, "回来了") {
		t.Fatalf("unexpected stop or recovery events: %s", events)
	}
}

func TestStoppedWorkerCanExplicitlyResume(t *testing.T) {
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	alias := "collie-test-claude"
	old := &Worker{
		Name: "w1", Kind: "claude", Thread: mainThread, Cwd: sp.s.home, Status: "idle",
		WorkspaceID: "w-old", Session: "original-session", Alias: &alias,
	}
	old.PaneID = f.add(old.WorkspaceID, old.Name, old.Name, old.Kind, old.Cwd)
	sp.st.Workers[old.Name] = old
	sp.s.herdr.Remember(old.PaneID, old.Name)
	sp.s.aliases.put(old.Machine, aliasReport{Aliases: []LauncherAlias{{Name: alias, Kind: "claude"}}}, nil)
	f.onCreate = func(p *fakePane) {
		p.screen = "$"
		p.onKeys = func(keys []string) {
			if slices.Equal(keys, []string{"enter"}) && strings.HasPrefix(p.box, alias+" ") {
				p.kind = "claude"
			}
		}
	}
	if err := sp.s.stopWorker(t.Context(), old.Name); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/super/spawn", bytes.NewBufferString(`{"resume":"w1","task":"carry on"}`))
	rec := httptest.NewRecorder()
	sp.s.superSpawn(rec, req)
	if rec.Code != 202 {
		t.Fatalf("resume status = %d: %s", rec.Code, rec.Body.String())
	}
	w := sp.st.Workers[old.Name]
	if w == old || w.Stopped || w.Ended || w.Status != "idle" || w.Session != old.Session ||
		w.Machine != old.Machine || w.Cwd != old.Cwd || workerAlias(w) != alias || w.PaneID == "" {
		t.Fatalf("resumed worker: %+v", w)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.panes[w.PaneID]
	if p == nil || !strings.HasPrefix(p.box, alias+" --resume "+old.Session+" ") {
		t.Fatalf("resume did not launch original session through its alias: %+v", p)
	}
}
