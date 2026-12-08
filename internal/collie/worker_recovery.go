package collie

import (
	"cmp"
	"context"
	"errors"
	"log"
	"time"
)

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
func (sp *Super) recoverStartingWorkers(ctx context.Context) {
	if sp == nil || sp.s == nil || sp.s.herdr == nil || sp.st == nil {
		return
	}
	sp.mu.Lock()
	var candidates []*Worker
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
		}
	}
	if len(candidates) == 0 {
		sp.startingRecoveryPending = false
		sp.mu.Unlock()
		return
	}
	sp.mu.Unlock()

	qctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	agents, answeredAgents, agentsErr := sp.s.herdr.AgentsListed(qctx)
	if agentsErr != nil {
		sp.mu.Lock()
		sp.startingRecoveryPending = true
		sp.mu.Unlock()
		return
	}
	wss, answeredWS, wsErr := sp.s.herdr.WorkspacesListed(qctx)
	panes, answeredPanes, paneErr := sp.s.herdr.PanesListed(qctx)
	if wsErr != nil && paneErr != nil {
		sp.mu.Lock()
		sp.startingRecoveryPending = true
		sp.mu.Unlock()
		return
	}

	snap := buildRecoverySnapshot(wss, panes, agents)
	now := time.Now()
	pending := false
	anyChanged := false

	for _, w := range candidates {
		sp.mu.Lock()
		cur, ok := sp.workerMatchesGenerationLocked(w.Name, w, w.CreatedAt)
		if !ok || cur.Ended || cur.Stopped || cur.Status != "starting" || cur.launching {
			sp.mu.Unlock()
			continue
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
			pending = true
			continue
		}

		match := matchStartingWorker(snap, target, claimedPane, claimedWS)
		if match.conflictReason != "" {
			sp.failStartingOrphan(w, wCreatedAt, match.conflictReason, now, true)
			anyChanged = true
			continue
		}
		if match.paneID == "" {
			// A launch interrupted before its pane was recorded may still be naming
			// its agent in herdr; wait until workerLaunchWait expires before failing.
			if target.paneID == "" && target.wsID == "" && !wCreatedAt.IsZero() && now.Sub(wCreatedAt) < workerLaunchWait {
				pending = true
				continue
			}
			if match.emptyWS != "" && sp.workerMatchesGeneration(target.name, w, wCreatedAt) {
				closeCtx, closeCancel := context.WithTimeout(qctx, 5*time.Second)
				_ = sp.s.herdr.closeWorkspace(closeCtx, match.emptyWS)
				closeCancel()
			}
			sp.failStartingOrphan(w, wCreatedAt, "worker pane was lost across hub restart during startup", now, false)
			anyChanged = true
			continue
		}

		// Re-verify live pane & agent identity right before binding or renaming.
		liveMatch, retry, lost, conflict := sp.verifyLiveRecoveryCandidate(qctx, match, target, claimedPane, claimedWS)
		if retry {
			pending = true
			continue
		}
		if conflict != "" {
			sp.failStartingOrphan(w, wCreatedAt, conflict, now, true)
			anyChanged = true
			continue
		}
		if lost {
			sp.failStartingOrphan(w, wCreatedAt, "worker pane was lost across hub restart during startup", now, false)
			anyChanged = true
			continue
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
				if err := sp.s.herdr.Call(qctx, "agent.rename", map[string]any{"target": match.paneID, "name": target.name}, nil); err != nil {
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
			continue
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
		anyChanged = true

		rr, rerr := sp.s.herdr.Read(qctx, match.paneID, "detection", "text", 0)
		if liveStatus == "blocked" || (rerr == nil && screenAsks(rr.Text)) {
			sp.mu.Lock()
			if cur, ok := sp.workerMatchesGenerationLocked(target.name, w, wCreatedAt); ok && !cur.Ended && !cur.Stopped {
				cur.Status = "blocked"
				if !sp.workerAskQuietLocked(cur) {
					cur.BusySince = time.Time{}
				}
				sp.changed()
			}
			sp.mu.Unlock()
			sp.workerSettled(qctx, w, true)
			continue
		}

		sp.mu.Lock()
		if cur, ok := sp.workerMatchesGenerationLocked(target.name, w, wCreatedAt); ok && !cur.Ended && !cur.Stopped && cur.Status == "starting" {
			switch liveStatus {
			case "working", "idle", "done":
				if kindMatches {
					cur.Status = liveStatus
					if liveStatus == "working" {
						if cur.BusySince.IsZero() {
							cur.BusySince = now
						}
					} else {
						cur.BusySince = time.Time{}
					}
				} else {
					cur.Status = "unknown"
					cur.BusySince = time.Time{}
				}
			default:
				cur.Status = "unknown"
				cur.BusySince = time.Time{}
			}
			sp.changed()
		}
		sp.mu.Unlock()
	}

	sp.mu.Lock()
	sp.startingRecoveryPending = pending
	hasDB := sp.db != nil
	sp.mu.Unlock()
	if anyChanged && hasDB {
		sp.flush()
	}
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
		return recoveryMatch{}, false, false, "worker pane lost agent name before recovery completed"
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
