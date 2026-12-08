package collie

import (
	"context"
	"strings"
	"time"
)

// Post-report graceful stop drain. When a worker has just called
// `collie report`, its agent CLI still needs a short window to finish
// streaming its closing reply. Sending Esc immediately truncates that reply
// mid-sentence; the drain polls the pane until it settles or a bounded wait
// expires. --force skips the wait while keeping every other stop guard.

type stopDrainTimings struct {
	freshWindow time.Duration
	maxWait     time.Duration
	poll        time.Duration
	idleSettle  time.Duration
}

var defaultStopDrainTimings = stopDrainTimings{
	freshWindow: 90 * time.Second,
	maxWait:     30 * time.Second,
	poll:        350 * time.Millisecond,
	idleSettle:  1500 * time.Millisecond,
}

// hasTriggerForWorkerAfterLocked reports whether a live (non-ignored)
// trigger targeting workerName was enqueued after after: such a trigger means
// the worker has already been given its next task, so the last report closed
// no turn and no drain is owed.
func hasTriggerForWorkerAfterLocked(triggers []*Trigger, workerName string, after time.Time) bool {
	if workerName == "" || after.IsZero() {
		return false
	}
	for _, t := range triggers {
		if t == nil || !t.At.After(after) || t.Status == "ignored" {
			continue
		}
		for _, target := range t.Targets {
			if target == workerName {
				return true
			}
		}
	}
	return false
}

// probePaneStopState queries the pane's live status so the drain can tell a
// still-streaming final turn apart from an idle/done pane or a vanished one.
func (s *Server) probePaneStopState(ctx context.Context, paneID string) (alive, working, blocked, known bool) {
	if s == nil || s.herdr == nil || paneID == "" {
		return false, false, false, false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	panes, err := s.herdr.panesOnMachine(probeCtx, machineOf(paneID))
	if err == nil {
		for _, p := range panes {
			if p.ID != paneID {
				continue
			}
			st := strings.ToLower(strings.TrimSpace(p.AgentStatus))
			if deref(p.Agent) == "" && !isActiveAgentStatus(st) {
				return false, false, false, true
			}
			if st == "working" {
				return true, true, false, true
			}
			if st == "blocked" {
				return true, false, true, true
			}
			if rr, rerr := s.herdr.Read(probeCtx, paneID, "detection", "text", 0); rerr == nil {
				if screenAsks(rr.Text) {
					return true, false, true, true
				}
				if screenLooksActivelyWorking(rr.Text) {
					return true, true, false, true
				}
			} else if notFound(rerr) {
				return false, false, false, true
			}
			return true, false, false, true
		}
		return false, false, false, true
	}
	if rr, rerr := s.herdr.Read(probeCtx, paneID, "detection", "text", 0); rerr == nil {
		if screenAsks(rr.Text) {
			return true, false, true, true
		}
		if screenLooksActivelyWorking(rr.Text) {
			return true, true, false, true
		}
		return true, false, false, true
	} else if notFound(rerr) {
		return false, false, false, true
	}
	return false, false, false, false
}

// shouldDrainWorkerLocked decides whether a stop request owes the worker the
// post-report drain window.
func (sp *Super) shouldDrainWorkerLocked(w *Worker, force bool, now time.Time, cfg stopDrainTimings) bool {
	if force || w == nil || w.PaneID == "" || w.Stopped || w.Ended {
		return false
	}
	if w.Status == "failed" || w.Status == "gone" {
		return false
	}
	if w.ReportAt.IsZero() || now.Sub(w.ReportAt) > cfg.freshWindow || now.Sub(w.ReportAt) < -5*time.Second {
		return false
	}
	return !hasTriggerForWorkerAfterLocked(sp.st.Triggers, w.Name, w.ReportAt)
}

// waitForPostReportDrain gives a worker that just reported time to finish its
// closing turn. It returns true when the guarded stop still needs to interrupt
// the pane (timeout, blocked dialog, canceled context) and false once the turn
// settled cleanly or the pane vanished.
func (s *Server) waitForPostReportDrain(ctx context.Context, paneID string, cfg stopDrainTimings) bool {
	if s == nil || s.herdr == nil || paneID == "" || cfg.maxWait <= 0 {
		return true
	}
	deadline := time.Now().Add(cfg.maxWait)
	var idleSince time.Time
	for {
		if ctx.Err() != nil {
			return true
		}
		alive, working, blocked, known := s.probePaneStopState(ctx, paneID)
		if known && !alive {
			return false
		}
		if blocked {
			return true
		}
		if known && !working {
			if idleSince.IsZero() {
				idleSince = time.Now()
			} else if time.Since(idleSince) >= cfg.idleSettle {
				return false
			}
		} else {
			idleSince = time.Time{}
			if !known {
				return true
			}
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			return true
		}
		wait := cfg.poll
		if rem < wait {
			wait = rem
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return true
		case <-timer.C:
		}
	}
}
