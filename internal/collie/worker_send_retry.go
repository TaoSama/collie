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

const routerSendFailSummaryWindow = 30 * time.Minute

type routerSendFailSummary struct {
	entryID string
	thread  string
	count   int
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
			r.State, r.Reason, r.Finished = "", "", nil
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

// checkDeliveredBeforeRetry avoids duplicating a router→worker prompt if the
// previous attempt landed in the pane or log during backoff.
func (sp *Super) checkDeliveredBeforeRetry(ctx context.Context, target, pane string, list []*Trigger) bool {
	if len(list) == 0 {
		return false
	}
	id := list[0].ID
	probe := receiptProbe(id)
	var kind string
	var info struct {
		Agent Agent `json:"agent"`
	}
	checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if sp.s.herdr.Call(checkCtx, "agent.get", map[string]any{"target": pane}, &info) == nil {
		kind = deref(info.Agent.Agent)
	}
	if res, err := sp.s.herdr.Read(checkCtx, pane, "recent_unwrapped", "text", promptReadLines); err == nil {
		if receiptOnScreen(res.Text, kind, id) {
			sp.mu.Lock()
			sp.finishDeliveryLocked(target, list, false, "", deliveryReceipt{Confirmed: receiptTime()})
			sp.mu.Unlock()
			return true
		}
	}
	if sp.inLog(checkCtx, pane, "\n"+probe) {
		sp.mu.Lock()
		sp.finishDeliveryLocked(target, list, false, "", deliveryReceipt{Confirmed: receiptTime()})
		sp.mu.Unlock()
		return true
	}
	return false
}

func formatRouterSendFailSummary(target string, count, retries int, latestID, reason string) string {
	reason = clip(strings.TrimSpace(reason), 160)
	if count > 1 {
		if retries > 0 {
			return fmt.Sprintf("没能把消息送进 %s 的终端（共 %d 条，已自动重试，最近 #%s）：%s", target, count, latestID, reason)
		}
		return fmt.Sprintf("没能把消息送进 %s 的终端（共 %d 条，最近 #%s）：%s", target, count, latestID, reason)
	}
	if retries > 0 {
		return fmt.Sprintf("没能把消息送进 %s 的终端（已自动重试 %d 次，#%s）：%s", target, retries, latestID, reason)
	}
	return fmt.Sprintf("没能把消息送进 %s 的终端（#%s）：%s", target, latestID, reason)
}

func (sp *Super) routerSendFailSummaryLocked(target string, list []*Trigger, failure string) (newNotice, updateRow *Entry, updateIdx int, commit func()) {
	updateIdx = -1
	now := sp.now()
	thread := list[0].Thread
	latestID := list[len(list)-1].ID
	retries := 0
	for _, t := range list {
		retries = max(retries, t.RetryCount)
	}
	if sp.routerSendFails != nil {
		if cur := sp.routerSendFails[target]; cur != nil && cur.thread == thread && now.Sub(cur.at) <= routerSendFailSummaryWindow {
			if existing, idx := sp.entryLocked(cur.entryID); existing != nil && !existing.Removed && idx >= 0 {
				nextCount := cur.count + len(list)
				row := *existing
				row.Text = formatRouterSendFailSummary(target, nextCount, retries, latestID, failure)
				return nil, &row, idx, func() {
					cur.count = nextCount
					cur.at = now
					sp.st.Entries[idx] = &row
				}
			}
		}
	}
	text := formatRouterSendFailSummary(target, len(list), retries, latestID, failure)
	notice := &Entry{
		ID:     sp.st.nextID("e"),
		Role:   "event",
		Thread: thread,
		At:     now,
		Ref:    target,
		Tone:   "error",
		Text:   text,
	}
	return notice, nil, -1, func() {
		if sp.routerSendFails == nil {
			sp.routerSendFails = map[string]*routerSendFailSummary{}
		}
		sp.routerSendFails[target] = &routerSendFailSummary{
			entryID: notice.ID,
			thread:  thread,
			count:   len(list),
			at:      now,
		}
	}
}

func (sp *Super) clearRouterSendFailSummaryLocked(target string) {
	if sp.routerSendFails != nil {
		delete(sp.routerSendFails, target)
	}
}

func hideFailedRouterSendEntry(e *Entry, r *deliveryReceipt) bool {
	return e != nil && e.Role == "event" && e.Tone == "send" &&
		r != nil && !r.RoutedBack && (r.State == "failed" || r.State == "unknown")
}

// suppressFailedRouterSendLateReceipt hides a failed router→worker send row
// that may still be cached in a browser page outside the latest snapshot.
func (sp *Super) suppressFailedRouterSendLateReceipt(t *Trigger, r *deliveryReceipt) {
	if t == nil || t.Receipt == nil || r == nil || t.Source != "router" {
		return
	}
	e, _ := sp.entryLocked(t.Receipt.EntryID)
	if hideFailedRouterSendEntry(e, r) {
		r.State = "removed"
	}
}

func routerWorkerBatchHasRetry(list []*Trigger, target string) bool {
	return slices.ContainsFunc(list, func(t *Trigger) bool {
		return isRouterWorkerDelivery(t, target) && t.RetryCount > 0
	})
}
