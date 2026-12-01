package collie

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRouterSelectionUsesDestinationAndAlias(t *testing.T) {
	running := [2]string{"", "medium"}
	sp := &Super{
		st:             &State{Settings: Settings{RouterKind: "claude", RouterMachine: "old", RouterAlias: "review"}},
		routerLaunched: &routerLaunch{Machine: "old", Alias: "review"},
		routerRun:      &running,
	}
	machine := "old"
	req := routerSwitchRequest{Kind: "claude", Machine: &machine, Alias: "review", Effort: "medium"}
	if target := sp.routerSelectionLocked(req); !sp.sameRouterSelectionLocked(target) {
		t.Fatalf("same alias and machine should match the running options, got %+v", target)
	}
	machine = "new"
	req.Model = "ignored-model"
	target := sp.routerSelectionLocked(req)
	if target.Model != "" || sp.sameRouterSelectionLocked(target) {
		t.Fatalf("same alias on another computer must switch and own its model, got %+v", target)
	}
	sp.selectAgentLocked(target)
	if s := sp.st.Settings; s.RouterMachine != machine || s.RouterAlias != req.Alias || s.RouterModel != "" || s.RouterEffort != req.Effort {
		t.Fatalf("saved settings: machine=%q alias=%q model=%q effort=%q", s.RouterMachine, s.RouterAlias, s.RouterModel, s.RouterEffort)
	}
	req.Alias = ""
	plain := sp.routerSelectionLocked(req)
	if plain.Alias != "" || plain.Model != req.Model {
		t.Fatalf("clearing alias should keep the explicitly selected model, got %+v", plain)
	}
}

func TestRouterSwitchKeepsLaunchArgsOnAnotherComputer(t *testing.T) {
	sp := &Super{st: &State{Settings: Settings{RouterKind: "claude", RouterMachine: "old", RouterArgs: []string{"--permission-mode", "plan"}}}}
	machine := "new"
	req := routerSwitchRequest{Kind: "claude", Machine: &machine}
	target := sp.routerSelectionLocked(req)
	if strings.Join(target.Args, " ") != "--permission-mode plan" {
		t.Fatalf("lost the existing launch args: %v", target.Args)
	}
	sp.st.Settings.RouterArgs[1] = "default"
	if sp.routerSwitchSourceLocked(target) {
		t.Fatal("a later edit of the launch args did not invalidate the switch")
	}
	req.Alias = "custom"
	if target := sp.routerSelectionLocked(req); len(target.Args) != 0 {
		t.Fatalf("alias should bring its own arguments: %v", target.Args)
	}
}

