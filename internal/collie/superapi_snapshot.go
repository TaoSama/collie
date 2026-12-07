package collie

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	superLiveAgentsTimeout     = 2 * time.Second
	superLiveAgentsColdTimeout = 5 * time.Second
	routerLiveCacheTTL         = 15 * time.Second
)

type routerLiveCache struct {
	agent    liveAgent
	machine  string
	name     string
	gen      uint64
	closeSeq uint64
	at       time.Time
}

type routerCacheIdentity struct {
	gen      uint64
	machine  string
	name     string
	closeSeq uint64
}

func (sp *Super) herdrCloseSeq() uint64 {
	if sp.s == nil || sp.s.herdr == nil {
		return 0
	}
	return sp.s.herdr.closeSeq.Load()
}

func (sp *Super) herdrCloseAt() time.Time {
	if sp.s == nil || sp.s.herdr == nil {
		return time.Time{}
	}
	if ns := sp.s.herdr.closeAt.Load(); ns > 0 {
		return time.Unix(0, ns)
	}
	return time.Time{}
}

func (sp *Super) invalidateRouterLiveLocked() {
	sp.routerCacheGen++
	sp.routerInvalidatedAt = time.Now()
	sp.routerLiveKnown = false
	sp.lastRouterLive = nil
}

func (sp *Super) routerCacheIdentity() routerCacheIdentity {
	closeSeq := sp.herdrCloseSeq()
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return routerCacheIdentity{
		gen: sp.routerCacheGen, machine: sp.routerOnLocked(),
		name: sp.routerAgentLocked(), closeSeq: closeSeq,
	}
}

func (sp *Super) routerSampleValidLocked(id routerCacheIdentity, sampledAt time.Time) bool {
	if sp.routerCacheGen != id.gen || sp.routerOnLocked() != id.machine ||
		sp.routerAgentLocked() != id.name || sp.herdrCloseSeq() != id.closeSeq {
		return false
	}
	if !sampledAt.IsZero() {
		if !sp.routerInvalidatedAt.IsZero() && sampledAt.Before(sp.routerInvalidatedAt) {
			return false
		}
		if closeAt := sp.herdrCloseAt(); !closeAt.IsZero() && sampledAt.Before(closeAt) {
			return false
		}
	}
	return true
}

func (sp *Super) recordRouterLive(id routerCacheIdentity, byName map[string]liveAgent, answered map[string]bool, sampledAt map[string]time.Time) {
	now := time.Now()
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if !sp.routerSampleValidLocked(id, sampledAt[id.machine]) {
		return
	}
	if a, ok := byName[routerName]; ok {
		if machineOf(a.Pane) != id.machine {
			return
		}
		cp := a
		sp.lastRouterLive = &routerLiveCache{
			agent: cp, machine: id.machine, name: id.name,
			gen: id.gen, closeSeq: id.closeSeq, at: now,
		}
		sp.routerLiveKnown = true
		sp.routerLiveKnownAt = now
		sp.routerLiveClose = id.closeSeq
		return
	}
	if answered[id.machine] {
		sp.lastRouterLive = nil
		sp.routerLiveKnown = true
		sp.routerLiveKnownAt = now
		sp.routerLiveClose = id.closeSeq
	}
}

func (sp *Super) hasFreshRouterCacheLocked(now time.Time) bool {
	if !sp.routerLiveKnown || sp.routerLiveClose != sp.herdrCloseSeq() {
		return false
	}
	return now.Sub(sp.routerLiveKnownAt) <= routerLiveCacheTTL
}

func (sp *Super) cachedRouterLiveLocked(now time.Time) (liveAgent, bool) {
	c := sp.lastRouterLive
	if c == nil {
		return liveAgent{}, false
	}
	if c.gen != sp.routerCacheGen || c.machine != sp.routerOnLocked() ||
		c.name != sp.routerAgentLocked() || c.closeSeq != sp.herdrCloseSeq() ||
		now.Sub(c.at) > routerLiveCacheTTL {
		return liveAgent{}, false
	}
	return c.agent, true
}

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
	// Pinned: messages in chat:main manually pinned by the human until unpinned.
	Pinned          []PinnedItem                `json:"pinned"`
	Workers         []*Worker                   `json:"workers"`
	OfflineReceipts []deliveryReceipt           `json:"offline_receipts,omitempty"`
	LateReceipts    map[string]*deliveryReceipt `json:"late_receipts,omitempty"`
	Queued          int                         `json:"queued"`
	// QueuedRouter: those waiting for Collie itself, not for a worker.
	QueuedRouter int    `json:"queued_router"`
	QuietChat    bool   `json:"quiet_chat,omitempty"`
	Paused       bool   `json:"paused"`
	WorkerTitle  string `json:"worker_title,omitempty"`
	// Workbench: the 工作台 is turned on in 接入 (its entry shows).
	Workbench bool `json:"workbench"`
	// TopicsGoals: topics and goals are on (topics.go); Topics lists the
	// main chat's topics then.
	TopicsGoals bool        `json:"topics_goals,omitempty"`
	Topics      []topicView `json:"topics,omitempty"`
	// Follow: the next time Collie set itself to look at something again.
	Follow *followView `json:"follow,omitempty"`
}

