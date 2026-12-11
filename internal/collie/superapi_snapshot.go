package collie

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
)

// ---------------------------------------------------------------- snapshot

type routerView struct {
	Alive  bool   `json:"alive"`
	Status string `json:"status"`
	PaneID string `json:"pane_id,omitempty"`
	Kind   string `json:"kind"`
	// How full its context is (percent), and when it rotates to a fresh session.
	Context  int    `json:"context,omitempty"`
	Used     int    `json:"used,omitempty"`   // tokens in its window now
	Window   int    `json:"window,omitempty"` // of how many
	RotateAt int    `json:"rotate_at"`
	Handover bool   `json:"handover,omitempty"`
	Problem  string `json:"problem,omitempty"`
	SwitchTo string `json:"switch_to,omitempty"`
	Dreaming bool   `json:"dreaming,omitempty"`
	// It has already replied this turn, and is only wrapping up (memory…).
	Replied   bool `json:"replied,omitempty"`
	HumanTurn bool `json:"human_turn,omitempty"`
	// The model and effort it runs with ("" = the agent's own default), and
	// whether the settings have changed since it started.
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
	Pending bool   `json:"pending,omitempty"`
	// The launch selections, before the agent's logs resolve any defaults.
	LaunchModel  string `json:"launch_model"`
	LaunchEffort string `json:"launch_effort"`
	// The computer it runs on ("" for the hub's own) and the alias it was
	// started through; while asleep, where and how it will start.
	Machine string `json:"machine"`
	Alias   string `json:"alias,omitempty"`
}

type superView struct {
	Leaders []leaderView `json:"leaders,omitempty"`
	Router  routerView   `json:"router"`
	Read    mainChatRead `json:"read"`
	Entries []*Entry     `json:"entries"`
	Earlier bool         `json:"earlier,omitempty"` // older chat than Entries: /api/super/earlier
	// Pending: Collie's --opt and --check messages in chat:main still waiting on the human.
	Pending []PendingItem `json:"pending"`
	// InboxPending: unread, unmuted external conversations still awaiting review.
	InboxPending []InboxPendingItem `json:"inbox_pending,omitempty"`
	// Pinned: messages in chat:main manually pinned by the human until unpinned.
	Pinned          []PinnedItem                `json:"pinned"`
	Workers         []*Worker                   `json:"workers"`
	ResourceAlerts  []resourceAlertView         `json:"resource_alerts,omitempty"`
	OfflineReceipts []deliveryReceipt           `json:"offline_receipts,omitempty"`
	LateReceipts    map[string]*deliveryReceipt `json:"late_receipts,omitempty"`
	LateSummaries   map[string]*Entry           `json:"late_summaries,omitempty"`
	Queued          int                         `json:"queued"`
	// QueuedRouter: those waiting for Collie itself, not for a worker.
	QueuedRouter int           `json:"queued_router"`
	QuietChat    bool          `json:"quiet_chat,omitempty"`
	Stashed      []StashedItem `json:"stashed"`
	Paused       bool          `json:"paused"`
	WorkerTitle  string        `json:"worker_title,omitempty"`
	// Workbench: the 工作台 is turned on in 接入 (its entry shows).
	Workbench bool `json:"workbench"`
	// Knowledge-base experiment. KB is only true while the experiment is
	// fully on; the browser gates the whole entry on this strict equality so
	// starting/error/stopping states never leak the archive.
	KB       bool   `json:"kb"`
	KBRev    uint64 `json:"kb_rev,omitempty"`
	KBStatus string `json:"kb_status,omitempty"`
	// TopicsGoals is always true in snapshots so already-open pre-upgrade
	// browser tabs keep topics and goals visible until refreshed; Topics lists
	// the main chat's topics (topics.go).
	TopicsGoals bool        `json:"topics_goals,omitempty"`
	Topics      []topicView `json:"topics,omitempty"`
	// Follow: the next time Collie set itself to look at something again.
	Follow *followView `json:"follow,omitempty"`
	// Ended worker capping: beyond the newest endedWorkerSnapshotCap ended
	// workers only a compact index is sent; workers=all restores the full list.
	EndedWorkersTotal   int                     `json:"ended_workers_total,omitempty"`
	EndedWorkersOmitted int                     `json:"ended_workers_omitted,omitempty"`
	EndedWorkerIndex    []endedWorkerIndexEntry `json:"ended_worker_index,omitempty"`
}

