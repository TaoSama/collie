package collie

import (
	"context"
	"log"
	"slices"
	"time"
)

// routerSendRetryWaits bounds automatic retries for failed router→worker
// deliveries before surfacing a single summary notice to the human.
var routerSendRetryWaits = []time.Duration{
	5 * time.Second,
	15 * time.Second,
	45 * time.Second,
}

func isRouterWorkerDelivery(t *Trigger, target string) bool {
	return t != nil && t.Source == "router" && target != routerName
}

// pendingRouterWorkerRetryLocked isolates retrying router→worker triggers and
// holds newer sends to the same worker until the backoff elapses.
func (sp *Super) pendingRouterWorkerRetryLocked(target string, list []*Trigger) ([]*Trigger, bool, bool) {
	var first *Trigger
	for _, t := range list {
		if isRouterWorkerDelivery(t, target) && t.RetryCount > 0 {
			first = t
			break
		}
	}
	if first == nil {
		return list, false, false
	}
	if !first.RetryAt.IsZero() && sp.now().Before(first.RetryAt) {
		return nil, false, true
	}
	var due []*Trigger
	for _, t := range list {
		if isRouterWorkerDelivery(t, target) && t.RetryCount > 0 && t.RetryAt.Equal(first.RetryAt) {
			due = append(due, t)
		}
	}
	return due, true, true
}

func (sp *Super) retryRouterWorkerDeliveryLocked(target string, list []*Trigger, reason string, allowRetry bool) bool {
	if !allowRetry || len(list) == 0 || !isRouterWorkerDelivery(list[0], target) {
		return false
	}
	w := sp.st.Workers[target]
	if w == nil || w.Ended || w.Stopped || w.stopping {
		return false
	}
	retries := 0
	for _, t := range list {
		retries = max(retries, t.RetryCount)
	}
	if retries >= len(routerSendRetryWaits) {
		return false
	}
	wait := routerSendRetryWaits[retries]
	nextAt := sp.now().Add(wait)
	if !sp.updateDeliveryStateLocked(list, nil, nil, nil, func(t *Trigger) {
		delete(t.Deliveries, target)
		t.RetryCount = retries + 1
		t.RetryAt = nextAt
		if tracksDelivery(t, target) {
			r := *t.Receipt
			r.State, r.Reason, r.SummaryEntryID, r.Finished = "", "", "", nil
			t.Receipt = &r
		}
	}) {
		return false
	}
	log.Printf("router→worker delivery %s to %s failed (%d/%d), retrying in %s: %s",
		list[0].ID, target, retries+1, len(routerSendRetryWaits), wait, clip(reason, 160))
	sp.changed()
	return true
}

func (sp *Super) holdRouterWorkerRetryLocked(target string, list []*Trigger) {
	wait := 5 * time.Second
	if len(routerSendRetryWaits) > 0 && routerSendRetryWaits[0] > 0 {
		wait = routerSendRetryWaits[0]
	}
	nextAt := sp.now().Add(wait)
	if !sp.updateDeliveryStateLocked(list, nil, nil, nil, func(t *Trigger) {
		delete(t.Deliveries, target)
		if w := sp.st.Workers[target]; w != nil && w.Stopped {
			t.cancelWorkerDelivery(target)
			return
		}
		t.RetryAt = nextAt
	}) {
		return
	}
	sp.changed()
}

// claimPreRetryEnterLocked durably persists EnterSent=true on the read-back
// record before sending Enter for a delayed draft, so subsequent reconcile
// passes never send a second Enter for the same draft.
func (sp *Super) claimPreRetryEnterLocked(target string, list []*Trigger, reason string) (time.Time, bool) {
	if !slices.ContainsFunc(list, func(t *Trigger) bool {
		return tracksDelivery(t, target) && t.Receipt.Confirmed == nil
	}) {
		return time.Time{}, false
	}
	at := sp.now()
	submitted := at
	until := at.Add(receiptReadBackWait)
	ok := sp.updateDeliveryStateLocked(list, nil, nil, nil, func(t *Trigger) {
		attempt := t.Deliveries[target]
		if attempt.Pane == "" {
			return
		}
		attempt.ReadBack = &deliveryReadBack{
			Submitted: &submitted,
			Until:     until,
			Reason:    reason,
			EnterSent: true,
		}
		t.Deliveries[target] = attempt
		if tracksDelivery(t, target) {
			r := *t.Receipt
			r.PaneID, r.Started, r.Submitted = attempt.Pane, &attempt.At, &submitted
			r.Machine = machineOf(attempt.Pane)
			r.State, r.Reason, r.SummaryEntryID, r.Finished, r.Retry = "", "", "", nil, false
			t.Receipt = &r
		}
	})
	if !ok {
		return time.Time{}, false
	}
	sp.changed()
	return until, true
}

