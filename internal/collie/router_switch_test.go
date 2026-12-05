package collie

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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

func TestRouterSwitchRejectsOfflineDestination(t *testing.T) {
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	sp.setRouterOn("old", "")
	sp.st.Settings.RouterMachine = "old"
	for _, target := range []string{"new", "old"} {
		w := requestTestRouterSwitch(sp, target)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "电脑离线") ||
			sp.routerSwitch != nil || sp.st.Settings.RouterMachine != "old" || f.count("workspace.create") != 0 {
			t.Fatalf("switch to %s: %d %s", target, w.Code, w.Body)
		}
	}
	sp.s.herdr.local.conn.dial = func(context.Context) (net.Conn, error) {
		return nil, errors.New("destination herdr did not answer")
	}
	w := requestTestRouterSwitch(sp, "")
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "目标电脑未响应") ||
		sp.routerSwitch != nil || sp.st.Settings.RouterMachine != "old" {
		t.Fatalf("switch to an unresponsive hub: %d %s", w.Code, w.Body)
	}
}

func TestRouterSwitchSkipsUnrelatedComputer(t *testing.T) {
	for _, target := range []string{"", "target"} {
		t.Run("machine="+target, func(t *testing.T) {
			source, destination, unrelated := newFakeHerdr(t), newFakeHerdr(t), newFakeHerdr(t)
			sp := newRouterTestSuper(t, source)
			h := sp.s.herdr
			pane := source.add("old", routerLabel, "", "claude", sp.routerDir())
			source.panes[pane].log = "old-session.jsonl"
			h.Remember(pane, routerName)
			h.attach(&Machine{ID: "target", Name: "target", Online: true, conn: &herdrConn{dial: destination.dial}})
			workerDir := t.TempDir()
			worker := unrelated.add("worker", "", "worker", "claude", workerDir)
			node := &Machine{ID: "unrelated", Name: "unrelated", Online: true, conn: &herdrConn{dial: unrelated.dial}}
			h.attach(node)
			if _, err := h.Agents(t.Context()); err != nil {
				t.Fatal(err)
			}

			called := make(chan struct{}, 1)
			node.conn = &herdrConn{dial: func(ctx context.Context) (net.Conn, error) {
				called <- struct{}{}
				<-ctx.Done()
				return nil, ctx.Err()
			}}
			sourceLists, targetLists := source.count("agent.list"), destination.count("agent.list")
			start := time.Now()
			w := requestTestRouterSwitch(sp, target)
			t.Logf("switch returned HTTP %d in %v", w.Code, time.Since(start))

			if len(called) != 0 {
				t.Error("switch contacted the unrelated computer")
			}
			wantTargetLists := targetLists
			if target != "" {
				wantTargetLists++
			}
			if source.count("agent.list") != sourceLists+1 || destination.count("agent.list") != wantTargetLists {
				t.Error("switch should list each involved computer once")
			}
			if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"handover":true`) ||
				sp.routerSwitch == nil || sp.routerSwitch.pane != pane || sp.routerSwitch.session != "old-session" {
				t.Fatalf("switch should reserve handover of the source Router: %d %s", w.Code, w.Body)
			}
			wantWorker := join(worker, node.ID)
			if got := h.listedPaneOfName("worker"); got != wantWorker {
				t.Errorf("cached worker pane = %q, want %q", got, wantWorker)
			}
			if got := h.listedPaneAt(agentLocation{"worker", node.ID, workerDir}); got != wantWorker {
				t.Errorf("cached worker pane at location = %q, want %q", got, wantWorker)
			}
		})
	}
}

func requestTestRouterSwitch(sp *Super, machine string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	body := `{"kind":"claude","machine":` + strconv.Quote(machine) + `,"confirm":true}`
	sp.s.superSwitchAgent(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
	return w
}

func TestPausingDeliveryCancelsWaitingRouterSwitch(t *testing.T) {
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	pane := f.add("old", routerLabel, routerName, "claude", sp.routerDir())
	f.panes[pane].sim = true
	f.panes[pane].log = filepath.Join(t.TempDir(), "old-session.jsonl")
	if err := os.WriteFile(f.panes[pane].log, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	sp.st.Settings.RouterModel = "old-model"
	w := requestTestRouterSwitch(sp, "")
	if w.Code != http.StatusAccepted || sp.routerSwitch == nil {
		t.Fatalf("switch: %d %s", w.Code, w.Body)
	}
	sp.st.Settings.Paused = true
	sp.tick(t.Context())
	if sp.routerSwitch != nil || sp.handover != nil || f.count("workspace.close") != 0 ||
		!strings.Contains(chatEvents(sp), "已暂停投递") {
		t.Fatalf("waiting switch should cancel on pause: %s", chatEvents(sp))
	}
}

func TestPausingDeliveryLetsStartedRouterHandoverFinish(t *testing.T) {
	isolateHistory(t)
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	pane := f.add("old", routerLabel, routerName, "claude", sp.routerDir())
	f.panes[pane].sim = true
	f.panes[pane].log = filepath.Join(t.TempDir(), "old-session.jsonl")
	if err := os.WriteFile(f.panes[pane].log, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w := requestTestRouterSwitch(sp, "")
	if w.Code != http.StatusAccepted {
		t.Fatalf("switch: %d %s", w.Code, w.Body)
	}
	sp.tick(t.Context())
	if sp.handover == nil {
		t.Fatal("handover did not start")
	}
	sp.handover.at = time.Now().Add(-6 * time.Second)
	f.panes[pane].status = "idle"
	f.panes[pane].completionSeq++
	sp.st.Settings.Paused = true
	sp.tick(t.Context())
	if sp.routerSwitch != nil || sp.handover != nil {
		t.Fatal("started handover should finish while delivery is paused")
	}
	launchRouter(t, sp)
	if f.count("workspace.close") != 1 || f.count("agent.start") != 1 || !sp.st.Settings.Paused {
		t.Fatal("handover should replace the old session and leave delivery paused")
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
	sp.ensureRouterLocked(true, false)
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

func TestRouterDeliveryIgnoresSameNameOnAnotherComputer(t *testing.T) {
	f, old := newFakeHerdr(t), newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	pane := f.add("wNew", routerLabel, routerName, "claude", sp.routerDir())
	f.panes[pane].sim = true
	oldPane := old.add("wOld", routerLabel, routerName, "claude", t.TempDir())
	old.panes[oldPane].sim = true
	sp.s.herdr.attach(&Machine{ID: "old", Online: true, conn: &herdrConn{dial: old.dial}})
	tr := sp.Ingest("chat", mainThread, "you", "deliver here", "", routerName, "")
	sp.tick(t.Context())
	if tr.Status != "delivered" || sp.routerTurn == nil || sp.routerTurn.Pane != pane ||
		len(old.panes[oldPane].said) != 0 {
		t.Fatalf("delivery did not use the current Router: status=%s turn=%+v", tr.Status, sp.routerTurn)
	}
}