// endedWorkerSnapshotCap bounds how many recently ended workers keep their
// full records in a default snapshot. Older ones survive as a compact index.
const endedWorkerSnapshotCap = 15

// endedWorkerIndexCap bounds the compact index itself so an extreme burst of
// worker endings cannot turn the snapshot into an unbounded payload; workers
// beyond it remain available through workers=all and the detail endpoint.
const endedWorkerIndexCap = 200

// endedWorkerIndexEntry carries identity and scheduling metadata without the
// heavy task/report/note texts of a full worker.
type endedWorkerIndexEntry struct {
	Name      string    `json:"name"`
	Kind      string    `json:"kind,omitempty"`
	Machine   string    `json:"machine,omitempty"`
	Status    string    `json:"status"`
	Ended     bool      `json:"ended"`
	PaneID    string    `json:"pane_id,omitempty"`
	Session   string    `json:"session,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	EndedAt   time.Time `json:"ended_at,omitempty"`
	Topic     string    `json:"topic,omitempty"`
	Thread    string    `json:"thread,omitempty"`
}

// splitSnapshotWorkers keeps every active worker and, unless all is requested,
// caps ended workers to the newest endedWorkerSnapshotCap entries while
// returning compact metadata for the omitted ones.
func splitSnapshotWorkers(workers []*Worker, all bool) (kept []*Worker, index []endedWorkerIndexEntry, totalEnded, omitted int) {
	active := make([]*Worker, 0, len(workers))
	ended := make([]*Worker, 0)
	for _, w := range workers {
		if w.Ended {
			ended = append(ended, w)
		} else {
			active = append(active, w)
		}
	}
	totalEnded = len(ended)
	sort.SliceStable(ended, func(i, j int) bool {
		ri, rj := ended[i].retentionStart(), ended[j].retentionStart()
		if !ri.Equal(rj) {
			return ri.After(rj)
		}
		return ended[i].Name < ended[j].Name
	})
	headEnded := ended
	if !(all || len(ended) <= endedWorkerSnapshotCap) {
		headEnded = ended[:endedWorkerSnapshotCap]
		rest := ended[endedWorkerSnapshotCap:]
		if len(rest) > endedWorkerIndexCap {
			rest = rest[:endedWorkerIndexCap]
		}
		index = make([]endedWorkerIndexEntry, 0, len(rest))
		for _, w := range rest {
			index = append(index, endedWorkerIndexEntry{
				Name: w.Name, Kind: w.Kind, Machine: w.Machine, Status: w.Status,
				Ended: w.Ended, PaneID: w.PaneID, Session: w.Session, CreatedAt: w.CreatedAt,
				EndedAt: w.EndedAt, Topic: w.Topic, Thread: w.Thread,
			})
		}
		omitted = len(ended) - endedWorkerSnapshotCap
	}
	kept = make([]*Worker, 0, len(active)+len(headEnded))
	kept = append(kept, active...)
	kept = append(kept, headEnded...)
	return kept, index, totalEnded, omitted
}

// workerSummary is the worker data needed by the browser for status badges,
// task and history links, and the session's model and alias.
// Keep these fields in sync with the browser's sup.workers reads.
type workerSummary struct {
	Name         string     `json:"name"`
	Kind         string     `json:"kind"`
	Status       string     `json:"status"`
	QuietAsk     bool       `json:"quiet_ask,omitempty"`
	AskMuted     bool       `json:"ask_muted,omitempty"`
	Recovery     string     `json:"recovery,omitempty"`
	ErrorRetries int        `json:"error_retries,omitempty"`
	LastError    string     `json:"last_error,omitempty"`
	Searchable   bool       `json:"searchable,omitempty"`
	PaneID       string     `json:"pane_id,omitempty"`
	Machine      string     `json:"machine,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	BusySince    time.Time  `json:"busy_since,omitzero"`
	Ended        bool       `json:"ended,omitempty"`
	Session      string     `json:"session,omitempty"`
	Alias        *string    `json:"alias,omitempty"`
	Run          *[2]string `json:"run,omitempty"`
	Topic        string     `json:"topic,omitempty"`
	Thread       string     `json:"thread,omitempty"`
}

