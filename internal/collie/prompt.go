package collie

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
)

// Prompt submits text to an agent, then reads the agent back until it shows
// the message was taken: herdr accepting a prompt only means the keys went
// out, and an agent can drop them (Enter landing before the paste is read,
// a screen that was not taking input yet). The agent's own log says so first
// (see prompt_log.go); its screen settles what the log can't. Text still in
// the input box gets another Enter; text that never arrived is sent again,
// but only when the agent was idle and nothing on its screen or in its state
// moved, so a message that did go in is never sent twice. What stays
// unconfirmed comes back as a "prompt_unconfirmed" error.
func (h *Herdr) Prompt(ctx context.Context, target, text string) error {
	return h.prompt(ctx, target, text, "", nil)
}

func (h *Herdr) prompt(ctx context.Context, target, text, eventProbe string, receipt *deliveryReceipt) error {
	return h.promptReadBack(ctx, target, text, eventProbe, receipt, true)
}

func (h *Herdr) promptReadBack(ctx context.Context, target, text, eventProbe string, receipt *deliveryReceipt, allowResend bool) error {
	pane := target
	if !strings.Contains(pane, ":") {
		pane = h.paneOfName(ctx, target)
	}
	mark := h.logMark(ctx, pane)
	before, screen, seen := h.lookPrompt(ctx, pane, "")
	if screenAsks(screen) || (!seen && pane != "" && h.ScreenAsks(ctx, pane)) {
		return &HerdrError{Code: "agent_blocked", Message: "agent is showing a question"}
	}
	probe := promptProbe(text, screen)
	if eventProbe != "" {
		probe = eventProbe
	}
	before = before.with(screen, probe)
	err := h.submit(ctx, target, pane, text)
	var he *HerdrError
	if receipt != nil && err == nil {
		receipt.Submitted = receiptTime()
	}
	if errors.As(err, &he) || (!seen && receipt == nil && allowResend) {
		return err // refused, so nothing was typed; or nothing to read back
	}
	if receipt != nil {
		return h.awaitReceipt(ctx, pane, probe, before, mark, seen, receipt)
	}
	if !seen {
		return &HerdrError{Code: "prompt_unconfirmed", Message: promptUnknown.why()}
	}
	// A transport error may still have typed the text. Read back before retrying.
	resent := !allowResend
	for tries := 1; ; tries++ {
		v, now := h.awaitPrompt(ctx, pane, probe, before, mark)
		more := tries < promptTries && ctx.Err() == nil
		switch {
		case v == promptRejected:
			return &HerdrError{Code: promptRejectedCode, Message: now.sendError}
		case v == promptIn, v == promptUnknown && err == nil && allowResend:
			return nil
		case more && v == promptTyped && now.probeTyped && !before.probeTyped &&
			(eventProbe != "" || !strings.HasPrefix(probe, "[collie] ")):
			fresh, freshScreen, ok := h.lookPrompt(ctx, pane, probe)
			if !ok || fresh.status == "blocked" || screenAsks(freshScreen) {
				return &HerdrError{Code: "prompt_unconfirmed", Message: v.why()}
			}
			switch judgePrompt(before, fresh) {
			case promptRejected:
				return &HerdrError{Code: promptRejectedCode, Message: fresh.sendError}
			case promptIn:
				return nil
			case promptTyped:
				if fresh.probeTyped && !before.probeTyped {
					err = h.SendKeys(ctx, pane, "enter")
					continue
				}
			}
			return &HerdrError{Code: "prompt_unconfirmed", Message: v.why()}
		case v == promptMissing && err != nil && allowResend:
			return err
		case more && v == promptMissing && !resent &&
			(now.status == "idle" || now.status == "done") && !h.ScreenAsks(ctx, pane):
			err, resent = h.paste(ctx, pane, text), true
		default:
			return &HerdrError{Code: "prompt_unconfirmed", Message: v.why()}
		}
	}
}

