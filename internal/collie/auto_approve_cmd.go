package collie

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

type autoApproveAttempt struct {
	sig      string
	inFlight bool
	approved bool
	probing  bool
}

type commandApprovalKind int

const (
	cmdApprovalNone commandApprovalKind = iota
	cmdApprovalGeneric
	cmdApprovalClaude
	cmdApprovalCodex
)

type autoDialogAction int

const (
	autoDialogNone autoDialogAction = iota
	autoDialogApproveCommand
	autoDialogSkipUpdate
)

type autoDialogMatch struct {
	Action autoDialogAction
	Choice Choice
}

func matchAutoDialog(a Approval) (autoDialogMatch, bool) {
	if c, ok := matchAutoApproveCommand(a); ok {
		return autoDialogMatch{Action: autoDialogApproveCommand, Choice: c}, true
	}
	if c, ok := matchAutoSkipCLIUpdate(a); ok {
		return autoDialogMatch{Action: autoDialogSkipUpdate, Choice: c}, true
	}
	return autoDialogMatch{}, false
}

var (
	errAutoApproveStopped = errors.New("auto-approve stopped before send")
	quotedCommandSpanRe   = regexp.MustCompile(`(?:^|\s)(?:'[^']*'|"[^"]*"|` + "`[^`]*`" + `)`)
	negativeActionWordRe  = regexp.MustCompile(`\b(?:cancel|deny|reject|abort|skip|exit|esc)\b`)
)

func (sp *Super) canAutoApproveLocked() bool {
	return sp.st.Settings.AutoApproveCommand && !sp.st.Settings.Paused
}

func (sp *Super) canAutoApproveWorkerLocked(w *Worker) bool {
	return sp.canAutoApproveLocked() && w != nil && !w.Restricted && !w.RestrictedLaunch
}

// matchAutoApproveCommand returns option 2 when a is a recognized command
// execution approval dialog whose 2nd choice has allow / always-allow semantics
// (and is not a negative/cancel or global/user-level persistence choice).
func matchAutoApproveCommand(a Approval) (Choice, bool) {
	if len(a.Choices) < 2 {
		return Choice{}, false
	}
	kind := detectCommandApprovalKind(a)
	if kind == cmdApprovalNone {
		return Choice{}, false
	}
	if !isAllowOnceChoice(a.Choices[0]) || !isAutoApproveOption2(kind, a.Choices[1]) {
		return Choice{}, false
	}
	return a.Choices[1], true
}

func detectCommandApprovalKind(a Approval) commandApprovalKind {
	labels := choiceLabels(a)
	hint := strings.ToLower(a.Hint)
	if strings.HasPrefix(hint, "enter submit") && strings.Contains(hint, "main prompt") ||
		slices.Contains(labels, "Chat about this") && strings.HasPrefix(hint, "enter to select") {
		return cmdApprovalNone
	}
	lines := trimBlank(strings.Split(claudeApprovalCountdown.ReplaceAllString(a.Question, ""), "\n"))
	if len(lines) == 0 {
		return cmdApprovalNone
	}
	bottom := strings.ToLower(strings.TrimSpace(lines[len(lines)-1]))
	if isNonCommandHeading(bottom) || bottom == "choose an option:" {
		return cmdApprovalNone
	}
	for i := len(lines) - 1; i >= 0; i-- {
		heading := strings.ToLower(strings.TrimSpace(lines[i]))
		if isNonCommandHeading(heading) {
			return cmdApprovalNone
		}
		switch heading {
		case "bash command":
			if bottom == "do you want to proceed?" && i+1 < len(lines)-1 {
				return cmdApprovalClaude
			}
			return cmdApprovalNone
		case "would you like to run the following command?",
			"would you like to run the following command outside the sandbox?":
			return cmdApprovalCodex
		case "run command?", "run this command?", "allow this command?":
			return cmdApprovalGeneric
		}
	}
	return cmdApprovalNone
}

func isNonCommandHeading(h string) bool {
	switch h {
	case "folder access", "accessing workspace:", "hooks need review",
		"select login method:", "read file", "edit file", "write file",
		"create file", "update file", "delete file",
		"approve this project mcp server?", "allow network access?",
		"do you want to make this edit?", "permission request pending":
		return true
	}
	return isCLIUpdateHeading(normalizeUpdateHeading(h)) ||
		strings.HasPrefix(h, "allow this tool") ||
		strings.HasPrefix(h, "allow calling this tool") ||
		strings.HasPrefix(h, "allow access to")
}

