package collie

import (
	"fmt"
	"time"
)

type workerTickResult struct {
	w           *Worker
	blocked     bool
	draft       string
	interrupted bool
	evidence    []deliveryEvidenceJob
}

func (w *Worker) needsSessionConfirmation() bool {
	return kinds[w.Kind] == "codex" && !w.SessionConfirmed
}

func (w *Worker) setSession(session string) {
	confirm := w.needsSessionConfirmation()
	// Older Codex workers may have saved a title guess as their first session.
	// An explicit resume has no FirstSession and keeps that distinction.
	if w.Session == "" || (confirm && w.FirstSession != "") {
		w.FirstSession = session
	}
	if confirm {
		w.SessionConfirmed = true
	}
	w.Session = session
}

func (sp *Super) tickWorkersLocked(now time.Time, paused bool, settled map[string]*Worker, live map[string]liveAgent, answered, unconfirmed, away map[string]bool) (fin []workerTickResult, dead, resumes []*Worker) {
	for _, w := range sp.st.Workers {
		if w.Stopped || w.stopping || w.launching || sp.isPendingStartingRecoveryLocked(w) {
			continue
		}
		if w.Ended {
			// herdr restored its pane (a herdr restart or update): it's back.
			if a, ok := live[w.Name]; ok && a.Status != compacting && w.Status == "gone" && w.PaneID != "" && a.Pane == w.PaneID {
				next := *w
				next.Ended, next.EndedAt, next.Status = false, time.Time{}, a.Status
				next.compacting, next.busyPhase = false, busyPhaseNone
				if a.Status == "working" {
					next.BusySince = now
				} else {
					next.BusySince = time.Time{}
					if a.Status == "blocked" && !sp.workerAskQuietLocked(&next) {
						next.busyPhase = busyPhaseHumanPaused
					}
				}
				next.clearResume()
				// A completion while the pane was gone belongs to the old turn.
				if a.CompletionSeq > 0 {
					next.CompletionSeq = a.CompletionSeq
				}
				switch {
				case a.Status == "done" || a.Status == "idle":
					if !sp.clearDraftTurnLocked(w, next) {
						continue
					}
					sp.failWorkerDocTurnLocked(w, docWorkerExited)
				case w.DraftTrigger == "" || a.Status == "working" || a.Status == "blocked":
					*w = next
				default:
					continue // wait until herdr knows whether the draft turn is still running
				}
				sp.ingestLocked("worker", w.Thread, w.Name, fmt.Sprintf("worker %s is back: herdr restored its pane (status %s).", w.Name, a.Status), "", "", w.Name)
				sp.addEntryLocked("event", w.Thread, w.Name+" 回来了（herdr 恢复了它的窗格）", w.Name, "info")
				sp.changed()
			}
			continue
		}
		a, alive := live[w.Name]
		if alive && settled[w.Name] != nil && settled[w.Name] != w {
			continue // stale live snapshot from a previous generation of this name
		}
		if !alive && (unconfirmed[w.Name] || away[w.Machine] || sp.taskWorkerOfflineLocked(w, answered)) {
			continue // its computer didn't answer: it may well be running
		}
		if !alive {
			if w.Status == "unknown" && w.PaneID == "" && now.Sub(w.CreatedAt) < workerLaunchWait {
				continue // a launch interrupted by a hub restart can still be naming its agent
			}
			if w.Status != "starting" && w.Status != "failed" && settled[w.Name] == w {
				w.markEnded(now)
				w.Status = "gone"
				w.Background = nil
				sp.clearRouterSendFailSummaryLocked(w.Name)
				sp.onWorkerEndedLocked(w, now)
				if w.ConvTrigger != "" && isDocWorker(w) {
					dead = append(dead, w)
					continue
				}
				sp.ingestLocked("worker", w.Thread, w.Name, fmt.Sprintf("worker %s exited (its herdr pane is gone).", w.Name), "", "", w.Name)
				sp.addEntryLocked("event", w.Thread, w.Name+" 已退出", w.Name, "info")
			}
			continue
		}
		// No agent in the pane for a while: it failed to start (a broken
		// install, a bad flag) or quit. Messages for it would wait forever.
		if a.stillStarting() {
			delete(sp.noAgent, w.Name)
			continue
		}
		if a.Kind == "" {
			if settled[w.Name] != w {
				continue
			}
			since, seen := sp.noAgent[w.Name]
			if !seen {
				sp.noAgent[w.Name], since = now, now
			}
			if now.Sub(since) > 30*time.Second && now.Sub(w.CreatedAt) > 45*time.Second {
				delete(sp.noAgent, w.Name)
				w.markEnded(now)
				w.Status, w.PaneID = "failed", a.Pane
				w.Background = nil
				sp.onWorkerEndedLocked(w, now)
				var unsent []*Trigger
				for _, t := range sp.st.Triggers {
					if t.Status == "queued" && len(t.Deliveries) == 0 && len(t.Targets) == 1 && t.Targets[0] == w.Name {
						if t.Receipt != nil {
							unsent = append(unsent, t)
						} else {
							t.Status = "ignored"
						}
					}
				}
				sp.unavailableReceiptsLocked(unsent, "会话启动失败", a.Pane)
				dead = append(dead, w)
				sp.changed()
			}
			continue
		}
		delete(sp.noAgent, w.Name)
		if a.Status == compacting {
			wasCompacting := w.compacting
			changed := !wasCompacting
			w.compacting = true
			if !wasCompacting {
				humanPaused := w.busyPhase == busyPhaseHumanPaused || (w.Status == "blocked" && !sp.workerAskQuietLocked(w))
				ongoingRound := !humanPaused && (w.busyPhase == busyPhaseQuietResume || w.Status == "working" || w.Status == "starting" || (w.Status == "blocked" && sp.workerAskQuietLocked(w)))
				if humanPaused || (w.BusySince.IsZero() && !ongoingRound) {
					w.BusySince = now
					changed = true
				}
				if !(w.busyPhase == busyPhaseQuietResume && now.Sub(sp.lastAnswer[a.Pane]) < dialogRedraw) {
					w.busyPhase = busyPhaseNone
				}
			}
			if changed {
				sp.changed()
			}
			continue
		}
		if sp.workerCompactBlocksTickLocked(w, a.Pane, now) {
			continue
		}
		wasCompacting := w.compacting
		if wasCompacting {
			w.compacting = false
			sp.changed()
		}
		if a.Session != "" && (a.Session != w.Session || w.needsSessionConfirmation()) {
			w.setSession(a.Session)
			sp.dirty = true
		}
		prev, prevComp := w.Status, w.CompletionSeq
		if a.CompletionSeq > 0 && a.CompletionSeq != w.CompletionSeq {
			w.CompletionSeq = a.CompletionSeq
			sp.dirty = true
		}
		if a.Status == "blocked" {
			if now.Sub(sp.lastAnswer[a.Pane]) < dialogRedraw {
				continue // give a just-answered dialog a moment to redraw
			}
			// Start may already have recorded "blocked". The next dialog can
			// also replace this one without changing herdr's status.
			fin = append(fin, workerTickResult{w: w, blocked: true})
			if wasCompacting && prev == "blocked" && !sp.workerAskQuietLocked(w) {
				w.BusySince = time.Time{}
				w.busyPhase = busyPhaseHumanPaused
			}
		}
		if a.Status != "blocked" || w.PaneID != a.Pane {
			w.dialogReadFailures = 0
			w.dialogGoneChecks = 0
		}
		if a.Status == "working" {
			w.workingSeenAt = now
		}
		if a.Status != prev || w.PaneID != a.Pane {
			wasHumanBlocked := prev == "blocked" && (w.busyPhase == busyPhaseHumanPaused || !sp.workerAskQuietLocked(w))
			if prev == "blocked" || a.Status != "blocked" {
				sp.settleAskLocked(w.PaneID, "", "") // answered in its terminal, or it moved on
			}
			w.Status = a.Status
			w.PaneID = a.Pane
			sp.touchWorkerActivityLocked(w.Name, now)
			sp.changed()
			switch a.Status {
			case "blocked":
				w.Background = nil
				if !sp.workerAskQuietLocked(w) {
					w.BusySince = time.Time{}
					w.busyPhase = busyPhaseHumanPaused
				} else {
					w.busyPhase = busyPhaseNone
				}
			case "working":
				w.Background = nil
				if wasCompacting {
					if w.BusySince.IsZero() && w.busyPhase == busyPhaseHumanPaused {
						w.BusySince = now
					}
				} else if wasHumanBlocked || w.busyPhase == busyPhaseHumanPaused {
					w.BusySince = now
				} else {
					keepLegacy := prev == "starting" || w.busyPhase == busyPhaseQuietResume || prev == "blocked"
					if w.BusySince.IsZero() && !keepLegacy {
						w.BusySince = now
					}
				}
				w.busyPhase = busyPhaseNone
				w.TurnAt = now
				if w.RetryBrief == "" {
					w.ResumeAt, w.ResumeProbe = time.Time{}, "" // it got going again
				}
				w.RuntimeError = false
			default:
				if !(a.Status == "idle" && w.busyPhase == busyPhaseQuietResume && now.Sub(sp.lastAnswer[a.Pane]) < dialogRedraw) {
					w.BusySince = time.Time{}
					w.busyPhase = busyPhaseNone
				}
			}
		} else if a.Status != "blocked" {
			if last := sp.lastAskLocked(w.PaneID); last != nil && last.Ask.Done == nil {
				sp.settleAskLocked(w.PaneID, "", "")
			}
		}
		if a.Status == "done" || a.Status == "idle" {
			if (!w.BusySince.IsZero() || w.busyPhase != busyPhaseNone) && !(a.Status == "idle" && w.busyPhase == busyPhaseQuietResume && now.Sub(sp.lastAnswer[a.Pane]) < dialogRedraw) {
				w.BusySince = time.Time{}
				w.busyPhase = busyPhaseNone
				sp.changed()
			}
			draft := w.DraftTrigger
			docTurn := w.ConvTrigger != "" && isDocWorker(w)
			completed := prev == "working" || (a.Status == "done" && prev != "blocked" &&
				(prev != "done" || (prevComp > 0 && a.CompletionSeq > prevComp)))
			interrupted := prev == "blocked" && a.CompletionSeq <= prevComp
			// Fast turns can reach idle between ticks. The completion sequence
			// still advances when herdr observed them.
			agy := externalKinds[a.Kind] == "agy"
			fastTurn := prevComp > 0 || !w.TurnAt.IsZero() || (w.Resumed > 0 && w.ResumeAt.IsZero())
			if (docTurn || ((agy || fastTurn) && prev != "blocked")) && a.CompletionSeq > prevComp {
				completed = true
			}
			if completed {
				if jobs := sp.deliveryEvidenceJobsLocked(w); len(jobs) > 0 {
					fin = append(fin, workerTickResult{evidence: jobs})
				}
			}
			switch {
			case draft != "" && (completed || prev == "blocked" || a.CompletionSeq > prevComp):
				if !sp.clearDraftTurnLocked(w, *w) {
					w.Status, w.CompletionSeq = prev, prevComp
					continue
				}
				fin = append(fin, workerTickResult{w: w, draft: draft, interrupted: interrupted})
			case docTurn && interrupted:
				sp.failWorkerDocTurnLocked(w, "专属助手处理已中断，请在 Collie 查看会话")
			case draft == "" && w.Background != nil:
				if prevComp > 0 && a.CompletionSeq > prevComp {
					w.Background = newWorkerBackgroundWait(w, now)
				}
				fin = append(fin, workerTickResult{w: w})
			case draft == "" && completed && w.RetryBrief == "" && !(agy && w.RuntimeError) && (docTurn || now.Sub(w.ReportAt) > workerReportGrace):
				if w.Conv == "" || sp.s.ext == nil {
					// herdr can report completion before the agent paints its footer.
					w.Background = newWorkerBackgroundWait(w, now)
					sp.dirty = true
				} else {
					fin = append(fin, workerTickResult{w: w})
				}
			}
		}
		if !paused && sp.resumeDueLocked(w, a.Status, now) {
			w.resumeSending = true
			resumes = append(resumes, w)
		}
	}
	return fin, dead, resumes
}

const workerStopTrustWindow = 2 * time.Minute

func newWorkerBackgroundWait(w *Worker, now time.Time) *workerBackgroundWait {
	var stopAt time.Time
	if !w.workingSeenAt.IsZero() && !now.Before(w.workingSeenAt) && now.Sub(w.workingSeenAt) <= workerStopTrustWindow {
		stopAt = now
	}
	w.workingSeenAt = time.Time{}
	return &workerBackgroundWait{Since: now, StopAt: stopAt, clearAt: now}
}
