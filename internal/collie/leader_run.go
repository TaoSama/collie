package collie

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"regexp"
	"strings"
	"time"
)

const leaderActivationWindow = 45 * time.Second

func (sp *Super) tickLeaders(ctx context.Context) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.tickLeaderDecisionsLocked()
	sp.tickLeaderOpsLocked(ctx)
	for id, run := range sp.leaders.runs {
		root := sp.leaders.runs[run.RootID]
		if run.Parent != "" && root.State == "stopping" && run.State != "stopped" && run.State != "stopping" {
			run.State = "stopping"
			if err := sp.saveLeaderLocked(&run, nil); err != nil {
				log.Printf("record cascading stop for Leader %s: %v", run.ID, err)
				continue
			}
		}
		if run.State == "stopping" && run.Parent == "" && sp.leaderHasChildrenLocked(run.ID) {
			continue
		}
		if sp.leaders.busy[id] {
			continue
		}
		switch run.State {
		case "creating", "booting", "ready", "activating", "stopping":
			sp.leaders.busy[id] = true
			go sp.advanceLeader(ctx, run)
		}
	}
}

func (sp *Super) advanceLeader(ctx context.Context, run leaderRun) {
	defer func() {
		sp.mu.Lock()
		delete(sp.leaders.busy, run.ID)
		sp.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(ctx, workerLaunchWait)
	defer cancel()
	switch run.State {
	case "creating":
		sp.launchLeader(ctx, run)
	case "booting":
		sp.recoverLeaderWorkspace(ctx, run)
	case "ready":
		sp.activateLeader(ctx, run)
	case "activating":
		sp.reconcileLeader(ctx, run)
	case "stopping":
		sp.closeLeader(ctx, run)
	}
}

// A concurrent stop wins over late I/O. Keep the coordinates returned by the
// launch so that the stop can be retried after a tunnel or Hub restart.
func (sp *Super) updateLeader(run leaderRun, request, state string) bool {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	current := sp.leaders.runs[run.ID]
	run.Deadline, run.Decision, run.DecisionType, run.DecisionFrom, run.Report = current.Deadline, current.Decision, current.DecisionType, current.DecisionFrom, current.Report
	if current.State == "waiting_human" {
		if run.State != "waiting_human" {
			run.DecisionFrom = run.State
		}
		run.State = current.State
	} else if current.State == "completed" && run.State != "stopping" && run.State != "stopped" {
		run.State = current.State
	}
	if current.State == "stopping" && run.State != "stopped" {
		current.Pane, current.Workspace = run.Pane, run.Workspace
		run = current
	}
	op := &leaderOp{Actor: run.ID, Request: request, Action: request, State: state, Receipt: run.Evidence}
	if err := sp.saveLeaderLocked(&run, op); err != nil {
		log.Printf("save Leader %s: %v", run.ID, err)
		return false
	}
	return run.State != "stopping"
}

func (sp *Super) launchLeader(ctx context.Context, run leaderRun) {
	s := sp.s
	var alias *LauncherAlias
	var err error
	if run.Alias != "" {
		alias, err = s.aliasOn(ctx, run.Machine, run.Alias, run.Kind)
		if err != nil {
			run.State, run.Evidence = "failed", leaderLaunchError(err)
			sp.updateLeader(run, "launch", "refused")
			return
		}
	}
	run.State = "booting"
	token := randomToken()
	run.CapabilityHash = hashToken(token)
	if !sp.updateLeader(run, "launch", "sending") {
		return
	}
	args := sp.leaderLaunchArgs(run)
	env := map[string]string{leaderCapabilityEnv: run.ID + "." + token}
	if run.Machine == "" {
		env["COLLIE_HOME"] = sp.dir
	}
	run.Pane, run.Workspace, err = s.startAgentWithEnv(ctx, run.Machine, run.Kind, run.Name, run.Cwd, run.Name, alias, args, env)
	if err != nil {
		var he *HerdrError
		if errors.As(err, &he) && he.Code == "agent_not_ready" && run.Pane != "" {
			run.State = "ready"
			sp.updateLeader(run, "launch", "confirmed")
		} else {
			run.Evidence = leaderLaunchError(err)
			if run.Workspace != "" {
				run.State = "failed"
			}
			sp.updateLeader(run, "launch", "uncertain")
		}
		return
	}
	run.State = "ready"
	s.herdr.RememberRun(run.Pane, aliasModel(alias, run.Model), run.Effort)
	sp.updateLeader(run, "launch", "confirmed")
}

func (sp *Super) findLeaderWorkspace(ctx context.Context, run leaderRun) (string, error) {
	var result struct {
		Workspaces []Workspace `json:"workspaces"`
	}
	m, err := sp.s.herdr.machine(run.Machine)
	if err != nil {
		return "", err
	}
	raw, err := m.conn.call(ctx, "workspace.list", nil)
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", err
	}
	for _, workspace := range result.Workspaces {
		if workspace.Label == run.Name {
			return join(workspace.ID, run.Machine), nil
		}
	}
	return "", nil
}

