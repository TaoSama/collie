package collie

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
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
	err := sp.s.herdr.Call(ctx, "workspace.close", map[string]any{"workspace_id": ws}, nil)
	var he *HerdrError
	if err == nil || (errors.As(err, &he) && he.Code == "workspace_not_found") {
		return true
	}
	log.Printf("close workspace %s: %v", ws, err)
	return false
}

func (sp *Super) retireBotAgentLocked(w *Worker) {
	w.BotAgentRetiring = w.WorkspaceID != ""
	if !w.BotAgentRetiring {
		w.Ended, w.Status = true, "gone"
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
	var pending []Worker
	for _, w := range sp.st.Workers {
		if w.BotAgentRetiring && answered[w.Machine] && (w.Ended ||
			w.ConvTrigger == "" && w.DraftTrigger == "" && (w.Status == "idle" || w.Status == "done" || w.Status == "blocked")) {
			pending = append(pending, *w)
		}
	}
	sp.mu.Unlock()
	for _, w := range pending {
		if sp.closeWorkspace(ctx, w.WorkspaceID) {
			sp.mu.Lock()
			current := sp.st.Workers[w.Name]
			if current != nil && current.BotAgentRetiring && current.WorkspaceID == w.WorkspaceID {
				current.WorkspaceID, current.PaneID = "", ""
				current.Ended, current.Status, current.BotAgentRetiring = true, "gone", false
				sp.changed()
			}
			sp.mu.Unlock()
		}
	}
}

// workerDead records a vanished agent while its original terminal is still available.
func (sp *Super) workerDead(ctx context.Context, w *Worker) {
	sp.mu.Lock()
	pane := w.PaneID
	sp.mu.Unlock()
	tail := sp.paneTail(ctx, pane)
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if w.Stopped {
		return
	}
	if w.CompletionSeq > 0 || !w.ReportAt.IsZero() {
		sp.ingestLocked("worker", w.Thread, w.Name, fmt.Sprintf(
			"worker %s: %s is no longer running in its pane. Inspect the terminal before resuming. Last lines:\n%s",
			w.Name, w.Kind, tail), "", "", w.Name)
		sp.appendEntryLocked(&Entry{ID: sp.st.nextID("e"), Role: "event", Thread: w.Thread, At: time.Now(),
			Text: w.Name + " 的 CLI 已退出，请查看原终端。", Ref: w.Name, Tone: "error", PaneID: w.PaneID})
		return
	}
	msg := sp.recordLaunchFailureLocked(w, classifyLaunch(fmt.Errorf("%s is no longer running in its pane", w.Kind), tail), true)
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
		sp.mu.Unlock()
		if err != nil {
			sp.notifyConvError(w, fmt.Sprintf("无法读取专属助手 %s 的回复请求：%v", w.Name, err))
			return
		}
		ext, _, _ := channelOf(w.Thread)
		if trigger == "" && isLarkExtension(ext) {
			return
		}
		if trigger != "" {
			defer sp.clearConvTrigger(w, trigger)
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
		label := sp.s.ext.convLabel(w.Conv)
		if msg := sp.workerAgentError(ctx, &snapshot, text); msg != "" {
			sp.markWorkerRuntimeError(w)
			sp.notifyConvError(w, fmt.Sprintf("专属助手 %s（%s）出错，未发回外部会话：%s", w.Name, label, msg))
			return
		}
		if text == "" {
			sp.notifyConvError(w, fmt.Sprintf("没取到专属助手 %s（%s）的回答（找不到会话记录），未发回外部会话。请在 Collie 里查看 %s。", w.Name, label, w.Name))
			return
		}
		if _, err := sp.s.ext.sendOutMessage(w.Thread, text, extproto.KindAnswer, runInfo{}, trigger, nil, func() runInfo {
			return sp.workerRunInfo(ctx, &snapshot)
		}); err != nil {
			log.Printf("worker %s: send the answer back: %v", w.Name, err)
			if !errors.Is(err, errLarkCredential) {
				sp.notifyConvError(w, fmt.Sprintf("专属助手 %s 的回答未加入发送队列，请在 Collie 中查看原会话。", w.Name))
			}
		} else {
			sp.clearWorkerRecovery(w)
		}
		return
	}
	sp.mu.Unlock()
	summary := sp.lastAssistant(ctx, &snapshot)
	var run *runInfo
	if snapshot.LarkRequestTrigger != "" {
		info := sp.workerRunInfo(ctx, &snapshot)
		run = &info
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if w.Ended {
		return
	}
	if w.Background != nil {
		// Save the cleared wait with the resulting event or resume plan.
		w.Background = nil
		sp.dirty = true
		if time.Since(w.ReportAt) <= workerReportGrace {
			return
		}
	}
	if msg := sp.workerAgentError(ctx, w, summary); msg != "" {
		// Its agent stopped it (out of quota, logged out, the API down):
		// the turn ended, the work did not.
		sp.workerStoppedLocked(w, msg, summary, time.Now())
		return
	}
	t, th := sp.prepareTriggerLocked("worker", w.Thread, w.Name,
		fmt.Sprintf("worker %s finished a turn.%s Last message:\n%s", w.Name, resumedNote(w.Resumed), summary), "", "", w.Name)
	t.LarkRequestTrigger, t.LarkReplyRun = snapshot.LarkRequestTrigger, run
	sp.publishTriggerLocked(t, th)
	w.clearResume()
	sp.addEntryLocked("event", w.Thread, w.Name+" 完成了一轮", w.Name, "done")
}

const workerDialogReadAttempts = 3

// workerDialog runs for each blocked observation. The live menu, not the
// herdr status edge, tells us whether there is a new decision to handle.
func (sp *Super) workerDialog(ctx context.Context, w *Worker) {
	sp.mu.Lock()
	pane, dir := w.PaneID, w.Cwd
	sp.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var dialog *Approval
	var sig, summary string
	screen, err := sp.s.herdr.ReadAsk(ctx, pane)
	if err == nil {
		a, visible := visibleApproval(screen)
		summary = clip(a.Screen, 1200)
		if visible {
			dialog, sig = &a, askSig(a)
		}
	}

	sp.mu.Lock()
	if !sp.workerDialogCurrentLocked(w, pane) {
		sp.mu.Unlock()
		return
	}
	if err == nil {
		w.dialogReadFailures = 0
	} else if w.dialogReadFailures < workerDialogReadAttempts {
		w.dialogReadFailures++
		if w.dialogReadFailures < workerDialogReadAttempts {
			sp.mu.Unlock()
			return // the next blocked tick can read the menu again
		}
		log.Printf("worker %s: reading blocked pane %s after %d attempts: %v", w.Name, pane, workerDialogReadAttempts, err)
	}
	if last := sp.lastAskLocked(pane); last != nil && last.Ask.Done == nil {
		if sig == "" || last.Ask.Sig == sig {
			sp.mu.Unlock()
			return // same decision, or the next frame is still drawing
		}
		sp.settleAskLocked(pane, "", "")
	}
	auto := !sp.st.Settings.AskPermissions && !w.Restricted && w.CwdFallback == ""
	sp.mu.Unlock()
	if auto && dialog != nil && sp.answerTrust(ctx, pane, dir, *dialog) {
		return
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if !sp.workerDialogCurrentLocked(w, pane) {
		return
	}
	last := sp.lastAskLocked(pane)
	decision := sp.addAskLocked(w, dialog)
	if last != nil && last.ID == decision {
		return // a redraw reopened the existing decision
	}
	if strings.HasPrefix(w.Thread, larkBotSource+":") {
		if sp.s.ext != nil && w.ConvTrigger != "" {
			go func(thread, trigger string) {
				if err := sp.s.ext.queueLarkDecision(thread, trigger, decision); err != nil {
					log.Printf("lark-bot: queue decision %s: %v", decision, err)
				}
			}(w.Thread, w.ConvTrigger)
		}
		return
	}
	sp.ingestLocked("worker", w.Thread, w.Name,
		fmt.Sprintf("worker %s is BLOCKED on a dialog in its terminal (decision entry %s; the human also sees it as a card in chat). Screen:\n%s%s\nIf the answer follows from what the human asked, or is routine, answer it yourself: `collie answer %s <choice>`. Leave it to the human only when it is theirs to decide (see ROUTER.md).", w.Name, decision, summary, choicesText(dialog), w.Name), "", "", w.Name)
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
	sp.changed()
	if err := sp.flushLocked(); err != nil {
		log.Printf("worker %s: save completed conversation turn: %v", w.Name, err)
	}
}

const (
	workerReportGrace     = 90 * time.Second
	backgroundFooterGrace = 5 * time.Second // the input hint can cover the footer after a turn
	backgroundStall       = 20 * time.Minute
)

// workerWaiting rechecks a pending completion. Read the live footer here so
// a stale UI cache can't let a just-finished turn through.
func (sp *Super) workerWaiting(ctx context.Context, w *Worker) bool {
	sp.mu.Lock()
	pending, pane := w.Background != nil, w.PaneID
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
	if w.Background == nil {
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
	m.clearAt = time.Time{}
	if h := progressHash(r.Text); h != m.Hash {
		m.Hash, m.Since = h, now
	} else if !m.Stalled && now.Sub(m.Since) > backgroundStall {
		m.Stalled = true
		sp.ingestLocked("worker", w.Thread, w.Name, fmt.Sprintf(
			"worker %s has been waiting for background work with no visible progress for %d minutes. Its terminal shows:\n%s", w.Name, int(backgroundStall.Minutes()), footer), "", "", w.Name)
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
	if w.PaneID == "" {
		return ""
	}
	rr, err := sp.s.herdr.Read(ctx, w.PaneID, "recent", "text", 40)
	if err != nil {
		return ""
	}
	return agentStopLine(rr.Text, summary)
}

func agentStopLine(screen, summary string) string {
	var tail []string
	for _, l := range strings.Split(screen, "\n") {
		if strings.Contains(l, workerResumeMark) {
			tail = nil // what is above was handled when Collie said to carry on
		} else if t := strings.TrimSpace(l); t != "" {
			tail = append(tail, t)
		}
	}
	if len(tail) > 12 {
		tail = tail[len(tail)-12:]
	}
	for _, l := range tail {
		if workerStopRe.MatchString(l) && !strings.Contains(summary, strings.Trim(l, "⎿⏺●•✗✘⚠■│ ")) {
			return clip(strings.Trim(l, "⎿⏺●•✗✘⚠■│ "), 200)
		}
	}
	return ""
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
	if interrupted {
		h.completeDraft(t.Ref, "", "AI 起草已中断")
		return
	}
	text := sp.convLastReply(ctx, &snapshot, "")
	if msg := sp.workerAgentError(ctx, &snapshot, text); msg != "" {
		sp.markWorkerRuntimeError(w)
		h.completeDraft(t.Ref, "", "agent 出错："+msg)
	} else if strings.TrimSpace(text) == "" {
		h.completeDraft(t.Ref, "", "没取到 agent 生成的草稿")
	} else if h.completeDraft(t.Ref, text, "") {
		sp.clearWorkerRecovery(w)
	}
}

var (
	convReplyRetries = 3
	convReplyWait    = 500 * time.Millisecond
)

func (sp *Super) notifyConvError(w *Worker, text string) {
	log.Printf("worker %s: %s", w.Name, text)
	sp.mu.Lock()
	sp.addEntryLocked("event", mainThread, text, w.Name, "error")
	sp.mu.Unlock()
}

// convLastReply reads a dedicated worker's last message, retrying briefly
// when the transcript isn't indexed yet (e.g. Codex writing session_index.jsonl
// right after task_complete).
func (sp *Super) convLastReply(ctx context.Context, w *Worker, trigger string) string {
	for i := 0; ; i++ {
		if text := sp.lastReply(ctx, w, 0, false, trigger); text != "" {
			return text
		}
		if i >= convReplyRetries || sp.workerAgentError(ctx, w, "") != "" {
			return ""
		}
		select {
		case <-ctx.Done():
			return ""
		case <-time.After(convReplyWait):
		}
	}
}

func (sp *Super) lastAssistant(ctx context.Context, w *Worker) string {
	return sp.lastReply(ctx, w, 1200, true, "")
}

// lastReply is w's last message, clipped to most runes (0: all of it). With
// screen, the bottom of its screen stands in when its transcript can't be
// found; without, that is "".
func (sp *Super) lastReply(ctx context.Context, w *Worker, most int, screen bool, trigger string) string {
	cut := func(s string) string {
		if most > 0 {
			return clip(s, most)
		}
		return s
	}
	if pane, machine := split(w.PaneID); machine != "" {
		// Its transcript lives on that computer: ask its node.
		if c, err := sp.s.herdr.Client(machine); err == nil {
			q := url.Values{}
			if !screen {
				q.Set("screen", "0")
			}
			if w.Session != "" {
				q.Set("session", w.Session)
			}
			if trigger != "" {
				q.Set("trigger", trigger)
			}
			u := "http://node/api/panes/" + url.PathEscape(pane) + "/last"
			if encoded := q.Encode(); encoded != "" {
				u += "?" + encoded
			}
			req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
			if resp, err := c.Do(req); err == nil {
				var out struct {
					Text    string          `json:"text"`
					Trigger json.RawMessage `json:"trigger"`
				}
				decodeErr := json.NewDecoder(resp.Body).Decode(&out)
				resp.Body.Close()
				if resp.StatusCode == http.StatusOK && decodeErr == nil && out.Text != "" {
					if trigger == "" {
						return cut(out.Text)
					}
					if out.Trigger == nil {
						log.Printf("worker %s: node %s returned a legacy reply without request verification", w.Name, machine)
						return cut(out.Text)
					}
					var confirmed string
					if err := json.Unmarshal(out.Trigger, &confirmed); err == nil && confirmed == trigger {
						return cut(out.Text)
					}
				}
			}
		}
	} else if w.PaneID != "" {
		var info struct {
			Agent agentDetail `json:"agent"`
		}
		if sp.s.herdr.Call(ctx, "agent.get", map[string]any{"target": w.PaneID}, &info) == nil {
			if info.Agent.Session == nil && w.Session != "" {
				info.Agent.Session = &agentSession{Kind: "id", Value: w.Session}
			}
			if tr := sp.s.transcriptFor(w.Name, w.PaneID, info.Agent, sp.transcripts); tr != nil {
				tr.update()
				if trigger != "" {
					return cut(tr.replyForTrigger(trigger))
				}
				return cut(latestAssistant(tr.view()))
			}
		}
		if !screen {
			return ""
		}
		if res, err := sp.s.herdr.Read(ctx, w.PaneID, "detection", "text", 0); err == nil {
			return tailLines(res.Text, 14)
		}
	}
	if !screen {
		return ""
	}
	return "(no output captured)"
}
