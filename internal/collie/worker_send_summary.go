package collie

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

const routerSendFailSummaryWindow = 30 * time.Minute

type routerSendFailSummary struct {
	entryID string
	thread  string
	items   []failedDeliveryItem
	at      time.Time
}

func formatRouterSendFailSummary(target string, items []failedDeliveryItem) string {
	if len(items) == 0 {
		return fmt.Sprintf("没能把消息送进 %s 的终端", target)
	}
	latest := items[len(items)-1]
	retries := 0
	for _, it := range items {
		retries = max(retries, it.Retries)
	}
	if len(items) == 1 {
		preview := ""
		if latest.Preview != "" {
			preview = "「" + latest.Preview + "」"
		}
		if retries > 0 {
			return fmt.Sprintf("没能把消息送进 %s 的终端（已自动重试 %d 次，#%s）%s：%s", target, retries, latest.TriggerID, preview, latest.Reason)
		}
		return fmt.Sprintf("没能把消息送进 %s 的终端（#%s）%s：%s", target, latest.TriggerID, preview, latest.Reason)
	}
	ids := make([]string, 0, len(items))
	for _, it := range items {
		ids = append(ids, "#"+it.TriggerID)
	}
	var b strings.Builder
	if retries > 0 {
		fmt.Fprintf(&b, "没能把消息送进 %s 的终端（共 %d 条，已自动重试，涵盖 %s）：%s",
			target, len(items), strings.Join(ids, "、"), latest.Reason)
	} else {
		fmt.Fprintf(&b, "没能把消息送进 %s 的终端（共 %d 条，涵盖 %s）：%s",
			target, len(items), strings.Join(ids, "、"), latest.Reason)
	}
	for _, it := range items {
		if it.Preview != "" {
			fmt.Fprintf(&b, "\n- #%s「%s」：%s", it.TriggerID, it.Preview, it.Reason)
		} else {
			fmt.Fprintf(&b, "\n- #%s：%s", it.TriggerID, it.Reason)
		}
	}
	return b.String()
}

