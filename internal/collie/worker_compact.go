package collie

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"time"
)

const (
	defaultWorkerCompactPct = 80
	workerCompactCommand    = "/compact"
)

// Tunable durations for pre-send worker auto-compaction (overridden in tests).
var (
	workerCompactCooldown   = 5 * time.Minute
	workerCompactTimeout    = 45 * time.Second
	workerCompactProbeWait  = 2 * time.Second
	workerCompactSubmitWait = 10 * time.Second
	workerCompactPoll       = 500 * time.Millisecond
	workerCompactStartGrace = 2 * time.Second
)

// compactSettledRe matches terminal completion or error notices produced by
// native `/compact` across Claude Code, Codex CLI, and Antigravity CLI.
var compactSettledRe = regexp.MustCompile(`(?im)(?:conversation compacted|context compacted|error compacting|compaction failed|nothing to compact|compacted \()`)

type workerCompactState struct {
	pane      string
	createdAt time.Time
	active    bool
	done      chan struct{}
	cancel    context.CancelFunc
	startedAt time.Time
	lastAt    time.Time
	doneAt    time.Time
}

func (st *workerCompactState) matches(createdAt time.Time, pane string) bool {
	return st != nil && st.createdAt.Equal(createdAt) && st.pane == pane
}

type workerCompactJob struct {
	target    string
	pane      string
	kind      string
	session   string
	cwd       string
	thread    string
	topic     string
	createdAt time.Time
	threshold int
	pct       int
	used      int
	worker     *Worker
	state      *workerCompactState
	ctx        context.Context
	cancel     context.CancelFunc
	probeWait  time.Duration
	submitWait time.Duration
	poll       time.Duration
	startGrace time.Duration
}

type workerPaneSnapshot struct {
	kind    string
	status  string
	session string
	seq     uint64
	compSeq uint64
	screen  string
}

// workerSupportsAutoCompact reports whether kind is a confirmed agent engine
// with native `/compact` support (commands_builtin.go). Unknown or unsupported
// kinds must return false so `/compact` is never sent as a regular prompt.
func workerSupportsAutoCompact(kind string) bool {
	switch externalKinds[kind] {
	case "claude", "codex", "agy":
		return true
	default:
		return false
	}
}

// resolveCompactKind validates the live pane kind when known and otherwise
// falls back to the worker's configured kind. A known unsupported live kind
// always rejects compaction even if the worker record says otherwise.
func resolveCompactKind(liveKind, workerKind string) string {
	if liveKind != "" {
		k := externalKinds[liveKind]
		if !workerSupportsAutoCompact(k) {
			return ""
		}
		return k
	}
	k := externalKinds[workerKind]
	if !workerSupportsAutoCompact(k) {
		return ""
	}
	return k
}

// workerCompactAtLocked returns the context usage percentage that triggers
// pre-send `/compact` for workers; 0 means disabled.
func (sp *Super) workerCompactAtLocked() int {
	switch p := sp.st.Settings.WorkerCompactPct; {
	case p < 0:
		return 0
	case p == 0:
		return defaultWorkerCompactPct
	default:
		return p
	}
}

func (sp *Super) workerCompactInFlight(name string) bool {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	st := sp.workerCompacts[name]
	return st != nil && st.active
}

// workerCompactBlocksTickLocked reports whether tickWorkersLocked should skip
// settling w because a pre-send compaction is active or finished after the
// current tick's agent list snapshot began.
func (sp *Super) workerCompactBlocksTickLocked(w *Worker, pane string, now time.Time) bool {
	if w == nil {
		return false
	}
	st := sp.workerCompacts[w.Name]
	if !st.matches(w.CreatedAt, pane) {
		return false
	}
	listAt := sp.tickListStartedAt
	if listAt.IsZero() {
		listAt = now
	}
	return st.active || (!st.doneAt.IsZero() && listAt.Before(st.doneAt))
}

func (sp *Super) clearWorkerCompactLocked(name string) {
	st := sp.workerCompacts[name]
	if st == nil {
		return
	}
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
	delete(sp.workerCompacts, name)
}

