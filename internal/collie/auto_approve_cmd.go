package collie

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

func (sp *Super) canAutoApproveLocked() bool {
	return sp.st.Settings.AutoApproveCommand && !sp.st.Settings.Paused
}

func (sp *Super) canAutoApproveWorkerLocked(w *Worker) bool {
	return sp.canAutoApproveLocked() && w != nil && !w.Restricted && !w.RestrictedLaunch
}

// matchAutoApproveCommand returns option 2 when a is a recognized command
// execution approval dialog whose 2nd choice has allow / always-allow semantics
// (and is not a negative/cancel or explicit global-persistence choice).
func matchAutoApproveCommand(a Approval) (Choice, bool) {
	if len(a.Choices) < 2 || !isCommandApprovalDialog(a) {
		return Choice{}, false
	}
	if !isAllowOnceChoice(a.Choices[0]) || !isAutoApproveOption2(a.Choices[1]) {
		return Choice{}, false
	}
	return a.Choices[1], true
}

func isCommandApprovalDialog(a Approval) bool {
	labels := choiceLabels(a)
	hint := strings.ToLower(a.Hint)
	if strings.HasPrefix(hint, "enter submit") && strings.Contains(hint, "main prompt") ||
		slices.Contains(labels, "Chat about this") && strings.HasPrefix(hint, "enter to select") {
		return false
	}
	lines := trimBlank(strings.Split(claudeApprovalCountdown.ReplaceAllString(a.Question, ""), "\n"))
	if len(lines) == 0 {
		return false
	}
	bottom := strings.ToLower(strings.TrimSpace(lines[len(lines)-1]))
	if isNonCommandHeading(bottom) || bottom == "choose an option:" {
		return false
	}
	for i := len(lines) - 1; i >= 0; i-- {
		heading := strings.ToLower(strings.TrimSpace(lines[i]))
		if isNonCommandHeading(heading) {
			return false
		}
		switch heading {
		case "bash command":
			return bottom == "do you want to proceed?" && i+1 < len(lines)-1
		case "run command?", "run this command?", "allow this command?",
			"would you like to run the following command?",
			"would you like to run the following command outside the sandbox?":
			return true
		}
	}
	return false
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
	return strings.HasPrefix(h, "update available ·") ||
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

func isAutoApproveOption2(c Choice) bool {
	text := strings.ToLower(oneLine(strings.TrimSpace(c.Label + " " + c.Desc)))
	if text == "" {
		return false
	}
	if text == "no" || strings.HasPrefix(text, "no,") || strings.HasPrefix(text, "no ") {
		return false
	}
	for _, bad := range []string{
		"cancel", "deny", "reject", "abort", "skip", "exit", "esc",
		"what to do differently", "suggest changes", "tell claude", "tell codex", "back to",
		"persist to", "settings.json", "settings.local.json", "save to",
		"permanently", "all projects", "globally", "global config",
	} {
		if strings.Contains(text, bad) {
			return false
		}
	}
	for _, good := range []string{
		"always allow", "don't ask again", "do not ask again",
		"allow for this session", "allow in this session", "allow in this conversation",
		"始终允许", "不再询问",
	} {
		if strings.Contains(text, good) {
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
	if _, ok := matchAutoApproveCommand(a); !ok {
		return false
	}
	sp.mu.Lock()
	if !sp.workerDialogCurrentLocked(w, pane) || !sp.canAutoApproveWorkerLocked(w) || sp.lastAutoApprove[pane] == sig {
		sp.mu.Unlock()
		return false
	}
	w.dialogReadFailures = 0
	name, thread := w.Name, w.Thread
	sp.mu.Unlock()
	return sp.tryAutoApproveCommand(ctx, pane, name, thread, a)
}

func (sp *Super) tryAutoApproveCommand(ctx context.Context, pane, label, thread string, a Approval) bool {
	choice, ok := matchAutoApproveCommand(a)
	if !ok {
		return false
	}
	sig := askSig(a)
	sp.mu.Lock()
	if !sp.canAutoApproveLocked() || sp.lastAutoApprove[pane] == sig {
		sp.mu.Unlock()
		return false
	}
	sp.mu.Unlock()

	picked, err := sp.answerPane(ctx, pane, byCollie, dialogSelection{Sig: sig, Choice: oneLine(choice.Label)})
	if err != nil {
		if errors.Is(err, errNotAsking) {
			return true
		}
		log.Printf("auto-approve command in pane %s (%s): %v", pane, label, err)
		return false
	}

	now := sp.now()
	if thread == "" {
		thread = mainThread
	}
	cmd := commandApprovalSummary(a)
	text := fmt.Sprintf("自动选第 2 项（%s）：%s", label, clip(picked, 120))
	if cmd != "" {
		text = fmt.Sprintf("自动选第 2 项（%s · %s）：%s", label, cmd, clip(picked, 120))
	}
	sp.mu.Lock()
	if sp.lastAutoApprove == nil {
		sp.lastAutoApprove = map[string]string{}
	}
	sp.lastAutoApprove[pane] = sig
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
	log.Printf("pane %s (%s): auto-approved command option 2: %s", pane, label, picked)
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
	for pane := range sp.lastAutoApprove {
		if answered[machineOf(pane)] && !blocked[pane] {
			delete(sp.lastAutoApprove, pane)
		}
	}
}

func (sp *Super) autoApproveOtherPanes(ctx context.Context, list []Agent, routerPane string) {
	now := sp.now()
	sp.mu.Lock()
	if !sp.canAutoApproveLocked() {
		sp.mu.Unlock()
		return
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
		targets = append(targets, a)
	}
	sp.mu.Unlock()
	if len(targets) == 0 {
		return
	}
	var wg sync.WaitGroup
	for _, a := range targets {
		wg.Go(func() {
			pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			screen, err := sp.s.herdr.ReadAsk(pctx, a.PaneID)
			if err != nil {
				return
			}
			dlg, visible := visibleApproval(screen)
			if !visible {
				return
			}
			label := a.PaneID
			if a.Name != nil && strings.TrimSpace(*a.Name) != "" {
				label = strings.TrimSpace(*a.Name)
			} else if cwd := deref(a.Cwd); cwd != "" {
				label = filepath.Base(cwd)
			}
			sp.tryAutoApproveCommand(pctx, a.PaneID, label, mainThread, dlg)
		})
	}
	wg.Wait()
}
