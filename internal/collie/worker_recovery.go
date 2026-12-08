package collie

import (
	"cmp"
	"context"
	"errors"
	"log"
	"slices"
	"sync"
	"time"
)

const (
	startingRecoveryListWait  = tickListWait
	startingRecoveryOpWait    = 5 * time.Second
	startingRecoveryRetryBase = 2 * time.Second
	startingRecoveryRetryMax  = 30 * time.Second
)

type startingRecoveryState struct {
	running  bool
	failures int
	retryAt  time.Time
	done     chan struct{}
}

func startingRecoveryRetryDelay(failures int) time.Duration {
	if failures <= 1 {
		return startingRecoveryRetryBase
	}
	return min(startingRecoveryRetryBase<<min(failures-1, 4), startingRecoveryRetryMax)
}

// startStartingRecovery launches at most one background startup-recovery pass
// when orphan starting workers are pending and retry backoff has elapsed,
// keeping regular ticks and healthy subscribers off the blocking probe path.
func (sp *Super) startStartingRecovery(ctx context.Context) {
	if sp == nil || sp.s == nil || sp.s.herdr == nil || sp.st == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return
	}
	now := sp.now()
	sp.mu.Lock()
	if !sp.startingRecoveryPending || sp.startingRecovery.running ||
		(!sp.startingRecovery.retryAt.IsZero() && now.Before(sp.startingRecovery.retryAt)) {
		sp.mu.Unlock()
		return
	}
	done := make(chan struct{})
	sp.startingRecovery.running = true
	sp.startingRecovery.done = done
	sp.mu.Unlock()

	go func() {
		defer close(done)
		changed := sp.recoverStartingWorkers(ctx)
		finishAt := sp.now()
		sp.mu.Lock()
		sp.startingRecovery.running = false
		if sp.startingRecovery.done == done {
			sp.startingRecovery.done = nil
		}
		if !sp.startingRecoveryPending {
			sp.startingRecovery.failures = 0
			sp.startingRecovery.retryAt = time.Time{}
		} else if ctx.Err() == nil {
			if changed {
				sp.startingRecovery.failures = 1
			} else {
				sp.startingRecovery.failures++
			}
			sp.startingRecovery.retryAt = finishAt.Add(startingRecoveryRetryDelay(sp.startingRecovery.failures))
		}
		sp.mu.Unlock()
		if changed {
			sp.wakeRouterLoop()
		}
	}()
}

