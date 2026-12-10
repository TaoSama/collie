package collie

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"
)

const (
	backgroundFooterGrace = 5 * time.Second // the input hint can cover the footer after a turn
	backgroundStall       = 20 * time.Minute
	// backgroundMaxWait bounds a wait from the last visible progress so a
	// residual footer line that never clears cannot hold a turn forever.
	backgroundMaxWait = 30 * time.Minute
	// backgroundReadFailLimit releases a wait after this many consecutive
	// failed footer reads, when a node is too degraded to report its screen.
	backgroundReadFailLimit = 3
)

// workerWaiting rechecks a pending completion. Read the live footer here so
// a stale UI cache can't let a just-finished turn through.
func (sp *Super) workerWaiting(ctx context.Context, w *Worker) bool {
	sp.mu.Lock()
	name, createdAt, pending, pane := w.Name, w.CreatedAt, w.Background != nil, w.PaneID
	sp.mu.Unlock()
	if !pending {
		return false
	}
	readCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	r, err := sp.s.herdr.Read(readCtx, pane, "detection", "text", 0)
	if err != nil {
		// A failed read normally retries next tick, but repeated failures on a
		// degraded node must not park the answer forever: after the limit, let
		// settlement produce an explicit failure receipt instead.
		sp.mu.Lock()
		defer sp.mu.Unlock()
		cur, ok := sp.workerMatchesGenerationLocked(name, w, createdAt)
		if !ok || cur.Ended || w.Background == nil {
			return true
		}
		m := *w.Background
		m.ReadFails++
		w.Background = &m
		sp.dirty = true
		return m.ReadFails < backgroundReadFailLimit
	}
	footer := backgroundFooter(r.Text)
	now := time.Now()
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if _, ok := sp.workerMatchesGenerationLocked(name, w, createdAt); !ok || w.Ended || w.Background == nil {
		return true
	}
	m := *w.Background
	m.ReadFails = 0 // a successful read resets the failure streak
	if footer == "" {
		if m.clearAt.IsZero() {
			m.clearAt = now
			w.Background = &m
		}
		return now.Sub(m.clearAt) < backgroundFooterGrace
	}
	sp.markWorkerPostReportWorkLocked(name)
	m.clearAt = time.Time{}
	m.StopAt = time.Time{} // active background progress invalidates the earlier turn-stop anchor
	if h := progressHash(r.Text); h != m.Hash {
		m.Hash, m.Since = h, now
	} else if !m.Stalled && now.Sub(m.Since) > backgroundStall {
		m.Stalled = true
		msg := fmt.Sprintf(
			"worker %s has been waiting for background work with no visible progress for %d minutes. Its terminal shows:\n%s", w.Name, int(backgroundStall.Minutes()), footer)
		if w.Conv != "" {
			// The extension thread is subscribed by this worker itself;
			// ingesting there loops the event back to it. Surface on the main
			// thread like other dedicated-agent failures.
			log.Print(msg)
			sp.addEntryLocked("event", mainThread, msg, w.Name, "error")
		} else {
			sp.ingestLocked("worker", w.Thread, w.Name, msg, "", "", w.Name)
		}
	}
	if m != *w.Background {
		w.Background = &m
		sp.dirty = true
	}
	// Hard ceiling from the last visible progress: release even if the footer
	// keeps matching (e.g. a final answer quoted the running-line shape).
	return now.Sub(m.Since) <= backgroundMaxWait
}

// clearDraftTurnLocked commits the worker transition before another request can
// enter the pane. A restart must not see the old draft attached to a new turn.
func (sp *Super) clearDraftTurnLocked(w *Worker, next Worker) bool {
	next.DraftTrigger = ""
	if w.DraftTrigger != "" {
		if err := sp.saveDeliveryStateLocked(nil, nil, &next); err != nil {
			log.Printf("worker %s: clear draft turn: %v", w.Name, err)
			return false
		}
	}
	*w = next
	return true
}

// releaseDraftTurnLocked detaches a draft turn that can no longer produce a
// result (settled, timed out, or completed externally). It clears
// DraftTrigger and releases the background wait unless a conversation turn
// still owns the pane, whose own settlement path clears the wait.
func (sp *Super) releaseDraftTurnLocked(w *Worker) bool {
	if sp.st.Workers[w.Name] != w {
		return false
	}
	next := *w
	if next.ConvTrigger == "" {
		next.Background = nil
	}
	if !sp.clearDraftTurnLocked(w, next) {
		return false
	}
	sp.changed()
	return true
}

func (sp *Super) finishDraftTurn(ctx context.Context, w *Worker, triggerID string, interrupted bool) {
	sp.mu.Lock()
	t, err := sp.deliveryTriggerLocked(triggerID)
	snapshot := *w
	sp.mu.Unlock()
	if err != nil {
		log.Printf("worker %s: read draft trigger %s: %v", w.Name, triggerID, err)
		return
	}
	if t == nil {
		return
	}
	h := sp.s.ext
	if d, ok := h.getDraft(t.Ref); !ok || d.Status != "pending" {
		// The draft timed out or was completed externally: release the worker
		// so a retry or a new request can be delivered instead of leaving
		// DraftTrigger and the background wait attached forever.
		sp.mu.Lock()
		sp.releaseDraftTurnLocked(w)
		sp.mu.Unlock()
		return
	}
	if !interrupted && sp.workerWaiting(ctx, w) {
		return // background work still running; the draft stays attached
	}
	sp.mu.Lock()
	if !sp.releaseDraftTurnLocked(w) {
		sp.mu.Unlock()
		return
	}
	sp.mu.Unlock()
	if interrupted {
		h.completeDraft(t.Ref, "", "AI 起草已中断")
		return
	}
	text := sp.convLastReply(ctx, &snapshot, "")
	if msg := sp.workerAgentError(ctx, &snapshot, text); msg != "" {
		sp.markWorkerRuntimeError(w)
		h.completeDraft(t.Ref, "", "agent 出错："+clip(msg, 200))
	} else if strings.TrimSpace(text) == "" {
		h.completeDraft(t.Ref, "", "没取到 agent 生成的草稿")
	} else if h.completeDraft(t.Ref, text, "") {
		sp.clearWorkerRecovery(w)
	}
}
