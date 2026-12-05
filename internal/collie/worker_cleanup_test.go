package collie

import (
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStopWorkerKeepsUserPanes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(*Worker, *fakePane)
		keepJob bool
	}{
		{name: "focused sibling"},
		{name: "headless default focus", change: func(_ *Worker, p *fakePane) { p.focused, p.launchPending = true, true }},
		{name: "working worker pane", change: func(_ *Worker, p *fakePane) { p.status = "working" }, keepJob: true},
		{name: "background shell", change: func(_ *Worker, p *fakePane) {
			p.status = "done"
			p.screen = "────\n❯\n────\n⏵⏵ bypass permissions on · 1 shell"
		}, keepJob: true},
		{name: "unsent draft", change: func(_ *Worker, p *fakePane) {
			p.screen = "────\n❯ ask another question\n────"
		}, keepJob: true},
		{name: "shell after agent exit", change: func(_ *Worker, p *fakePane) { p.kind = "" }, keepJob: true},
		{name: "different session in the original pane", change: func(_ *Worker, p *fakePane) {
			p.log = "other-session.jsonl"
		}, keepJob: true},
		{name: "worker followed its name to a split", change: func(w *Worker, _ *fakePane) {
			w.PaneID = w.WorkspaceID + ":p2"
		}, keepJob: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHerdr(t)
			sp := newRouterTestSuper(t, f)
			w := &Worker{Name: "job", Kind: "claude", Thread: mainThread, Status: "idle",
				WorkspaceID: "w-job", Session: "original-session"}
			jobPane := f.add(w.WorkspaceID, w.Name, w.Name, w.Kind, sp.s.home)
			userPane := w.WorkspaceID + ":p2"
			f.panes[userPane] = &fakePane{ws: w.WorkspaceID, name: "human", kind: "claude", status: "working", focused: true}
			f.panes[jobPane].screen = workerIdleScreen(w.Kind)
			w.PaneID = jobPane
			sp.st.Workers[w.Name] = w
			if tc.change != nil {
				tc.change(w, f.panes[jobPane])
			}
			workspace := w.WorkspaceID

			if err := sp.s.stopWorker(t.Context(), w.Name); (err != nil) != tc.keepJob {
				t.Fatalf("stop result: %v", err)
			}
			if f.panes[userPane] == nil || f.ws[workspace] == "" || (f.panes[jobPane] != nil) != tc.keepJob {
				t.Fatalf("unexpected pane state after stop: %v, workspaces %v", f.panes, f.ws)
			}
			if f.count("workspace.close") != 0 || w.Session != "original-session" {
				t.Fatalf("stop closed a workspace or lost the conversation: %+v", w)
			}
			if tc.keepJob {
				if w.Stopped || w.Ended || w.PaneID == "" || w.WorkspaceID == "" || strings.Contains(chatEvents(sp), "已停止") {
					t.Fatalf("unconfirmed stop detached the worker: %+v", w)
				}
				if _, err := sp.resumeFrom(w.Name); err == nil {
					t.Fatal("a kept pane allowed a concurrent resume")
				}
				if tc.name != "working worker pane" && f.count("pane.send_keys") != 0 {
					t.Fatal("stop sent input to a protected pane")
				}
			} else if !w.Stopped || !w.Ended || w.PaneID != "" || w.WorkspaceID != "" {
				t.Fatalf("confirmed stop left scheduling active: %+v", w)
			}
		})
	}
}

func TestStopWorkerRestoresHerdrName(t *testing.T) {
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	w := &Worker{Name: "job", Kind: "agy", Status: "done", Thread: mainThread, WorkspaceID: "w-job"}
	w.PaneID = f.add(w.WorkspaceID, w.Name, "", "agy", sp.s.home)
	f.panes[w.PaneID].status = "done"
	f.panes[w.PaneID].screen = workerIdleScreen(w.Kind)
	sp.s.herdr.named[w.PaneID] = w.Name
	sp.st.Workers[w.Name] = w

	for _, kind := range []string{"agent", "pane"} {
		var reply struct {
			Type  string
			Agent Agent
			Pane  Agent
		}
		params := map[string]any{"pane_id": w.PaneID}
		if kind == "agent" {
			params = map[string]any{"target": w.PaneID}
		}
		if err := sp.s.herdr.Call(t.Context(), kind+".get", params, &reply); err != nil {
			t.Fatal(err)
		}
		if reply.Type != kind+"_info" || (deref(reply.Agent.Name) != w.Name && deref(reply.Pane.Name) != w.Name) {
			t.Errorf("%s.get did not preserve the type and restore the name: %+v", kind, reply)
		}
	}
	if err := sp.s.stopWorker(t.Context(), w.Name); err != nil {
		t.Fatal(err)
	}
	if !w.Stopped || f.count("pane.close") != 1 {
		t.Fatalf("stop did not close the restored Agy worker: %+v", w)
	}
}