func (sp *Super) waitStartingRecovery(ctx context.Context) {
	if sp == nil {
		return
	}
	sp.mu.Lock()
	done := sp.startingRecovery.done
	sp.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (sp *Super) hasOrphanStartingWorkersLocked() bool {
	if sp == nil || sp.st == nil {
		return false
	}
	for _, w := range sp.st.Workers {
		if w != nil && !w.Ended && !w.Stopped && !w.launching && w.Status == "starting" {
			return true
		}
	}
	return false
}

func (sp *Super) isPendingStartingRecoveryLocked(w *Worker) bool {
	return sp != nil && sp.startingRecoveryPending && w != nil && !w.Ended && !w.Stopped && !w.launching && w.Status == "starting"
}

func (sp *Super) hasStartingRecoveryPending() bool {
	if sp == nil {
		return false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.startingRecoveryPending
}

// recoverStartingWorkers reconciles persisted workers left in "starting" across
// a hub restart (with no active launch goroutine). For each candidate whose
// machine answered all required lists (agents, workspaces, panes), it verifies
// pane/workspace/kind/name/session/cwd ownership — including a live re-probe
// right before binding or renaming — before adopting or retiring it.
func (sp *Super) recoverStartingWorkers(ctx context.Context) bool {
	if sp == nil || sp.s == nil || sp.s.herdr == nil || sp.st == nil {
		return false
	}
	sp.mu.Lock()
	var candidates []*Worker
	var machines []string
	claimedPane := map[string]string{}
	claimedWS := map[string]string{}
	for _, w := range sp.st.Workers {
		if w == nil || w.Ended || w.Stopped {
			continue
		}
		if w.PaneID != "" {
			claimedPane[w.PaneID] = w.Name
		}
		if w.WorkspaceID != "" {
			claimedWS[w.WorkspaceID] = w.Name
		}
		if w.Status == "starting" && !w.launching {
			candidates = append(candidates, w)
			if !slices.Contains(machines, w.Machine) {
				machines = append(machines, w.Machine)
			}
		}
	}
	if len(candidates) == 0 {
		sp.startingRecoveryPending = false
		sp.mu.Unlock()
		return false
	}
	sp.mu.Unlock()

	rawCtx := withRawAgentNames(ctx)
	agCtx, cancelAg := context.WithTimeout(rawCtx, startingRecoveryListWait)
	agents, answeredAgents, agentsErr := sp.s.herdr.AgentsListed(agCtx, machines...)
	cancelAg()
	if agentsErr != nil {
		sp.mu.Lock()
		sp.startingRecoveryPending = sp.hasOrphanStartingWorkersLocked()
		sp.mu.Unlock()
		return false
	}
	wpCtx, cancelWP := context.WithTimeout(rawCtx, startingRecoveryListWait)
	var (
		wss           []Workspace
		answeredWS    map[string]bool
		wsErr         error
		panes         []Pane
		answeredPanes map[string]bool
		paneErr       error
	)
	var listWG sync.WaitGroup
	listWG.Go(func() {
		wss, answeredWS, wsErr = sp.s.herdr.WorkspacesListed(wpCtx, machines...)
	})
	listWG.Go(func() {
		panes, answeredPanes, paneErr = sp.s.herdr.PanesListed(wpCtx, machines...)
	})
	listWG.Wait()
	cancelWP()
	if wsErr != nil && paneErr != nil {
		sp.mu.Lock()
		sp.startingRecoveryPending = sp.hasOrphanStartingWorkersLocked()
		sp.mu.Unlock()
		return false
	}

	snap := buildRecoverySnapshot(wss, panes, agents)
	now := sp.now()
	anyChanged := false

	for _, w := range candidates {
		if sp.recoverStartingCandidate(rawCtx, snap, w, now, answeredAgents, answeredWS, answeredPanes, claimedPane, claimedWS) {
			anyChanged = true
		}
	}

	sp.mu.Lock()
	sp.startingRecoveryPending = sp.hasOrphanStartingWorkersLocked()
	hasDB := sp.db != nil
	sp.mu.Unlock()
	if anyChanged && hasDB {
		sp.flush()
	}
	return anyChanged
}

func (sp *Super) recoverStartingCandidate(rawCtx context.Context, snap recoverySnapshot, w *Worker, now time.Time, answeredAgents, answeredWS, answeredPanes map[string]bool, claimedPane, claimedWS map[string]string) bool {
	sp.mu.Lock()
	cur, ok := sp.workerMatchesGenerationLocked(w.Name, w, w.CreatedAt)
	if !ok || cur.Ended || cur.Stopped || cur.Status != "starting" || cur.launching {
		sp.mu.Unlock()
		return false
	}
	target := recoveryWorkerTarget{
		name:     cur.Name,
		machine:  cur.Machine,
		paneID:   cur.PaneID,
		wsID:     cur.WorkspaceID,
		wantKind: kinds[cur.Kind],
		session:  cur.Session,
		cwd:      cur.Cwd,
	}
	if target.machine == "" {
		target.home = sp.s.home
	}
	wCreatedAt := cur.CreatedAt
	sp.mu.Unlock()

	// Confirm every required list answered on this candidate's machine; an
	// aggregate list call can succeed solely because another machine replied.
	if !answeredAgents[target.machine] || !answeredWS[target.machine] || !answeredPanes[target.machine] {
		return false
	}

	match := matchStartingWorker(snap, target, claimedPane, claimedWS)
	if match.conflictReason != "" {
		sp.failStartingOrphan(w, wCreatedAt, match.conflictReason, now, true)
		return true
	}
	if match.paneID == "" {
		// A launch interrupted before its pane was recorded may still be naming
		// its agent in herdr; wait until workerLaunchWait expires before failing.
		if target.paneID == "" && target.wsID == "" && !wCreatedAt.IsZero() && now.Sub(wCreatedAt) < workerLaunchWait {
			return false
		}
		if match.emptyWS != "" && sp.workerMatchesGeneration(target.name, w, wCreatedAt) {
			closeCtx, closeCancel := context.WithTimeout(rawCtx, startingRecoveryOpWait)
			_ = sp.s.herdr.closeWorkspace(closeCtx, match.emptyWS)
			closeCancel()
		}
		sp.failStartingOrphan(w, wCreatedAt, "worker pane was lost across hub restart during startup", now, false)
		return true
	}

	opCtx, cancelOp := context.WithTimeout(rawCtx, startingRecoveryOpWait)
	defer cancelOp()

	// Re-verify live pane & agent identity right before binding or renaming.
	liveMatch, retry, lost, conflict := sp.verifyLiveRecoveryCandidate(opCtx, match, target, claimedPane, claimedWS)
	if retry {
		return false
	}
	if conflict != "" {
		sp.failStartingOrphan(w, wCreatedAt, conflict, now, true)
		return true
	}
	if lost {
		sp.failStartingOrphan(w, wCreatedAt, "worker pane was lost across hub restart during startup", now, false)
		return true
	}
	match = liveMatch

	claimedPane[match.paneID] = target.name
	if match.wsID != "" {
		claimedWS[match.wsID] = target.name
	}

	liveKind, liveStatus := "", ""
	if match.agent != nil {
		liveKind = deref(match.agent.Agent)
		liveStatus = match.agent.AgentStatus
	}
	if match.pane != nil {
		if liveKind == "" {
			liveKind = deref(match.pane.Agent)
		}
		if liveStatus == "" {
			liveStatus = match.pane.AgentStatus
		}
	}

	kindMatches := liveKind != "" && (target.wantKind == "" || liveKind == target.wantKind)
	if kindMatches && sp.workerMatchesGeneration(target.name, w, wCreatedAt) {
		if match.agent == nil || deref(match.agent.Name) == "" {
			if err := sp.s.herdr.Call(opCtx, "agent.rename", map[string]any{"target": match.paneID, "name": target.name}, nil); err != nil {
				log.Printf("recover starting worker %s: rename %s: %v", target.name, match.paneID, err)
			}
		}
		if sp.workerMatchesGeneration(target.name, w, wCreatedAt) {
			sp.s.herdr.Remember(match.paneID, target.name)
		}
	}

	sp.mu.Lock()
	cur, ok = sp.workerMatchesGenerationLocked(target.name, w, wCreatedAt)
	if !ok || cur.Ended || cur.Stopped || cur.Status != "starting" {
		sp.mu.Unlock()
		return false
	}
	cur.PaneID = match.paneID
	if match.wsID != "" {
		cur.WorkspaceID = match.wsID
	}
	if match.agent != nil {
		if sid := workerAgentSession(*match.agent); sid != "" && cur.Session == "" {
			cur.setSession(sid)
		}
	}
	sp.clearLaunchingReceiptLocked(target.name)
	sp.changed()
	sp.mu.Unlock()

	rr, rerr := sp.s.herdr.Read(opCtx, match.paneID, "detection", "text", 0)
	if liveStatus == "blocked" || (rerr == nil && screenAsks(rr.Text)) {
		sp.mu.Lock()
		if cur, ok := sp.workerMatchesGenerationLocked(target.name, w, wCreatedAt); ok && !cur.Ended && !cur.Stopped {
			cur.Status = "blocked"
			sp.changed()
		}
		sp.mu.Unlock()
		sp.workerSettled(opCtx, w, true)
		return true
	}

	sp.mu.Lock()
	if cur, ok := sp.workerMatchesGenerationLocked(target.name, w, wCreatedAt); ok && !cur.Ended && !cur.Stopped && cur.Status == "starting" {
		switch liveStatus {
		case "working", "idle", "done":
			if kindMatches {
				cur.Status = liveStatus
			} else {
				cur.Status = "unknown"
			}
		default:
			cur.Status = "unknown"
		}
		sp.changed()
	}
	sp.mu.Unlock()
	return true
}

func (sp *Super) verifyLiveRecoveryCandidate(ctx context.Context, match recoveryMatch, target recoveryWorkerTarget, claimedPane, claimedWS map[string]string) (verified recoveryMatch, retry bool, lost bool, conflict string) {
	p, paneErr := sp.s.herdr.Pane(ctx, match.paneID)
	if notFound(paneErr) {
		return recoveryMatch{}, false, true, ""
	}
	if paneErr != nil {
		return recoveryMatch{}, true, false, ""
	}
	var info struct{ Agent Agent }
	agentErr := sp.s.herdr.Call(ctx, "agent.get", map[string]any{"target": match.paneID}, &info)
	if agentErr != nil && !notFound(agentErr) {
		return recoveryMatch{}, true, false, ""
	}
	cand := recoveryCandidate{
		paneID: match.paneID,
		wsID:   p.WorkspaceID,
		pane:   &p,
	}
	if agentErr == nil && info.Agent.PaneID != "" {
		ag := info.Agent
		cand.agent = &ag
		if cand.wsID == "" {
			cand.wsID = ag.WorkspaceID
		}
	} else if deref(p.Agent) != "" {
		// Pane reports an agent while agent.get returned not_found: transient state.
		return recoveryMatch{}, true, false, ""
	}
	// Reconfirm the initial match's selection basis (original workspace, name,
	// session) before renaming, binding, or settling receipts.
	if match.requireWS != "" {
		if cand.wsID == "" || cand.wsID != match.requireWS ||
			(cand.agent != nil && cand.agent.WorkspaceID != "" && cand.agent.WorkspaceID != match.requireWS) {
			return recoveryMatch{}, false, false, "worker pane moved workspace before recovery completed"
		}
	}
	if match.requireName != "" && cand.observedName() != match.requireName {
		sp.s.herdr.forgetRememberedName(cand.paneID, match.requireName)
		return recoveryMatch{}, false, false, "worker pane lost agent name before recovery completed"
	}
	if cand.observedName() == "" && sp.s.herdr.namedFor(cand.paneID) != "" {
		if target.session == "" || cand.observedSession() != target.session {
			sp.s.herdr.forgetRememberedName(cand.paneID, target.name)
			return recoveryMatch{}, false, false, "worker pane lost remembered agent name without matching session"
		}
	}
	if match.requireSession != "" && cand.observedSession() != match.requireSession {
		return recoveryMatch{}, false, false, "worker pane changed session before recovery completed"
	}
	checkTarget := target
	checkTarget.wsID = cmp.Or(checkTarget.wsID, match.requireWS)
	checkTarget.session = cmp.Or(checkTarget.session, match.requireSession)
	ok, isConflict := checkRecoveryCandidate(cand, checkTarget, claimedPane, claimedWS)
	if !ok || isConflict {
		return recoveryMatch{}, false, false, "worker pane changed ownership before recovery completed"
	}
	if match.fromLabel && !hasLabelOwnershipEvidence(cand, checkTarget) {
		return recoveryMatch{}, false, false, "worker pane ownership could not be reconfirmed before recovery completed"
	}
	verified = match
	verified.wsID = cand.wsID
	verified.pane = cand.pane
	verified.agent = cand.agent
	return verified, false, false, ""
}

func (sp *Super) clearLaunchingReceiptLocked(name string) {
	for _, t := range sp.st.Triggers {
		if t.Receipt != nil && t.Receipt.Target == name && t.Receipt.State == "launching" {
			r := *t.Receipt
			r.State = ""
			t.Receipt = &r
		}
	}
}

func (sp *Super) failStartingOrphan(w *Worker, createdAt time.Time, reason string, now time.Time, clearBinding bool) {
	sp.mu.Lock()
	cur, ok := sp.workerMatchesGenerationLocked(w.Name, w, createdAt)
	if !ok || cur.Ended || cur.Stopped || cur.Status != "starting" {
		sp.mu.Unlock()
		return
	}
	name, thread, paneID := cur.Name, cur.Thread, cur.PaneID
	if clearBinding {
		cur.PaneID, cur.WorkspaceID = "", ""
		paneID = ""
	}
	delete(sp.noAgent, name)
	sp.failWorkerDocTurnLocked(cur, "专属助手启动失败，请在 Collie 查看会话")
	failure := classifyLaunch(errors.New(reason), paneID, "")
	msg := sp.recordLaunchFailureLocked(cur, failure, true)
	var receipts []*Trigger
	for _, t := range sp.st.Triggers {
		if t.Status == "queued" && len(t.Deliveries) == 0 && len(t.Targets) == 1 && t.Targets[0] == name {
			if t.Receipt != nil {
				receipts = append(receipts, t)
			} else {
				t.Status = "ignored"
			}
		}
	}
	sp.failReceiptsLocked(receipts, failure.Title, paneID)
	sp.ingestLocked("worker", thread, name, msg, "", "", name)
	sp.mu.Unlock()
}