func TestRouterSwitchDoesNotStartIfOldComputerDidNotAnswer(t *testing.T) {
	dir := t.TempDir()
	herdr := newHerdr(filepath.Join(dir, "test.sock"), "test", dir)
	herdr.local.conn.dial = func(context.Context) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			var req struct{ ID string }
			if err := json.NewDecoder(server).Decode(&req); err != nil {
				t.Errorf("read herdr request: %v", err)
				return
			}
			if err := json.NewEncoder(server).Encode(map[string]any{"id": req.ID, "result": map[string]any{"agents": []Agent{}}}); err != nil {
				t.Errorf("write herdr response: %v", err)
			}
		}()
		return client, nil
	}
	s := &Server{herdr: herdr, home: dir}
	s.sup = &Super{
		s: s, st: &State{Settings: Settings{RouterKind: "claude", RouterMachine: "old"}},
		routerLaunched: &routerLaunch{Machine: "old"},
	}
	// A CLI on the destination passes validation. An unanswered source must
	// still prevent a second session from starting.
	machine := ""
	kind := "claude"
	if err := os.MkdirAll(filepath.Join(dir, ".local", "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".local", "bin", kind), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(routerSwitchRequest{Kind: kind, Machine: &machine, Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	s.superSwitchAgent(response, httptest.NewRequest(http.MethodPost, "/api/super/router/switch-agent", strings.NewReader(string(body))))
	if response.Code != http.StatusServiceUnavailable || s.sup.routerSwitch != nil || s.sup.st.Settings.RouterMachine != "old" {
		t.Fatalf("switch with unknown source: status=%d settings=%+v", response.Code, s.sup.st.Settings)
	}
}

func TestRouterSwitchHandover(t *testing.T) {
	isolateHistory(t)
	tests := []struct {
		name        string
		action      string
		wantCancel  string
		wantPrompt  bool
		wantLaunch  bool
		wantFailure bool
	}{
		{name: "completion sequence starts destination", action: "complete", wantPrompt: true, wantLaunch: true},
		{name: "selected launch fails after close", action: "fail launch", wantPrompt: true, wantLaunch: true, wantFailure: true},
		{name: "unanswered source can return", action: "missed tick", wantPrompt: true, wantLaunch: true},
		{name: "answered source is gone", action: "left", wantLaunch: true},
		{name: "pane changed", action: "replace pane", wantCancel: "原会话或启动设置已变更，请重试"},
		{name: "session changed", action: "replace session", wantCancel: "原会话或启动设置已变更，请重试"},
		{name: "settings changed before prompt", action: "change model", wantCancel: "原会话或启动设置已变更，请重试"},
		{name: "settings changed during handover", action: "change effort", wantPrompt: true, wantCancel: "原会话或启动设置已变更，请重试"},
		{name: "waiting expires while offline", action: "queue timeout", wantCancel: "等待交接超时"},
		{name: "handover expires while offline", action: "handover timeout", wantPrompt: true, wantCancel: "没有等到原会话"},
		{name: "prompt rejected", action: "prompt error", wantPrompt: true, wantCancel: "无法把交接请求"},
		{name: "restart cannot interrupt switch", action: "restart"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			f := newFakeHerdr(t)
			sp := newRouterTestSuper(t, f)
			pane := f.add("wOld", routerLabel, routerName, "claude", sp.routerDir())
			oldPane := f.panes[pane]
			oldPane.sim = true
			a := liveAgent{Pane: pane, Kind: "claude", Status: "idle", Session: "old-session", CompletionSeq: 7}
			alive := map[string]liveAgent{routerName: a}
			local := map[string]bool{"": true}
			machine := ""
			target := sp.routerSelectionLocked(routerSwitchRequest{Kind: "claude", Machine: &machine, Model: "chosen-model", Effort: "high"})
			target.pane, target.session, target.requestedAt = pane, a.Session, time.Now()
			sp.routerSwitch = &target
			tick := func() { sp.checkHandover(ctx, alive, local, false) }

			switch tc.action {
			case "left":
				if err := sp.s.herdr.Call(ctx, "workspace.close", map[string]any{"workspace_id": oldPane.ws}, nil); err != nil {
					t.Fatal(err)
				}
				sp.checkHandover(ctx, nil, local, false)
				launchRouter(t, sp)
			case "replace pane":
				a.Pane = "wNew:p1"
				alive[routerName] = a
				tick()
			case "replace session":
				a.Session = "new-session"
				alive[routerName] = a
				tick()
			case "change model":
				sp.st.Settings.RouterModel = "saved-model"
				tick()
			case "prompt error":
				f.promptError = &HerdrError{Code: "agent_blocked", Message: "test prompt rejected"}
				tick()
			case "queue timeout":
				target.requestedAt = time.Now().Add(-routerSwitchWait)
				sp.checkHandover(ctx, nil, nil, true)
			case "restart":
				w := httptest.NewRecorder()
				sp.s.superRestartRouter(w, httptest.NewRequest(http.MethodPost, "/", nil))
				if w.Code != http.StatusConflict || sp.routerSwitch != &target || f.count("workspace.close") != 0 {
					t.Fatalf("restart while waiting: status=%d switch=%+v", w.Code, sp.routerSwitch)
				}
				return
			default:
				tick()
				if sp.handover == nil || sp.handover.completion != a.CompletionSeq || sp.handover.worked {
					t.Fatalf("handing over before completion: %+v", sp.handover)
				}
				if tc.action == "change effort" {
					sp.st.Settings.RouterEffort = "low"
					tick()
					break
				}
				if tc.action == "handover timeout" {
					sp.handover.at = time.Now().Add(-6 * time.Minute)
					sp.checkHandover(ctx, nil, nil, true)
					break
				}
				if tc.action == "missed tick" {
					sp.checkHandover(ctx, nil, map[string]bool{"other": true}, false)
					if sp.handover == nil || sp.routerSwitch != &target {
						t.Fatal("a missing list response cancelled the handover")
					}
				}
				if tc.wantFailure {
					f.createError = &HerdrError{Code: "test_start_failed", Message: "test launch failed"}
				}
				sp.handover.at = time.Now().Add(-6 * time.Second)
				a.CompletionSeq++
				alive[routerName] = a
				tick()
				launchRouter(t, sp)
			}

			if got := f.count("agent.prompt"); (got == 1) != tc.wantPrompt {
				t.Fatalf("prompts = %d, expected one: %t", got, tc.wantPrompt)
			}
			if tc.wantPrompt && tc.action != "prompt error" && (len(oldPane.said) != 1) {
				t.Fatal("prompt was not received")
			}
			if sp.routerSwitch != nil || sp.handover != nil {
				t.Fatalf("pending switch=%+v handover=%+v", sp.routerSwitch, sp.handover)
			}
			if tc.wantLaunch {
				if f.count("workspace.close") != 1 || f.count("workspace.create") != 1 {
					t.Fatalf("closed=%d created=%d", f.count("workspace.close"), f.count("workspace.create"))
				}
				sp.flush()
				saved, err := loadState(sp.db)
				if err != nil {
					t.Fatal(err)
				}
				if saved.Settings.RouterModel != target.Model || saved.Settings.RouterEffort != target.Effort {
					t.Fatalf("switch launch options were not saved: %+v", saved.Settings)
				}
				if tc.wantFailure {
					found := false
					for _, e := range saved.Entries {
						found = found || e.Tone == "error" && e.Ref == routerName && strings.Contains(e.Text, "test launch failed")
					}
					if !found || sp.routerProblem == "" {
						t.Fatalf("explicit launch failure not shown: problem=%q entries=%v", sp.routerProblem, saved.Entries)
					}
				} else if f.count("agent.start") != 1 || sp.routerProblem != "" {
					t.Fatal("replacement agent did not start")
				}
				return
			}
			if f.count("workspace.close") != 0 || f.count("agent.start") != 0 || sp.routerProblem != "" {
				t.Fatal("cancellation touched the original session or added recovery state")
			}
			if len(sp.st.Entries) == 0 || !strings.Contains(sp.st.Entries[len(sp.st.Entries)-1].Text, tc.wantCancel) {
				t.Fatalf("missing cancellation %q in %v", tc.wantCancel, sp.st.Entries)
			}
			if (tc.action == "change model" && sp.st.Settings.RouterModel != "saved-model") ||
				(tc.action == "change effort" && sp.st.Settings.RouterEffort != "low") {
				t.Fatal("cancellation overwrote settings")
			}
		})
	}
}

