package collie

import (
	"context"
	"slices"
	"time"
)

type workerSpawnHandle struct {
	w                *Worker
	cancel           context.CancelFunc
	panePublished    bool
	paneClosedByStop bool
}

func (sp *Super) registerWorkerSpawnLocked(w *Worker, cancel context.CancelFunc) {
	if sp == nil || w == nil || w.Name == "" || cancel == nil {
		return
	}
	if sp.workerSpawnCancels == nil {
		sp.workerSpawnCancels = map[string]workerSpawnHandle{}
	}
	sp.workerSpawnCancels[w.Name] = workerSpawnHandle{w: w, cancel: cancel}
}

func (sp *Super) clearWorkerSpawnLocked(w *Worker) {
	if sp == nil || w == nil || w.Name == "" {
		return
	}
	if cur, ok := sp.workerSpawnCancels[w.Name]; ok && cur.w == w {
		delete(sp.workerSpawnCancels, w.Name)
	}
}

func (sp *Super) cancelWorkerSpawnLocked(w *Worker) {
	if sp == nil || w == nil || w.Name == "" {
		return
	}
	if cur, ok := sp.workerSpawnCancels[w.Name]; ok && cur.w == w {
		cancel := cur.cancel
		cur.cancel = nil
		sp.workerSpawnCancels[w.Name] = cur
		if cancel != nil {
			cancel()
		}
	}
}

func (sp *Super) markWorkerPanePublishedLocked(w *Worker) {
	if sp == nil || w == nil || w.Name == "" {
		return
	}
	if cur, ok := sp.workerSpawnCancels[w.Name]; ok && cur.w == w {
		cur.panePublished = true
		sp.workerSpawnCancels[w.Name] = cur
	}
}

func (sp *Super) workerPanePublishedLocked(w *Worker) bool {
	if sp == nil || w == nil || w.Name == "" {
		return false
	}
	cur, ok := sp.workerSpawnCancels[w.Name]
	return ok && cur.w == w && cur.panePublished
}

func (sp *Super) markWorkerPaneClosedByStopLocked(w *Worker) {
	if sp == nil || w == nil || w.Name == "" {
		return
	}
	if cur, ok := sp.workerSpawnCancels[w.Name]; ok && cur.w == w {
		cur.paneClosedByStop = true
		cancel := cur.cancel
		cur.cancel = nil
		sp.workerSpawnCancels[w.Name] = cur
		if cancel != nil {
			cancel()
		}
	}
}

func (sp *Super) workerPaneClosedByStopLocked(w *Worker) bool {
	if sp == nil || w == nil || w.Name == "" {
		return false
	}
	cur, ok := sp.workerSpawnCancels[w.Name]
	return ok && cur.w == w && cur.paneClosedByStop
}

// workerMatchesGenerationLocked checks whether name still maps to the exact
// Worker pointer and CreatedAt generation, preventing stale async cleanup or
// lifecycle callbacks from interfering with a respawned same-name worker.
func (sp *Super) workerMatchesGenerationLocked(name string, old *Worker, createdAt time.Time) (*Worker, bool) {
	if sp == nil || sp.st == nil || name == "" || old == nil {
		return nil, false
	}
	cur := sp.st.Workers[name]
	if cur == nil || cur != old || !cur.CreatedAt.Equal(createdAt) {
		return nil, false
	}
	return cur, true
}

func (sp *Super) workerMatchesGeneration(name string, old *Worker, createdAt time.Time) bool {
	if sp == nil || name == "" || old == nil {
		return false
	}
	sp.mu.Lock()
	_, ok := sp.workerMatchesGenerationLocked(name, old, createdAt)
	sp.mu.Unlock()
	return ok
}

