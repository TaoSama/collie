package collie

import (
	"testing"
)

func TestRouterCancelsScheduledRetryWhenLoginIsRequired(t *testing.T) {
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	pane := f.add("old", routerLabel, routerName, "claude", sp.routerDir())
	p := f.panes[pane]
	p.sim = true
	queueRouterChat(t, sp, "request")
	sp.tick(t.Context())
	p.sim, p.status, p.screen = false, "idle", "429\n❯"
	ageRouterTurn(t, sp, false)
	sp.routerSettled(t.Context(), pane)
	if sp.routerTurn.RetryAt.IsZero() {
		t.Fatal("429 did not schedule a retry")
	}
	ageRouterTurn(t, sp, true)
	p.screen = "Not logged in\n❯"
	sp.routerSettled(t.Context(), pane)
	turn := sp.routerTurn
	if turn == nil || !turn.Alerted || !turn.RetryAt.IsZero() || turn.FailReason != "Not logged in" || f.count("agent.prompt") != 1 {
		t.Fatalf("scheduled retry survived login failure: %+v, prompts=%d", turn, f.count("agent.prompt"))
	}
}