func TestExplicitRouterAliasStillRequiredAfterFailedLaunch(t *testing.T) {
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	const alias = "selected-claude"
	sp.st.Settings.RouterAlias = alias
	sp.s.aliases.put("", aliasReport{RC: "~/.zshrc", Aliases: []LauncherAlias{{Name: alias, Kind: "claude"}}}, nil)
	f.createError = &HerdrError{Code: "test_start_failed", Message: "test launch failed"}

	sp.mu.Lock()
	sp.ensureRouterLocked(true)
	sp.mu.Unlock()
	launchRouter(t, sp)
	if sp.routerProblem == "" || !sp.routerLaunchLocked().StrictAlias {
		t.Fatalf("explicit alias failure was not reported and retained: %q, %+v", sp.routerProblem, sp.routerLaunchLocked())
	}

	// Simulate a hub reload and the alias ceasing to exist before a retry.
	sp.routerLaunched = nil
	sp.s.aliases.put("", aliasReport{}, nil)
	f.createError = nil
	sp.routerLaunchAt = time.Time{}
	launchRouter(t, sp)
	if f.count("agent.start") != 0 || sp.routerLaunchLocked().Alias != alias || !sp.routerLaunchLocked().StrictAlias {
		t.Fatalf("retry fell back to a plain agent: %+v", sp.routerLaunchLocked())
	}
}

func TestRouterSwitchSameRunningSettings(t *testing.T) {
	isolateHistory(t)
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	pane := f.add("old", routerLabel, routerName, "claude", sp.routerDir())
	old := f.panes[pane]
	old.sim = true
	old.log = filepath.Join(t.TempDir(), "old-session.jsonl")
	if err := os.WriteFile(old.log, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	sp.setRouterRun([2]string{"running-model", "medium"})
	sp.st.Settings.RouterModel, sp.st.Settings.RouterEffort = "unapplied-model", "medium"
	sp.st.Settings.RouterArgs = []string{"--verbose"}
	body := `{"kind":"claude","machine":"","model":"running-model","effort":"medium","confirm":true}`
	request := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		sp.s.superSwitchAgent(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
		return w
	}
	if w := request(); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "重启后生效") ||
		sp.routerSwitch != nil || sp.st.Settings.RouterModel != "unapplied-model" ||
		!slices.Equal(sp.st.Settings.RouterArgs, []string{"--verbose"}) {
		t.Fatalf("same selection replaced pending settings: %d %s", w.Code, w.Body)
	}
	sp.st.Settings.RouterModel = "running-model"
	w := request()
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"handover":true`) ||
		sp.routerSwitch == nil || !sp.routerSwitch.restart || !sp.routerSwitch.useSavedSettings {
		t.Fatalf("same running options did not request a fresh session: %d %s", w.Code, w.Body)
	}
	queued := sp.Ingest("chat", mainThread, "you", "wait for new Router", "", routerName, "")
	sp.tick(t.Context())
	if sp.handover == nil || queued.Status != "queued" {
		t.Fatal("queued work should wait while a manual handover starts")
	}
	sp.handover.at = time.Now().Add(-6 * time.Second)
	sp.checkHandover(t.Context(), map[string]liveAgent{routerName: {
		Pane: pane, Kind: "claude", Status: "idle", Session: "old-session", CompletionSeq: 1,
	}}, map[string]bool{"": true}, true)
	launchRouter(t, sp)
	if len(old.said) != 1 || !strings.Contains(old.said[0], "requested a fresh session") ||
		f.count("workspace.close") != 1 || f.count("agent.start") != 1 ||
		*sp.routerRunLocked() != [2]string{"running-model", "medium"} {
		t.Fatal("same-option handoff did not reopen using the selected running options")
	}
}
