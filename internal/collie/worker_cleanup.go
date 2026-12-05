package collie

import (
	"context"
	"fmt"
	"strings"
)

// workerRootPane is the pane created with the worker's workspace. PaneID can
// follow an agent that later appears in a different pane.
func (w Worker) workerRootPane() string {
	workspace, machine := split(w.WorkspaceID)
	if workspace == "" {
		return ""
	}
	return join(workspace+":p1", machine)
}

// reclaimWorkerPane returns the conversation ID and the pane address if the
// terminal was kept. Closing the last pane also removes its workspace.
func (s *Server) reclaimWorkerPane(ctx context.Context, w Worker) (string, string, error) {
	session := w.Session
	root, pane := w.workerRootPane(), w.PaneID
	if pane == "" {
		pane = root
	}
	if pane == "" || pane != root {
		return session, pane, nil
	}

	screen, err := s.herdr.Read(ctx, pane, "visible", "ansi", 0)
	if notFound(err) {
		return session, "", nil
	}
	if err != nil {
		return session, "", fmt.Errorf("read pane %s: %w", pane, err)
	}
	// Check identity, focus and status after reading the terminal.
	var info struct{ Agent Agent }
	err = s.herdr.Call(ctx, "agent.get", map[string]any{"target": pane}, &info)
	if notFound(err) {
		// The agent can be gone while the terminal is still in use as a shell.
		return session, pane, nil
	}
	if err != nil {
		return session, "", fmt.Errorf("inspect pane %s: %w", pane, err)
	}
	agent := info.Agent
	kind := kinds[w.Kind]
	if agent.PaneID != pane || agent.WorkspaceID != w.WorkspaceID ||
		deref(agent.Name) != w.Name || deref(agent.Agent) != kind {
		return session, pane, nil
	}
	if agent.Session != nil {
		if session != "" && agent.Session.Value != "" && session != agent.Session.Value {
			return session, pane, nil
		}
		if session == "" {
			session = agent.Session.Value
		}
	}
	if session == "" {
		// herdr does not always know (Antigravity); ask the pane's machine.
		local, machine := split(pane)
		session = s.titlesFor(machine, ctx)[local].Session
	}
	if agent.Focused || agent.LaunchPending || w.Background != nil ||
		(agent.AgentStatus != "idle" && agent.AgentStatus != "done") {
		return session, pane, nil
	}
	plain := plainClaudeEffort(screen.Text)
	if screenAsks(plain) || hasBackground(plain) || screenCompacting(kind, plain) ||
		!workerEmptyInput(screen.Text, kind) {
		return session, pane, nil
	}
	if err := s.herdr.Call(ctx, "pane.close", map[string]any{"pane_id": pane}, nil); err != nil && !notFound(err) {
		return session, "", fmt.Errorf("close pane %s: %w", pane, err)
	}
	s.herdr.forgetLiveName(pane, w.Name)
	return session, "", nil
}

func workerEmptyInput(screen, kind string) bool {
	if kind == "claude" {
		_, empty, ok := claudeEffortPrompt(screen)
		return ok && empty
	}
	lines := strings.Split(screen, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if plain := plainClaudeEffort(lines[i]); isPromptLine(plain) {
			return emptyBoxRe.MatchString(plain) || agentInputSuggestion(lines[i])
		}
	}
	return false
}