// checkBeforeRetry inspects the pane and transcript under separate budgets
// before resending a router→worker trigger so a delayed arrival (committed,
// queued, or still in the input box), a collapsed draft, or unreadable evidence
// never triggers a duplicate paste.
func (sp *Super) checkBeforeRetry(ctx context.Context, target, pane string, list []*Trigger) bool {
	if len(list) == 0 {
		return false
	}
	id := list[0].ID
	probe := receiptProbe(id)
	h := sp.s.herdr

	// 1. Read live agent state and terminal screen under their own bounded budget.
	screenCtx, cancelScreen := context.WithTimeout(ctx, 2*time.Second)
	var info struct {
		Agent Agent `json:"agent"`
	}
	if err := h.Call(screenCtx, "agent.get", map[string]any{"target": pane}, &info); err != nil {
		cancelScreen()
		sp.mu.Lock()
		sp.holdRouterWorkerRetryLocked(target, list)
		sp.mu.Unlock()
		return true
	}
	kind := deref(info.Agent.Agent)
	res, err := h.Read(screenCtx, pane, "recent_unwrapped", "text", promptReadLines)
	cancelScreen()
	if err != nil {
		sp.mu.Lock()
		sp.holdRouterWorkerRetryLocked(target, list)
		sp.mu.Unlock()
		return true
	}
	if info.Agent.AgentStatus == "blocked" || screenAsks(res.Text) {
		sp.mu.Lock()
		sp.holdRouterWorkerRetryLocked(target, list)
		sp.mu.Unlock()
		return true
	}

	look := screenPrompt(res.Text, probe, kind)
	if (look.seen > 0 || look.queued > 0) && look.typed == 0 {
		sp.mu.Lock()
		sp.finishDeliveryLocked(target, list, false, "", deliveryReceipt{Confirmed: receiptTime()})
		sp.mu.Unlock()
		return true
	}
	if look.probeTyped {
		// Original event is already sitting in the input box: never re-paste.
		// Verify no approval dialog first, durably claim EnterSent=true, then
		// reuse sendRecoveryEnter's post-commit fresh check before pressing Enter.
		checkCtx, cancelCheck := context.WithTimeout(ctx, 2*time.Second)
		asking, detOK := h.screenAsksChecked(checkCtx, pane)
		cancelCheck()
		if !detOK || asking {
			sp.mu.Lock()
			sp.holdRouterWorkerRetryLocked(target, list)
			sp.mu.Unlock()
			return true
		}
		sp.mu.Lock()
		until, claimed := sp.claimPreRetryEnterLocked(target, list, promptTyped.why())
		if !claimed {
			sp.holdRouterWorkerRetryLocked(target, list)
		}
		sp.mu.Unlock()
		if claimed {
			sp.sendRecoveryEnter(ctx, pane, kind, id, until)
		}
		return true
	}
	if look.typed > 0 || look.queuedTotal > 0 {
		// A collapsed/unattributable draft in the input box or an unattributed
		// queued item may belong to the previous attempt: hold instead of re-pasting.
		sp.mu.Lock()
		sp.holdRouterWorkerRetryLocked(target, list)
		sp.mu.Unlock()
		return true
	}

	// 2. Check agent transcript under its own independent budget.
	if sp.s != nil {
		logCtx, cancelLog := context.WithTimeout(ctx, promptLogWait)
		_, found, ok := sp.s.promptLogged(logCtx, pane, "\n"+probe, -promptLogTail)
		logTimedOut := logCtx.Err() != nil
		cancelLog()
		if found {
			sp.mu.Lock()
			sp.finishDeliveryLocked(target, list, false, "", deliveryReceipt{Confirmed: receiptTime()})
			sp.mu.Unlock()
			return true
		}
		if logTimedOut || !ok {
			sp.mu.Lock()
			sp.holdRouterWorkerRetryLocked(target, list)
			sp.mu.Unlock()
			return true
		}
	}
	return false
}

func routerWorkerBatchHasRetry(list []*Trigger, target string) bool {
	return slices.ContainsFunc(list, func(t *Trigger) bool {
		return isRouterWorkerDelivery(t, target) && t.RetryCount > 0
	})
}