// startWorkerAutoCompactAsync probes whether target needs pre-send compaction
// during a scheduler tick. When compaction is needed (or already running), it
// runs in a detached goroutine and returns true so the tick does not block
// other workers or the Router; queued triggers stay intact for the next tick.
func (sp *Super) startWorkerAutoCompactAsync(parent context.Context, target string, live liveAgent, list []*Trigger) bool {
	if target == routerName || len(list) == 0 || sp.s == nil || sp.s.herdr == nil {
		return false
	}
	ordered := append([]*Trigger(nil), list...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].At.Before(ordered[j].At) })
	sp.mu.Lock()
	if sp.deliveryAwaitingReadBackLocked(target, "") {
		sp.mu.Unlock()
		return false
	}
	batch, retrying := sp.pendingRejectedDeliveryLocked(target, ordered)
	batch, _ = deliveryBatch(batch, target)
	sp.mu.Unlock()
	if retrying || len(batch) == 0 || batch[0].Source == wbAskSource {
		return false
	}
	job, waitCh := sp.prepareWorkerAutoCompact(parent, target, live.Pane, live, batch)
	if waitCh != nil {
		return true // already compacting; defer this worker until done
	}
	if job == nil {
		return false
	}
	go sp.runWorkerAutoCompact(job, true)
	return true
}

// ensureWorkerCompacted runs pre-send auto-compaction synchronously for direct
// deliver() callers, deduplicating concurrent deliveries to the same worker.
func (sp *Super) ensureWorkerCompacted(ctx context.Context, target, pane string, list []*Trigger) {
	if target == routerName || len(list) == 0 || sp.s == nil || sp.s.herdr == nil {
		return
	}
	job, waitCh := sp.prepareWorkerAutoCompact(ctx, target, pane, liveAgent{}, list)
	if waitCh != nil {
		select {
		case <-waitCh:
		case <-ctx.Done():
		}
		return
	}
	if job == nil {
		return
	}
	sp.runWorkerAutoCompact(job, false)
}

