package collie

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A worker's agent can stop mid-job on an error that isn't the job's: the
// connection dropped, the API was busy, a usage limit ran out. Most of these
// pass. Collie tells the worker to carry on by itself, so neither the Router
// nor the human has to; only what needs someone (a login, a key, credits),
// or an error that keeps coming back, goes to the Router.

type agentStop int

const (
	stopHandOff agentStop = iota // a login, a key, credits: someone has to act
	stopQuota                    // a usage limit: passes when it resets
	stopBlip                     // the connection or the API: passes in a moment
	stopPayload                  // an oversized request: needs a fresh session
)

const (
	handOffPat = `please run /login|not logged in|log ?in again|invalid api key|unauthori[sz]ed|authentication|\b40[13]\b|forbidden|token (has )?expired|credit balance|out of credits`
	payloadPat = `\b(?:(?:http(?:/\d(?:\.\d)?)?|status(?: code)?|api error)[: ]+413\b|(?:payload|request entity|request body|413 content) too large\b|request body .*exceeds?.*limit\b)`
	quotaPat   = `usage limit|limit reached|hit your( \w+)? limit|reached your( \w+)? limit|quota exceeded|exceeded your( current)? quota|resource.?exhausted|daily limit|rate.?limit(ed)?\b|\b429\b|too many requests|try again (at|in) `
	blipPat    = `api error|overloaded|unexpected status \d{3}|econnreset|econnrefused|etimedout|socket hang up|connection (dropped|reset|refused|closed|error)|stream (error|disconnected)|fetch failed|internal server error|bad gateway|service unavailable|gateway timeout`
)

var (
	agentPayloadRe = regexp.MustCompile(`(?i)(` + payloadPat + `)`)
	// The Router shares these provider patterns and also recognizes its
	// CLI's generic error prefixes. A worker's "error:" can be task output.
	workerStopRe = regexp.MustCompile(`(?i)(` + handOffPat + `|` + quotaPat + `|` + payloadPat + `|` + blipPat + `)`)
)

// classifyStop sorts specific provider failures before generic API errors,
// reusing the Router's non-retryable classification so deterministic 4xx / 505 /
// region errors hand off immediately instead of retrying.
func classifyStop(line string) agentStop {
	class, kind := classifyRouterFailure(line)
	if kind == stopPayload {
		return stopPayload
	}
	if len(routerRetrySchedule(class)) == 0 {
		return stopHandOff
	}
	return kind
}

func (kind agentStop) retryable() bool {
	return kind == stopQuota || kind == stopBlip
}

const payloadStopNotice = "请求体超限（413）。继续重试会增大请求体。请停掉旧会话，新开会话带上摘要继续。如需看图，先缩小图片体积。"

// workerResumeMark starts the message that tells a worker to carry on. The
// error scan reads the screen from the last one: the error above it is the
// one already handled.
const workerResumeMark = "[collie] 继续"

func workerResumeText(probe string) string {
	return workerResumeMark + " (" + probe + ")：你上一轮被模型 API 的错误打断了（不是任务本身的问题），接着做没做完的事。"
}

const (
	// resumeAfterReset: a limit's reset time is to the minute; give it one.
	resumeAfterReset = time.Minute
	// resetPastGrace keeps a dateless reset clock on the same day when read
	// during or shortly after the reset minute (including just past midnight),
	// so planStop applies its 1-minute buffer instead of waiting a full day.
	resetPastGrace = 5 * time.Minute
	// maxQuotaWait: past a weekly limit's reset, waiting isn't the answer.
	maxQuotaWait = 8 * 24 * time.Hour
)

// workerStoppedLocked handles a worker whose turn ended on msg, its agent's
// error: plan a "carry on" when it passes by itself, otherwise hand the job
// to the Router as before.
func (sp *Super) workerStoppedLocked(w *Worker, msg, summary string, now time.Time) {
	n, quota := w.planStop(msg, now)
	sp.announceWorkerStopLocked(w, msg, summary, n, quota)
}

