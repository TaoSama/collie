package collie

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"
)

const workerLaunchWait = 2 * time.Minute

var workerNameRe = regexp.MustCompile(`[^a-z0-9_-]+`)

func cleanWorkerName(name string) string {
	return strings.Trim(workerNameRe.ReplaceAllString(strings.ToLower(name), "-"), "-")
}

// Spawn starts a worker session asynchronously (start() returns at once; the
// outcome arrives later as a trigger — the async ReAct pattern).
// model and effort are launch choices for this worker; "" falls back to the
// default worker settings when kind is the default kind, else the agent's own.
// resumeFrom is what `spawn --resume` carries over from a stopped worker:
// where it ran and the conversation to open again.
func (sp *Super) resumeFrom(name string) (*Worker, error) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	w := sp.st.Workers[name]
	switch {
	case w == nil:
		return nil, launchError("configuration", fmt.Errorf("no worker named %s", name))
	case !w.Ended || w.stopping || w.launching || w.launchCleanupPending() || w.BotAgentRetiring:
		return nil, launchError("configuration", fmt.Errorf("%s is still running: `send` it instead", name))
	case w.Session == "":
		return nil, launchError("configuration", fmt.Errorf("%s left no conversation to resume; spawn a fresh worker", name))
	}
	c := *w
	return &c, nil
}

// SpawnSpec is what a worker starts with; "" takes the settings' default.
type SpawnSpec struct {
	Kind, Cwd, Task, Thread, Name, By, Machine, Model, Effort string
	// Alias launches it through one of the computer's shell aliases: nil for
	// the default worker alias (which goes with the default kind), "" for none.
	Alias              *string
	Subscribe          bool
	Resume             string
	LarkRequestTrigger string
	Conv               string // extension conversation whose first request is already queued
	Restricted         bool
	BotAgentLaunch     string
	Topic              string
}

