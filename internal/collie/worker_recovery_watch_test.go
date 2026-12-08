package collie

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestCachedWatchSnapshotCannotRestoreRevokedRoute(t *testing.T) {
	remote := newFakeHerdr(t)
	const proj = "/remote/proj"
	remote.ws["manual"] = "manual-space"
	remote.panes["manual:p1"] = &fakePane{
		ws:     "manual",
		name:   "victim",
		kind:   "claude",
		cwd:    proj,
		status: "idle",
		screen: workerIdleScreen("claude"),
		sim:    true,
	}

	h, m := remoteNode(t, remote, http.NotFoundHandler(), true)
	rawAgents, err := m.conn.call(t.Context(), "agent.list", nil)
	if err != nil {
		t.Fatal(err)
	}
	rawPanes, err := m.conn.call(t.Context(), "pane.list", nil)
	if err != nil {
		t.Fatal(err)
	}
	rawWS, err := m.conn.call(t.Context(), "workspace.list", nil)
	if err != nil {
		t.Fatal(err)
	}
	m.snap.set(map[string]json.RawMessage{
		"agent.list":     suffixIDs(rawAgents, m.ID),
		"pane.list":      suffixIDs(rawPanes, m.ID),
		"workspace.list": suffixIDs(rawWS, m.ID),
	})

	paneID := join("manual:p1", m.ID)
	h.Remember(paneID, "victim")
	if _, err := h.Agents(t.Context()); err != nil {
		t.Fatal(err)
	}

	s := &Server{herdr: h, home: t.TempDir()}
	sp, err := newSuper(s, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.sup = sp

	remote.mu.Lock()
	remote.panes["manual:p1"].name = ""
	remote.mu.Unlock()

	victim := &Worker{
		Name:      "victim",
		Kind:      "claude",
		Machine:   m.ID,
		Thread:    mainThread,
		Cwd:       proj,
		Status:    "starting",
		CreatedAt: time.Now().Add(-3 * time.Minute),
	}
	sp.st.Workers[victim.Name] = victim
	sp.startingRecoveryPending = true

	sp.recoverStartingWorkers(t.Context())

	loc := agentLocation{name: "victim", machine: m.ID, cwd: proj}
	assertRevoked := func(phase string) {
		t.Helper()
		if got := h.namedFor(paneID); got != "" {
			t.Fatalf("%s: remembered name = %q, want empty", phase, got)
		}
		if got := h.listedPaneOfName("victim"); got != "" {
			t.Fatalf("%s: h.names route = %q, want empty", phase, got)
		}
		if got := h.listedPaneAt(loc); got != "" {
			t.Fatalf("%s: h.located route = %q, want empty", phase, got)
		}
		if h.hasName("victim") {
			t.Fatalf("%s: hasName(victim) = true, want false", phase)
		}
		if got := h.paneOfName(t.Context(), "victim"); got != "" {
			t.Fatalf("%s: paneOfName = %q, want empty", phase, got)
		}
		if got := h.paneOfName(withCachedLists(t.Context()), "victim"); got != "" {
			t.Fatalf("%s: cached-ctx paneOfName = %q, want empty", phase, got)
		}
	}

	if !victim.Ended || victim.Status != "failed" {
		t.Fatalf("victim did not fail recovery: status=%q ended=%v", victim.Status, victim.Ended)
	}
	assertRevoked("after recovery")

	// Confirm the cached pre-swap watch frame is still populated before reading superState.
	if _, ok := m.snap.get("agent.list"); !ok {
		t.Fatal("pre-swap watch snapshot unexpectedly missing before superState")
	}
	_ = s.superState(t.Context())
	assertRevoked("after superState cached watch read")

	if _, err := h.Agents(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertRevoked("after fresh Agents read")
}
