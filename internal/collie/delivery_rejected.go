package collie

import (
	"fmt"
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
		}
		if kind != stopHandOff && next.Retries < len(routerRetryWait) {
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
			notice = &Entry{Role: "event", Thread: mainThread, At: now, Ref: routerName, Tone: "error",
				Text: "Collie 出错了：" + reason}
		}
		next.LastAt = now
		progress = &routerProgress{turn: &next, fresh: sp.routerFresh}
	case workerInitialBrief(list[0], target):
		if w := sp.st.Workers[target]; w != nil && !w.Ended {
			w.Background = nil
			sp.workerStoppedLocked(w, reason, "", now)
			retry = !w.ResumeAt.IsZero()
			if retry {
				w.RetryBrief = list[0].ID
			}
			worker = w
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
		sp.routerProblem = progress.turn.problem()
	}
	if notice != nil {
		sp.appendEntryLocked(notice)
	}
	sp.changed()
}
