package collie

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"time"
)

// Bypass-flag self-heal. When herdr restarts and restores a bare resume
// command (such as `agy --conversation <id>`) without the permission-bypass
// or model flags the worker was launched with, every later command would sit
// waiting for an approval nobody sees. These routines detect the stripped
// argv through pane.process_info and losslessly relaunch idle workers with
// the full flag set; active panes are flagged and healed once their turn
// settles.

const (
	bypassRelaunchMinInterval = 45 * time.Second
	bypassProcessInfoTimeout  = 3 * time.Second
	bypassRelaunchTimeout     = 90 * time.Second
	bypassCloseTimeout        = 8 * time.Second
)

func nativeBypassKind(kind string) bool {
	switch canonicalKind(kind) {
	case "claude", "codex", "agy":
		return true
	}
	return false
}

// workerEligibleForBypassHeal mirrors the dialog bypass rules and adds the
// launch-shape constraints: alias-owned launches keep their own flags, and
// Feishu bot workers are never silently relaunched.
func (sp *Super) workerEligibleForBypassHealLocked(w *Worker) bool {
	if w == nil || !nativeBypassKind(w.Kind) {
		return false
	}
	if !sp.workerBypassesLocked(w) {
		return false
	}
	if strings.HasPrefix(w.Thread, larkBotSource+":") {
		return false
	}
	if w.Alias != nil && *w.Alias != "" {
		return false
	}
	return true
}

// liveArgvMissingBypass reports whether a running agent process lost the
// bypass flag it should carry. Empty argv (an older herdr that omits it) is
// inconclusive and never treated as drift.
func liveArgvMissingBypass(kind string, argv []string) bool {
	if len(argv) == 0 {
		return false
	}
	for _, f := range bypassArgs(kind) {
		if slices.Contains(argv, f) {
			return false
		}
	}
	return true
}

type bypassCheckTarget struct {
	name      string
	pane      string
	kind      string
	machine   string
	epoch     uint64
	status    string
	session   string
	needsHeal bool
	idle      bool
}

// paneEpochs returns the current attachment epoch of every connected machine,
// keyed by machine id ("" for the local herdr). A reconnect bumps the epoch,
// invalidating any bypass verification recorded before it.
func (h *Herdr) paneEpochs() map[string]uint64 {
	out := map[string]uint64{}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.local != nil {
		out[""] = h.local.epoch
	}
	for id, m := range h.remote {
		if m != nil && m.Online {
			out[id] = m.epoch
		}
	}
	return out
}

// collectBypassChecks builds the worker pane list to verify this tick under
// the Super lock.
func (sp *Super) collectBypassChecksLocked(live map[string]liveAgent, epochs map[string]uint64) []bypassCheckTarget {
	var out []bypassCheckTarget
	for _, w := range sp.st.Workers {
		if w == nil || w.Ended || w.Stopped || w.PaneID == "" || sp.bypassRelaunching[w.Name] {
			continue
		}
		a, alive := live[w.Name]
		if !alive || a.Pane == "" || a.LaunchPending {
			continue
		}
		if !sp.workerEligibleForBypassHealLocked(w) {
			continue
		}
		canon := canonicalKind(firstNonEmpty(a.Kind, w.Kind))
		if !nativeBypassKind(canon) {
			continue
		}
		machine := firstNonEmpty(w.Machine, machineOf(a.Pane))
		epoch := epochs[machine]
		needs := sp.workerNeedsBypassRelaunch[w.Name]
		if !needs && sp.bypassVerified[a.Pane] == epoch {
			continue
		}
		sess := strings.TrimSpace(firstNonEmpty(a.Session, w.Session))
		idle := (a.Status == "idle" || a.Status == "done") &&
			(w.Status == "idle" || w.Status == "done") && sess != ""
		out = append(out, bypassCheckTarget{
			name:      w.Name,
			pane:      a.Pane,
			kind:      canon,
			machine:   machine,
			epoch:     epoch,
			status:    a.Status,
			session:   sess,
			needsHeal: needs,
			idle:      idle,
		})
	}
	return out
}

// reconcileWorkerBypassFlags detects stripped launch flags on live worker
// panes and either relaunches idle workers immediately or flags active ones
// for healing once their turn settles.
func (sp *Super) reconcileWorkerBypassFlags(ctx context.Context, live map[string]liveAgent) {
	if sp == nil || sp.s == nil || sp.s.herdr == nil {
		return
	}
	if sp.bypassVerified == nil {
		sp.bypassVerified = map[string]uint64{}
	}
	if sp.workerNeedsBypassRelaunch == nil {
		sp.workerNeedsBypassRelaunch = map[string]bool{}
	}
	epochs := sp.s.herdr.paneEpochs()
	sp.mu.Lock()
	targets := sp.collectBypassChecksLocked(live, epochs)
	sp.mu.Unlock()

	for _, c := range targets {
		drifted := c.needsHeal
		if !drifted {
			procs, err := sp.s.paneForegroundWithTimeout(ctx, c.pane, c.kind)
			if err != nil || len(procs) == 0 {
				continue // transient: re-evaluate on a later tick
			}
			argv := procs[0].args
			if len(argv) == 0 {
				continue
			}
			drifted = liveArgvMissingBypass(c.kind, argv)
			if !drifted {
				sp.mu.Lock()
				sp.bypassVerified[c.pane] = c.epoch
				sp.mu.Unlock()
				continue
			}
			log.Printf("bypass self-heal: stripped launch flags on worker %s (%s, pane=%s, status=%s, argv=%q)", c.name, c.kind, c.pane, c.status, strings.Join(argv, " "))
		}
		if c.idle && c.session != "" {
			sp.relaunchWorkerWithBypass(ctx, c.name, c.pane, c.kind, c.session)
		} else {
			sp.mu.Lock()
			if sp.workerNeedsBypassRelaunch == nil {
				sp.workerNeedsBypassRelaunch = map[string]bool{}
			}
			sp.workerNeedsBypassRelaunch[c.name] = true
			sp.mu.Unlock()
		}
	}
}