func (h *Herdr) awaitReceipt(parentCtx context.Context, pane, probe string, before promptLook, mark promptMark, baseline bool, r *deliveryReceipt) error {
	ctx, cancel := context.WithTimeout(parentCtx, promptConfirmWait)
	defer cancel()
	v := promptUnknown
	echo := false
	var lastNow promptLook
	var nextLog time.Time
	if !mark.ok {
		mark.size = -promptLogTail
		nextLog = time.Now().Add(promptMissingLogPoll)
	}
	nextEnter := time.Now().Add(promptConfirmWait / 2)
	for enters := 0; sleepCtx(ctx, promptPoll) == nil; {
		if h.logged != nil && !time.Now().Before(nextLog) {
			found, ok := h.inLog(ctx, pane, "\n"+probe, &mark)
			if found {
				if baseline && len(queueSendKeys(before.kind)) > 0 && (before.status == "working" || before.queuedTotal > 0) {
					if err := h.flushQueuedPrompt(parentCtx, pane, probe, before, true); err != nil {
						return err
					}
				}
				r.Confirmed = receiptTime()
				return nil
			}
			if !ok {
				nextLog = time.Now().Add(promptMissingLogPoll)
			}
		}
		if !baseline {
			continue
		}
		now, screen, ok := h.lookPrompt(ctx, pane, probe)
		if !ok {
			continue
		}
		lastNow = now
		echo = now.typed == 0 && (now.seen > before.seen || now.queued > before.queued)
		switch {
		case now.rejectedAfter(before):
			return &HerdrError{Code: promptRejectedCode, Message: now.sendError}
		case echo && !now.awaitingSendError():
			if now.queued > before.queued {
				if err := h.flushQueuedPrompt(parentCtx, pane, probe, before, false); err != nil {
					return err
				}
			}
			r.Confirmed = receiptTime()
			return nil
		case now.typed > before.typed || (now.probeTyped && !before.probeTyped):
			v = promptTyped
			// Only press Enter when this delivery's own probe is visibly in
			// the input box; anonymous collapsed pastes stay read-only.
			if now.probeTyped && !before.probeTyped && now.status != "blocked" && !screenAsks(screen) &&
				enters < promptTries-1 && !time.Now().Before(nextEnter) && ctx.Err() == nil {
				if err := h.SendKeys(ctx, pane, "enter"); err == nil && r.Submitted == nil {
					r.Submitted = receiptTime()
				}
				enters++
				nextEnter = time.Now().Add(promptConfirmWait / 2)
			}
		default:
			v = promptMissing
		}
	}
	if echo {
		if lastNow.queued > before.queued {
			if err := h.flushQueuedPrompt(parentCtx, pane, probe, before, false); err != nil {
				return err
			}
		}
		r.Confirmed = receiptTime()
		return nil
	}
	return &HerdrError{Code: "prompt_unconfirmed", Message: v.why()}
}

// flushQueuedPrompt triggers an agent's native "send immediately" shortcut only
// after a fresh pane read re-verifies no dialog/approval appeared and the
// queued entry is attributable to this delivery.
func (h *Herdr) flushQueuedPrompt(ctx context.Context, pane, probe string, before promptLook, logEnqueued bool) error {
	keys := queueSendKeys(before.kind)
	if len(keys) == 0 {
		return nil
	}
	fresh, freshScreen, ok := h.lookPrompt(ctx, pane, probe)
	if !ok {
		return nil
	}
	if keys = queueSendKeys(fresh.kind); len(keys) == 0 {
		return nil
	}
	if fresh.status == "blocked" || screenAsks(freshScreen) || h.ScreenAsks(ctx, pane) {
		return nil
	}
	attributable := fresh.queued > before.queued ||
		(logEnqueued && before.queuedTotal == 0 && fresh.queuedTotal == 1)
	if !attributable {
		return nil
	}
	if err := h.SendKeys(ctx, pane, keys...); err != nil {
		return nil
	}
	waitCtx, cancel := context.WithTimeout(ctx, promptQueueFlushWait)
	defer cancel()
	for sleepCtx(waitCtx, promptPoll) == nil {
		after, _, ok := h.lookPrompt(waitCtx, pane, probe)
		if !ok {
			continue
		}
		if after.rejectedAfter(before) {
			return &HerdrError{Code: promptRejectedCode, Message: after.sendError}
		}
		if after.queued <= before.queued && (!logEnqueued || after.queuedTotal <= before.queuedTotal) && !after.awaitingSendError() {
			return nil
		}
	}
	return nil
}

