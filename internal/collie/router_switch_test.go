package collie

import "testing"

func TestRouterSelectionAppliesAliasBeforeLaunch(t *testing.T) {
	running := [2]string{"", "medium"}
	sp := &Super{
		st:             &State{Settings: Settings{RouterKind: "claude", RouterAlias: "claude-focus", RouterEffort: "high"}},
		routerLaunched: &routerLaunch{Alias: "claude-review"},
		routerRun:      &running,
	}
	kind := routerSwitchRequest{Kind: "claude"}
	current := sp.routerSelectionLocked(kind, true, "claude")
	if current.Alias != "claude-review" || !sp.sameRouterSelectionLocked(current) {
		t.Fatalf("inherit should use the running launch, got %+v", current)
	}

	alias, model, effort := "claude-focus", "ignored-model", "low"
	kind.Alias, kind.Model, kind.Effort = &alias, &model, &effort
	next := sp.routerSelectionLocked(kind, true, "claude")
	if next.Alias != alias || next.Model != "" || next.Effort != effort || sp.sameRouterSelectionLocked(next) {
		t.Fatalf("switching aliases within Claude should keep the selected effort and let the alias own the model, got %+v", next)
	}
	sp.selectAgentLocked(next)
	if s := sp.st.Settings; s.RouterAlias != alias || s.RouterModel != "" || s.RouterEffort != effort {
		t.Fatalf("settings after selection: alias=%q model=%q effort=%q", s.RouterAlias, s.RouterModel, s.RouterEffort)
	}

	noAlias := ""
	kind.Alias = &noAlias
	plain := sp.routerSelectionLocked(kind, true, "claude")
	if plain.Alias != "" || plain.Model != model || sp.sameRouterSelectionLocked(plain) {
		t.Fatalf("explicit no alias should launch plainly with the selected model, got %+v", plain)
	}
}
