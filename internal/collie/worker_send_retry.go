package collie

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"
)

// routerSendRetryWaits bounds automatic retries for failed router→worker
// deliveries before surfacing a single summary notice to the human.
var routerSendRetryWaits = []time.Duration{
	5 * time.Second,
	15 * time.Second,
	45 * time.Second,
}

const (
	routerSendFailSummaryWindow   = 30 * time.Minute
	routerSendFailSummaryMaxLines = 8
)

type routerSendFailItem struct {
	id      string
	preview string
	reason  string
	retries int
}

type routerSendFailSummary struct {
	entryID string
	thread  string
	items   []routerSendFailItem
	at      time.Time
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

// checkBeforeRetry inspects the pane and transcript before resending a
// router→worker trigger so a delayed arrival (committed, queued, or still in
// the input box) or unreadable evidence never triggers a duplicate paste.
// Returns true when the retry has been settled, handled via protected Enter,
// or deferred without calling agent.prompt.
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
		// Re-check for dialogs right before sending a protected Enter.
		enterCtx, cancelEnter := context.WithTimeout(ctx, 2*time.Second)
		fresh, freshScreen, ok := h.lookPrompt(enterCtx, pane, probe)
		asking := !ok || fresh.status == "blocked" || screenAsks(freshScreen) || h.ScreenAsks(enterCtx, pane)
		if asking || !fresh.probeTyped {
			cancelEnter()
			sp.mu.Lock()
			if ok && (fresh.seen > 0 || fresh.queued > 0) && fresh.typed == 0 {
				sp.finishDeliveryLocked(target, list, false, "", deliveryReceipt{Confirmed: receiptTime()})
			} else {
				sp.holdRouterWorkerRetryLocked(target, list)
			}
			sp.mu.Unlock()
			return true
		}
		err := h.SendKeys(enterCtx, pane, "enter")
		cancelEnter()
		sp.mu.Lock()
		if err == nil && sp.deferDeliveryReadBackLocked(target, list, promptTyped.why(), receiptTime()) {
			sp.mu.Unlock()
			return true
		}
		sp.holdRouterWorkerRetryLocked(target, list)
		sp.mu.Unlock()
		return true
	}
	if look.queuedTotal > 0 {
		// An unattributed queued entry is present and could be our earlier attempt.
		sp.mu.Lock()
		sp.holdRouterWorkerRetryLocked(target, list)
		sp.mu.Unlock()
		return true
	}

	// 2. Check agent transcript under its own independent budget.
	if sp.s != nil {
		logCtx, cancelLog := context.WithTimeout(ctx, promptLogWait)
		_, found, _ := sp.s.promptLogged(logCtx, pane, "\n"+probe, -promptLogTail)
		logTimedOut := logCtx.Err() != nil
		cancelLog()
		if found {
			sp.mu.Lock()
			sp.finishDeliveryLocked(target, list, false, "", deliveryReceipt{Confirmed: receiptTime()})
			sp.mu.Unlock()
			return true
		}
		if logTimedOut {
			sp.mu.Lock()
			sp.holdRouterWorkerRetryLocked(target, list)
			sp.mu.Unlock()
			return true
		}
	}
	return false
}

func formatRouterSendFailSummary(target string, items []routerSendFailItem) string {
	if len(items) == 0 {
		return fmt.Sprintf("没能把消息送进 %s 的终端", target)
	}
	latest := items[len(items)-1]
	retries := 0
	for _, it := range items {
		retries = max(retries, it.retries)
	}
	if len(items) == 1 {
		if retries > 0 {
			return fmt.Sprintf("没能把消息送进 %s 的终端（已自动重试 %d 次，#%s）：%s", target, retries, latest.id, latest.reason)
		}
		return fmt.Sprintf("没能把消息送进 %s 的终端（#%s）：%s", target, latest.id, latest.reason)
	}
	ids := make([]string, 0, len(items))
	for _, it := range items {
		ids = append(ids, "#"+it.id)
	}
	var b strings.Builder
	if retries > 0 {
		fmt.Fprintf(&b, "没能把消息送进 %s 的终端（共 %d 条，已自动重试，涵盖 %s）：%s",
			target, len(items), strings.Join(ids, "、"), latest.reason)
	} else {
		fmt.Fprintf(&b, "没能把消息送进 %s 的终端（共 %d 条，涵盖 %s）：%s",
			target, len(items), strings.Join(ids, "、"), latest.reason)
	}
	start := max(0, len(items)-routerSendFailSummaryMaxLines)
	if start > 0 {
		fmt.Fprintf(&b, "\n- …另 %d 条更早失败记录", start)
	}
	for _, it := range items[start:] {
		if it.preview != "" {
			fmt.Fprintf(&b, "\n- #%s「%s」：%s", it.id, it.preview, it.reason)
		} else {
			fmt.Fprintf(&b, "\n- #%s：%s", it.id, it.reason)
		}
	}
	return b.String()
}