// prepareWorkerAutoCompact decides whether target should run `/compact` before
// delivering list. It returns either a claimed job to execute, a wait channel
// when another compaction for the same worker is already in flight, or (nil, nil)
// when normal delivery should proceed immediately.
func (sp *Super) prepareWorkerAutoCompact(parent context.Context, target, pane string, live liveAgent, list []*Trigger) (*workerCompactJob, <-chan struct{}) {
	if target == routerName || len(list) == 0 || list[0].Source == wbAskSource {
		return nil, nil
	}

	// Step 1: fast in-memory eligibility check under sp.mu.
	sp.mu.Lock()
	threshold := sp.workerCompactAtLocked()
	w := sp.st.Workers[target]
	if threshold <= 0 || w == nil || w.Ended || w.Stopped || w.stopping || sp.deliveryAwaitingReadBackLocked(target, "") {
		sp.mu.Unlock()
		return nil, nil
	}
	pane = cmp.Or(pane, live.Pane, w.PaneID)
	if pane == "" {
		sp.mu.Unlock()
		return nil, nil
	}
	if live.Status != "" && live.Status != "idle" && live.Status != "done" {
		sp.mu.Unlock()
		return nil, nil
	}
	workerKind := w.Kind
	if live.Kind != "" {
		if resolveCompactKind(live.Kind, workerKind) == "" {
			sp.mu.Unlock()
			return nil, nil
		}
	} else if workerKind != "" && !workerSupportsAutoCompact(workerKind) {
		sp.mu.Unlock()
		return nil, nil
	}
	createdAt := w.CreatedAt
	session := cmp.Or(live.Session, w.Session)
	cwd, thread, topic := w.Cwd, w.Thread, w.Topic
	if st := sp.workerCompacts[target]; st.matches(createdAt, pane) {
		if st.active {
			wait := st.done
			sp.mu.Unlock()
			return nil, wait
		}
		if !st.lastAt.IsZero() && sp.now().Sub(st.lastAt) < workerCompactCooldown {
			sp.mu.Unlock()
			return nil, nil
		}
	}
	sp.mu.Unlock()

	// Step 2: probe live agent state (if unknown) and context usage outside sp.mu.
	probeCtx, cancelProbe := context.WithTimeout(parent, workerCompactProbeWait)
	defer cancelProbe()

	liveKind, liveStatus := live.Kind, live.Status
	if liveKind == "" || liveStatus == "" {
		var info struct {
			Agent Agent `json:"agent"`
		}
		if err := sp.s.herdr.Call(probeCtx, "agent.get", map[string]any{"target": pane}, &info); err != nil {
			return nil, nil
		}
		liveKind = deref(info.Agent.Agent)
		liveStatus = info.Agent.AgentStatus
		if session == "" && info.Agent.Session != nil {
			session = sessionID(info.Agent.Session.Kind, info.Agent.Session.Value)
		}
	}
	kind := resolveCompactKind(liveKind, workerKind)
	if kind == "" {
		return nil, nil
	}
	if liveStatus != "idle" && liveStatus != "done" {
		return nil, nil
	}

	usage := sp.readWorkerContextUsage(probeCtx, kind, pane, session, cwd)
	pct := usage.Pct()
	if usage.Window <= 0 || usage.Used <= 0 || pct < threshold {
		return nil, nil
	}

	// Step 3: atomically claim the single-flight compaction slot under sp.mu.
	sp.mu.Lock()
	defer sp.mu.Unlock()
	cur, sameGen := sp.workerMatchesGenerationLocked(target, w, createdAt)
	threshold = sp.workerCompactAtLocked()
	if !sameGen || cur.Ended || cur.Stopped || cur.stopping || threshold <= 0 || pct < threshold || sp.deliveryAwaitingReadBackLocked(target, "") {
		return nil, nil
	}
	if cur.PaneID != "" && cur.PaneID != pane {
		return nil, nil
	}
	if st := sp.workerCompacts[target]; st.matches(createdAt, pane) {
		if st.active {
			return nil, st.done
		}
		if !st.lastAt.IsZero() && sp.now().Sub(st.lastAt) < workerCompactCooldown {
			return nil, nil
		}
	}
	if sp.workerCompacts == nil {
		sp.workerCompacts = map[string]*workerCompactState{}
	}
	compactCtx, cancelCompact := context.WithTimeout(parent, workerCompactTimeout)
	st := &workerCompactState{
		pane:      pane,
		createdAt: createdAt,
		active:    true,
		done:      make(chan struct{}),
		cancel:    cancelCompact,
		startedAt: sp.now(),
	}
	sp.workerCompacts[target] = st
	return &workerCompactJob{
		target:     target,
		pane:       pane,
		kind:       kind,
		session:    session,
		cwd:        cwd,
		thread:     thread,
		topic:      topic,
		createdAt:  createdAt,
		threshold:  threshold,
		pct:        pct,
		used:       usage.Used,
		worker:     cur,
		state:      st,
		ctx:        compactCtx,
		cancel:     cancelCompact,
		probeWait:  workerCompactProbeWait,
		submitWait: workerCompactSubmitWait,
		poll:       workerCompactPoll,
		startGrace: workerCompactStartGrace,
	}, nil
}

