package collie

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

// paneTail includes the diagnostic above a CLI's usage text.
func (sp *Super) paneTail(ctx context.Context, pane string) string {
	res, err := sp.s.herdr.Read(ctx, pane, "recent_unwrapped", "text", 80)
	if err != nil {
		return ""
	}
	return strings.TrimRight(res.Text, "\n")
}

// closeWorkspace closes a herdr workspace, logging a failure.
func (sp *Super) closeWorkspace(ctx context.Context, ws string) bool {
	if err := sp.s.herdr.closeWorkspace(ctx, ws); err != nil {
		log.Printf("close workspace %s: %v", ws, err)
		return false
	}
	return true
}

func (h *Herdr) closeWorkspace(ctx context.Context, ws string) error {
	err := h.Call(ctx, "workspace.close", map[string]any{"workspace_id": ws}, nil)
	var he *HerdrError
	if errors.As(err, &he) && he.Code == "workspace_not_found" {
		return nil
	}
	return err
}

func (sp *Super) retireBotAgentLocked(w *Worker) {
	w.BotAgentRetiring = w.WorkspaceID != "" || w.PaneID != ""
	if !w.BotAgentRetiring {
		w.markEnded(time.Now())
		w.Status = "gone"
	}
	if th := sp.st.Threads[w.Thread]; th != nil {
		th.Subscribers = remove(th.Subscribers, w.Name)
	}
	sp.changed()
}

// Retired workers accept no more requests. An in-flight turn keeps its pane
// until the reply has been collected. A disconnected node retries on reconnect.
func (sp *Super) finishBotAgentRetirements(ctx context.Context, answered map[string]bool) {
	sp.mu.Lock()
	var pending []*Worker
	for _, w := range sp.st.Workers {
		if w.BotAgentRetiring && answered[w.Machine] {
			pending = append(pending, w)
		}
	}
	sp.mu.Unlock()
	for _, w := range pending {
		sp.mu.Lock()
		createdAt := w.CreatedAt
		if _, ok := sp.workerMatchesGenerationLocked(w.Name, w, createdAt); !ok || !w.BotAgentRetiring || w.stopping || (!w.Ended &&
			(w.ConvTrigger != "" || w.DraftTrigger != "" || (w.Status != "idle" && w.Status != "done" && w.Status != "blocked"))) {
			sp.mu.Unlock()
			continue
		}
		w.stopping = true
		snapshot := *w
		sp.mu.Unlock()

		// Keep the last screen before the guarded stop closes the pane; a
		// failed capture never blocks the retirement.
		tailText, tailLines, tailErr := sp.s.captureTerminalTail(ctx, snapshot.PaneID)
		if tailErr != nil {
			log.Printf("retire worker %s: capture terminal tail: %v", w.Name, tailErr)
			tailText, tailLines = "", 0
		}
		session, err := sp.s.stopWorkerSessionGuarded(ctx, snapshot, func() bool {
			return sp.workerMatchesGeneration(snapshot.Name, w, createdAt)
		})
		sp.mu.Lock()
		w.stopping = false
		if err != nil {
			log.Printf("retire worker %s: %v", w.Name, err)
		} else if _, ok := sp.workerMatchesGenerationLocked(snapshot.Name, w, createdAt); ok && w.WorkspaceID == snapshot.WorkspaceID && w.PaneID == snapshot.PaneID {
			if w.Session == "" && session != "" {
				w.setSession(session)
			}
			if tailText != "" {
				if key, ok := terminalTailKey(w.Machine, w.Kind, w.Session); ok {
					if saveErr := sp.s.saveTerminalTail(key, tailText, terminalTailReasonStopped, tailLines, sp.now()); saveErr != nil {
						log.Printf("retire worker %s: save terminal tail: %v", w.Name, saveErr)
					}
				}
			}
			w.WorkspaceID, w.PaneID = "", ""
			w.markEnded(time.Now())
			w.Status, w.BotAgentRetiring = "gone", false
			sp.changed()
		}
		sp.mu.Unlock()
	}
}