func summarizeWorkers(list []*Worker) []workerSummary {
	workers := make([]workerSummary, 0, len(list))
	for _, w := range list {
		workers = append(workers, workerSummary{
			Name: w.Name, Kind: w.Kind, Status: workerDisplayStatus(w), QuietAsk: w.quietAsk, AskMuted: w.askMuted, Recovery: w.recovery(), ErrorRetries: w.ErrorRetries, LastError: w.LastError, PaneID: w.PaneID, Machine: w.Machine, CreatedAt: w.CreatedAt, BusySince: w.BusySince,
			Searchable: w.searchableTask(), Ended: w.Ended, Session: w.Session, Alias: w.Alias, Run: w.Run, Topic: w.Topic, Thread: w.Thread,
		})
	}
	return workers
}

// wireView keeps the existing complete worker records for API clients and
// omits task prompts and reports from the browser's snapshots and events.
func (v superView) wireView(summary bool) any {
	if !summary {
		return v
	}
	return struct {
		superView
		Workers []workerSummary `json:"workers"`
	}{superView: v, Workers: summarizeWorkers(v.Workers)}
}

type dialogActivity struct {
	At   time.Time `json:"at"`
	Sig  string    `json:"sig,omitempty"`
	Done bool      `json:"done"`
}

type superActivity struct {
	Cards   map[string]time.Time      `json:"cards"`
	Dialogs map[string]dialogActivity `json:"dialogs"`
}

// superCompactView is the companion snapshot returned when entries=0: it omits
// chat entries and browser-only fields while preserving the fields and entry
// activity timestamps consumed by mobile clients.
type superCompactView struct {
	Leaders             []leaderView            `json:"leaders,omitempty"`
	Pending             []PendingItem           `json:"pending"`
	InboxPending        []InboxPendingItem      `json:"inbox_pending,omitempty"`
	Workers             any                     `json:"workers"`
	ResourceAlerts      []resourceAlertView     `json:"resource_alerts,omitempty"`
	Workbench           bool                    `json:"workbench"`
	KB                  bool                    `json:"kb"`
	KBRev               uint64                  `json:"kb_rev,omitempty"`
	KBStatus            string                  `json:"kb_status,omitempty"`
	Activity            superActivity           `json:"activity"`
	EndedWorkersTotal   int                     `json:"ended_workers_total,omitempty"`
	EndedWorkersOmitted int                     `json:"ended_workers_omitted,omitempty"`
	EndedWorkerIndex    []endedWorkerIndexEntry `json:"ended_worker_index,omitempty"`
}

type followView struct {
	Next     time.Time `json:"next"`
	NextText string    `json:"next_text"` // what it will look at then
}

func (s *Server) superState(ctx context.Context) superView {
	return s.superStateWindow(ctx, false, false)
}