func isAllowOnceChoice(c Choice) bool {
	text := strings.ToLower(oneLine(strings.TrimSpace(c.Label)))
	return text == "yes" ||
		strings.HasPrefix(text, "yes,") ||
		strings.HasPrefix(text, "yes ") ||
		strings.HasPrefix(text, "allow ") ||
		text == "allow"
}

func option2Framing(c Choice) string {
	full := strings.TrimSpace(strings.ToLower(oneLine(strings.TrimSpace(c.Label)) + " " + oneLine(strings.TrimSpace(c.Desc))))
	return strings.TrimSpace(quotedCommandSpanRe.ReplaceAllString(full, ""))
}

func isAutoApproveOption2(kind commandApprovalKind, c Choice) bool {
	framing := option2Framing(c)
	if framing == "" {
		return false
	}
	if framing == "no" || strings.HasPrefix(framing, "no,") || strings.HasPrefix(framing, "no ") {
		return false
	}
	if negativeActionWordRe.MatchString(framing) {
		return false
	}
	for _, bad := range []string{
		"what to do differently", "suggest changes", "tell claude", "tell codex", "back to",
		"persist to", "settings.json", "settings.local.json", "save to",
		"permanently", "all projects", "for this project", "globally", "global config",
	} {
		if strings.Contains(framing, bad) {
			return false
		}
	}
	if kind == cmdApprovalClaude {
		// Claude Code's Bash option 2 ("don't ask again" / "... commands in <dir>")
		// persists rules to .claude/settings.local.json across future sessions.
		// Only auto-approve when option 2 explicitly scopes itself to this session.
		if strings.Contains(framing, "commands in ") {
			return false
		}
		return (strings.Contains(framing, "don't ask again") ||
			strings.Contains(framing, "do not ask again") ||
			strings.Contains(framing, "always allow")) &&
			(strings.Contains(framing, "this session") || strings.Contains(framing, "this conversation"))
	}
	if kind == cmdApprovalCodex {
		// Codex "for commands that start with ..." writes a persistent rule to
		// $CODEX_HOME/rules/default.rules; only allow session-scoped approval.
		if strings.Contains(framing, "for commands that start with") {
			return false
		}
		return (strings.Contains(framing, "don't ask again") || strings.Contains(framing, "do not ask again")) &&
			strings.Contains(framing, "this session")
	}
	for _, good := range []string{
		"always allow", "don't ask again", "do not ask again",
		"allow for this session", "allow in this session", "allow in this conversation",
		"始终允许", "不再询问",
	} {
		if strings.Contains(framing, good) {
			return true
		}
	}
	return false
}