// planStop can update a copy so rejected delivery state is saved before publishing it.
func (w *Worker) planStop(msg string, now time.Time) (n int, quota bool) {
	kind := classifyStop(msg)
	n = w.Resumed
	if kind.retryable() && n < len(routerRetryWait) {
		at := now.Add(routerRetryWait[n])
		if kind == stopQuota {
			if t, ok := resetTime(msg, now); ok && t.Sub(now) < maxQuotaWait {
				at, quota = later(t, now).Add(resumeAfterReset), true
			}
		}
		w.Resumed, w.ResumeAt, w.RuntimeError, w.ResumeProbe = n+1, at, false, ""
		return n, quota
	}
	w.clearResume()
	w.RuntimeError = true
	return n, false
}

func (sp *Super) announceWorkerStopLocked(w *Worker, msg, summary string, n int, quota bool) {
	display := clip(msg, 200)
	if !w.ResumeAt.IsZero() {
		sp.changed()
		log.Printf("worker %s stopped on an agent error (%s); carry on at %s (%d/%d)", w.Name, display, w.ResumeAt.Format(time.DateTime), w.Resumed, len(routerRetryWait))
		if quota {
			// Waiting may be too slow for the job: the Router can decide.
			sp.ingestLocked("worker", w.Thread, w.Name, fmt.Sprintf(
				"worker %s hit a usage limit: %s\nCollie will tell it to carry on at %s, after the limit resets (auto-resume %d of %d). Nothing to do if the job can wait. If it can't: `collie stop %s` first, so the two don't both carry on, then hand the job to another kind of agent.",
				w.Name, display, w.ResumeAt.Format("01-02 15:04"), w.Resumed, len(routerRetryWait), w.Name), "", "", w.Name)
			sp.addEntryLocked("event", w.Thread, fmt.Sprintf("%s 用完了额度，%s 额度重置后 Collie 让它自动继续", w.Name, w.ResumeAt.Format("01-02 15:04")), w.Name, "info")
			return
		}
		sp.addEntryLocked("event", w.Thread, fmt.Sprintf("%s 遇到模型 API 错误（%s），%s后自动继续（第 %d/%d 次）",
			w.Name, clip(display, 80), waitText(routerRetryWait[n]), w.Resumed, len(routerRetryWait)), w.Name, "info")
		return
	}
	again := ""
	if n > 0 {
		again = fmt.Sprintf("Collie already told it to carry on %d times; the error keeps coming back.\n", n)
	}
	advice := "If this is a usage limit, a login or an outage, it won't get better by itself soon: hand the job to another kind of agent (spawn a fresh one with the brief and what this one got done; --resume only works with the same agent), then tell the human in one line what happened and who carries on."
	if classifyStop(msg) == stopPayload {
		advice = fmt.Sprintf("Request body too large (413). Retrying adds to the request body. Run `collie stop %s` and continue in a fresh session with a summary of the task and progress. Use smaller images if needed.", w.Name)
		sp.addEntryLocked("event", w.Thread, w.Name+" "+payloadStopNotice, w.Name, "error")
	}
	sp.ingestLocked("worker", w.Thread, w.Name,
		fmt.Sprintf("worker %s stopped on an error from its agent, not because it was done:\n%s\n%sLast message before it:\n%s\n%s",
			w.Name, display, again, summary, advice), "", "", w.Name)
	log.Printf("worker %s stopped on an agent error: %s", w.Name, display)
}

func (w *Worker) clearResume() {
	w.ResumeAt, w.Resumed, w.RuntimeError, w.RetryBrief, w.ResumeProbe = time.Time{}, 0, false, "", ""
}

// recovery is for the UI. Scheduling still uses the herdr state in Status.
func (w *Worker) recovery() string {
	if w.Ended || (w.Status != "idle" && w.Status != "done" && w.Status != "unknown") {
		return ""
	}
	if !w.ResumeAt.IsZero() {
		return "retrying"
	}
	if w.RuntimeError {
		return "error"
	}
	return ""
}

func (sp *Super) clearWorkerRecovery(w *Worker) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st.Workers[w.Name] == w && (w.RuntimeError || !w.ResumeAt.IsZero() || w.Resumed != 0) {
		w.clearResume()
		sp.changed()
	}
}