func TestStopWorkerGoneShell(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Worker, *fakePane)
	}{
		{name: "restored shell"},
		{name: "focused", change: func(_ *Worker, p *fakePane) { p.focused = true }},
		{name: "scrollback", change: func(_ *Worker, p *fakePane) { p.scrollback = 1 }},
		{name: "changed screen", change: func(_ *Worker, p *fakePane) { p.revision++ }},
		{name: "typed command", change: func(_ *Worker, p *fakePane) { p.screen += " sleep 100" }},
		{name: "active worker", change: func(w *Worker, _ *fakePane) { w.Ended, w.Status = false, "idle" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHerdr(t)
			sp := newRouterTestSuper(t, f)
			w := &Worker{Name: "job", Kind: "codex", Status: "gone", Ended: true, Thread: mainThread, WorkspaceID: "w-job"}
			w.PaneID = f.add(w.WorkspaceID, w.Name, "", "", "/tmp/collie")
			p := f.panes[w.PaneID]
			p.status, p.revision, p.screen = "unknown", 1, "➜  collie git:(main)"
			if tc.change != nil {
				tc.change(w, p)
			}
			sp.st.Workers[w.Name] = w

			err := sp.s.stopWorker(t.Context(), w.Name)
			wantClose := tc.change == nil
			if (err == nil) != wantClose || w.Stopped != wantClose || (f.count("pane.close") == 1) != wantClose || len(p.sentKeys) != 0 {
				t.Fatalf("stop result = %v, stopped = %v, closes = %d, keys = %v", err, w.Stopped, f.count("pane.close"), p.sentKeys)
			}
		})
	}
}

func TestStopWorkerExplainsBackgroundTerminal(t *testing.T) {
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	w := &Worker{Name: "job", Kind: "codex", Status: "done", Thread: mainThread, WorkspaceID: "w-job"}
	w.PaneID = f.add(w.WorkspaceID, w.Name, w.Name, w.Kind, sp.s.home)
	p := f.panes[w.PaneID]
	const footer = "1 background terminal running · /ps to view · /stop to close"
	p.status, p.screen = "done", footer+"\n"+workerIdleScreen(w.Kind)
	sp.st.Workers[w.Name] = w

	err := sp.s.stopWorker(t.Context(), w.Name)
	if err == nil || !strings.Contains(err.Error(), footer) || w.Stopped || f.count("pane.close") != 0 || len(p.sentKeys) != 0 {
		t.Fatalf("stop result = %v, stopped = %v, closes = %d, keys = %v", err, w.Stopped, f.count("pane.close"), p.sentKeys)
	}
}

func TestBotAgentRetirementKeepsUserPane(t *testing.T) {
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	w := &Worker{Name: "job", Kind: "claude", Thread: mainThread, Status: "idle", WorkspaceID: "w-job"}
	jobPane := f.add(w.WorkspaceID, w.Name, w.Name, w.Kind, sp.s.home)
	userPane := w.WorkspaceID + ":p2"
	f.panes[userPane] = &fakePane{ws: w.WorkspaceID, name: "human", kind: "claude", status: "working"}
	f.panes[jobPane].screen = workerIdleScreen(w.Kind)
	w.PaneID = jobPane
	sp.st.Workers[w.Name] = w
	sp.retireBotAgentLocked(w)

	sp.finishBotAgentRetirements(t.Context(), map[string]bool{"": true})

	if !w.Ended || w.BotAgentRetiring || f.panes[jobPane] != nil || f.panes[userPane] == nil {
		t.Fatalf("retirement left unexpected state: worker=%+v panes=%v", w, f.panes)
	}
}

func workerIdleScreen(kind string) string {
	switch kind {
	case "codex":
		return "› \x1b[2mAsk Codex to do anything\x1b[0m"

	case "agy":
		return "│ > \x1b[2mType your message...\x1b[0m │"
	default:
		return "────\n❯\n────"
	}
}