func (sp *Super) Spawn(spec SpawnSpec) (*Worker, <-chan error, error) {
	kind, cwd, task, thread, name, by, machine, model, effort := spec.Kind, spec.Cwd, spec.Task, spec.Thread, spec.Name, normalizeWorkerCreatedBy(spec.By), spec.Machine, spec.Model, spec.Effort
	subscribe, resume := spec.Subscribe, spec.Resume
	m, err := sp.s.herdr.machine(machine)
	if err != nil {
		if spec.Conv != "" {
			return nil, nil, err
		}
		return nil, nil, launchError("retry", fmt.Errorf("machine %q is not connected", machine))
	}
	if err := sp.checkMachineResourcesForSpawn(m); err != nil {
		return nil, nil, err
	}
	cachedCores := sp.cachedAllMachineCores()
	if err := sp.checkMachineCapacity(*m, cachedCores); err != nil {
		return nil, nil, err
	}
	if kind == "" {
		kind = sp.settings().WorkerKind
	}
	if _, ok := kinds[kind]; !ok {
		return nil, nil, launchError("configuration", fmt.Errorf("unknown kind %q (claude, codex, antigravity)", kind))
	}
	releaseSession := func() {}
	if resume != "" {
		var ok bool
		releaseSession, ok = sp.s.sessionLaunches.tryAcquire(m.ID, kind, resume)
		if !ok {
			return nil, nil, launchError("configuration", fmt.Errorf("session %s is already being resumed on %s", resume, machineDisplayLabel(*m)))
		}
		if live, reason, checkErr := sp.s.checkSessionLive(context.Background(), m.ID, kind, resume); checkErr != nil {
			releaseSession()
			return nil, nil, launchError("retry", fmt.Errorf("cannot verify whether session %s is idle: %w", resume, checkErr))
		} else if live {
			releaseSession()
			return nil, nil, launchError("configuration", fmt.Errorf("cannot resume %s: %s", resume, reason))
		}
	}
	var dir string
	if spec.Restricted {
		dir, err = sp.s.restrictedWorkerDir(m, spec.Conv)
		if err != nil {
			releaseSession()
			if _, offline := sp.s.herdr.machine(machine); offline != nil {
				return nil, nil, offline
			}
			if failure := classifyLaunch(err, "", ""); failure.Category == "retry" {
				return nil, nil, failure
			}
			return nil, nil, launchError("configuration", fmt.Errorf("prepare restricted worker directory: %w", err))
		}
	} else if spec.BotAgentLaunch != "" {
		if m.Local {
			dir, err = launchDir(m.Home, cwd)
		} else {
			dir, err = sp.s.remoteDir(m, cwd)
		}
		if err != nil {
			releaseSession()
			if _, offline := sp.s.herdr.machine(machine); offline != nil {
				return nil, nil, offline
			}
			if failure := classifyLaunch(err, "", ""); failure.Category == "retry" {
				return nil, nil, failure
			}
		}
		if err != nil || dir != expandIn(m.Home, cwd) {
			releaseSession()
			return nil, nil, launchError("configuration", fmt.Errorf("无法在 %s 上使用指定的工作目录 %q", m.Name, cwd))
		}
	} else {
		if cwd == "" {
			if st := sp.settings(); m.ID == st.WorkerMachine || (m.Local && st.WorkerMachine == "") {
				cwd = st.WorkerCwd
			}
		}
		dir, err = sp.s.ensureWorkerDirOn(m, cwd)
		if err != nil {
			releaseSession()
			if _, offline := sp.s.herdr.machine(machine); offline != nil {
				err = offline
			}
			return nil, nil, classifyLaunch(err, "", "")
		}
	}
	var project *taskProject
	if !spec.Restricted && spec.Conv == "" {
		project = sp.s.workerTaskProject(m.ID, dir)
	}
	sp.mu.Lock()
	// takenLocked: herdr wants each agent's name its own, so one another
	// agent has (a session of the human's, an old worker's pane) goes to a
	// spare name. Called with sp.mu held.
	takenLocked := func(n string) bool {
		w := sp.st.Workers[n]
		return (w != nil && (!w.Ended || w.stopping || w.launching || w.launchCleanupPending() || w.BotAgentRetiring)) || sp.s.herdr.hasName(n) || n == routerName || n == sp.routerAgentLocked()
	}
	if resume != "" {
		for _, other := range sp.st.Workers {
			if other.Session == resume && other.Machine == m.ID && kinds[other.Kind] == kinds[kind] &&
				(!other.Ended || other.stopping || other.launching || other.launchCleanupPending() || other.BotAgentRetiring) {
				sp.mu.Unlock()
				releaseSession()
				return nil, nil, launchError("configuration", fmt.Errorf("%s still owns this conversation", other.Name))
			}
		}
	}
	if err := sp.checkMachineCapacityLocked(*m, cachedCores); err != nil {
		sp.mu.Unlock()
		releaseSession()
		return nil, nil, err
	}
	// Say so now, while the router can still pick another computer or kind.
	have := m.Agents
	if m.Local {
		have = localAgents(sp.s.home, false)
	}
	if have != nil && !slices.Contains(have, kinds[kind]) {
		sp.mu.Unlock()
		releaseSession()
		return nil, nil, launchError("unavailable", fmt.Errorf("%s has no %s installed (it has: %s)", m.Name, kind, strings.Join(append(have, "none")[:max(len(have), 1)], ", ")))
	}
	if thread == "" {
		thread = mainThread
	}
	if name == "" {
		base := kind
		if base == "antigravity" {
			base = "agy"
		}
		for i := 1; ; i++ {
			if n := fmt.Sprintf("%s-%d", base, i); !takenLocked(n) {
				name = n
				break
			}
		}
	}
	name = cleanWorkerName(name)
	if !nameRe.MatchString(name) || name == routerName {
		sp.mu.Unlock()
		releaseSession()
		return nil, nil, launchError("configuration", fmt.Errorf("invalid worker name %q", name))
	}
	if w := sp.st.Workers[name]; w != nil && !w.Ended && spec.Conv == "" {
		sp.mu.Unlock()
		releaseSession()
		return nil, nil, launchError("configuration", fmt.Errorf("worker %s is still running: `collie send %s …` to give it more, or spawn under another name such as %s", name, name, spareName(name, takenLocked)))
	}
	if takenLocked(name) {
		n := spareName(name, takenLocked)
		log.Printf("spawn: %q is taken in herdr; the worker is %q", name, n)
		name = n
	}
	now := time.Now()
	w := &Worker{Name: name, Kind: kind, Model: model, Effort: effort, Machine: m.ID, Cwd: dir, Project: project, Task: task, Thread: thread, CreatedBy: by, CreatedAt: now, BusySince: now, Status: "starting", Session: resume, Topic: cleanTopic(spec.Topic), launching: true}
	w.BotAgentLaunch = spec.BotAgentLaunch
	w.LarkRequestTrigger = spec.LarkRequestTrigger
	w.Conv, w.Restricted = spec.Conv, spec.Restricted
	w.AskPermissions = sp.st.Settings.AskPermissions || spec.Restricted
	where := ""
	if !m.Local {
		where = " @ " + m.Name
	}
	verb := "派出"
	if resume != "" {
		verb = "续上"
	}
	label := fmt.Sprintf("%s %s（%s%s）：%s", verb, name, kind, where, clip(firstLine(task), 120))
	bin := sp.machineBin(m)
	var initial *Trigger
	if thread == mainThread && spec.Conv == "" {
		e := &Entry{ID: sp.st.nextID("e"), Role: "event", Thread: thread, Text: label, At: w.CreatedAt, Ref: name, Tone: "spawn", Topic: w.Topic}
		t, th := sp.prepareTriggerLocked("system", thread, routerName, workerBrief(bin, w), "", name, name)
		if subscribe && !slices.Contains(th.Subscribers, name) {
			th.Subscribers = append(th.Subscribers, name)
		}
		trackReceipt(e, t, name, m.ID)
		t.Receipt.State = "launching"
		if err := sp.commitTriggerLocked(t, th, e, w); err != nil {
			sp.mu.Unlock()
			releaseSession()
			return nil, nil, fmt.Errorf("save dispatch: %w", err)
		}
		initial = t
	} else {
		if subscribe {
			th := sp.threadLocked(thread)
			if !slices.Contains(th.Subscribers, name) {
				th.Subscribers = append(th.Subscribers, name)
			}
		}
		sp.addEntryLocked("event", thread, label, name, "spawn").Topic = w.Topic
	}
	sp.st.Workers[name] = w
	sp.touchWorkerActivityLocked(name, w.CreatedAt)

	// The default alias, model and effort go with the default kind. The
	// default model only with the default alias: settings take it from that
	// alias, and another one (or none) brings (or leaves) its own.
	def, aliasName := kinds[kind] == kinds[sp.st.Settings.WorkerKind], ""
	if def {
		aliasName = sp.st.Settings.WorkerAlias
	}
	if spec.Restricted {
		aliasName = ""
	} else if spec.Alias != nil {
		aliasName = *spec.Alias
	}
	if spec.BotAgentLaunch == "" && def && aliasName == sp.st.Settings.WorkerAlias {
		if model == "" {
			model = sp.st.Settings.WorkerModel
		}
		if effort == "" {
			effort = sp.st.Settings.WorkerEffort
		}
	}
	runModel := model
	if aliasName != "" {
		runModel = "" // the alias's own (aliasArgs drops --model); a plain fallback keeps it
	}
	w.Run, w.Alias = &[2]string{runModel, effort}, &aliasName
	ask := w.AskPermissions
	createdAt := w.CreatedAt
	delete(sp.lastScreen, name)
	spawnCtx, spawnCancel := context.WithTimeout(context.Background(), workerLaunchWait)
	sp.registerWorkerSpawnLocked(w, spawnCancel)
	sp.mu.Unlock()
	wargs := withBypass(modelArgs(kind, model, effort), kind, ask)
	if spec.Restricted {
		wargs = append(wargs, restrictedWorkerArgs(kinds[kind])...)
	}

	// started answers whoever is still waiting on the spawn (superSpawn waits
	// a few seconds): a failure it hears it can say at once, as the spawn's
	// own error, instead of as an event after it already said "started".
	started := make(chan error)
	if spec.Conv != "" {
		started = make(chan error, 1)
	}
	tell := func(err error) bool {
		select {
		case started <- err:
			return true
		default:
			return false
		}
	}
	go func() {
		defer func() {
			releaseSession()
			spawnCancel()
			sp.mu.Lock()
			sp.clearWorkerSpawnLocked(w)
			sp.mu.Unlock()
		}()
		var createdPane, createdWS string
		ctx := withWorkspaceCreatedCallback(spawnCtx, func(pID, wID string) {
			if pID != "" {
				createdPane = pID
			}
			if wID != "" {
				createdWS = wID
			}
			sp.mu.Lock()
			cur, sameGen := sp.workerMatchesGenerationLocked(name, w, createdAt)
			bound := false
			if sameGen && !cur.Stopped && !cur.Ended {
				if pID != "" && cur.PaneID == "" {
					cur.PaneID = pID
					bound = true
				}
				if wID != "" && cur.WorkspaceID == "" {
					cur.WorkspaceID = wID
					bound = true
				}
				if bound {
					sp.markWorkerPanePublishedLocked(cur)
					sp.changed()
				}
			}
			hasDB := sp.db != nil
			sp.mu.Unlock()
			if bound && hasDB {
				sp.flush()
			}
		})
		// codex's resume is a subcommand: it goes first, the flags after it.
		args := append(resumeArgs(kinds[kind], resume), wargs...)
		if kinds[kind] == "claude" && !spec.Restricted {
			// Reporting back is part of the job; don't make it a permission prompt.
			args = append(args, "--allowedTools", strings.Join(collieAllow(bin), ","))
		}
		var alias *LauncherAlias
		var pane, ws string
		var err error
		if spec.BotAgentLaunch != "" && aliasName != "" {
			alias, err = sp.s.aliasOn(ctx, m.ID, aliasName, kinds[kind])
		} else {
			alias = sp.launchAlias(ctx, m.ID, aliasName, kinds[kind], name)
		}
		if err == nil {
			pane, ws, err = sp.s.startAgentAs(ctx, m.ID, kinds[kind], name, dir, name, alias, args)
		}
		if pane == "" {
			pane = createdPane
		}
		if ws == "" {
			ws = createdWS
		}
		var he *HerdrError
		blocked := err != nil && errors.As(err, &he) && he.Code == "agent_not_ready"
		if pane != "" && (err == nil || blocked) && sp.workerMatchesGeneration(name, w, createdAt) {
			sp.s.herdr.RememberRun(pane, aliasModel(alias, model), effort)
			go sp.s.raiseWorkerPaneOOMScoreAdj(context.Background(), pane, name)
		}
		var failure *workerLaunchError
		announce := true
		if err != nil && !blocked {
			taken := nameTaken(err)
			announce = !taken && !(spec.Conv != "" && he != nil && he.Code == "machine_offline")
			if taken {
				sp.mu.Lock()
				err = fmt.Errorf("%w (spawn again under another name such as %s)", err, spareName(name, takenLocked))
				sp.mu.Unlock()
			}
			tail := ""
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			switch {
			case !announce && ws != "":
				pane, ws = sp.cleanupFailedLaunchPane(cleanupCtx, name, kind, resume, pane, ws, w, createdAt)
			case pane != "":
				tail = sp.paneTail(cleanupCtx, pane)
			}
			cancel()
			failure = classifyLaunch(err, pane, tail)
		}
		sp.mu.Lock()
		_, sameGen := sp.workerMatchesGenerationLocked(name, w, createdAt)
		if !sameGen || w.Stopped || w.Ended {
			closedByStop := sp.workerPaneClosedByStopLocked(w)
			published := sp.workerPanePublishedLocked(w)
			if closedByStop || published {
				// Published panes are closed only through stopWorkerSessionGuarded
				// (checking drafts, foreground activity, and session identity).
				w.launching = false
				sp.mu.Unlock()
				tell(errors.New("worker was stopped during launch"))
				return
			}
			stopped := *w
			stopped.WorkspaceID = ws
			if sameGen && w.Stopped {
				w.PaneID = ""
				w.WorkspaceID = ws
				sp.changed()
			}
			cur := sp.st.Workers[name]
			ownsWS := !sameGen && cur != nil && ws != "" && cur.WorkspaceID == ws
			sp.mu.Unlock()
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			var cleanupErr error
			if ws != "" && !ownsWS {
				cleanupErr = sp.s.herdr.closeUnpublishedWorkerPane(cleanupCtx, stopped)
			}
			cancel()
			sp.mu.Lock()
			w.launching = false
			_, stillSame := sp.workerMatchesGenerationLocked(name, w, createdAt)
			if cleanupErr != nil {
				log.Printf("clean up stopped launch %s: %v", name, cleanupErr)
			} else if stillSame && w.Stopped {
				w.WorkspaceID = ""
				sp.changed()
			}
			sp.mu.Unlock()
			tell(errors.New("worker was stopped during launch"))
			return
		}
		w.launching = false
		w.PaneID, w.WorkspaceID = pane, ws
		if failure != nil {
			msg := sp.recordLaunchFailureLocked(w, failure, announce)
			if initial != nil {
				sp.failReceiptsLocked([]*Trigger{initial}, failure.Title, pane)
			}
			sp.mu.Unlock()
			log.Printf("worker %s failed to start: %s", name, failure.Title)
			if !tell(failure) {
				sp.Ingest("worker", thread, name, msg, "", "", name)
			}
			return
		}
		w.RestrictedLaunch = spec.Restricted
		w.Status = "idle"
		w.BusySince = time.Time{}
		if blocked {
			w.Status = "blocked"
			if !sp.workerAskQuietLocked(w) {
				w.busyPhase = busyPhaseHumanPaused
			}
		}
		if initial != nil {
			if !sp.updateDeliveryStateLocked([]*Trigger{initial}, nil, w, nil, func(t *Trigger) {
				receipt := *t.Receipt
				receipt.State = ""
				t.Receipt = &receipt
			}) {
				// The ordinary state flush will retry the write.
				initial.Receipt.State = ""
			}
		}
		// The task brief waits if the worker is stuck on a startup dialog.
		if initial == nil && spec.Conv == "" {
			sp.ingestLocked("system", thread, routerName, workerBrief(bin, w), "", name, name)
		}
		sp.changed()
		sp.mu.Unlock()
		tell(nil)
	}()
	return w, started, nil
}