// workerDead records a vanished agent while its original terminal is still available.
func (sp *Super) workerDead(ctx context.Context, w *Worker) {
	sp.mu.Lock()
	name, pane, createdAt := w.Name, w.PaneID, w.CreatedAt
	sp.mu.Unlock()
	tail := sp.paneTail(ctx, pane)
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if _, ok := sp.workerMatchesGenerationLocked(name, w, createdAt); !ok || w.Stopped || w.stopping {
		return
	}
	sp.failWorkerDocTurnLocked(w, docWorkerExited)
	if w.CompletionSeq > 0 || !w.ReportAt.IsZero() {
		t := sp.ingestWorkerEventLocked(w.Thread, w.Name, fmt.Sprintf(
			"worker %s: %s is no longer running in its pane. Inspect the terminal before resuming. Last lines:\n%s",
			w.Name, w.Kind, tail), w.Name+" 的 CLI 已退出，请查看原终端。", "error")
		if t != nil {
			for _, e := range sp.st.Entries {
				if e != nil && e.ID == t.Entry {
					e.PaneID = w.PaneID
					break
				}
			}
		}
		return
	}
	msg := sp.recordLaunchFailureLocked(w, classifyLaunch(fmt.Errorf("%s is no longer running in its pane", w.Kind), w.PaneID, tail), true)
	sp.ingestLocked("worker", w.Thread, w.Name, msg, "", "", w.Name)
}