func (sp *Super) runWorkerAutoCompact(job *workerCompactJob, wakeOnDone bool) {
	started := time.Now()
	attempted := false
	finalStatus := ""
	var finalCompSeq uint64

	defer func() {
		job.cancel()
		sp.mu.Lock()
		finished := sp.now()
		if sp.workerCompacts[job.target] == job.state {
			job.state.active = false
			job.state.cancel = nil
			job.state.doneAt = finished
			if attempted {
				job.state.lastAt = finished
			}
		}
		if w, ok := sp.workerMatchesGenerationLocked(job.target, job.worker, job.createdAt); ok && !w.Ended && !w.Stopped {
			if finalStatus == "idle" || finalStatus == "done" {
				w.Status = finalStatus
			}
			if finalCompSeq > w.CompletionSeq {
				w.CompletionSeq = finalCompSeq
				sp.dirty = true
			}
		}
		close(job.state.done)
		sp.mu.Unlock()
		if wakeOnDone {
			sp.wakeRouterLoop()
		}
	}()

	// Pre-submit snapshot: confirm the pane is still idle, supported, and dialog-free.
	preCtx, cancelPre := context.WithTimeout(job.ctx, job.probeWait)
	before, ok := sp.readWorkerPaneSnapshot(preCtx, job.pane)
	cancelPre()
	if !ok {
		log.Printf("worker %s: pre-send auto-compact skipped (pane unreadable); continuing delivery", job.target)
		return
	}
	finalStatus, finalCompSeq = before.status, before.compSeq
	if resolveCompactKind(before.kind, job.kind) == "" {
		log.Printf("worker %s: pre-send auto-compact skipped (unsupported engine %q); continuing delivery", job.target, before.kind)
		return
	}
	if before.status == "blocked" || screenAsks(before.screen) {
		log.Printf("worker %s: pre-send auto-compact skipped (dialog active); continuing delivery", job.target)
		return
	}

	alreadyCompacting := screenCompacting(job.kind, before.screen)
	if !alreadyCompacting && ((before.status != "idle" && before.status != "done") || screenWorking(job.kind, before.screen)) {
		log.Printf("worker %s: pre-send auto-compact skipped (agent busy: status=%s); continuing delivery", job.target, before.status)
		return
	}

	beforeNotices := compactNoticeCount(before.screen)
	attempted = true

	if !alreadyCompacting {
		log.Printf("worker %s: pre-send auto-compact triggered (kind=%s usage=%d%% threshold=%d%% pane=%s)",
			job.target, job.kind, job.pct, job.threshold, job.pane)
		sp.recordWorkerCompactEvent(job, fmt.Sprintf("%s 上下文已达 %d%%，发前自动执行 /compact 压缩上下文", job.target, job.pct))

		submitCtx, cancelSubmit := context.WithTimeout(job.ctx, job.submitWait)
		err := sp.s.herdr.Prompt(submitCtx, job.pane, workerCompactCommand)
		cancelSubmit()
		if err != nil {
			checkCtx, cancelCheck := context.WithTimeout(job.ctx, job.probeWait)
			afterErr, readOK := sp.readWorkerPaneSnapshot(checkCtx, job.pane)
			cancelCheck()
			if !readOK || !screenCompacting(job.kind, afterErr.screen) {
				log.Printf("worker %s: pre-send /compact submit failed (%v); continuing delivery", job.target, err)
				sp.recordWorkerCompactEvent(job, fmt.Sprintf("%s 自动压缩未成功，已继续投递原消息", job.target))
				return
			}
			alreadyCompacting = true
			finalStatus, finalCompSeq = afterErr.status, afterErr.compSeq
		}
	} else {
		log.Printf("worker %s: pre-send auto-compact joining in-progress compaction (kind=%s usage=%d%% pane=%s)",
			job.target, job.kind, job.pct, job.pane)
	}

	sawBusy := alreadyCompacting
	waitStart := time.Now()
	completed := false

	for {
		if !sp.workerMatchesGeneration(job.target, job.worker, job.createdAt) {
			return
		}
		if job.ctx.Err() != nil {
			break
		}
		pollCtx, cancelPoll := context.WithTimeout(job.ctx, job.probeWait)
		snap, snapOK := sp.readWorkerPaneSnapshot(pollCtx, job.pane)
		cancelPoll()
		if snapOK {
			finalStatus, finalCompSeq = snap.status, snap.compSeq
			if snap.status == "blocked" || screenAsks(snap.screen) {
				log.Printf("worker %s: pre-send auto-compact aborted (dialog appeared); continuing delivery", job.target)
				return
			}
			compactingNow := screenCompacting(job.kind, snap.screen)
			workingNow := snap.status == "working" || screenWorking(job.kind, snap.screen)
			if compactingNow || workingNow {
				sawBusy = true
			} else if snap.status == "idle" || snap.status == "done" {
				if sawBusy || snap.compSeq > before.compSeq || compactNoticeCount(snap.screen) > beforeNotices || time.Since(waitStart) >= job.startGrace {
					completed = true
					break
				}
			}
		}
		if sleepCtx(job.ctx, job.poll) != nil {
			break
		}
	}

	elapsed := time.Since(started).Round(time.Millisecond)
	if completed {
		afterCtx, cancelAfter := context.WithTimeout(context.Background(), time.Second)
		after := sp.readWorkerContextUsage(afterCtx, job.kind, job.pane, job.session, job.cwd)
		cancelAfter()
		if after.Window > 0 && after.Used > 0 {
			log.Printf("worker %s: pre-send auto-compact completed in %s (kind=%s usage=%d%%->%d%%)",
				job.target, elapsed, job.kind, job.pct, after.Pct())
		} else {
			log.Printf("worker %s: pre-send auto-compact completed in %s (kind=%s usage=%d%%)",
				job.target, elapsed, job.kind, job.pct)
		}
		return
	}

	if sp.workerMatchesGeneration(job.target, job.worker, job.createdAt) {
		log.Printf("worker %s: pre-send auto-compact timed out after %s (kind=%s usage=%d%%); continuing delivery",
			job.target, elapsed, job.kind, job.pct)
		sp.recordWorkerCompactEvent(job, fmt.Sprintf("%s 自动压缩超时，已继续投递原消息", job.target))
	}
}