const promptRejectedCode = "prompt_rejected"

// promptConfirmWait: how long one read-back waits for the agent to show it.
var promptConfirmWait = 4 * time.Second

// promptQueueFlushWait: how long read-back waits after sending a queue-flush shortcut.
var promptQueueFlushWait = 1500 * time.Millisecond

// promptLogWait bounds one look at the agent's log, so a slow node still
// leaves time for its screen.
const promptLogWait = 2 * time.Second

const (
	promptTries          = 3 // reads back; between them another Enter, or one resend
	promptPoll           = 300 * time.Millisecond
	promptMissingLogPoll = 1500 * time.Millisecond
	promptReadLines      = 120
	promptProbeRunes     = 16
)

// promptVerdict is what a pane shows of a message sent to it.
type promptVerdict int

const (
	promptIn       promptVerdict = iota // the agent took it
	promptTyped                         // it sits in the input box: Enter didn't take
	promptMissing                       // no sign of it
	promptUnknown                       // can't tell (mid-turn, or the pane unreadable)
	promptRejected                      // the CLI explicitly failed to start a conversation
)

func (v promptVerdict) why() string {
	switch v {
	case promptTyped:
		return "消息停在输入框里，没有提交"
	case promptMissing:
		return "终端里没看到这条消息"
	}
	return "没能确认终端收到了这条消息"
}

// promptLook is one read of an agent: its state and how often the message's
// first words show on its screen outside the input box.
type promptLook struct {
	kind        string
	status      string
	seq         uint64
	seen        int  // probe occurrences above the input box
	queued      int  // attributable queued prompt occurrences matching probe
	queuedTotal int  // total visible queued prompt items in the agent's queue
	typed       int  // probe and collapsed paste occurrences in the input box
	probeTyped  bool // the probe itself is visible in the input box
	sendErrors  int
	sendError   string
	errorFrame  string
	rejected    bool
}

// lookPrompt reads the agent's state and screen, and finds probe on it.
func (h *Herdr) lookPrompt(ctx context.Context, pane, probe string) (promptLook, string, bool) {
	if pane == "" {
		return promptLook{}, "", false
	}
	var info struct {
		Agent Agent `json:"agent"`
	}
	if h.Call(ctx, "agent.get", map[string]any{"target": pane}, &info) != nil {
		return promptLook{}, "", false
	}
	res, err := h.Read(ctx, pane, "recent", "text", promptReadLines)
	if err != nil {
		return promptLook{}, "", false
	}
	l := promptLook{kind: deref(info.Agent.Agent), status: info.Agent.AgentStatus, seq: info.Agent.StateSeq}
	return l.with(res.Text, probe), res.Text, true
}

// with is l counting probe on screen.
func (l promptLook) with(screen, probe string) promptLook {
	on := screenPrompt(screen, probe, l.kind)
	l.seen, l.queued, l.queuedTotal, l.typed, l.probeTyped = on.seen, on.queued, on.queuedTotal, on.typed, on.probeTyped
	if (l.status == "done" || l.status == "idle" || l.status == "unknown") && screenWorking(l.kind, screen) {
		l.status = "working"
	}
	if externalKinds[l.kind] == "agy" {
		l.sendErrors, l.sendError, l.rejected, l.errorFrame = sendError(screen)
	}
	return l
}

func (l promptLook) awaitingSendError() bool {
	return externalKinds[l.kind] == "agy" && l.queuedTotal == 0 && (l.status == "idle" || l.status == "done")
}

func (l promptLook) rejectedAfter(before promptLook) bool {
	// A long echo can scroll the previous warning out of the read-back.
	// A sequence change alone cannot distinguish an unchanged old warning.
	return l.awaitingSendError() && l.rejected && (l.sendErrors > before.sendErrors ||
		l.seen > before.seen || (l.seq != before.seq && l.errorFrame != before.errorFrame))
}

// promptMark is where the agent's log ends, read before a send; ok is false
// for an agent without one.
type promptMark struct {
	size int64
	ok   bool
}