func (s *Server) paneForegroundWithTimeout(ctx context.Context, pane, kind string) ([]proc, error) {
	pctx, cancel := context.WithTimeout(ctx, bypassProcessInfoTimeout)
	defer cancel()
	return s.paneForeground(pctx, pane, kind)
}

// relaunchWorkerWithBypass losslessly relaunches an idle/done native worker
// whose live process lost its bypass flag. A known session id is mandatory so
// conversation history is never lost.
func (sp *Super) relaunchWorkerWithBypass(ctx context.Context, name, oldPane, canon, sessionID string) bool {
	sessionID = strings.TrimSpace(sessionID)
	if sp == nil || sp.s == nil || sp.s.herdr == nil || name == "" || oldPane == "" || sessionID == "" || !nativeBypassKind(canon) {
		return false
	}
	now := sp.now()
	sp.mu.Lock()
	w := sp.st.Workers[name]
	if w == nil || w.Ended || w.Stopped || w.PaneID != oldPane || !sp.workerEligibleForBypassHealLocked(w) {
		sp.mu.Unlock()
		return false
	}
	if sp.bypassRelaunching[name] {
		sp.mu.Unlock()
		return false
	}
	if last := sp.bypassRelaunchAt[name]; !last.IsZero() && now.Sub(last) < bypassRelaunchMinInterval {
		sp.mu.Unlock()
		return false
	}
	if sp.bypassRelaunching == nil {
		sp.bypassRelaunching = map[string]bool{}
	}
	sp.bypassRelaunching[name] = true
	sp.bypassRelaunchAt[name] = now
	delete(sp.workerNeedsBypassRelaunch, name)
	wsID, cwd, machine := w.WorkspaceID, w.Cwd, w.Machine
	wKind, wModel, wEffort := w.Kind, w.Model, w.Effort
	if wModel == "" && wEffort == "" && w.Run != nil {
		wModel, wEffort = w.Run[0], w.Run[1]
	}
	sp.mu.Unlock()

	defer func() {
		sp.mu.Lock()
		delete(sp.bypassRelaunching, name)
		sp.mu.Unlock()
	}()

	if wsID != "" {
		closeCtx, closeCancel := context.WithTimeout(ctx, bypassCloseTimeout)
		if err := sp.s.herdr.Call(closeCtx, "workspace.close", map[string]any{"workspace_id": wsID}, nil); err != nil && !notFound(err) {
			log.Printf("bypass self-heal: close old workspace %s for %s: %v", wsID, name, err)
		}
		closeCancel()
	}

	wargs := withBypass(modelArgs(wKind, wModel, wEffort), canon, false)
	args := append(resumeArgs(canon, sessionID), wargs...)
	m, err := sp.s.herdr.machine(machine)
	if err == nil {
		args = appendClaudeAllowedTools(args, canon, sp.machineBin(m))
	}

	lctx, lcancel := context.WithTimeout(ctx, bypassRelaunchTimeout)
	newPane, newWS, err := sp.s.startAgentAs(lctx, machine, canon, name, cwd, name, nil, args)
	lcancel()

	var he *HerdrError
	if err != nil && !(errors.As(err, &he) && he.Code == "agent_not_ready") {
		log.Printf("bypass self-heal: relaunch worker %s failed (kind=%s session=%s): %v", name, canon, sessionID, err)
		sp.mu.Lock()
		if sp.workerNeedsBypassRelaunch == nil {
			sp.workerNeedsBypassRelaunch = map[string]bool{}
		}
		sp.workerNeedsBypassRelaunch[name] = true
		sp.mu.Unlock()
		return false
	}

	sp.mu.Lock()
	defer sp.mu.Unlock()
	cur := sp.st.Workers[name]
	if cur == nil || cur.Ended {
		return false
	}
	if newPane != "" {
		delete(sp.bypassVerified, oldPane)
		cur.PaneID = newPane
	}
	if newWS != "" {
		cur.WorkspaceID = newWS
	}
	cur.Session = sessionID
	cur.Status = "idle"
	if he != nil && he.Code == "agent_not_ready" {
		cur.Status = "blocked"
	}
	sp.changed()
	log.Printf("bypass self-heal: relaunched worker %s with full launch flags (pane=%s session=%s)", name, cur.PaneID, sessionID)
	return true
}

func appendClaudeAllowedTools(args []string, canon, bin string) []string {
	if canon != "claude" {
		return args
	}
	return append(args, "--allowedTools", strings.Join(collieAllow(bin), ","))
}