func (sp *Super) markWorkerRuntimeError(w *Worker) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st.Workers[w.Name] == w && !w.Ended && !w.RuntimeError {
		w.RuntimeError = true
		sp.changed()
	}
}

// resumedNote is what the Router hears with a finished turn when Collie had
// to tell the worker to carry on n times.
func resumedNote(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(" (Collie auto-resumed it %d time(s) after its agent stopped on an API error or a usage limit.)", n)
}

// resumeDueLocked says whether to send w its "carry on" now: it's due, w is
// still running and idle, and nothing new waits for it.
func (sp *Super) resumeDueLocked(w *Worker, status string, now time.Time) bool {
	if w.RetryBrief != "" || w.ResumeAt.IsZero() || w.Ended || now.Before(w.ResumeAt) || (status != "idle" && status != "done") {
		return false
	}
	for _, t := range sp.st.Triggers {
		if t.Status == "queued" && slices.Contains(t.Targets, w.Name) {
			return false // a new message for it: that carries it on
		}
	}
	return true
}

// resumeWorker tells w to carry on. A send that fails counts as a try and
// is tried again in a moment.
func (sp *Super) resumeWorker(ctx context.Context, w *Worker) {
	sp.mu.Lock()
	name, createdAt := w.Name, w.CreatedAt
	if _, ok := sp.workerMatchesGenerationLocked(name, w, createdAt); !ok || !sp.resumeDueLocked(w, w.Status, time.Now()) || w.stopping {
		w.resumeSending = false
		sp.mu.Unlock()
		return
	}
	pane, at, probe := w.PaneID, w.ResumeAt, w.ResumeProbe
	recovering := probe != ""
	if !recovering {
		probe = "resume-" + strconv.FormatInt(at.UnixNano(), 36)
		w.ResumeProbe = probe
		sp.dirty = true
	}
	if err := sp.flushLocked(); err != nil {
		log.Printf("worker %s: save carry-on: %v", w.Name, err)
		w.resumeSending = false
		sp.mu.Unlock()
		return
	}
	sp.mu.Unlock()

	if !sp.workerMatchesGeneration(name, w, createdAt) {
		sp.mu.Lock()
		w.resumeSending = false
		sp.mu.Unlock()
		return
	}
	err := sp.sendWorkerResume(ctx, pane, probe, recovering)
	sp.mu.Lock()
	defer sp.mu.Unlock()
	w.resumeSending = false
	if _, ok := sp.workerMatchesGenerationLocked(name, w, createdAt); !ok || w.Ended || w.ResumeProbe != probe || !w.ResumeAt.Equal(at) || ctx.Err() != nil {
		return
	}
	if err == nil {
		w.ResumeAt, w.ResumeProbe = time.Time{}, ""
		sp.changed()
		log.Printf("worker %s: told it to carry on (%d/%d)", w.Name, w.Resumed, len(routerRetryWait))
		return
	}
	log.Printf("worker %s: carry on: %v", w.Name, err)
	if w.stopping {
		return
	}
	if w.Resumed < len(routerRetryWait) {
		w.Resumed++
		w.ResumeAt = time.Now().Add(routerRetryWait[0])
		// A rejected prompt can still be echoed on screen.
		var he *HerdrError
		if errors.As(err, &he) && he.Code == promptRejectedCode {
			w.ResumeProbe = ""
		}
		sp.changed()
	} else {
		sp.workerStoppedLocked(w, "Collie could not tell it to carry on: "+err.Error(), "", time.Now())
	}
}