func routerSendFailItems(list []*Trigger, failure string) []routerSendFailItem {
	reason := clip(strings.TrimSpace(failure), 160)
	out := make([]routerSendFailItem, 0, len(list))
	for _, t := range list {
		out = append(out, routerSendFailItem{
			id:      t.ID,
			preview: clip(firstLine(t.Text), 48),
			reason:  reason,
			retries: t.RetryCount,
		})
	}
	return out
}

func (sp *Super) routerSendFailSummaryLocked(target string, list []*Trigger, failure string) (summaryID string, newNotice, updateRow *Entry, commit func()) {
	now := sp.now()
	thread := list[0].Thread
	added := routerSendFailItems(list, failure)
	var latestTracked *Trigger
	for i := len(list) - 1; i >= 0; i-- {
		if tracksDelivery(list[i], target) {
			latestTracked = list[i]
			break
		}
	}
	pane := ""
	if w := sp.st.Workers[target]; w != nil && !w.Ended {
		pane = w.PaneID
	}
	if pane == "" {
		if a := list[len(list)-1].Deliveries[target]; a.Pane != "" {
			pane = a.Pane
		}
	}

	windowStart := max(0, len(sp.st.Entries)-superSnapshotEntries)
	if sp.routerSendFails != nil {
		if cur := sp.routerSendFails[target]; cur != nil && cur.thread == thread && now.Sub(cur.at) <= routerSendFailSummaryWindow {
			if existing, idx := sp.entryLocked(cur.entryID); existing != nil && !existing.Removed && idx >= windowStart {
				nextItems := append(slices.Clone(cur.items), added...)
				row := *existing
				row.Text = formatRouterSendFailSummary(target, nextItems)
				if latestTracked != nil {
					row.TriggerID = latestTracked.ID
				}
				if pane != "" {
					row.PaneID = pane
				}
				return row.ID, nil, &row, func() {
					cur.items = nextItems
					cur.at = now
					sp.st.Entries[idx] = &row
				}
			}
		}
	}
	notice := &Entry{
		ID:     sp.st.nextID("e"),
		Role:   "event",
		Thread: thread,
		At:     now,
		Ref:    target,
		Tone:   "error",
		PaneID: pane,
		Text:   formatRouterSendFailSummary(target, added),
	}
	if latestTracked != nil {
		notice.TriggerID = latestTracked.ID
	}
	return notice.ID, notice, nil, func() {
		if sp.routerSendFails == nil {
			sp.routerSendFails = map[string]*routerSendFailSummary{}
		}
		sp.routerSendFails[target] = &routerSendFailSummary{
			entryID: notice.ID,
			thread:  thread,
			items:   added,
			at:      now,
		}
	}
}

func (sp *Super) clearRouterSendFailSummaryLocked(target string) {
	if sp.routerSendFails != nil {
		delete(sp.routerSendFails, target)
	}
}

// hideFailedRouterSendEntry hides an individual failed router→worker send row
// only when it was explicitly linked to a failure summary that is visible in
// the current entries window.
func hideFailedRouterSendEntry(e *Entry, r *deliveryReceipt, visibleSummaries map[string]bool) bool {
	return e != nil && e.Role == "event" && e.Tone == "send" &&
		r != nil && !r.RoutedBack && (r.State == "failed" || r.State == "unknown") &&
		r.SummaryEntryID != "" && visibleSummaries[r.SummaryEntryID]
}

// suppressFailedRouterSendLateReceipt marks a failed router→worker send row
// removed for cached browser views only when its linked failure summary is
// visible in the live snapshot window.
func (sp *Super) suppressFailedRouterSendLateReceipt(t *Trigger, r *deliveryReceipt) {
	if t == nil || t.Receipt == nil || r == nil || t.Source != "router" || t.Receipt.SummaryEntryID == "" {
		return
	}
	summary, idx := sp.entryLocked(t.Receipt.SummaryEntryID)
	windowStart := max(0, len(sp.st.Entries)-superSnapshotEntries)
	if summary == nil || summary.Removed || idx < windowStart {
		return
	}
	e, _ := sp.entryLocked(t.Receipt.EntryID)
	if hideFailedRouterSendEntry(e, r, map[string]bool{summary.ID: true}) {
		r.State = "removed"
	}
}

func routerWorkerBatchHasRetry(list []*Trigger, target string) bool {
	return slices.ContainsFunc(list, func(t *Trigger) bool {
		return isRouterWorkerDelivery(t, target) && t.RetryCount > 0
	})
}