func TestWorkerStopInterruptsTurn(t *testing.T) {
	dialog := strings.Replace(agyTrust, "Accessing workspace:", "Workspace approval:", 1)
	for _, tc := range []struct {
		name, kind, status, screen          string
		folderGate, remainsBlocked, protect bool
	}{
		{name: "working", kind: "claude", status: "working", screen: workerIdleScreen("claude")},
		{name: "Claude suggestion", kind: "claude", status: "idle", screen: "────\n❯ \x1b[7mT\x1b[0m\x1b[2mry\x1b[0m\n────"},
		{name: "Agy trust gate", kind: "agy", status: "blocked", screen: agyTrust, folderGate: true},
		{name: "Agy option dismissed", kind: "agy", status: "blocked", screen: dialog},
		{name: "Agy option still visible", kind: "agy", status: "blocked", screen: dialog, remainsBlocked: true},
		{name: "Agy draft while marked blocked", kind: "agy", status: "blocked", screen: "> do not discard my draft", protect: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHerdr(t)
			sp := newRouterTestSuper(t, f)
			w := &Worker{Name: "job", Kind: tc.kind, Thread: mainThread, Status: tc.status,
				WorkspaceID: "w-job", Session: "original-session"}
			w.PaneID = f.add(w.WorkspaceID, w.Name, w.Name, w.Kind, sp.s.home)
			p := f.panes[w.PaneID]
			p.status, p.screen = tc.status, tc.screen
			p.onKeys = func(keys []string) {
				if len(keys) == 1 && keys[0] == "esc" && !tc.remainsBlocked {
					p.status, p.screen = "idle", workerIdleScreen(w.Kind)
				}
			}
			sp.st.Workers[w.Name] = w

			err := sp.s.stopWorker(t.Context(), w.Name)
			if tc.protect {
				if err == nil || w.Stopped || len(p.sentKeys) != 0 || f.count("pane.close") != 0 {
					t.Fatalf("draft did not protect the pane: error=%v worker=%+v keys=%v", err, w, p.sentKeys)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			interrupted := len(p.sentKeys) == 1 && p.sentKeys[0] == "esc"
			if !w.Stopped || f.count("pane.close") != 1 || interrupted == tc.folderGate {
				t.Fatalf("unexpected close or interrupt: %+v keys %v", w, p.sentKeys)
			}
		})
	}
}

func TestWorkerInputState(t *testing.T) {
	for _, tc := range []struct {
		kind, screen string
		empty        bool
	}{
		{"codex", workerIdleScreen("codex"), true},
		{"codex", "› drafted input", false},
		{"agy", "│ >                  │", true},
		{"agy", workerIdleScreen("agy"), true},
		{"agy", "> \x1b[2mAsk anything\x1b[0m", true},
		{"agy", "│ > drafted input       │", false},
		{"agy", "> Plan mode: research & plan only (shift+tab to cycle)", true},
		{"agy", "> Auto mode: edits & safe commands auto-approved (shift+tab to cycle)", true},
		{"agy", "> Use plan mode (shift+tab to cycle)", false},
		{"agy", "────\n> Plan mode: research & plan only\n  (shift+tab to cycle)\n────\n? for shortcuts", true},
		{"agy", "────\n> Plan mode: research & plan only (shift+tab to cycle)\n  my draft\n────", false},
		{"claude", "────\n❯ \x1b[7mT\x1b[0;38;5;8mry\x1b[0m\n────", true},
		{"claude", "────\n❯ \x1b[7mT\x1b[0;90;22mry\x1b[0m\n────", true},
		{"claude", "────\n❯ \x1b[7md\x1b[0mraft\n────", false},
	} {
		if got, found := workerInputState(tc.screen, tc.kind); !found || got != tc.empty {
			t.Errorf("%s input %q: empty=%t found=%t", tc.kind, tc.screen, got, found)
		}
	}
}

func TestStoppedUnpublishedLaunchRetriesClose(t *testing.T) {
	for _, code := range []string{"agent_not_ready", "fixture_name_error"} {
		t.Run(code, func(t *testing.T) {
			f := newFakeHerdr(t)
			sp := newRouterTestSuper(t, f)
			f.startError = &HerdrError{Code: code}
			f.closeError = &HerdrError{Code: "close_failed"}
			created, release := make(chan struct{}), make(chan struct{})
			releaseCreate := sync.OnceFunc(func() { close(release) })
			defer releaseCreate()
			f.onCreate = func(*fakePane) {
				f.panes["wN1:p2"] = &fakePane{ws: "wN1", kind: "claude", status: "working"}
				close(created)
				<-release
			}
			w, started, err := sp.Spawn(SpawnSpec{Name: "job", Kind: "claude", Conv: "test", Cwd: sp.s.home, Resume: "fixture-session"})
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-created:
			case <-time.After(5 * time.Second):
				t.Fatal("workspace did not start creating")
			}
			if err := sp.s.stopWorker(t.Context(), w.Name); err != nil {
				t.Fatal(err)
			}
			releaseCreate()
			select {
			case err := <-started:
				if err == nil {
					t.Fatal("stopped launch reported success")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("launch did not settle")
			}
			if !w.launchCleanupPending() {
				t.Fatalf("failed close lost the cleanup address: %+v", w)
			}
			if _, err := sp.resumeFrom(w.Name); err == nil {
				t.Fatal("resume was allowed while the first pane still existed")
			}
			f.mu.Lock()
			f.closeError = nil
			f.mu.Unlock()
			sp.finishLaunchCleanup(t.Context(), map[string]bool{"": true})
			if w.launchCleanupPending() || f.panes["wN1:p1"] != nil || f.panes["wN1:p2"] == nil {
				t.Fatalf("retry lost or closed the wrong pane: %+v", w)
			}
			if _, err := sp.resumeFrom(w.Name); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestUnpublishedLaunchCleanupKeepsDifferentUnnamedAgent(t *testing.T) {
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	w := &Worker{Name: "job", Kind: "claude", WorkspaceID: "w-job", Ended: true, Stopped: true}
	pane := f.add(w.WorkspaceID, "replacement", "", "agy", sp.s.home)
	sp.st.Workers[w.Name] = w

	sp.finishLaunchCleanup(t.Context(), map[string]bool{"": true})

	if !w.launchCleanupPending() || f.panes[pane] == nil || f.count("pane.close") != 0 {
		t.Fatalf("retry closed a different unnamed agent or forgot the original address: %+v", w)
	}
}
