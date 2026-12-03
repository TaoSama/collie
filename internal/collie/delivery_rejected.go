package collie

import (
	"fmt"
	"log"
	"slices"
	"time"
)

// After an explicit refusal, send only the original batch. Unrelated queued
// work must not replace a rejected brief or join its retry.
func (sp *Super) pendingRejectedDeliveryLocked(target string, list []*Trigger) ([]*Trigger, bool) {
	var ids []string
	if target == routerName && sp.routerTurn != nil {
		ids = sp.routerTurn.Rejected
		if len(ids) > 0 && time.Now().Before(sp.routerTurn.RetryAt) {
			return nil, false
		}
	} else if w := sp.st.Workers[target]; w != nil && w.RetryBrief != "" {
		if time.Now().Before(w.ResumeAt) || (w.Status != "idle" && w.Status != "done") {
			return nil, false
		}
		ids = []string{w.RetryBrief}
	}
	if len(ids) != 0 {
		return slices.DeleteFunc(list, func(t *Trigger) bool { return !slices.Contains(ids, t.ID) }), true
	}
	return list, false
}

// Clear abandoned retries after routing has applied cancellations and target
// changes. An in-flight trigger still counts as queued.
func (sp *Super) pruneRejectedDeliveriesLocked() {
	queuedFor := func(id, target string) bool {
		t := sp.st.trigger(id)
		return t != nil && t.Status == "queued" && slices.Contains(t.Targets, target)
	}
	if turn := sp.routerTurn; turn != nil && len(turn.Rejected) > 0 &&
		!slices.ContainsFunc(turn.Rejected, func(id string) bool { return queuedFor(id, routerName) }) {
		next := turn.withoutRejected()
		if sp.saveRouterProgressLocked(next, sp.routerFresh) && next == nil {
			sp.routerProblem = ""
		}
	}
	for _, w := range sp.st.Workers {
		if w.RetryBrief == "" || queuedFor(w.RetryBrief, w.Name) {
			continue
		}
		next := *w
		next.clearResume()
		if err := sp.saveDeliveryStateLocked(nil, nil, &next); err != nil {
			log.Printf("worker %s: clear canceled brief retry: %v", w.Name, err)
			continue
		}
		*w = next
		sp.changed()
	}
}

func (turn *routerTurn) acceptsDelivery(pane string, idle bool) bool {
	if len(turn.Rejected) > 0 {
		return idle
	}
	return turn.Pane != pane || (!idle && !turn.Failed)
}

func (sp *Super) deliveryRejectedLocked(target, pane string, list []*Trigger, reason string) {
	now := time.Now()
	var worker *Worker
	var progress *routerProgress
	var notice *Entry
	retry := false
	var workerAttempts int
	var workerQuota bool
	switch {
	case target == routerName && !isRouterHandoff(list[0]):
		next := routerTurn{Pane: pane, StartedAt: now}
		if sp.routerTurn != nil {
			next = *sp.routerTurn
		}
		next.Pane = pane
		kind := classifyStop(reason)
		if next.RedactError || slices.ContainsFunc(list, privateRouterEvent) {
			reason = "Agent API error"
			if kind == stopPayload {
				reason = "413 Payload Too Large"
			}
		}
		if kind.retryable() && next.Retries < len(routerRetryWait) {
			wait := routerRetryWait[next.Retries]
			next.Retries++
			next.RetryAt = now.Add(wait)
			next.Rejected = make([]string, 0, len(list))
			for _, t := range list {
				next.Rejected = append(next.Rejected, t.ID)
			}
			retry = true
			notice = &Entry{Role: "event", Thread: mainThread, At: now, Tone: "info",
				Text: fmt.Sprintf("Collie 遇到 API 错误（%s），%s后自动重试", clip(reason, 80), waitText(wait))}
		} else {
			next.Rejected = nil
			next.RetryAt = time.Time{}
			next.Failed, next.Alerted, next.FailReason = true, true, reason
			text := "Collie 出错了：" + reason
			if kind == stopPayload {
				text = "Collie " + routerPayloadStopNotice
			}
			notice = &Entry{Role: "event", Thread: mainThread, At: now, Ref: routerName, Tone: "error", Text: text}
		}
		next.LastAt = now
		progress = &routerProgress{fresh: sp.routerFresh}
		if retry || len(next.Triggers) > 0 {
			progress.turn = &next
		}
	case workerInitialBrief(list[0], target):
		if w := sp.st.Workers[target]; w != nil && !w.Ended {
			next := *w
			next.Background = nil
			workerAttempts, workerQuota = next.planStop(reason, now)
			retry = !next.ResumeAt.IsZero()
			if retry {
				next.RetryBrief = list[0].ID
			}
			worker = &next
		}
	default:
		// Preserve the existing recovery path for other prompts.
		sp.finishDeliveryLocked(target, list, false, reason)
		return
	}
	if notice != nil {
		notice.ID = sp.st.nextID("e")
	}
	if !sp.updateDeliveryStateLocked(list, notice, worker, progress, func(t *Trigger) {
		delete(t.Deliveries, target)
		if retry {
			return
		}
		t.Targets = remove(t.Targets, target)
		if len(t.Targets) == 0 {
			t.Status = "failed"
		}
		if tracksDelivery(t, target) {
			r := *t.Receipt
			r.State, r.Reason, r.PaneID, r.Finished = "failed", reason, pane, &now
			t.Receipt = &r
		}
	}) {
		return
	}
	if progress != nil {
		sp.routerProblem = ""
		if progress.turn != nil {
			sp.routerProblem = progress.turn.problem()
		}
	}
	if worker != nil {
		sp.announceWorkerStopLocked(worker, reason, "", workerAttempts, workerQuota)
	}
	if notice != nil {
		sp.appendEntryLocked(notice)
	}
	sp.changed()
}