// filterTickLiveLocked strips live entries belonging to a previous generation
// of a same-name worker replaced while agent.list was in flight, or to workers
// whose startup recovery is still pending, marking them unconfirmed so tick
// neither transitions nor reroutes their triggers.
func (sp *Super) filterTickLiveLocked(observed map[string]*Worker, live map[string]liveAgent, unconfirmed map[string]bool) map[string]bool {
	for name, a := range live {
		if name == routerName {
			continue
		}
		cur := sp.st.Workers[name]
		if cur == nil {
			continue
		}
		obs, existed := observed[name]
		if sp.isPendingStartingRecoveryLocked(cur) ||
			(existed && obs != cur) ||
			(!existed && cur.PaneID != "" && a.Pane != cur.PaneID) {
			delete(live, name)
			if unconfirmed == nil {
				unconfirmed = map[string]bool{}
			}
			unconfirmed[name] = true
		}
	}
	for name, cur := range sp.st.Workers {
		if sp.isPendingStartingRecoveryLocked(cur) {
			if unconfirmed == nil {
				unconfirmed = map[string]bool{}
			}
			unconfirmed[name] = true
		}
	}
	return unconfirmed
}

func cloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}

func cloneDeliveryReceipt(r *deliveryReceipt) *deliveryReceipt {
	if r == nil {
		return nil
	}
	cp := *r
	cp.Received = cloneTimePtr(r.Received)
	cp.Started = cloneTimePtr(r.Started)
	cp.Submitted = cloneTimePtr(r.Submitted)
	cp.Confirmed = cloneTimePtr(r.Confirmed)
	cp.Finished = cloneTimePtr(r.Finished)
	return &cp
}

func cloneEntry(e *Entry) *Entry {
	if e == nil {
		return nil
	}
	ec := *e
	if e.Failure != nil {
		f := *e.Failure
		ec.Failure = &f
	}
	if e.Re != nil {
		re := *e.Re
		ec.Re = &re
	}
	ec.Options = slices.Clone(e.Options)
	if e.InboxReminder != nil {
		rem := *e.InboxReminder
		ec.InboxReminder = &rem
	}
	ec.Files = slices.Clone(e.Files)
	if e.Ask != nil {
		ask := *e.Ask
		ask.Choices = slices.Clone(e.Ask.Choices)
		if e.Ask.Done != nil {
			done := *e.Ask.Done
			ask.Done = &done
		}
		ec.Ask = &ask
	}
	ec.Receipt = cloneDeliveryReceipt(e.Receipt)
	return &ec
}

func cloneWorker(w *Worker) *Worker {
	if w == nil {
		return nil
	}
	wc := *w
	if w.Project != nil {
		p := *w.Project
		wc.Project = &p
	}
	if w.Alias != nil {
		a := *w.Alias
		wc.Alias = &a
	}
	if w.Run != nil {
		r := *w.Run
		wc.Run = &r
	}
	if w.Background != nil {
		bg := *w.Background
		wc.Background = &bg
	}
	return &wc
}

func cloneTrigger(t *Trigger) *Trigger {
	if t == nil {
		return nil
	}
	tc := *t
	tc.Targets = slices.Clone(t.Targets)
	if t.Deliveries != nil {
		tc.Deliveries = make(map[string]deliveryAttempt, len(t.Deliveries))
		for k, v := range t.Deliveries {
			if v.ReadBack != nil {
				rb := *v.ReadBack
				rb.Submitted = cloneTimePtr(v.ReadBack.Submitted)
				v.ReadBack = &rb
			}
			tc.Deliveries[k] = v
		}
	}
	tc.Receipt = cloneDeliveryReceipt(t.Receipt)
	if t.LarkRequest != nil {
		lr := *t.LarkRequest
		if t.LarkRequest.Doc != nil {
			doc := *t.LarkRequest.Doc
			lr.Doc = &doc
		}
		tc.LarkRequest = &lr
	}
	if t.LarkReplyRun != nil {
		run := *t.LarkReplyRun
		tc.LarkReplyRun = &run
	}
	return &tc
}

func cloneSettings(st Settings) Settings {
	st.RouterArgs = slices.Clone(st.RouterArgs)
	return st
}

func clonePolicies(ps []Policy) []Policy {
	if ps == nil {
		return nil
	}
	out := make([]Policy, len(ps))
	for i, p := range ps {
		p.Allow = slices.Clone(p.Allow)
		out[i] = p
	}
	return out
}