func (s *Server) superStateWindow(ctx context.Context, startup, allWorkers bool) superView {
	sp := s.sup
	sp.mu.Lock()
	timeout := superLiveAgentsColdTimeout
	if sp.hasFreshRouterCacheLocked(time.Now()) {
		timeout = superLiveAgentsTimeout
	}
	sp.mu.Unlock()
	liveCtx, cancel := context.WithTimeout(withCachedLists(ctx), timeout)
	res := sp.liveAgentsDetailed(liveCtx)
	cancel()
	wb := s.workbenchOn() // before sp.mu: an extension's setting may ask where Collie runs
	inboxPend := s.inboxPending()
	resourceAlerts := sp.resourceAlertViews(time.Now())
	sp.mu.Lock()
	defer sp.mu.Unlock()
	now := time.Now()
	expectedMachine := sp.routerOnLocked()
	// conn.SetDeadline(dl) can wake just before context.WithTimeout flips
	// liveCtx.Err(), so rely on the per-machine timeout signal directly.
	targetTimedOut := ctx.Err() == nil && res.timedOut[expectedMachine]
	var routerLive liveAgent
	var routerAlive bool
	if res.ok && sp.routerIdentityCurrentLocked(res.identity, res.sampledAt[expectedMachine]) {
		if a, ok := res.byName[routerName]; ok {
			if sp.routerLiveSampleValidLocked(res.identity, a, res.sampledAt[expectedMachine]) {
				routerLive, routerAlive = a, true
			}
		} else if !res.answered[expectedMachine] && targetTimedOut {
			routerLive, routerAlive = sp.cachedRouterLiveLocked(now)
		}
	} else if !res.ok && targetTimedOut {
		routerLive, routerAlive = sp.cachedRouterLiveLocked(now)
	}
	v := superView{Router: routerView{Kind: sp.st.Settings.RouterKind, Status: "asleep"}, Paused: sp.st.Settings.Paused, WorkerTitle: normalizeWorkerTitle(sp.st.Settings.WorkerTitle), Workbench: wb, ResourceAlerts: resourceAlerts}
	if routerAlive {
		v.Router = routerView{Alive: true, Status: routerLive.Status, PaneID: routerLive.Pane, Kind: routerLive.Kind}
		if s.paneActivity(routerLive.Pane, routerLive.Kind, routerLive.Status) == compacting {
			v.Router.Status = compacting
		}
		if asked := sp.routerStartedAtLocked(); v.Router.Status == "working" && !asked.IsZero() {
			for i := len(sp.st.Entries) - 1; i >= 0 && !sp.st.Entries[i].At.Before(asked); i-- {
				if r := sp.st.Entries[i].Role; r == "collie" || r == "user" {
					v.Router.Replied = r == "collie" // unless the human has said more since
					break
				}
			}
		}
	} else if sp.routerLaunching {
		v.Router.Status = "starting"
	}
	v.QuietChat = sp.st.Settings.QuietChat
	if v.QuietChat && (v.Router.Status == "working" || v.Router.Status == compacting) {
		if turn := sp.routerTurn; turn != nil && turn.Pane == v.Router.PaneID && !sp.routerStartedAtLocked().IsZero() {
			human, unanswered := sp.quietChatTurnLocked(turn)
			v.Router.HumanTurn = human
			v.Router.Replied = human && len(unanswered) == 0
		}
	}
	u := sp.routerUsage
	v.Router.Context, v.Router.Used, v.Router.Window = u.Pct(), u.Used, u.Window
	v.Router.RotateAt, v.Router.Handover = sp.rotateAtLocked(), sp.handover != nil
	v.Router.Dreaming = sp.dream != nil
	v.Router.Problem = sp.routerProblem
	if sp.routerSwitch != nil {
		v.Router.SwitchTo = sp.routerSwitch.Kind
	}
	v.Leaders = sp.leaderViewsLocked()
	st := sp.st.Settings
	v.Router.Model, v.Router.Effort = st.RouterModel, st.RouterEffort
	v.Router.LaunchModel, v.Router.LaunchEffort = st.RouterModel, st.RouterEffort
	v.Router.Machine, v.Router.Alias = st.RouterMachine, st.RouterAlias
	if v.Router.Alive {
		l := sp.routerLaunchLocked()
		v.Router.Machine, v.Router.Alias = l.Machine, l.Alias
		if run := sp.routerRunLocked(); run != nil {
			v.Router.Model, v.Router.Effort = run[0], run[1]
			v.Router.LaunchModel, v.Router.LaunchEffort = run[0], run[1]
			v.Router.Pending = *run != [2]string{st.RouterModel, st.RouterEffort} || kinds[v.Router.Kind] != kinds[st.RouterKind] || l.Machine != st.RouterMachine || l.Alias != st.RouterAlias
		}
		if o := l.Options; o != nil {
			v.Router.Pending = v.Router.Pending || !slices.Equal(o.Args, st.RouterArgs) || o.AskPermissions != st.AskPermissions
		}
		// What its latest reply used, when it says: an alias or the agent's
		// own default may pick what the settings leave open.
		if u.Model != "" {
			v.Router.Model, v.Router.Effort = u.Model, cmp.Or(u.Effort, v.Router.Effort)
		}
	}
	if sp.dream != nil {
		v.Router.Status = "dreaming"
	}
	es := sp.st.Entries
	if len(es) > superSnapshotEntries {
		es = es[len(es)-superSnapshotEntries:]
		v.Earlier = true
	}
	if startup {
		first := startupChatStart(es)
		es = es[first:]
		v.Earlier = v.Earlier || first > 0
	}
	machines := s.receiptMachines()
	v.Entries = sp.receiptEntriesLocked(es, machines, nil)
	v.OfflineReceipts = sp.offlineReceiptsLocked(machines)
	v.LateReceipts = sp.lateReceiptViewsLocked(time.Now(), machines)
	v.LateSummaries = sp.lateSummaryViewsLocked(time.Now(), machines)
	v.Read = sp.mainRead
	v.Pending = sp.pendingLocked(time.Now())
	if v.Pending == nil {
		v.Pending = []PendingItem{}
	}
	v.Stashed = sp.notifyStashItemsLocked()
	v.InboxPending = inboxPend
	v.TopicsGoals, v.Topics = true, sp.topicViewsLocked(v.Pending)
	v.Pinned = sp.pinnedLocked()
	if v.Pinned == nil {
		v.Pinned = []PinnedItem{}
	}
	workers, endedIndex, endedTotal, endedOmitted := splitSnapshotWorkers(sp.snapshotWorkersLocked(now, allWorkers), allWorkers)
	v.Workers = workers
	v.EndedWorkerIndex = endedIndex
	v.EndedWorkersTotal = endedTotal
	v.EndedWorkersOmitted = endedOmitted
	v.Follow = sp.followLocked()
	v.KB, v.KBRev, v.KBStatus = sp.kbViewLocked()
	for _, t := range sp.st.Triggers {
		if t.Status == "queued" && !t.HoldForHuman {
			v.Queued++
			if len(t.Targets) == 0 || slices.Contains(t.Targets, routerName) {
				v.QueuedRouter++
			}
		}
	}
	return v
}