func (sp *Super) sendWorkerResume(ctx context.Context, pane, probe string, recovering bool) error {
	if pane == "" {
		return errors.New("no pane")
	}
	h := sp.s.herdr
	if recovering {
		// A stop or restart can interrupt the write after the agent took it.
		mark := promptMark{size: -promptLogTail}
		if h.logged != nil {
			var found bool
			if found, mark.ok = h.inLog(ctx, pane, probe, &mark); found {
				return nil
			}
		}
		look, screen, ok := h.lookPrompt(ctx, pane, probe)
		if !ok {
			return errors.New("pane not ready for carry-on")
		}
		if look.seen > 0 && !(look.awaitingSendError() && look.rejected) {
			return nil
		}
		if screenAsks(screen) || (look.status != "idle" && look.status != "done") {
			return errors.New("pane not ready for carry-on")
		}
		if look.probeTyped {
			if err := h.SendKeys(ctx, pane, "enter"); err != nil {
				return err
			}
			verdict, readBack := h.awaitPrompt(ctx, pane, probe, look, mark)
			switch verdict {
			case promptIn:
				return nil
			case promptRejected:
				return &HerdrError{Code: promptRejectedCode, Message: readBack.sendError}
			default:
				if readBack.probeTyped {
					verdict = promptTyped
				}
				return &HerdrError{Code: "prompt_unconfirmed", Message: verdict.why()}
			}
		}
	}
	return h.prompt(ctx, pane, workerResumeText(probe), probe, nil)
}

// later is t, or now if t has passed: a reset read a little wrong still waits.
func later(t, now time.Time) time.Time {
	if t.Before(now) {
		return now
	}
	return t
}

var (
	resetUnixRe  = regexp.MustCompile(`\|(\d{10})\b`)
	resetInRe    = regexp.MustCompile(`(?i)(?:try again in\s+(.+)|[(（]\s*in\s+(\d[^)）]*)[)）])`)
	resetDurRe   = regexp.MustCompile(`(?i)(\d+)\s*(days?|hours?|hrs?|minutes?|mins?|seconds?|secs?|[dhms])`)
	resetAtRe    = regexp.MustCompile(`(?i)(?:(?:resets?(?: at| on)?|try again at|continuing automatically at)\s+|可于\s*)(.+)`)
	resetZoneRe  = regexp.MustCompile(`[(（]([A-Za-z]+(?:/[A-Za-z_]+)+|UTC|GMT)[)）]|\b(UTC|GMT)\b`)
	resetClockRe = regexp.MustCompile(`(?i)\b(\d{1,2})(?::(\d{2}))?\s*(am|pm)\b|\b(\d{1,2}):(\d{2})\b`)
	resetMDRe    = regexp.MustCompile(`(?i)\b(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\.?\s+(\d{1,2})(?:st|nd|rd|th)?\b(?:,?\s+(\d{4})\b)?`)
	resetDMRe    = regexp.MustCompile(`(?i)\b(\d{1,2})(?:st|nd|rd|th)?\s+(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\.?(?:,?\s+(\d{4})\b)?`)
	resetDayRe   = regexp.MustCompile(`(?i)\b(sun|mon|tue|wed|thu|fri|sat)[a-z]*\b`)
)

var resetMonths = []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func parseResetDuration(s string) time.Duration {
	var d time.Duration
	prevEnd := -1
	for _, idx := range resetDurRe.FindAllStringSubmatchIndex(s, -1) {
		start, end := idx[0], idx[1]
		if start > 0 && start != prevEnd && isASCIIAlpha(s[start-1]) {
			continue
		}
		if end < len(s) && isASCIIAlpha(s[end]) {
			continue
		}
		v, _ := strconv.Atoi(s[idx[2]:idx[3]])
		unit := map[byte]time.Duration{'d': 24 * time.Hour, 'h': time.Hour, 'm': time.Minute, 's': time.Second}[strings.ToLower(s[idx[4]:idx[5]])[0]]
		d += time.Duration(v) * unit
		prevEnd = end
	}
	return d
}

func resetRelativeDuration(line string) time.Duration {
	for _, m := range resetInRe.FindAllStringSubmatch(line, -1) {
		dur := m[1]
		if dur == "" {
			dur = m[2]
		}
		if d := parseResetDuration(dur); d > 0 {
			return d
		}
	}
	return 0
}

// resetTime reads when a usage limit resets from the line an agent stopped
// on: "resets 3:45pm (Asia/Shanghai)", "resets Mon 12:00am", "try again at
// Apr 13th, 2026 12:46 AM", "try again at 20 Aug 2026, 16:29", "try again in
// 2 hours 15 minutes", "可于 11:02 UTC (in 3h15m)", "…limit reached|1749470400".
// A time without a zone is the hub's local time.
func resetTime(line string, now time.Time) (time.Time, bool) {
	if m := resetUnixRe.FindStringSubmatch(line); m != nil {
		sec, _ := strconv.ParseInt(m[1], 10, 64)
		return time.Unix(sec, 0), true
	}
	rel := resetRelativeDuration(line)
	if t, ok := parseResetAt(line, now, rel); ok {
		return t, true
	}
	if rel > 0 {
		return now.Add(rel), true
	}
	return time.Time{}, false
}