// workerSummary is the worker data needed by the browser for status badges,
// task and history links, and the session's model and alias.
// Keep these fields in sync with the browser's sup.workers reads.
type workerSummary struct {
	Name       string     `json:"name"`
	Kind       string     `json:"kind"`
	Status     string     `json:"status"`
	QuietAsk   bool       `json:"quiet_ask,omitempty"`
	Recovery   string     `json:"recovery,omitempty"`
	Searchable bool       `json:"searchable,omitempty"`
	PaneID     string     `json:"pane_id,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	Ended      bool       `json:"ended,omitempty"`
	Session    string     `json:"session,omitempty"`
	Alias      *string    `json:"alias,omitempty"`
	Run        *[2]string `json:"run,omitempty"`
	Topic      string     `json:"topic,omitempty"`
}

func summarizeWorkers(list []*Worker) []workerSummary {
	workers := make([]workerSummary, 0, len(list))
	for _, w := range list {
		workers = append(workers, workerSummary{
			Name: w.Name, Kind: w.Kind, Status: w.Status, QuietAsk: w.quietAsk, Recovery: w.recovery(), PaneID: w.PaneID, CreatedAt: w.CreatedAt,
			Searchable: w.searchableTask(), Ended: w.Ended, Session: w.Session, Alias: w.Alias, Run: w.Run, Topic: w.Topic,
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
	Leaders   []leaderView  `json:"leaders,omitempty"`
	Pending   []PendingItem `json:"pending"`
	Workers   any           `json:"workers"`
	Workbench bool          `json:"workbench"`
	Activity  superActivity `json:"activity"`
}

type followView struct {
	Next     time.Time `json:"next"`
	NextText string    `json:"next_text"` // what it will look at then
}

func (s *Server) superState(ctx context.Context) superView {
	return s.superStateWindow(ctx, false)
}

func (s *Server) superStateWindow(ctx context.Context, startup bool) superView {
	sp := s.sup
	sp.mu.Lock()
	timeout := superLiveAgentsColdTimeout
	if sp.hasFreshRouterCacheLocked(time.Now()) {
		timeout = superLiveAgentsTimeout
	}
	sp.mu.Unlock()
	liveCtx, cancel := context.WithTimeout(withCachedLists(ctx), timeout)
	res := sp.liveAgentsDetailed(liveCtx)
	budgetExceeded := errors.Is(liveCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil
	cancel()
	wb := s.workbenchOn() // before sp.mu: an extension's setting may ask where Collie runs
	sp.mu.Lock()
	defer sp.mu.Unlock()
	now := time.Now()
	expectedMachine := sp.routerOnLocked()
	var routerLive liveAgent
	var routerAlive bool
	if res.ok && sp.routerSampleValidLocked(res.identity, res.sampledAt[expectedMachine]) {
		if a, ok := res.byName[routerName]; ok && machineOf(a.Pane) == expectedMachine {
			routerLive, routerAlive = a, true
		} else if !res.answered[expectedMachine] && budgetExceeded && res.timedOut[expectedMachine] {
			routerLive, routerAlive = sp.cachedRouterLiveLocked(now)
		}
	} else if !res.ok && budgetExceeded && res.timedOut[expectedMachine] {
		routerLive, routerAlive = sp.cachedRouterLiveLocked(now)
	}
	v := superView{Router: routerView{Kind: sp.st.Settings.RouterKind, Status: "asleep"}, Paused: sp.st.Settings.Paused, WorkerTitle: normalizeWorkerTitle(sp.st.Settings.WorkerTitle), Workbench: wb}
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
	v.Read = sp.mainRead
	v.Pending = sp.pendingLocked(time.Now())
	if v.Pending == nil {
		v.Pending = []PendingItem{}
	}
	if sp.topicsOnLocked() {
		v.TopicsGoals, v.Topics = true, sp.topicViewsLocked(v.Pending)
	}
	v.Pinned = sp.pinnedLocked()
	if v.Pinned == nil {
		v.Pinned = []PinnedItem{}
	}
	v.Workers = sp.snapshotWorkersLocked(now)
	v.Follow = sp.followLocked()
	for _, t := range sp.st.Triggers {
		if t.Status == "queued" {
			v.Queued++
			if len(t.Targets) == 0 || slices.Contains(t.Targets, routerName) {
				v.QueuedRouter++
			}
		}
	}
	return v
}

func (sp *Super) snapshotWorkersLocked(now time.Time) []*Worker {
	workers := []*Worker{}
	for _, w := range sp.st.Workers {
		if !w.Ended || now.Sub(w.retentionStart()) < 12*time.Hour {
			cp := *w
			cp.quietAsk = !w.Ended && w.Status == "blocked" && sp.workerAskQuietLocked(w)
			workers = append(workers, &cp)
		}
	}
	sort.Slice(workers, func(i, j int) bool { return workers[i].CreatedAt.After(workers[j].CreatedAt) })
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

func (s *Server) superCompactState(workerSummary bool) superCompactView {
	sp := s.sup
	wb := s.workbenchOn() // before sp.mu: an extension's setting may ask where Collie runs
	sp.mu.Lock()
	defer sp.mu.Unlock()
	now := time.Now()
	leaders := sp.leaderViewsLocked()
	pending := sp.pendingLocked(now)
	if pending == nil {
		pending = []PendingItem{}
	}
	workers := sp.snapshotWorkersLocked(now)
	var wireWorkers any = workers
	if workerSummary {
		wireWorkers = summarizeWorkers(workers)
	}
	return superCompactView{
		Leaders:   leaders,
		Pending:   pending,
		Workers:   wireWorkers,
		Workbench: wb,
		Activity:  buildSuperActivity(sp.st.Entries, leaders),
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
	if query.Get("entries") == "0" {
		writeJSON(w, 200, s.superCompactState(workerSummary))
		return
	}
	view := s.superStateWindow(r.Context(), query.Get("startup") == "1")
	writeJSON(w, 200, view.wireView(workerSummary))
}