func (sp *Super) workerActiveBusyLocked(w *Worker) bool {
	if w == nil || w.Ended {
		return false
	}
	if w.compacting {
		return true
	}
	switch w.Status {
	case "working", compacting, "starting":
		return true
	case "blocked":
		return sp.workerAskQuietLocked(w)
	default:
		return false
	}
}

func (sp *Super) snapshotWorkersLocked(now time.Time, allWorkers bool) []*Worker {
	workers := []*Worker{}
	for _, w := range sp.st.Workers {
		// The 12-hour retention window only applies to default snapshots;
		// workers=all callers need the complete history.
		if !allWorkers && w.Ended && now.Sub(w.retentionStart()) >= 12*time.Hour {
			continue
		}
		cp := cloneWorker(w)
		if !w.Ended && w.compacting {
			cp.Status = compacting
		}
		cp.quietAsk = !w.Ended && cp.Status == "blocked" && sp.workerAskQuietLocked(w)
		cp.askMuted = !w.Ended && cp.Status == "blocked" && !cp.quietAsk && sp.isAskMutedLocked(w.PaneID, sp.currentAskSigLocked(w.PaneID))
		if !sp.workerActiveBusyLocked(w) {
			cp.BusySince = time.Time{}
		}
		workers = append(workers, cp)
	}
	sort.Slice(workers, func(i, j int) bool {
		if !workers[i].CreatedAt.Equal(workers[j].CreatedAt) {
			return workers[i].CreatedAt.After(workers[j].CreatedAt)
		}
		return workers[i].Name < workers[j].Name
	})
	return workers
}

