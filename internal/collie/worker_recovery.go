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
// machine answered, it looks up the surviving pane by PaneID, WorkspaceID,
// workspace label, or live agent name:
//   - Found: re-binds PaneID/WorkspaceID, renames/remembers the live agent if
//     present, clears any lingering "launching" receipt state, and transitions
//     the worker to its observed status (including blocked dialog handling).
//   - Not found: preserves the workerLaunchWait window when no pane/workspace
//     was bound yet, otherwise converges it to failed and notifies the Router.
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
	agents, answered, agentsErr := sp.s.herdr.AgentsListed(qctx)
	if agentsErr != nil {
		sp.mu.Lock()
		sp.startingRecoveryPending = true
		sp.mu.Unlock()
		return
	}
	wss, wsErr := sp.s.herdr.Workspaces(qctx)
	panes, paneErr := sp.s.herdr.Panes(qctx)
	if wsErr != nil && paneErr != nil {
		sp.mu.Lock()
		sp.startingRecoveryPending = true
		sp.mu.Unlock()
		return
	}

	agentByPane := make(map[string]Agent, len(agents))
	agentByNameMachine := make(map[string]Agent, len(agents))
	agentsByWS := make(map[string][]Agent, len(agents))
	for _, a := range agents {
		if a.PaneID != "" {
			agentByPane[a.PaneID] = a
		}
		if a.WorkspaceID != "" {
			agentsByWS[a.WorkspaceID] = append(agentsByWS[a.WorkspaceID], a)
		}
		if a.Name != nil && *a.Name != "" {
			agentByNameMachine[*a.Name+"\x00"+machineOf(a.PaneID)] = a
		}
	}
	paneByID := make(map[string]Pane, len(panes))
	panesByWS := make(map[string][]Pane, len(panes))
	for _, p := range panes {
		if p.ID != "" {
			paneByID[p.ID] = p
		}
		if p.WorkspaceID != "" {
			panesByWS[p.WorkspaceID] = append(panesByWS[p.WorkspaceID], p)
		}
	}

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
		wName := cur.Name
		wCreatedAt := cur.CreatedAt
		wPane := cur.PaneID
		wWS := cur.WorkspaceID
		wMachine := cur.Machine
		sp.mu.Unlock()

		if !answered[wMachine] {
			pending = true
			continue
		}

		var foundPane, foundWS string
		var foundAgent *Agent
		var foundPaneObj *Pane

		// 1. Direct PaneID lookup.
		if wPane != "" {
			if ag, ok := agentByPane[wPane]; ok {
				cp := ag
				foundAgent = &cp
				foundPane = wPane
				foundWS = cmp.Or(ag.WorkspaceID, wWS)
			}
			if p, ok := paneByID[wPane]; ok {
				cp := p
				foundPaneObj = &cp
				foundPane = wPane
				foundWS = cmp.Or(foundWS, p.WorkspaceID, wWS)
			}
		}

		// 2. Direct WorkspaceID lookup.
		if foundPane == "" && wWS != "" {
			for _, p := range panesByWS[wWS] {
				if owner := claimedPane[p.ID]; owner != "" && owner != wName {
					continue
				}
				cp := p
				foundPaneObj = &cp
				foundPane = p.ID
				foundWS = wWS
				if ag, ok := agentByPane[p.ID]; ok {
					acp := ag
					foundAgent = &acp
				}
				break
			}
		}

		// 3. Fallback workspace lookup by label + machine (never stealing another active worker's workspace).
		var emptyMatchedWS string
		if foundPane == "" && wName != routerName {
			for _, ws := range wss {
				if ws.ID == "" || ws.Label != wName || machineOf(ws.ID) != wMachine {
					continue
				}
				if owner := claimedWS[ws.ID]; owner != "" && owner != wName {
					continue
				}
				ownedByOther := false
				for _, ag := range agentsByWS[ws.ID] {
					if ag.Name != nil && *ag.Name != "" && *ag.Name != wName {
						ownedByOther = true
						break
					}
					if owner := claimedPane[ag.PaneID]; owner != "" && owner != wName {
						ownedByOther = true
						break
					}
				}
				if ownedByOther {
					continue
				}
				for _, p := range panesByWS[ws.ID] {
					if owner := claimedPane[p.ID]; owner != "" && owner != wName {
						ownedByOther = true
						break
					}
				}
				if ownedByOther {
					continue
				}
				if ps := panesByWS[ws.ID]; len(ps) > 0 {
					cp := ps[0]
					foundPaneObj = &cp
					foundPane = cp.ID
					foundWS = ws.ID
					if ag, ok := agentByPane[cp.ID]; ok {
						acp := ag
						foundAgent = &acp
					}
					break
				}
				if as := agentsByWS[ws.ID]; len(as) > 0 {
					acp := as[0]
					foundAgent = &acp
					foundPane = acp.PaneID
					foundWS = ws.ID
					break
				}
				if emptyMatchedWS == "" {
					emptyMatchedWS = ws.ID
				}
			}
		}

		// 4. Fallback live agent lookup by name + machine.
		if foundPane == "" {
			if ag, ok := agentByNameMachine[wName+"\x00"+wMachine]; ok && ag.PaneID != "" {
				if (claimedPane[ag.PaneID] == "" || claimedPane[ag.PaneID] == wName) &&
					(ag.WorkspaceID == "" || claimedWS[ag.WorkspaceID] == "" || claimedWS[ag.WorkspaceID] == wName) {
					acp := ag
					foundAgent = &acp
					foundPane = ag.PaneID
					foundWS = cmp.Or(ag.WorkspaceID, wWS)
					if p, ok := paneByID[foundPane]; ok {
						cp := p
						foundPaneObj = &cp
					}
				}
			}
		}

		if foundPane == "" {
			// A launch interrupted before its pane was recorded may still be naming
			// its agent in herdr; wait until workerLaunchWait expires before failing.
			if wPane == "" && wWS == "" && !wCreatedAt.IsZero() && now.Sub(wCreatedAt) < workerLaunchWait {
				pending = true
				continue
			}
			if emptyMatchedWS != "" && sp.workerMatchesGeneration(wName, w, wCreatedAt) {
				closeCtx, closeCancel := context.WithTimeout(qctx, 5*time.Second)
				_ = sp.s.herdr.closeWorkspace(closeCtx, emptyMatchedWS)
				closeCancel()
			}
			sp.failStartingOrphan(w, wCreatedAt, "worker pane was lost across hub restart during startup", now)
			anyChanged = true
			continue
		}

		claimedPane[foundPane] = wName
		if foundWS != "" {
			claimedWS[foundWS] = wName
		}

		sp.mu.Lock()
		cur, ok = sp.workerMatchesGenerationLocked(wName, w, wCreatedAt)
		if !ok || cur.Ended || cur.Stopped || cur.Status != "starting" {
			sp.mu.Unlock()
			continue
		}
		cur.PaneID = foundPane
		if foundWS != "" {
			cur.WorkspaceID = foundWS
		}
		if foundAgent != nil {
			if sid := workerAgentSession(*foundAgent); sid != "" && cur.Session == "" {
				cur.setSession(sid)
			}
		}
		sp.clearLaunchingReceiptLocked(wName)
		sp.changed()
		sp.mu.Unlock()
		anyChanged = true

		liveKind, liveStatus := "", ""
		if foundAgent != nil {
			liveKind = deref(foundAgent.Agent)
			liveStatus = foundAgent.AgentStatus
		}
		if foundPaneObj != nil {
			if liveKind == "" {
				liveKind = deref(foundPaneObj.Agent)
			}
			if liveStatus == "" {
				liveStatus = foundPaneObj.AgentStatus
			}
		}

		if liveKind != "" && sp.workerMatchesGeneration(wName, w, wCreatedAt) {
			if foundAgent == nil || deref(foundAgent.Name) != wName {
				if err := sp.s.herdr.Call(qctx, "agent.rename", map[string]any{"target": foundPane, "name": wName}, nil); err != nil {
					log.Printf("recover starting worker %s: rename %s: %v", wName, foundPane, err)
				}
			}
			if sp.workerMatchesGeneration(wName, w, wCreatedAt) {
				sp.s.herdr.Remember(foundPane, wName)
			}
		}

		rr, rerr := sp.s.herdr.Read(qctx, foundPane, "detection", "text", 0)
		if liveStatus == "blocked" || (rerr == nil && screenAsks(rr.Text)) {
			sp.mu.Lock()
			if cur, ok := sp.workerMatchesGenerationLocked(wName, w, wCreatedAt); ok && !cur.Ended && !cur.Stopped {
				cur.Status = "blocked"
				sp.changed()
			}
			sp.mu.Unlock()
			sp.workerSettled(qctx, w, true)
			continue
		}

		sp.mu.Lock()
		if cur, ok := sp.workerMatchesGenerationLocked(wName, w, wCreatedAt); ok && !cur.Ended && !cur.Stopped && cur.Status == "starting" {
			switch liveStatus {
			case "working", "idle", "done":
				if liveKind != "" {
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
	}

	sp.mu.Lock()
	sp.startingRecoveryPending = pending
	hasDB := sp.db != nil
	sp.mu.Unlock()
	if anyChanged && hasDB {
		sp.flush()
	}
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

func (sp *Super) failStartingOrphan(w *Worker, createdAt time.Time, reason string, now time.Time) {
	sp.mu.Lock()
	cur, ok := sp.workerMatchesGenerationLocked(w.Name, w, createdAt)
	if !ok || cur.Ended || cur.Stopped || cur.Status != "starting" {
		sp.mu.Unlock()
		return
	}
	name, thread, paneID := cur.Name, cur.Thread, cur.PaneID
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