func routerSendFailItems(list []*Trigger, failure string) []failedDeliveryItem {
	reason := clip(strings.TrimSpace(failure), 160)
	out := make([]failedDeliveryItem, 0, len(list))
	for _, t := range list {
		entryID := ""
		if t.Receipt != nil {
			entryID = t.Receipt.EntryID
		}
		out = append(out, failedDeliveryItem{
			EntryID:   entryID,
			TriggerID: t.ID,
			Preview:   clip(firstLine(t.Text), 48),
			Reason:    reason,
			Retries:   t.RetryCount,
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
				row.FailedItems = slices.Clone(nextItems)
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
		ID:          sp.st.nextID("e"),
		Role:        "event",
		Thread:      thread,
		At:          now,
		Ref:         target,
		Tone:        "error",
		PaneID:      pane,
		Text:        formatRouterSendFailSummary(target, added),
		FailedItems: slices.Clone(added),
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

// hydrateFailedItemsLocked populates live receipt views on every covered failed
// send attached to a summary entry so callers can inspect and resend any item.
func (sp *Super) hydrateFailedItemsLocked(row *Entry, ids, stored map[string]*Trigger, machines map[string]receiptMachine) {
	if row == nil || len(row.FailedItems) == 0 {
		return
	}
	for i := range row.FailedItems {
		tid := row.FailedItems[i].TriggerID
		t := ids[tid]
		if t == nil && stored != nil {
			t = stored[tid]
		}
		if t != nil && t.Receipt != nil {
			row.FailedItems[i].Receipt = sp.receiptViewLocked(t, machines)
		}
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

func canReceiptAction(action string, r *deliveryReceipt) bool {
	return r != nil && r.Retry && (action == "retry" && r.State == "failed" ||
		action == "resend" && r.State == "unknown")
}

// retrySummaryItemLocked resends either a requested covered trigger or the next
// remaining failed item in a coalesced summary entry, keeping any earlier still-
// failed items retryable on the summary until every covered failure is handled.
func (sp *Super) retrySummaryItemLocked(summary *Entry, requestedTriggerID, action string, machines map[string]receiptMachine) (*deliveryReceipt, bool, error) {
	if summary == nil || summary.Role != "event" || summary.Tone != "error" || len(summary.FailedItems) == 0 {
		return nil, false, nil
	}
	pickIdx := -1
	if requestedTriggerID != "" {
		pickIdx = slices.IndexFunc(summary.FailedItems, func(it failedDeliveryItem) bool {
			return it.TriggerID == requestedTriggerID
		})
		if pickIdx < 0 {
			return nil, true, fmt.Errorf("未找到可重发的事件 #%s", requestedTriggerID)
		}
	} else {
		// Prefer the summary's current TriggerID if still in FailedItems; otherwise pick the latest remaining item.
		pickIdx = slices.IndexFunc(summary.FailedItems, func(it failedDeliveryItem) bool {
			return it.TriggerID == summary.TriggerID
		})
		if pickIdx < 0 {
			pickIdx = len(summary.FailedItems) - 1
		}
	}
	item := summary.FailedItems[pickIdx]
	t, err := sp.deliveryTriggerLocked(item.TriggerID)
	if err != nil {
		return nil, true, err
	}
	if t == nil || t.Receipt == nil {
		return nil, true, fmt.Errorf("投递状态已变化，请刷新后再试")
	}
	r := sp.receiptViewLocked(t, machines)
	if !canReceiptAction(action, r) {
		return nil, true, fmt.Errorf("投递状态已变化，请刷新后再试")
	}

	targetEntry := summary
	if item.EntryID != "" {
		if orig, _ := sp.entryLocked(item.EntryID); orig != nil && orig.TriggerID == t.ID {
			targetEntry = orig
		}
	}
	if err := sp.retryReceiptLocked(targetEntry, t, r); err != nil {
		return nil, true, err
	}
	latestTarget, _ := sp.entryLocked(targetEntry.ID)
	current, err := sp.deliveryTriggerLocked(latestTarget.TriggerID)
	if err != nil {
		return nil, true, err
	}
	if targetEntry.ID != summary.ID {
		sp.updateSummaryAfterItemRetryLocked(summary.ID, item.TriggerID, current.ID, r.Target)
	}
	return sp.receiptViewLocked(current, machines), true, nil
}

// updateSummaryAfterItemRetryLocked removes a retried trigger from its linked
// summary and advances TriggerID to the next remaining failed item (or points
// to the retried trigger once every covered item has been resent).
func (sp *Super) updateSummaryAfterItemRetryLocked(summaryID, retriedTriggerID, nextTriggerID, target string) {
	if summaryID == "" {
		return
	}
	summary, idx := sp.entryLocked(summaryID)
	if summary == nil || idx < 0 || len(summary.FailedItems) == 0 {
		return
	}
	remaining := make([]failedDeliveryItem, 0, len(summary.FailedItems))
	for _, it := range summary.FailedItems {
		if it.TriggerID != retriedTriggerID {
			remaining = append(remaining, it)
		}
	}
	row := *summary
	row.FailedItems = remaining
	if len(remaining) > 0 {
		row.TriggerID = remaining[len(remaining)-1].TriggerID
		row.Text = formatRouterSendFailSummary(target, remaining)
	} else {
		row.TriggerID = nextTriggerID
		sp.clearRouterSendFailSummaryLocked(target)
	}
	if err := sp.saveDeliveryStateLocked(nil, nil, nil, &row); err != nil {
		return
	}
	sp.st.Entries[idx] = &row
	if sp.routerSendFails != nil {
		if cur := sp.routerSendFails[target]; cur != nil && cur.entryID == summaryID {
			if len(remaining) > 0 {
				cur.items = slices.Clone(remaining)
			} else {
				delete(sp.routerSendFails, target)
			}
		}
	}
	sp.changed()
}