func buildSuperActivity(entries []*Entry, leaders []leaderView) superActivity {
	if len(entries) > superSnapshotEntries {
		entries = entries[len(entries)-superSnapshotEntries:]
	}
	cardIDs := make(map[string]bool, len(leaders))
	for _, l := range leaders {
		if l.Card != "" {
			cardIDs[l.Card] = true
		}
	}
	act := superActivity{
		Cards:   map[string]time.Time{},
		Dialogs: map[string]dialogActivity{},
	}
	for _, e := range entries {
		if e == nil || e.Removed || e.At.IsZero() || e.quietAsk() {
			continue
		}
		at := e.At.UTC()
		if cardIDs[e.ID] {
			act.Cards[e.ID] = at
		}
		if e.Ask == nil || strings.TrimSpace(e.Ask.Pane) == "" {
			continue
		}
		if prev, ok := act.Dialogs[e.Ask.Pane]; ok && at.Before(prev.At) {
			continue
		}
		act.Dialogs[e.Ask.Pane] = dialogActivity{
			At:   at,
			Sig:  e.Ask.Sig,
			Done: e.Ask.Done != nil,
		}
	}
	return act
}

func (s *Server) superCompactState(workerSummary, allWorkers bool) superCompactView {
	sp := s.sup
	wb := s.workbenchOn() // before sp.mu: an extension's setting may ask where Collie runs
	inboxPend := s.inboxPending()
	resourceAlerts := sp.resourceAlertViews(time.Now())
	sp.mu.Lock()
	defer sp.mu.Unlock()
	now := time.Now()
	leaders := sp.leaderViewsLocked()
	pending := sp.pendingLocked(now)
	if pending == nil {
		pending = []PendingItem{}
	}
	workers, endedIndex, endedTotal, endedOmitted := splitSnapshotWorkers(sp.snapshotWorkersLocked(now, allWorkers), allWorkers)
	var wireWorkers any = workers
	if workerSummary {
		wireWorkers = summarizeWorkers(workers)
	}
	kbOn, kbRev, kbStatus := sp.kbViewLocked()
	return superCompactView{
		Leaders:             leaders,
		Pending:             pending,
		InboxPending:        inboxPend,
		Workers:             wireWorkers,
		ResourceAlerts:      resourceAlerts,
		Workbench:           wb,
		KB:                  kbOn,
		KBRev:               kbRev,
		KBStatus:            kbStatus,
		Activity:            buildSuperActivity(sp.st.Entries, leaders),
		EndedWorkerIndex:    endedIndex,
		EndedWorkersTotal:   endedTotal,
		EndedWorkersOmitted: endedOmitted,
	}
}

// Start with a recent contiguous window and cap large entry bodies. Keep
// the latest chat message if a run of worker events would hide it entirely.
func startupChatStart(entries []*Entry) int {
	const startupEntries = 24
	const startupEntryBytes = 64 << 10
	first, remaining := len(entries), startupEntryBytes
	for i := len(entries) - 1; i >= max(0, len(entries)-startupEntries); i-- {
		data, err := json.Marshal(entries[i])
		if err != nil {
			return i
		}
		if len(data) > remaining && first < len(entries) {
			break
		}
		remaining -= len(data)
		first = i
	}
	for i := len(entries) - 1; i >= 0; i-- {
		if isMainChatMessage(entries[i]) {
			return min(first, i)
		}
	}
	return first
}

func (s *Server) superSnapshot(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	workerSummary := query.Get("workers") == "summary"
	allWorkers := query.Get("workers") == "all"
	if query.Get("entries") == "0" {
		writeJSON(w, 200, s.superCompactState(workerSummary, allWorkers))
		return
	}
	view := s.superStateWindow(r.Context(), query.Get("startup") == "1", allWorkers)
	writeJSON(w, 200, view.wireView(workerSummary))
}