func (h *Herdr) logMark(ctx context.Context, pane string) promptMark {
	if h.logged == nil || pane == "" {
		return promptMark{}
	}
	ctx, cancel := context.WithTimeout(ctx, promptLogWait)
	defer cancel()
	size, _, ok := h.logged(ctx, pane, "", 0)
	return promptMark{size, ok}
}

// inLog looks for probe past mark, then moves mark up to what it read, less
// enough to still find a probe the log was midway through writing.
func (h *Herdr) inLog(ctx context.Context, pane, probe string, mark *promptMark) (bool, bool) {
	ctx, cancel := context.WithTimeout(ctx, promptLogWait)
	defer cancel()
	size, found, ok := h.logged(ctx, pane, probe, mark.size)
	if ok && !found {
		if !eventLogProbe(probe) {
			size -= int64(len(jsonInner(probe)))
		}
		mark.size = max(mark.size, size)
	}
	return found, ok
}

// awaitPrompt polls the pane for promptConfirmWait, returning as soon as its
// log or its screen shows the message taken.
func (h *Herdr) awaitPrompt(ctx context.Context, pane, probe string, before promptLook, mark promptMark) (promptVerdict, promptLook) {
	v, last := promptUnknown, promptLook{}
	accepted := false
	for until := time.Now().Add(promptConfirmWait); ; {
		if sleepCtx(ctx, promptPoll) != nil {
			break
		}
		if mark.ok {
			if found, _ := h.inLog(ctx, pane, probe, &mark); found {
				if len(queueSendKeys(before.kind)) > 0 && (before.status == "working" || before.queuedTotal > 0) {
					if err := h.flushQueuedPrompt(ctx, pane, probe, before, true); err != nil {
						var he *HerdrError
						if errors.As(err, &he) && he.Code == promptRejectedCode {
							last.sendError = he.Message
							return promptRejected, last
						}
					}
				}
				return promptIn, last
			}
		}
		if now, _, ok := h.lookPrompt(ctx, pane, probe); ok {
			v, last = judgePrompt(before, now), now
			accepted = accepted || v == promptIn
			if v == promptRejected {
				return v, last
			}
			if accepted && !now.awaitingSendError() {
				if now.typed == 0 && now.queued > before.queued {
					if err := h.flushQueuedPrompt(ctx, pane, probe, before, false); err != nil {
						var he *HerdrError
						if errors.As(err, &he) && he.Code == promptRejectedCode {
							last.sendError = he.Message
							return promptRejected, last
						}
					}
				}
				return promptIn, last
			}
		}
		if time.Now().After(until) {
			break
		}
	}
	if accepted {
		if last.typed == 0 && last.queued > before.queued {
			if err := h.flushQueuedPrompt(ctx, pane, probe, before, false); err != nil {
				var he *HerdrError
				if errors.As(err, &he) && he.Code == promptRejectedCode {
					last.sendError = he.Message
					return promptRejected, last
				}
			}
		}
		return promptIn, last
	}
	return v, last
}

// judgePrompt compares a pane before and after a send. The agent changing
// state (starting a turn, or one so short it is already over: herdr counts
// each change in state_change_seq) or the words appearing once more above
// the input box mean it took the message. Mid-turn the state says nothing
// and a queued message may be drawn anywhere, so missing words there are not
// taken as a lost message.
func judgePrompt(before, now promptLook) promptVerdict {
	switch {
	case now.rejectedAfter(before):
		return promptRejected
	case now.status == "blocked" && now.seen <= before.seen && now.queued <= before.queued:
		return promptMissing
	case now.seq != before.seq, now.status != before.status && now.status != "unknown":
		return promptIn
	case now.typed > before.typed || (now.probeTyped && !before.probeTyped):
		return promptTyped
	case now.seen > before.seen || (now.typed == 0 && now.queued > before.queued):
		return promptIn
	case before.status == "working" || now.status == "working":
		return promptUnknown
	}
	return promptMissing
}

// emptyBoxRe is an empty input box: herdr reads it back without its trailing
// space, as a bare "❯". Missing it took the message's own echo above for the
// box, and a message taken for one left in it.
var emptyBoxRe = regexp.MustCompile(`^\s*(?:[│┃|]\s*)?[❯›>]\s*$`)