func (sp *Super) workerSettled(ctx context.Context, w *Worker, blocked bool) {
	if blocked {
		sp.workerDialog(ctx, w)
		return
	}
	if sp.workerWaiting(ctx, w) {
		return
	}
	sp.mu.Lock()
	snapshot := *w
	if snapshot.Ended {
		sp.mu.Unlock()
		return
	}
	if snapshot.Conv != "" && sp.s.ext != nil {
		trigger := snapshot.ConvTrigger
		var request *Trigger
		var err error
		if trigger != "" {
			request, err = sp.deliveryTriggerLocked(trigger)
		}
		if w.Background != nil {
			// workerWaiting let this completion through: the background wait
			// is over, so drop it before the turn settles and persists.
			w.Background = nil
			sp.changed()
		}
		sp.mu.Unlock()
		keepTrigger := false
		if trigger != "" {
			defer func() {
				if !keepTrigger {
					sp.clearConvTrigger(w, trigger)
				}
			}()
		}
		if err != nil {
			sp.notifyConvError(w, fmt.Sprintf("无法读取专属助手 %s 的回复请求：%v", w.Name, err))
			return
		}
		ext, _, _ := channelOf(snapshot.Thread)
		if trigger == "" && isLarkExtension(ext) {
			return
		}
		// An extension conversation's agent: its turn's last message is the
		// answer, sent back to that chat, not a report for the Router.
		// Only its own words go out: never the screen, and never Collie's
		// internal errors (which stay in Collie for the human).
		replyTrigger := ""
		if request != nil && request.LarkRequest != nil {
			replyTrigger = request.ID
		}
		text := sp.convLastReply(ctx, &snapshot, replyTrigger)
		label := sp.s.ext.convLabel(snapshot.Conv)
		if msg := sp.workerAgentError(ctx, &snapshot, text); msg != "" {
			if classifyStop(msg).retryable() {
				sp.mu.Lock()
				_, generation := sp.workerMatchesGenerationLocked(snapshot.Name, w, snapshot.CreatedAt)
				current := generation && !w.Ended && !w.Stopped && !w.stopping &&
					w.PaneID == snapshot.PaneID && w.Session == snapshot.Session && w.Status == snapshot.Status &&
					w.CompletionSeq == snapshot.CompletionSeq && w.Background == snapshot.Background &&
					w.ConvTrigger == trigger && w.Resumed == snapshot.Resumed && w.ResumeAt.Equal(snapshot.ResumeAt)
				if !current {
					keepTrigger = true // a newer observation owns the live turn
					sp.mu.Unlock()
					return
				}
				if !w.ResumeAt.IsZero() {
					keepTrigger = true // this diagnostic already has a retry plan
					sp.mu.Unlock()
					return
				}
				w.planStop(msg, sp.now())
				if !w.ResumeAt.IsZero() {
					keepTrigger = true
					sp.changed()
					sp.mu.Unlock()
					return
				}
				sp.mu.Unlock()
			}
			sp.s.ext.failDocTurn(request, "专属助手运行失败，请在 Collie 查看会话")
			sp.markWorkerRuntimeError(w)
			sp.notifyConvError(w, fmt.Sprintf("专属助手 %s（%s）出错，未发回外部会话：%s", w.Name, label, clip(msg, 200)))
			return
		}
		if text == "" {
			sp.s.ext.failDocTurn(request, "未能核对本轮助手答复，请在 Collie 查看会话")
			sp.notifyConvError(w, fmt.Sprintf("没取到专属助手 %s（%s）的回答（找不到会话记录），未发回外部会话。请在 Collie 里查看 %s。", w.Name, label, w.Name))
			return
		}
		sp.mu.Lock()
		// Re-check the live generation after the transcript IO: when this
		// worker is registered, any pane/session/status/seq movement means a
		// newer turn owns the pane and this transcript read would answer the
		// wrong request. An unregistered worker (transient harness call) keeps
		// the branch's historical trust-the-caller behavior.
		cur := sp.st.Workers[snapshot.Name]
		staleness := cur != nil && (cur != w || !cur.CreatedAt.Equal(snapshot.CreatedAt) || cur.Ended ||
			cur.PaneID != snapshot.PaneID || cur.Session != snapshot.Session ||
			cur.Status != snapshot.Status || cur.CompletionSeq != snapshot.CompletionSeq)
		sp.mu.Unlock()
		if staleness {
			// A newer turn already owns the pane: publishing this transcript
			// read would answer the wrong request. The new turn settles itself.
			return
		}
		if out, err := sp.s.ext.sendOutMessage(snapshot.Thread, text, extproto.KindAnswer, runInfo{}, trigger, nil, func() runInfo {
			return sp.workerRunInfo(ctx, &snapshot)
		}); err != nil {
			log.Printf("worker %s: send the answer back: %v", w.Name, err)
			if out == nil {
				sp.s.ext.failDocTurn(request, "答复未加入发送队列，请在 Collie 查看会话")
			}
			if !errors.Is(err, errLarkCredential) {
				sp.notifyConvError(w, fmt.Sprintf("专属助手 %s 的回答未加入发送队列，请在 Collie 中查看原会话。", w.Name))
			}
		} else {
			sp.clearWorkerRecovery(w)
		}
		return
	}
	sp.mu.Unlock()
	reply := sp.lastAssistantForSettlement(ctx, &snapshot, snapshot.ReportAt)
	summary := reply.text
	stop, errorScreen, hasErrorScreen := sp.workerAgentErrorAndScreen(ctx, &snapshot, summary)
	var screenEvidence screenReportEvidence
	if hasErrorScreen && !snapshot.ReportAt.IsZero() {
		screenEvidence.sawReport, screenEvidence.toolAfter, _ = inspectScreenPostReportTools(errorScreen)
	}
	var run *runInfo
	if snapshot.LarkRequestTrigger != "" {
		info := sp.workerRunInfo(ctx, &snapshot)
		run = &info
	}
	sp.mu.Lock()
	var stopActivity *ActivityLogInput
	defer func() {
		sp.mu.Unlock()
		sp.recordWorkerStopActivity(stopActivity)
	}()
	if _, ok := sp.workerMatchesGenerationLocked(snapshot.Name, w, snapshot.CreatedAt); !ok || w.Ended || w.PaneID != snapshot.PaneID ||
		w.Session != snapshot.Session || w.Status != snapshot.Status ||
		w.CompletionSeq != snapshot.CompletionSeq || w.Background != snapshot.Background {
		return
	}
	defer delete(sp.workerReportState, w.Name)
	var occurredAt time.Time
	if w.Background != nil {
		occurredAt = w.Background.StopAt
		// Save the cleared wait and wake browser views even when a closing
		// report suppresses the completion event.
		w.Background = nil
		sp.changed()
	}
	if stop != "" {
		// Its agent stopped it (out of quota, logged out, the API down):
		// the turn ended, the work did not.
		stopActivity = sp.workerStoppedAtLocked(w, stop, summary, occurredAt, time.Now())
		return
	}
	if sp.shouldSuppressSettledByReportLocked(w, snapshot.ReportAt, reply, screenEvidence) {
		return
	}
	t, th := sp.prepareTriggerLocked("worker", w.Thread, w.Name,
		fmt.Sprintf("worker %s finished a turn.%s Last message:\n%s", w.Name, resumedNote(w.Resumed), summary), "", "", w.Name)
	t.LarkRequestTrigger, t.LarkReplyRun = snapshot.LarkRequestTrigger, run
	sp.publishTriggerLocked(t, th)
	w.clearResume()
	sp.addEntryLocked("event", w.Thread, w.Name+" 完成了一轮", w.Name, "done")
}

const docWorkerExited = "专属助手已退出，请在 Collie 查看会话"

func (sp *Super) failWorkerConvTurnLocked(w *Worker, reason string) {
	if w.ConvTrigger == "" {
		return
	}
	if isDocWorker(w) {
		request, err := sp.deliveryTriggerLocked(w.ConvTrigger)
		if err != nil {
			log.Printf("worker %s: read interrupted document turn: %v", w.Name, err)
		} else if sp.s.ext != nil {
			sp.s.ext.failDocTurn(request, reason)
		}
	}
	w.ConvTrigger = ""
	w.ConvStartedAt, w.ConvProgressAt = time.Time{}, time.Time{}
	sp.changed()
}