func (sp *Super) recordWorkerCompactEvent(job *workerCompactJob, text string) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if w, ok := sp.workerMatchesGenerationLocked(job.target, job.worker, job.createdAt); ok && !w.Ended && !w.Stopped {
		e := sp.addEntryLocked("event", job.thread, text, job.target, "info")
		e.Topic = job.topic
	}
}

func (sp *Super) readWorkerPaneSnapshot(ctx context.Context, pane string) (workerPaneSnapshot, bool) {
	if pane == "" || sp.s == nil || sp.s.herdr == nil {
		return workerPaneSnapshot{}, false
	}
	var info struct {
		Agent Agent `json:"agent"`
	}
	if err := sp.s.herdr.Call(ctx, "agent.get", map[string]any{"target": pane}, &info); err != nil {
		return workerPaneSnapshot{}, false
	}
	res, err := sp.s.herdr.Read(ctx, pane, "recent", "text", promptReadLines)
	if err != nil {
		return workerPaneSnapshot{}, false
	}
	snap := workerPaneSnapshot{
		kind:    deref(info.Agent.Agent),
		status:  info.Agent.AgentStatus,
		seq:     info.Agent.StateSeq,
		compSeq: info.Agent.CompletionSeq,
		screen:  res.Text,
	}
	if info.Agent.Session != nil {
		snap.session = sessionID(info.Agent.Session.Kind, info.Agent.Session.Value)
	}
	return snap, true
}

func (sp *Super) readWorkerContextUsage(ctx context.Context, kind, pane, session, cwd string) ctxUsage {
	if sp.workerUsageFn != nil {
		return sp.workerUsageFn(ctx, kind, pane, session, cwd)
	}
	return sp.workerContextUsage(ctx, kind, pane, session, cwd)
}

func (sp *Super) workerContextUsage(ctx context.Context, kind, pane, session, cwd string) ctxUsage {
	if pane == "" || sp.s == nil || sp.s.herdr == nil {
		return ctxUsage{}
	}
	kind = externalKinds[kind]
	if kind == "" {
		return ctxUsage{}
	}
	local, machine := split(pane)
	if session == "" && (kind == "claude" || (kind == "codex" && machine != "")) {
		var info struct {
			Agent agentDetail `json:"agent"`
		}
		if err := sp.s.herdr.Call(ctx, "agent.get", map[string]any{"target": pane}, &info); err == nil && info.Agent.Session != nil {
			session = sessionID(info.Agent.Session.Kind, info.Agent.Session.Value)
		}
	}
	if kind == "claude" && session == "" {
		return ctxUsage{}
	}
	if machine == "" {
		return sp.s.contextFor(ctx, kind, session, local, cwd, 0)
	}
	client, err := sp.s.herdr.Client(machine)
	if err != nil {
		return ctxUsage{}
	}
	q := url.Values{"kind": {kind}, "session": {session}, "pane": {local}, "cwd": {cwd}}
	var u ctxUsage
	if err := nodeJSON(ctx, client, http.MethodGet, "/api/context?"+q.Encode(), nil, &u); err != nil {
		log.Printf("worker context (%s): %v", pane, err)
		return ctxUsage{}
	}
	return u
}

func compactNoticeCount(screen string) int {
	if screen == "" {
		return 0
	}
	return len(compactSettledRe.FindAllStringIndex(screen, -1))
}
