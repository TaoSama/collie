package collie

import (
	"strings"
	"testing"
)

func TestStopWorkerKeepsUserPanes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(*Worker, *fakePane)
		keepJob bool
	}{
		{name: "focused sibling"},
		{name: "focused worker pane", change: func(_ *Worker, p *fakePane) { p.focused = true }, keepJob: true},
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

			if err := sp.s.stopWorker(t.Context(), w.Name); err != nil {
				t.Fatal(err)
			}
			if f.panes[userPane] == nil || f.ws[workspace] == "" || (f.panes[jobPane] != nil) != tc.keepJob {
				t.Fatalf("unexpected pane state after stop: %v, workspaces %v", f.panes, f.ws)
			}
			if f.count("workspace.close") != 0 || f.count("pane.send_keys") != 0 {
				t.Fatal("stop sent input or tried to close the whole workspace")
			}
			if !w.Stopped || !w.Ended || w.PaneID != "" || w.WorkspaceID != "" || w.Session != "original-session" {
				t.Fatalf("stop lost the conversation or left scheduling active: %+v", w)
			}
			if kept := strings.Contains(chatEvents(sp), "面板已保留"); kept != tc.keepJob {
				t.Fatalf("unexpected stop event: %s", chatEvents(sp))
			}
		})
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
		return "› \x1b[7m \x1b[0m\x1b[2mAsk Codex to do anything\x1b[0m"
	case "agy":
		return ">"
	default:
		return "────\n❯\n────"
	}
}