func (sp *Super) failWorkerDocTurnLocked(w *Worker, reason string) {
	if isDocWorker(w) {
		sp.failWorkerConvTurnLocked(w, reason)
	}
}

func isDocWorker(w *Worker) bool {
	return w.Conv != "" && strings.HasPrefix(w.Thread, larkSource+":doc:")
}

const workerDialogReadAttempts = 3

// workerDialog runs for each blocked observation. The live menu, not the
// herdr status edge, tells us whether there is a new decision to handle.
func (sp *Super) workerDialog(ctx context.Context, w *Worker) {
	sp.mu.Lock()
	pane, dir, kind := w.PaneID, w.Cwd, w.Kind
	sp.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var dialog *Approval
	var sig, summary string
	var idleBelow bool
	var leftStatus string
	var leftDialog bool
	screen, err := sp.s.herdr.ReadAsk(ctx, pane)
	if err == nil {
		a, visible := visibleApproval(screen)
		summary, idleBelow = clip(a.Screen, 1200), a.idleBelow
		if visible {
			dialog, sig = &a, askSig(a)
		} else {
			leftStatus, leftDialog = screenLeftDialog(kind, screen)
		}
	}
	if dialog != nil && sp.handleWorkerAutoApprove(ctx, w, pane, *dialog, sig) {
		return
	}

	sp.mu.Lock()
	if !sp.workerDialogCurrentLocked(w, pane) {
		sp.mu.Unlock()
		return
	}
	if err == nil {
		w.dialogReadFailures = 0
		if dialog != nil || !leftDialog {
			w.dialogGoneChecks = 0
		}
	} else if w.dialogReadFailures < workerDialogReadAttempts {
		w.dialogReadFailures++
		if w.dialogReadFailures < workerDialogReadAttempts {
			sp.mu.Unlock()
			return // the next blocked tick can read the menu again
		}
		log.Printf("worker %s: reading blocked pane %s after %d attempts: %v", w.Name, pane, workerDialogReadAttempts, err)
	}
	if err == nil && dialog == nil && leftDialog {
		w.dialogGoneChecks++
		if w.dialogGoneChecks >= blockedClearSamples {
			w.dialogGoneChecks = 0
			settled := false
			if last := sp.lastAskLocked(pane); last != nil && last.Ask.Done == nil {
				sp.settleAskLocked(pane, "", "")
				settled = true
			}
			if w.Status == "blocked" {
				now := sp.now()
				w.Status = leftStatus
				if leftStatus == "working" {
					w.BusySince = now
					w.TurnAt = now
					w.workingSeenAt = now
				} else {
					w.BusySince = time.Time{}
				}
				w.busyPhase = busyPhaseNone
				sp.touchWorkerActivityLocked(w.Name, now)
				sp.changed()
			} else if settled {
				sp.changed()
			}
		}
		sp.mu.Unlock()
		return
	}
	if last := sp.lastAskLocked(pane); last != nil && last.Ask.Done == nil {
		if sig == "" || last.Ask.Sig == sig {
			if !idleBelow {
				sp.surfaceWorkerAskLocked(w, last, time.Now())
			}
			sp.mu.Unlock()
			return // same decision, or the next frame is still drawing
		}
		sp.settleAskLocked(pane, "", "")
	}
	auto := sp.workerBypassesLocked(w) && !sp.st.Settings.Paused
	autoApprove := sp.st.Settings.AutoApproveCommand
	sp.mu.Unlock()
	routine := auto && routineWorkerDialog(dialog)
	if auto && dialog != nil && !autoApprove {
		if sp.answerTrust(ctx, pane, dir, *dialog) {
			return
		}
		if cands := trustDialogDirs(*dialog); routine && len(cands) > 0 {
			_, routine = sp.s.matchTrustDialogDir(ctx, machineOf(pane), dir, cands)
		}
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if !sp.workerDialogCurrentLocked(w, pane) {
		return
	}
	var grace time.Duration
	if routine && sp.workerCanDeferAskLocked(w) {
		grace = bypassDialogGrace
	}
	last := sp.lastAskLocked(pane)
	entry := sp.addAskLocked(w, dialog, grace)
	if !entry.quietAsk() {
		changed := !w.BusySince.IsZero()
		w.BusySince = time.Time{}
		w.busyPhase = busyPhaseHumanPaused
		if changed {
			sp.changed()
		}
	}
	decision := entry.ID
	if last == entry {
		sp.surfaceWorkerAskLocked(w, entry, time.Now())
		return // a redraw reopened the existing decision
	}
	if sp.larkBotDMWorkerLocked(w) {
		if sp.s.ext != nil && w.ConvTrigger != "" {
			go func(thread, trigger string) {
				if err := sp.s.ext.queueLarkDecision(thread, trigger, decision); err != nil {
					log.Printf("lark-bot: queue decision %s: %v", decision, err)
				}
			}(w.Thread, w.ConvTrigger)
		}
		return
	}
	bin := shellQuote(sp.promptBin(sp.routerOnLocked()))
	audience := "the human also sees it as a card in chat"
	if entry.quietAsk() {
		audience = fmt.Sprintf("you have %ds to handle this quietly before it is shown to the human", int(bypassDialogGrace.Seconds()))
	}
	sp.ingestLocked("worker", w.Thread, w.Name,
		fmt.Sprintf("worker %s is BLOCKED on a dialog in its terminal (decision entry %s; %s). Screen:\n%s%s\nIf the answer follows from what the human asked, or is routine, answer it yourself: `%s answer %s <choice>`. Leave it to the human only when it is theirs to decide (see ROUTER.md).", w.Name, decision, audience, summary, choicesText(dialog), bin, w.Name), "", "", w.Name)
}

func (sp *Super) workerDialogCurrentLocked(w *Worker, pane string) bool {
	return sp.st.Workers[w.Name] == w && !w.Ended && w.PaneID == pane && w.Status == "blocked" &&
		!sp.answering[pane] && time.Since(sp.lastAnswer[pane]) >= dialogRedraw
}

func (sp *Super) clearConvTrigger(w *Worker, trigger string) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st.Workers[w.Name] != w || w.ConvTrigger != trigger {
		return
	}
	w.ConvTrigger = ""
	w.ConvStartedAt, w.ConvProgressAt = time.Time{}, time.Time{}
	sp.changed()
	if err := sp.flushLocked(); err != nil {
		log.Printf("worker %s: save completed conversation turn: %v", w.Name, err)
	}
}