func isBlockedReport(text string) bool {
	s := strings.TrimSpace(text)
	if len(s) < len("BLOCKED:") || !strings.EqualFold(s[:len("BLOCKED")], "BLOCKED") {
		return false
	}
	rest := strings.TrimLeft(s[len("BLOCKED"):], " \t")
	return strings.HasPrefix(rest, ":") || strings.HasPrefix(rest, "：")
}

func (sp *Super) Report(ctx context.Context, name, text string) error {
	return sp.report(ctx, name, text, "")
}

func (sp *Super) report(ctx context.Context, name, text, ref string) error {
	sp.mu.Lock()
	w := sp.st.Workers[name]
	if w == nil {
		sp.mu.Unlock()
		return fmt.Errorf("%w %s", errUnknownWorker, name)
	}
	var run *runInfo
	if w.LarkRequestTrigger != "" {
		snapshot := *w
		sp.mu.Unlock()
		info := sp.workerRunInfo(ctx, &snapshot)
		sp.mu.Lock()
		if sp.st.Workers[name] != w || w.LarkRequestTrigger != snapshot.LarkRequestTrigger {
			sp.mu.Unlock()
			return fmt.Errorf("worker %s changed while recording its report", name)
		}
		run = &info
	}
	defer sp.mu.Unlock()
	updated := *w
	updated.LastReport, updated.ReportAt = text, time.Now()
	updated.clearResume()
	t, th := sp.prepareTriggerLocked("worker", w.Thread, name, fmt.Sprintf("report from %s:\n%s", name, text), "", "", name)
	t.LarkRequestTrigger, t.LarkReplyRun = w.LarkRequestTrigger, run
	tone := "done"
	if isBlockedReport(text) {
		tone = "blocked"
	}
	e := &Entry{ID: sp.st.nextID("e"), Role: "event", Thread: w.Thread, Text: name + " 回报：" + clip(text, 160), At: updated.ReportAt, Ref: name, Tone: tone}
	if err := sp.commitTriggerLocked(t, th, e, &updated); err != nil {
		return err
	}
	*w = updated
	sp.touchWorkerActivityLocked(name, updated.ReportAt)
	if ref == "" {
		ref = w.LarkRequestTrigger
	}
	if w.PaneID != "" {
		sp.confirmReferencedReceiptLocked(ref, name, w.PaneID, e.At)
	}
	return nil
}

func (sp *Super) workerByPane(pane string) string {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.workerByPaneLocked(pane)
}