func isPromptLine(line string) bool {
	return (promptLineRe.MatchString(line) || emptyBoxRe.MatchString(line)) && !menuLineRe.MatchString(line)
}

// screenPrompt finds the input box and whether it, or the lines above it,
// show probe. Event IDs and collapsed paste badges may wrap onto continuation
// lines inside the active input box.
func screenPrompt(screen, probe, kind string) promptLook {
	in, above := screenInputBox(screen, kind)
	lowIn := strings.ToLower(in)
	l := promptLook{
		typed: strings.Count(lowIn, "[pasted text") + strings.Count(lowIn, "[pasted content"),
	}
	if probe != "" {
		count := strings.Count(in, probe)
		l.typed += count
		l.probeTyped = count > 0
		for _, s := range above {
			if strings.HasPrefix(probe, "#t") && strings.HasSuffix(probe, " · ") {
				line := strings.TrimLeft(s, " \t")
				folded := (kind == "codex" || kind == "claude") && (strings.HasPrefix(line, "› [collie] ") || strings.HasPrefix(line, "❯ [collie] "))
				if strings.HasPrefix(line, probe) || folded && strings.Contains(line, probe) {
					l.seen++
				}
			} else {
				l.seen += strings.Count(s, probe)
			}
		}
	}
	rawQueued := screenQueuedRaw(kind, screen)
	l.queuedTotal = len(rawQueued)
	l.queued = queuedPromptCount(rawQueued, probe)
	if kind != "claude" {
		l.typed = min(l.typed, 1)
	}
	return l
}

// promptProbe is a few words of text as an agent draws them back: the start
// of a line, short enough not to wrap. The first line not already on screen
// is taken, so a header every message has ("[collie] 1 new event") doesn't
// make an old message look like the new one.
func promptProbe(text, screen string) string {
	first := ""
	for _, s := range strings.Split(text, "\n") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		if r := []rune(s); len(r) > promptProbeRunes {
			s = string(r[:promptProbeRunes])
		}
		if first == "" {
			first = s
		}
		if strings.HasPrefix(s, "[collie] ") {
			continue
		}
		if !strings.Contains(screen, s) {
			return s
		}
	}
	return first
}

// submit hands text to herdr. herdr 0.8 refuses agent.prompt while it still
// marks the agent launch_pending, which can stick for good; once herdr
// reports the agent idle the terminal is ready, so paste into the pane and
// press enter instead.
func (h *Herdr) submit(ctx context.Context, target, pane, text string) error {
	err := h.Call(ctx, "agent.prompt", map[string]any{"target": target, "text": text}, nil)
	var he *HerdrError
	if err == nil || !errors.As(err, &he) || (he.Code != "agent_not_found" && he.Code != "agent_not_ready") {
		return err
	}
	if pane == "" {
		if pane = h.paneOfName(ctx, target); pane == "" {
			return err
		}
	}
	var info struct {
		Agent struct {
			Status string `json:"agent_status"`
		} `json:"agent"`
	}
	if h.Call(ctx, "agent.get", map[string]any{"target": pane}, &info) != nil {
		return err
	}
	switch info.Agent.Status {
	case "idle", "done":
	case "working", "blocked":
		return &HerdrError{Code: "agent_blocked", Message: "agent is " + info.Agent.Status}
	default:
		return err // still starting: let the caller retry
	}
	// herdr 0.8 also says "idle" while a dialog (folder trust, a permission
	// question) is up; pasting there would answer it. Look first.
	if h.ScreenAsks(ctx, pane) {
		return &HerdrError{Code: "agent_blocked", Message: "agent is showing a question"}
	}
	return h.paste(ctx, pane, text)
}

// paste types text into a pane as one bracketed paste, which keeps
// multi-line text one message, and presses enter.
func (h *Herdr) paste(ctx context.Context, pane, text string) error {
	if err := h.SendText(ctx, pane, "\x1b[200~"+text+"\x1b[201~"); err != nil {
		return err
	}
	if err := sleepCtx(ctx, 300*time.Millisecond); err != nil {
		return err
	}
	return h.SendKeys(ctx, pane, "enter")
}