const (
	backgroundFooterGrace = 5 * time.Second // the input hint can cover the footer after a turn
	backgroundStall       = 20 * time.Minute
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
		return true // the next tick can still check this completion
	}
	footer := backgroundFooter(r.Text)
	now := time.Now()
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if _, ok := sp.workerMatchesGenerationLocked(name, w, createdAt); !ok || w.Ended || w.Background == nil {
		return true
	}
	m := *w.Background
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
			log.Printf("worker %s: %s", w.Name, msg)
			sp.addEntryLocked("event", mainThread, msg, w.Name, "error")
		} else {
			sp.ingestLocked("worker", w.Thread, w.Name, msg, "", "", w.Name)
		}
	}
	if m != *w.Background {
		w.Background = &m
		sp.dirty = true
	}
	return true
}

// workerAgentError reads the bottom of a worker's terminal after a turn:
// what its agent printed when it gave up, or "". A line that is also in its
// last message is the work talking about such things, not the agent.
func (sp *Super) workerAgentError(ctx context.Context, w *Worker, summary string) string {
	msg, _, _ := sp.workerAgentErrorAndScreen(ctx, w, summary)
	return msg
}

func (sp *Super) workerAgentErrorAndScreen(ctx context.Context, w *Worker, summary string) (string, string, bool) {
	if w.PaneID == "" {
		return "", "", false
	}
	rr, err := sp.s.herdr.Read(ctx, w.PaneID, "recent_unwrapped", "text", 40)
	if err != nil {
		return "", "", false
	}
	return agentStopLine(rr.Text, summary), rr.Text, true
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
		return
	}
	if !interrupted && sp.workerWaiting(ctx, w) {
		return // background work still running; the draft stays attached
	}
	sp.mu.Lock()
	if sp.st.Workers[w.Name] != w {
		sp.mu.Unlock()
		return
	}
	next := *w
	next.DraftTrigger = ""
	// Keep the wait when a conversation turn is still attached: its own
	// settlement path clears it once the footer grace expires.
	if next.ConvTrigger != "" {
		next.Background = w.Background
	} else {
		next.Background = nil
	}
	if w.DraftTrigger != "" {
		if err := sp.saveDeliveryStateLocked(nil, nil, &next); err != nil {
			log.Printf("worker %s: clear draft turn: %v", w.Name, err)
			sp.mu.Unlock()
			return
		}
	}
	*w = next
	sp.changed()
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