func parseResetAt(line string, now time.Time, relDur time.Duration) (time.Time, bool) {
	m := resetAtRe.FindStringSubmatch(line)
	if m == nil {
		return time.Time{}, false
	}
	rest, loc := m[1], now.Location()
	if z := resetZoneRe.FindStringSubmatch(rest); z != nil {
		zone := z[1]
		if zone == "" {
			zone = z[2]
		}
		if l, err := time.LoadLocation(zone); err == nil {
			loc = l
		}
		rest = strings.Replace(rest, z[0], " ", 1)
	}
	c := resetClockRe.FindStringSubmatchIndex(rest)
	if c == nil {
		return time.Time{}, false
	}
	group := func(i int) string {
		if c[2*i] < 0 {
			return ""
		}
		return rest[c[2*i]:c[2*i+1]]
	}
	hh, mm, ampm := group(1), group(2), strings.ToLower(group(3))
	if hh == "" {
		hh, mm = group(4), group(5)
	}
	hour, _ := strconv.Atoi(hh)
	minute, _ := strconv.Atoi(mm)
	if ampm != "" {
		hour %= 12
		if ampm == "pm" {
			hour += 12
		}
	}
	if hour > 23 || minute > 59 {
		return time.Time{}, false
	}
	date := rest[:c[0]] + " " + rest[c[1]:] // the clock taken out
	local := now.In(loc)
	year, month, day := local.Date()
	explicit, hasYear := false, false
	if d := resetMDRe.FindStringSubmatch(date); d != nil {
		month, day, explicit = time.Month(slices.Index(resetMonths, strings.ToLower(d[1][:3]))+1), atoi(d[2]), true
		year, hasYear = cmpYear(d[3], year)
	} else if d := resetDMRe.FindStringSubmatch(date); d != nil {
		month, day, explicit = time.Month(slices.Index(resetMonths, strings.ToLower(d[2][:3]))+1), atoi(d[1]), true
		year, hasYear = cmpYear(d[3], year)
	}
	t := time.Date(year, month, day, hour, minute, 0, 0, loc)
	switch {
	case explicit:
		if !hasYear && t.Before(now.Add(-24*time.Hour)) {
			t = t.AddDate(1, 0, 0) // "Jan 2" read on Dec 31
		}
	case resetDayRe.MatchString(date): // "Mon 12:00am": the next one
		d := resetDayRe.FindStringSubmatch(date)
		t = t.AddDate(0, 0, int(weekdayNames[strings.ToLower(d[1][:3])]-t.Weekday()+7)%7)
		if t.Before(now.Add(-resetPastGrace)) {
			t = t.AddDate(0, 0, 7)
		}
	case t.Before(now):
		if relDur > 0 {
			// Only roll to tomorrow when tomorrow's clock fits the reported
			// wait duration (i.e. error occurred on/before now); otherwise the
			// reset already happened today.
			if tomorrow := t.AddDate(0, 0, 1); tomorrow.Sub(now) <= relDur+resetPastGrace {
				t = tomorrow
			}
		} else if t.Before(now.Add(-resetPastGrace)) {
			t = t.AddDate(0, 0, 1) // "3pm" said at 4pm: tomorrow's
		}
	case t.After(now):
		yesterday := t.AddDate(0, 0, -1)
		if relDur > 0 {
			if t.Sub(now) > relDur+resetPastGrace && now.Sub(yesterday) <= relDur+resetPastGrace {
				t = yesterday // reset passed across midnight
			}
		} else if !yesterday.Before(now.Add(-resetPastGrace)) {
			t = yesterday // reset just passed across midnight
		}
	}
	return t, true
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// cmpYear is the year written, or this year when none is.
func cmpYear(s string, this int) (int, bool) {
	if s == "" {
		return this, false
	}
	return atoi(s), true
}