func commandApprovalSummary(a Approval) string {
	lines := trimBlank(strings.Split(claudeApprovalCountdown.ReplaceAllString(a.Question, ""), "\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		heading := strings.ToLower(strings.TrimSpace(lines[i]))
		switch heading {
		case "bash command":
			if i+1 < len(lines)-1 {
				return clip(oneLine(lines[i+1]), 80)
			}
		case "run command?", "run this command?", "allow this command?",
			"would you like to run the following command?",
			"would you like to run the following command outside the sandbox?":
			for _, line := range lines[i+1:] {
				t := strings.TrimSpace(line)
				if t == "" || strings.HasPrefix(strings.ToLower(t), "reason:") {
					continue
				}
				t = strings.TrimPrefix(t, "$ ")
				return clip(oneLine(t), 80)
			}
		}
	}
	return ""
}

func (sp *Super) handleWorkerAutoApprove(ctx context.Context, w *Worker, pane string, a Approval, sig string) bool {
	if sig == "" {
		return false
	}
	match, ok := matchAutoDialog(a)
	if !ok {
		return false
	}
	sp.mu.Lock()
	if !sp.workerDialogCurrentLocked(w, pane) {
		sp.mu.Unlock()
		return false
	}
	if prev := sp.lastAutoApprove[pane]; prev.sig == sig {
		sp.mu.Unlock()
		return prev.approved || prev.inFlight
	}
	if !sp.canAutoApproveWorkerLocked(w) {
		sp.mu.Unlock()
		return false
	}
	w.dialogReadFailures = 0
	name, thread := w.Name, w.Thread
	sp.mu.Unlock()
	return sp.tryAutoDialog(ctx, pane, name, thread, w, a, match)
}

func (sp *Super) tryAutoApproveCommand(ctx context.Context, pane, label, thread string, w *Worker, a Approval) bool {
	match, ok := matchAutoDialog(a)
	if !ok {
		return false
	}
	return sp.tryAutoDialog(ctx, pane, label, thread, w, a, match)
}

func (sp *Super) tryAutoDialog(ctx context.Context, pane, label, thread string, w *Worker, a Approval, match autoDialogMatch) bool {
	if match.Action == autoDialogNone {
		return false
	}
	sig := askSig(a)
	sp.mu.Lock()
	if prev := sp.lastAutoApprove[pane]; prev.sig == sig {
		sp.mu.Unlock()
		return prev.approved || prev.inFlight
	}
	if !sp.canAutoApproveLocked() || (w != nil && !sp.canAutoApproveWorkerLocked(w)) {
		sp.mu.Unlock()
		return false
	}
	if sp.lastAutoApprove == nil {
		sp.lastAutoApprove = map[string]autoApproveAttempt{}
	}
	cur := sp.lastAutoApprove[pane]
	cur.sig, cur.inFlight, cur.approved = sig, true, false
	sp.lastAutoApprove[pane] = cur
	sp.mu.Unlock()

	beforeSend := func() error {
		sp.mu.Lock()
		defer sp.mu.Unlock()
		if !sp.canAutoApproveLocked() {
			return errAutoApproveStopped
		}
		if w != nil {
			if sp.st.Workers[w.Name] != w || w.Ended || w.PaneID != pane || w.Restricted || w.RestrictedLaunch {
				return errAutoApproveStopped
			}
			return nil
		}
		if pane == sp.privateAskPane || sp.workerByPaneLocked(pane) != "" {
			return errAutoApproveStopped
		}
		return nil
	}

	picked, err := sp.answerPane(ctx, pane, byCollie, dialogSelection{
		Sig:        sig,
		Choice:     oneLine(match.Choice.Label),
		NoUnfold:   true,
		beforeSend: beforeSend,
	})
	if err != nil {
		sp.mu.Lock()
		if cur := sp.lastAutoApprove[pane]; cur.sig == sig && cur.inFlight {
			switch {
			case errors.Is(err, errAutoApproveStopped), errors.Is(err, errNotAsking):
				cur.sig, cur.inFlight, cur.approved = "", false, false
				if cur.probing {
					sp.lastAutoApprove[pane] = cur
				} else {
					delete(sp.lastAutoApprove, pane)
				}
			default:
				// Outcome is unknown (keys may already have been written): keep
				// same-sig dedupe and leave the dialog for the human.
				cur.sig, cur.inFlight, cur.approved = sig, false, false
				sp.lastAutoApprove[pane] = cur
			}
		}
		sp.mu.Unlock()
		if errors.Is(err, errNotAsking) {
			return true
		}
		if !errors.Is(err, errAutoApproveStopped) {
			if match.Action == autoDialogSkipUpdate {
				log.Printf("auto-skip CLI update in pane %s (%s): %v", pane, label, err)
			} else {
				log.Printf("auto-approve command in pane %s (%s): %v", pane, label, err)
			}
		}
		return false
	}

	now := sp.now()
	if thread == "" {
		thread = mainThread
	}
	var text string
	switch match.Action {
	case autoDialogSkipUpdate:
		summary := cliUpdateSummary(a)
		text = fmt.Sprintf("自动跳过 CLI 升级（%s）：%s", label, clip(picked, 120))
		if summary != "" {
			text = fmt.Sprintf("自动跳过 CLI 升级（%s · %s）：%s", label, summary, clip(picked, 120))
		}
	default:
		cmd := commandApprovalSummary(a)
		text = fmt.Sprintf("自动选第 2 项（%s）：%s", label, clip(picked, 120))
		if cmd != "" {
			text = fmt.Sprintf("自动选第 2 项（%s · %s）：%s", label, cmd, clip(picked, 120))
		}
	}
	sp.mu.Lock()
	if sp.lastAutoApprove == nil {
		sp.lastAutoApprove = map[string]autoApproveAttempt{}
	}
	done := sp.lastAutoApprove[pane]
	done.sig, done.inFlight, done.approved = sig, false, true
	sp.lastAutoApprove[pane] = done
	if sp.lastAnswer == nil {
		sp.lastAnswer = map[string]time.Time{}
	}
	sp.lastAnswer[pane] = now
	sp.st.Triggers = append(sp.st.Triggers, &Trigger{
		ID:     sp.st.nextID("t"),
		Source: "system",
		Thread: thread,
		From:   label,
		Ref:    label,
		Text:   text,
		At:     now,
		Action: "respond",
		Status: "delivered",
	})
	sp.changed()
	sp.mu.Unlock()
	if match.Action == autoDialogSkipUpdate {
		log.Printf("pane %s (%s): auto-skipped CLI update: %s", pane, label, picked)
	} else {
		log.Printf("pane %s (%s): auto-approved command option 2: %s", pane, label, picked)
	}
	return true
}

func (sp *Super) cleanupBlockedDialogsLocked(list []Agent, answered map[string]bool) {
	if len(sp.lastTrust) == 0 && len(sp.lastAutoApprove) == 0 {
		return
	}
	blocked := map[string]bool{}
	for _, a := range list {
		if a.AgentStatus == "blocked" {
			blocked[a.PaneID] = true
		}
	}
	for pane := range sp.lastTrust {
		if answered[machineOf(pane)] && !blocked[pane] {
			delete(sp.lastTrust, pane)
		}
	}
	for pane, attempt := range sp.lastAutoApprove {
		if !attempt.inFlight && !attempt.probing && answered[machineOf(pane)] && !blocked[pane] {
			delete(sp.lastAutoApprove, pane)
		}
	}
}

func (sp *Super) autoApproveOtherPanes(ctx context.Context, list []Agent, routerPane string) {
	sp.startAutoApproveOtherPanes(ctx, list, routerPane).Wait()
}

// startAutoApproveOtherPanes probes eligible blocked non-worker panes in the
// background so slow reads never delay Router or worker deliveries.
func (sp *Super) startAutoApproveOtherPanes(ctx context.Context, list []Agent, routerPane string) *sync.WaitGroup {
	var wg sync.WaitGroup
	now := sp.now()
	sp.mu.Lock()
	if !sp.canAutoApproveLocked() {
		sp.mu.Unlock()
		return &wg
	}
	var targets []Agent
	router := sp.routerAgentLocked()
	for _, a := range list {
		if a.AgentStatus != "blocked" || a.PaneID == "" || a.Agent == nil || a.PaneID == routerPane || a.PaneID == sp.privateAskPane {
			continue
		}
		if a.Name != nil && (*a.Name == router || *a.Name == routerName || sp.st.Workers[*a.Name] != nil) {
			continue
		}
		if sp.workerByPaneLocked(a.PaneID) != "" || sp.answering[a.PaneID] || now.Sub(sp.lastAnswer[a.PaneID]) < dialogRedraw {
			continue
		}
		prev := sp.lastAutoApprove[a.PaneID]
		if prev.probing || prev.inFlight {
			continue
		}
		if sp.lastAutoApprove == nil {
			sp.lastAutoApprove = map[string]autoApproveAttempt{}
		}
		prev.probing = true
		sp.lastAutoApprove[a.PaneID] = prev
		targets = append(targets, a)
	}
	sp.mu.Unlock()
	for _, a := range targets {
		wg.Go(func() {
			defer func() {
				sp.mu.Lock()
				if cur, ok := sp.lastAutoApprove[a.PaneID]; ok && cur.probing {
					cur.probing = false
					if cur.sig == "" && !cur.inFlight && !cur.approved {
						delete(sp.lastAutoApprove, a.PaneID)
					} else {
						sp.lastAutoApprove[a.PaneID] = cur
					}
				}
				sp.mu.Unlock()
			}()
			pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			// Read-only probe: never send shift+left to expand collapsed Codex questions.
			res, err := sp.s.herdr.Read(pctx, a.PaneID, "detection", "text", 0)
			if err != nil || codexQueuedAsk(res.Text) {
				return
			}
			dlg, visible := visibleApproval(res.Text)
			if !visible {
				return
			}
			label := a.PaneID
			if a.Name != nil && strings.TrimSpace(*a.Name) != "" {
				label = strings.TrimSpace(*a.Name)
			} else if cwd := deref(a.Cwd); cwd != "" {
				label = filepath.Base(cwd)
			}
			sp.tryAutoApproveCommand(pctx, a.PaneID, label, mainThread, nil, dlg)
		})
	}
	return &wg
}