func (sp *Super) recoverLeaderWorkspace(ctx context.Context, run leaderRun) {
	ws, err := sp.findLeaderWorkspace(ctx, run)
	if err != nil {
		return
	}
	run.Workspace = ws
	run.State = "uncertain"
	if ws != "" {
		pane := sp.s.herdr.paneOfName(ctx, run.Name)
		if pane != "" && machineOf(pane) == run.Machine {
			run.Pane, run.State = pane, "ready"
		}
	}
	if run.State == "ready" {
		sp.updateLeader(run, "launch", "confirmed")
	} else {
		run.Evidence = "启动结果待核实"
		sp.updateLeader(run, "launch", "uncertain")
	}
}

func (sp *Super) closeLeader(ctx context.Context, run leaderRun) {
	ws, err := sp.findLeaderWorkspace(ctx, run)
	if err != nil {
		return
	}
	if ws != "" && !sp.closeWorkspace(ctx, ws) {
		return
	}
	run.State, run.Pane, run.Workspace = "stopped", "", ""
	sp.updateLeader(run, "stop", "confirmed")
}

func leaderEmptyInput(screen, kind string) bool {
	lines := strings.Split(screen, "\n")
	if kind == "claude" {
		_, empty, ok := claudeEffortPrompt(screen)
		return ok && empty
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if isPromptLine(lines[i]) {
			return emptyBoxRe.MatchString(lines[i])
		}
	}
	return false
}

func (sp *Super) activateLeader(ctx context.Context, run leaderRun) {
	h := sp.s.herdr
	look, screen, ok := h.lookPrompt(ctx, run.Pane, "")
	if !ok || (look.status != "idle" && look.status != "done") || !leaderEmptyInput(screen, run.Kind) || h.ScreenAsks(ctx, run.Pane) {
		return
	}
	run.State, run.SentAt = "activating", time.Now()
	run.NativeEvidence = leaderNativeEvidence(run, screen)
	if !sp.updateLeader(run, "native", "sending") {
		return
	}
	var receipt deliveryReceipt
	// Receipt mode only confirms the submission or presses Enter on a pending
	// draft. It never repeats a possibly registered goal or timer.
	if run.Parent != "" {
		if err := h.prompt(ctx, run.Pane, run.Native, "", &receipt); err == nil {
			run.State, run.Evidence = "running", "任务已送进会话"
			sp.updateLeader(run, "native", "confirmed")
		} else {
			run.State, run.Evidence = "uncertain", "待核实任务是否送达"
			sp.updateLeader(run, "native", "uncertain")
		}
		return
	}
	err := h.prompt(ctx, run.Pane, run.Native, "", &receipt)
	if err != nil {
		log.Printf("Leader %s native submission: %v", run.ID, err)
	}
	sp.reconcileLeader(ctx, run)
}

var (
	leaderGoalReceipt = regexp.MustCompile(`(?im)^\s*[●•✓✔]?\s*(?:goal (?:set|created|started|updated)(?:[:.! ]|$)|new goal:).*$`)
	leaderLoopReceipt = regexp.MustCompile(`(?im)^\s*[●•✓✔]?\s*(?:scheduled (?:task|job) [#a-z0-9-]+|cron (?:task|job) [#a-z0-9-]+ (?:created|registered)).*$`)
)

func leaderNativeEvidence(run leaderRun, screen string) int {
	switch run.Primitive {
	case "/goal":
		return len(leaderGoalReceipt.FindAllStringIndex(screen, -1))
	case "/loop":
		return len(leaderLoopReceipt.FindAllStringIndex(screen, -1))
	}
	return 0
}

func (sp *Super) reconcileLeader(ctx context.Context, run leaderRun) {
	_, screen, ok := sp.s.herdr.lookPrompt(ctx, run.Pane, "")
	if ok && leaderNativeEvidence(run, screen) > run.NativeEvidence {
		run.State, run.Evidence = "running", "已收到原生回执"
		sp.updateLeader(run, "native", "confirmed")
		return
	}
	if time.Since(run.SentAt) >= leaderActivationWindow {
		run.State, run.Evidence = "uncertain", "待核实原生命令是否生效"
		sp.updateLeader(run, "native", "uncertain")
	}
}
