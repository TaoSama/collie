package collie

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// workerRootPane is the pane created with the worker's workspace. PaneID can
// follow an agent that later appears in a different pane.
func (w Worker) workerRootPane() string {
	return joinRootPane(w.WorkspaceID)
}

func joinRootPane(id string) string {
	workspace, machine := split(id)
	if workspace == "" {
		return ""
	}
	return join(workspace+":p1", machine)
}

func workerPaneInUse(pane string) error {
	return &HerdrError{Code: "worker_pane_in_use", Message: "已保留窗格 " + pane + "，请在原窗格核对会话或输入后再停止"}
}

func (s *Server) stopWorkerSession(ctx context.Context, w Worker) (string, error) {
	root, pane := w.workerRootPane(), w.PaneID
	if pane == "" {
		pane = root
	}
	if pane == "" {
		return w.Session, nil
	}
	if pane != root {
		return w.Session, s.workerPaneConflict(ctx, pane)
	}

	agent, screen, err := s.workerStopView(ctx, w, pane)
	if err != nil || agent.PaneID == "" {
		return w.Session, err
	}
	session := w.Session
	if id := workerAgentSession(agent); id != "" {
		session = id
	}
	if session == "" {
		local, machine := split(pane)
		session = s.titlesFor(machine, ctx)[local].Session
	}
	kind := kinds[w.Kind]
	status := agent.AgentStatus
	plain := plainClaudeEffort(screen)
	if workerHasDraft(screen, kind, status) || w.Background != nil || hasBackground(plain) ||
		(status != "idle" && status != "done" && status != "working" && status != "blocked") {
		return session, workerPaneInUse(pane)
	}
	// The Agy folder gate precedes any turn. Esc exits to the shell, so
	// close the confirmed worker pane while the gate still identifies it.
	if kind == "agy" && status == "blocked" {
		if approval, ok := visibleApproval(plain); ok && trustDialogDir(approval) != "" {
			return session, s.herdr.closeWorkerPane(ctx, pane, w.Name)
		}
	}
	if err := s.herdr.SendKeys(ctx, pane, "esc"); err != nil {
		if notFound(err) {
			return session, s.workerPaneConflict(ctx, pane)
		}
		return session, fmt.Errorf("interrupt pane %s: %w", pane, err)
	}
	if kind == "codex" && session != "" {
		if err := s.stopCodexTurn(ctx, w.Machine, session); err != nil {
			return session, fmt.Errorf("interrupt worker %s: %w", w.Name, err)
		}
	}

	w.Session = session
	// Let the terminal settle after Esc and confirm it still belongs to the
	// same worker. A live turn or new input keeps the pane attached.
	if status == "working" || status == "blocked" {
		if err := sleepCtx(ctx, 700*time.Millisecond); err != nil {
			return session, err
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		agent, screen, err = s.workerStopView(ctx, w, pane)
		if err != nil || agent.PaneID == "" {
			return session, err
		}
		if status != "working" || agent.AgentStatus != "working" || time.Now().After(deadline) {
			break
		}
		if err := sleepCtx(ctx, 200*time.Millisecond); err != nil {
			return session, err
		}
	}
	plain = plainClaudeEffort(screen)
	settled := agent.AgentStatus == "idle" || agent.AgentStatus == "done"
	waiting := status == "blocked" && agent.AgentStatus == "blocked"
	if (!settled && !waiting) || workerHasDraft(screen, kind, agent.AgentStatus) || hasBackground(plain) ||
		screenCompacting(kind, plain) || (!waiting && screenAsks(plain)) {
		return session, workerPaneInUse(pane)
	}
	return session, s.herdr.closeWorkerPane(ctx, pane, w.Name)
}

func workerAgentSession(agent Agent) string {
	if agent.Session == nil {
		return ""
	}
	return sessionID(agent.Session.Kind, agent.Session.Value)
}

func (s *Server) workerStopView(ctx context.Context, w Worker, pane string) (Agent, string, error) {
	screen, err := s.herdr.Read(ctx, pane, "visible", "ansi", 0)
	if notFound(err) {
		s.herdr.forgetLiveName(pane, w.Name)
		return Agent{}, "", nil
	}
	if err != nil {
		return Agent{}, "", fmt.Errorf("read pane %s: %w", pane, err)
	}
	var info struct{ Agent Agent }
	if err := s.herdr.Call(ctx, "agent.get", map[string]any{"target": pane}, &info); err != nil {
		if notFound(err) {
			return Agent{}, "", s.workerPaneConflict(ctx, pane)
		}
		return Agent{}, "", fmt.Errorf("inspect pane %s: %w", pane, err)
	}
	agent := info.Agent
	id := workerAgentSession(agent)
	if agent.PaneID != pane || agent.WorkspaceID != w.WorkspaceID || deref(agent.Name) != w.Name ||
		deref(agent.Agent) != kinds[w.Kind] ||
		(id != "" && ((w.Session != "" && id != w.Session) || (w.FirstSession != "" && id != w.FirstSession))) {
		return Agent{}, "", workerPaneInUse(pane)
	}
	return agent, screen.Text, nil
}

// A missing agent can still have a live shell in its old terminal.
func (s *Server) workerPaneConflict(ctx context.Context, pane string) error {
	_, err := s.herdr.Pane(ctx, pane)
	switch {
	case notFound(err):
		return nil
	case err != nil:
		return fmt.Errorf("inspect pane %s: %w", pane, err)
	default:
		return workerPaneInUse(pane)
	}
}

func (h *Herdr) closeUnpublishedWorkerPane(ctx context.Context, w Worker) error {
	pane := w.workerRootPane()
	var info struct{ Agent Agent }
	if err := h.Call(ctx, "agent.get", map[string]any{"target": pane}, &info); err != nil && !notFound(err) {
		return fmt.Errorf("inspect unpublished pane %s: %w", pane, err)
	}
	// Startup can fail before the agent has a name. A different agent
	// or conversation is evidence that the original pane was taken over.
	name, kind := deref(info.Agent.Name), deref(info.Agent.Agent)
	session := workerAgentSession(info.Agent)
	if (name != "" && name != w.Name) || (kind != "" && kinds[w.Kind] != "" && kind != kinds[w.Kind]) ||
		(session != "" && w.Session != "" && session != w.Session) {
		return workerPaneInUse(pane)
	}
	return h.closeWorkerPane(ctx, pane, w.Name)
}

func (h *Herdr) closeWorkerPane(ctx context.Context, pane, name string) error {
	if err := h.Call(ctx, "pane.close", map[string]any{"pane_id": pane}, nil); err != nil && !notFound(err) {
		return fmt.Errorf("close pane %s: %w", pane, err)
	}
	h.forgetLiveName(pane, name)
	return nil
}

func workerHasDraft(screen, kind, status string) bool {
	if status == "blocked" && screenAsks(plainClaudeEffort(screen)) {
		return false // the selected option is not the composer
	}
	empty, found := workerInputState(screen, kind)
	return found && !empty
}

// workerInputState inspects the composer for an unsent draft.
func workerInputState(screen, kind string) (empty, found bool) {
	if kind == "claude" {
		_, empty, found = claudeEffortPrompt(screen)
		return empty, found
	}
	lines := strings.Split(screen, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		row := lines[i]
		cells := parseScreenLine(row)
		plain := plainScreenLine(row, cells)
		if !isPromptLine(strings.TrimRight(strings.TrimSpace(plain), "│┃|")) {
			continue
		}
		if kind == "agy" && agyModeHint(lines, i, plain) {
			return true, true
		}
		for len(cells) > 0 && (cells[0].space || cells[0].border) {
			cells = cells[1:]
		}
		if len(cells) == 0 {
			continue
		}
		cells = cells[1:] // prompt glyph
		for len(cells) > 0 && cells[len(cells)-1].space {
			cells = cells[:len(cells)-1]
		}
		if len(cells) > 0 && cells[len(cells)-1].border {
			cells = cells[:len(cells)-1]
		}
		return emptyWorkerInputCells(cells), true
	}
	return false, false
}

// Agy can render the mode hint without ANSI styling. Match its stable
// mode label and shortcut, including when the composer wraps between rules.
func agyModeHint(lines []string, prompt int, row string) bool {
	const shortcut = " (shift+tab to cycle)"
	input := strings.TrimSpace(strings.Trim(row, " │┃|"))
	if !(strings.HasPrefix(input, "> Plan mode:") || strings.HasPrefix(input, "> Auto mode:") ||
		strings.HasPrefix(input, "> Accept-edits mode:") || strings.HasPrefix(input, "> Best-of-N mode:")) {
		return false
	}
	if prompt == 0 {
		return strings.HasSuffix(input, shortcut)
	}
	top := strings.TrimSpace(plainClaudeEffort(lines[prompt-1]))
	if top == "" || strings.Trim(top, "─╭╮") != "" {
		return strings.HasSuffix(input, shortcut)
	}
	wrapped := input
	for _, raw := range lines[prompt+1:] {
		part := strings.TrimSpace(plainClaudeEffort(raw))
		if part != "" && strings.Trim(part, "─╰╯") == "" {
			return strings.HasSuffix(strings.Join(strings.Fields(wrapped), " "), shortcut)
		}
		wrapped += " " + strings.TrimSpace(strings.Trim(part, " │┃|"))
	}
	return false
}

func emptyWorkerInputCells(cells []screenRune) bool {
	for _, cell := range cells {
		if !cell.space && !cell.dim && !cell.gray {
			return false
		}
	}
	return true
}
