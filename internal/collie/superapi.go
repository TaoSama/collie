package collie

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/TaoSama/collie/internal/extproto"
	"io"
	"log"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (s *Server) superRoutes(mux *http.ServeMux) {
	api := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.auth(h)) }
	api("GET /api/super", s.superSnapshot)
	api("GET /api/super/read", s.superRead)
	api("POST /api/super/read", s.superRead)
	api("POST /api/super/say", s.superSay)
	api("POST /api/super/receipts", s.superReceiptAction)
	api("POST /api/super/reply", s.superReply)
	api("POST /api/super/reply-files", s.stageReplyFile)
	api("POST /api/super/dismiss", s.superDismiss)
	api("POST /api/super/pin", s.superPin)
	api("POST /api/super/spawn", s.superSpawn)
	api("POST /api/super/send", s.superSend)
	api("POST /api/super/report", s.superReport)
	api("POST /api/super/subscribe", s.superSubscribe)
	api("POST /api/super/stop", s.superStop)
	api("POST /api/super/answer", s.superAnswer)
	api("GET /api/super/decision", s.superDecision)
	api("POST /api/super/decide", s.superDecide)
	api("POST /api/super/decided", s.superDecided)
	api("GET /api/super/show/{id}", s.superShow)
	api("GET /api/super/list", s.superList)
	api("GET /api/super/task", s.superTaskList)
	api("GET /api/super/tasks/completed", s.superCompletedTasks)
	api("POST /api/super/task", s.superTask)
	api("POST /api/super/task/remind", s.superTaskRemind)
	api("GET /api/super/task/delivery", s.superTaskDelivery)
	api("POST /api/super/task/delivery", s.superTaskDelivery)
	api("GET /api/super/task/delivery/diff", s.superTaskDeliveryDiff)
	api("GET /api/super/triggers", s.superTriggers)
	api("GET /api/super/timers", s.superTimers)
	api("POST /api/super/timers", s.superAddTimer)
	api("POST /api/super/timers/{id}/delete", s.superDeleteTimer)
	api("GET /api/super/settings", s.superSettings)
	api("POST /api/super/settings", s.superSaveSettings)
	api("GET /api/super/aliases", s.superAliases)
	api("POST /api/super/seen", s.superSeen)
	api("GET /api/super/lark", s.superLark)
	api("GET /api/super/earlier", s.superEarlier)
	api("GET /api/super/search", s.superSearch)
	api("GET /api/super/memory", s.superMemory)
	api("POST /api/super/memory", s.superSaveMemory)
	api("POST /api/super/memory/delete", s.superDeleteMemory)
	api("POST /api/super/dream", s.superDream)
	api("POST /api/super/router/restart", s.superRestartRouter)
	api("POST /api/super/router/restart-with-handover", s.superRestartWithHandover)
	api("POST /api/super/router/switch-agent", s.superSwitchAgent)
	mux.HandleFunc("POST /hooks/{source}", s.webhook)
	mux.HandleFunc("POST /hooks/managed/github/{instance}", s.managedGitHubWebhook)
	mux.HandleFunc("GET /dl/{ref}/{n}", s.serveDownload) // signed, no sign-in (ext_links.go)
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
	Replied bool `json:"replied,omitempty"`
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
	Paused       bool   `json:"paused"`
	WorkerTitle  string `json:"worker_title,omitempty"`
	// Workbench: the 工作台 is turned on in 接入 (its entry shows).
	Workbench bool `json:"workbench"`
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
	Recovery   string     `json:"recovery,omitempty"`
	Searchable bool       `json:"searchable,omitempty"`
	PaneID     string     `json:"pane_id,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	Ended      bool       `json:"ended,omitempty"`
	Session    string     `json:"session,omitempty"`
	Alias      *string    `json:"alias,omitempty"`
	Run        *[2]string `json:"run,omitempty"`
}

// wireView keeps the existing complete worker records for API clients and
// omits task prompts and reports from the browser's snapshots and events.
func (v superView) wireView(summary bool) any {
	if !summary {
		return v
	}
	workers := make([]workerSummary, 0, len(v.Workers))
	for _, w := range v.Workers {
		workers = append(workers, workerSummary{
			Name: w.Name, Kind: w.Kind, Status: w.Status, Recovery: w.recovery(), PaneID: w.PaneID, CreatedAt: w.CreatedAt,
			Searchable: w.searchableTask(), Ended: w.Ended, Session: w.Session, Alias: w.Alias, Run: w.Run,
		})
	}
	return struct {
		superView
		Workers []workerSummary `json:"workers"`
	}{superView: v, Workers: workers}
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
	live, _ := sp.liveAgents(withCachedLists(ctx))
	wb := s.workbenchOn() // before sp.mu: an extension's setting may ask where Collie runs
	sp.mu.Lock()
	defer sp.mu.Unlock()
	v := superView{Router: routerView{Kind: sp.st.Settings.RouterKind, Status: "asleep"}, Paused: sp.st.Settings.Paused, WorkerTitle: normalizeWorkerTitle(sp.st.Settings.WorkerTitle), Workbench: wb}
	if a, ok := live[routerName]; ok {
		v.Router = routerView{Alive: true, Status: a.Status, PaneID: a.Pane, Kind: a.Kind}
		if s.paneActivity(a.Pane, a.Kind, a.Status) == compacting {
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
	u := sp.routerUsage
	v.Router.Context, v.Router.Used, v.Router.Window = u.Pct(), u.Used, u.Window
	v.Router.RotateAt, v.Router.Handover = sp.rotateAtLocked(), sp.handover != nil
	v.Router.Dreaming = sp.dream != nil
	v.Router.Problem = sp.routerProblem
	if sp.routerSwitch != nil {
		v.Router.SwitchTo = sp.routerSwitch.Kind
	}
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
	v.Pinned = sp.pinnedLocked()
	if v.Pinned == nil {
		v.Pinned = []PinnedItem{}
	}
	v.Workers = []*Worker{}
	for _, w := range sp.st.Workers {
		if !w.Ended || time.Since(w.CreatedAt) < 12*time.Hour {
			cp := *w
			v.Workers = append(v.Workers, &cp)
		}
	}
	sort.Slice(v.Workers, func(i, j int) bool { return v.Workers[i].CreatedAt.After(v.Workers[j].CreatedAt) })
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
	view := s.superStateWindow(r.Context(), query.Get("startup") == "1")
	writeJSON(w, 200, view.wireView(query.Get("workers") == "summary"))
}

// ---------------------------------------------------------------- conversation

func (s *Server) superSay(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text     string  `json:"text"`
		ClientID string  `json:"client_id"`
		Machine  string  `json:"machine"` // where to dispatch this time, "" = the default
		Kind     string  `json:"kind"`
		Model    string  `json:"model"`
		Effort   string  `json:"effort"`
		Alias    *string `json:"alias"` // absent: the default; "": none
		Re       string  `json:"re"`    // a message of Collie's (or the human's own) this answers
	}
	if !decode(w, r, &body) || strings.TrimSpace(body.Text) == "" {
		if strings.TrimSpace(body.Text) == "" {
			writeJSON(w, 400, map[string]any{"error": "empty message"})
		}
		return
	}
	sp := s.sup
	sp.mu.Lock()
	clientID := clip(body.ClientID, 80)
	if clientID != "" {
		var entry, trigger string
		err := sp.db.QueryRow(`SELECT id, COALESCE(data->>'trigger_id', '') FROM entries
            WHERE data->>'client_id' = ? AND thread = ? AND data->>'role' = 'user'
            ORDER BY n LIMIT 1`, clientID, mainThread).Scan(&entry, &trigger)
		if err != sql.ErrNoRows {
			sp.mu.Unlock()
			if err != nil {
				queuedWriteError(w, err)
			} else {
				writeJSON(w, 200, map[string]any{"entry": entry, "trigger": trigger})
			}
			return
		}
	}
	// The composer's "派到" chip: a one-off choice the router should honour.
	st := sp.st.Settings
	var hint []string
	if m := s.machineByName(body.Machine); m != "" || body.Machine == "local" {
		if m != st.WorkerMachine {
			name := "hub"
			if m != "" {
				name = m
			}
			hint = append(hint, "--machine "+name)
		}
	}
	if body.Kind == "agy" { // the composer's name for it
		body.Kind = "antigravity"
	}
	_, known := kinds[body.Kind]
	if known && kinds[body.Kind] != kinds[st.WorkerKind] {
		hint = append(hint, "--kind "+body.Kind)
	}
	// Model and alias choices only differ from the defaults for the default kind.
	defModel, defEffort, defAlias := "", "", ""
	if !known || kinds[body.Kind] == kinds[st.WorkerKind] {
		defModel, defEffort, defAlias = st.WorkerModel, st.WorkerEffort, st.WorkerAlias
	}
	alias := defAlias
	if body.Alias != nil {
		alias = *body.Alias
	}
	// An alias runs its own model: only the effort goes with one.
	if m := strings.TrimSpace(body.Model); m != "" && m != defModel && alias == "" && modelNameRe.MatchString(m) {
		hint = append(hint, "--model "+m)
	}
	if e := strings.TrimSpace(body.Effort); e != "" && e != defEffort && modelNameRe.MatchString(e) {
		hint = append(hint, "--effort "+e)
	}
	if a := body.Alias; a != nil && *a != defAlias && (*a == "" || aliasNameRe.MatchString(*a)) {
		if *a == "" {
			hint = append(hint, "--no-alias")
		} else {
			hint = append(hint, "--alias "+*a)
		}
	}
	note := ""
	if len(hint) > 0 {
		note = "\n\n[The human picked where this runs: spawn with " + strings.Join(hint, " ") + "]"
	}
	e, t, err := sp.sayLocked(body.Text, body.Re, note, clientID)
	sp.mu.Unlock()
	if err != nil {
		queuedWriteError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"entry": e.ID, "trigger": t.ID})
}

// sayLocked is your message to Collie, answering its message reID if set;
// note goes to Collie only.
func (sp *Super) sayLocked(text, reID, note, clientID string) (*Entry, *Trigger, error) {
	re := sp.sayQuoteLocked(reID)
	e := &Entry{ID: sp.st.nextID("e"), Role: "user", Thread: mainThread, Text: text, At: time.Now(), Re: re}
	prompt := text
	if re != nil { // which message they mean: Collie need not guess
		said := "you said"
		if re.Who == "你" {
			said = "the human said"
		}
		prompt = "[In reply to what " + said + " earlier: \"" + clip(re.Text, 300) + "\"]\n" + prompt
	}
	t, th := sp.prepareTriggerLocked("chat", mainThread, "you", prompt+note, "", routerName, e.ID)
	e.ClientID = clientID
	trackReceipt(e, t, routerName, sp.routerOnLocked())
	if err := sp.commitTriggerLocked(t, th, e, nil); err != nil {
		return nil, nil, err
	}
	return e, t, nil
}

func (s *Server) superReply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text     string     `json:"text"`
		Thread   string     `json:"thread"`
		Re       string     `json:"re"`
		Options  []string   `json:"options"`
		Check    bool       `json:"check"`
		To       string     `json:"to"`
		Progress bool       `json:"progress"`
		Files    []sendFile `json:"files"`
		Paths    []string   `json:"file_paths"`
		Inbox    string     `json:"inbox"`
		Draft    string     `json:"draft"`
	}
	if !decode(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeJSON(w, 400, map[string]any{"error": "empty reply"})
		return
	}
	ref := strings.TrimPrefix(strings.TrimSpace(body.Re), "#")
	if strings.HasPrefix(ref, wbAskReplyPrefix) {
		if (body.Thread != "" && body.Thread != mainThread) || body.To != "" || body.Check || len(body.Options) > 0 ||
			body.Progress || body.Inbox != "" || body.Draft != "" || len(body.Files)+len(body.Paths) > 0 {
			writeJSON(w, 400, map[string]any{"error": "工作台私有问答仅支持直接回复"})
			return
		}
		s.wbAskReply(w, ref, strings.TrimSpace(body.Text))
		return
	}
	private, err := s.sup.wbAskPublicRef(ref)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": "无法核对回复引用"})
		return
	}
	if private || strings.HasPrefix(ref, wbAskIDPrefix) || body.Thread == wbAskThread {
		writeJSON(w, 400, map[string]any{"error": "请用 Collie 投递时提供的私有引用回复工作台问题"})
		return
	}
	if err := validateInboxReminder(body.Inbox, body.Draft, body.Thread, body.To, body.Progress, len(body.Files)+len(body.Paths)); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	if len(body.Paths) > 0 && (!isReplyFileThread(body.Thread) || body.To != "" || body.Progress || len(body.Files) > 0) {
		writeJSON(w, 400, map[string]string{"error": "file paths are only supported in chat threads"})
		return
	}
	if body.To != "" {
		if s.ext == nil {
			writeJSON(w, 400, map[string]any{"error": "extensions run on the hub"})
			return
		}
		c, ok := s.ext.homeConv(r.Context(), body.To)
		if !ok {
			writeJSON(w, 400, map[string]any{"error": "no chat of " + body.To + " with the human yet (is the extension on and signed in?)"})
			return
		}
		body.Thread = c.thread()
	}
	if draftID, ok := strings.CutPrefix(body.Thread, draftThreadPrefix); ok && s.ext != nil {
		if !s.ext.completeDraft(draftID, body.Text, "") {
			writeJSON(w, 404, map[string]any{"error": "draft not found or already finished"})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "draft": draftID})
		return
	}
	if ext, _, ok := channelOf(body.Thread); ok && s.ext != nil {
		kind := s.ext.replyKind(body.Thread, body.To != "", body.Progress)
		if ext == larkBotID && (kind == extproto.KindAnswer || kind == extproto.KindProgress) && ref == "" {
			writeJSON(w, 400, map[string]any{"error": "请用 --re 指定这条回复对应的事件编号"})
			return
		}
		sent, err := s.ext.sendOutMessage(body.Thread, body.Text, kind, runInfo{}, ref, body.Files, func() runInfo {
			return s.sup.routerReplyRunInfo(r.Context())
		})
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "sent": sent.Ref})
		return
	}
	if len(body.Files) > 0 {
		writeJSON(w, 400, map[string]any{"error": "--file only goes to an extension conversation (ext:… thread or --to)"})
		return
	}
	files, err := s.replyFiles(r, body.Paths)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	var reminder *inboxReminder
	if body.Inbox != "" {
		reminder = &inboxReminder{Href: body.Inbox, Draft: strings.TrimSpace(body.Draft)}
	}
	e, warn := s.sup.reply(body.Thread, body.Text, body.Re, body.Options, body.Check, reminder, files)
	res := map[string]any{"ok": true, "entry": e.ID}
	if warn != "" {
		res["warning"] = warn
	}
	writeJSON(w, 200, res)
}

func (s *Server) superDismiss(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if !decode(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.ID)
	if id == "" {
		writeJSON(w, 400, map[string]any{"error": "id is required"})
		return
	}
	s.sup.Dismiss(id)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) superPin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID     string `json:"id"`
		Pinned bool   `json:"pinned"`
	}
	if !decode(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.ID)
	if id == "" {
		writeJSON(w, 400, map[string]any{"error": "id is required"})
		return
	}
	if err := s.sup.Pin(id, body.Pinned); err != nil {
		writeJSON(w, 404, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "pinned": body.Pinned})
}

// replyLen is a reply's length as people read it: each Chinese/Japanese/Korean
// character counts one, and so does each run of Latin text (a word).
func replyLen(s string) int {
	n, cjk := 0, 0
	for _, f := range strings.Fields(s) {
		ascii := true
		for _, r := range f {
			if r > 0x2E80 {
				cjk++
				ascii = false
			}
		}
		if ascii {
			n++
		}
	}
	return n + cjk
}

// ---------------------------------------------------------------- workers

// spawnBody is what `collie spawn` sends.
type spawnBody struct {
	Kind      string  `json:"kind"`
	Cwd       string  `json:"cwd"`
	Task      string  `json:"task"`
	Thread    string  `json:"thread"`
	Name      string  `json:"name"`
	By        string  `json:"by"`
	Machine   *string `json:"machine"`
	Model     string  `json:"model"`
	Effort    string  `json:"effort"`
	Alias     *string `json:"alias"` // absent: the default; "": none
	Subscribe *bool   `json:"subscribe"`
	Resume    string  `json:"resume"` // a stopped worker to carry on from
	Re        *string `json:"re"`     // absent on resume: keep the original Feishu request
}

// carryOver fills in what a resumed worker keeps from old, unless asked
// otherwise, and returns the conversation to open.
func (b *spawnBody) carryOver(old *Worker) (session string) {
	// Its own computer, directory, agent and alias: that is where the conversation is.
	b.Kind, b.Cwd = old.Kind, old.Cwd
	m := old.Machine
	b.Machine = &m
	if b.Alias == nil {
		b.Alias = old.Alias
	}
	if b.Name == "" {
		b.Name = old.Name
	}
	if b.Model == "" && b.Effort == "" {
		b.Model, b.Effort = old.Model, old.Effort
	}
	if b.Thread == "" {
		b.Thread = old.Thread
	}
	if b.Re == nil && old.LarkRequestTrigger != "" {
		b.Re = &old.LarkRequestTrigger
	}
	return old.Session
}

func (s *Server) superSpawn(w http.ResponseWriter, r *http.Request) {
	var body spawnBody
	if !decode(w, r, &body) {
		return
	}
	specifiedRequest := body.Re != nil
	session := ""
	if body.Resume != "" {
		old, err := s.sup.resumeFrom(body.Resume)
		if err != nil {
			writeJSON(w, 400, launchErrorResponse(err.Error(), err, ""))
			return
		}
		session = body.carryOver(old)
	}
	if strings.TrimSpace(body.Task) == "" {
		spawnErr := launchError("configuration", errors.New("task is required"))
		writeJSON(w, 400, launchErrorResponse(spawnErr.Error(), spawnErr, ""))
		return
	}
	if !modelNameRe.MatchString(body.Model) || !modelNameRe.MatchString(body.Effort) {
		spawnErr := launchError("configuration", errors.New("invalid model or effort"))
		writeJSON(w, 400, launchErrorResponse(spawnErr.Error(), spawnErr, ""))
		return
	}
	if body.Alias != nil && *body.Alias != "" && !aliasNameRe.MatchString(*body.Alias) {
		spawnErr := launchError("configuration", errors.New("invalid alias"))
		writeJSON(w, 400, launchErrorResponse(spawnErr.Error(), spawnErr, ""))
		return
	}
	if body.By == "" {
		body.By = routerName
	}
	if body.Thread == "" {
		body.Thread = mainThread
	}
	// Workers subscribe to their own thread unless it is the shared main chat,
	// which always stays with the router.
	sub := body.Thread != mainThread
	if body.Subscribe != nil {
		sub = *body.Subscribe
	}
	var request string
	if body.Re != nil {
		request = strings.TrimPrefix(strings.TrimSpace(*body.Re), "#")
	}
	if specifiedRequest && strings.TrimSpace(*body.Re) != "" {
		s.sup.mu.Lock()
		t, err := s.sup.deliveryTriggerLocked(request)
		valid := t != nil && isLarkSource(t.Source) && t.Ref != ""
		s.sup.mu.Unlock()
		if err != nil {
			writeJSON(w, 500, map[string]any{"error": "无法核对派发引用"})
			return
		}
		if !valid {
			spawnErr := launchError("configuration", fmt.Errorf("%s is not a Feishu request event", request))
			writeJSON(w, 400, launchErrorResponse(spawnErr.Error(), spawnErr, ""))
			return
		}
	}
	machine := s.sup.settings().WorkerMachine
	if session != "" {
		machine = *body.Machine // an id already
	} else if body.Machine != nil {
		machine = s.machineByName(*body.Machine)
	}
	wk, started, err := s.sup.Spawn(SpawnSpec{Kind: body.Kind, Cwd: body.Cwd, Task: body.Task, Thread: body.Thread, Name: body.Name, By: body.By,
		Machine: machine, Model: body.Model, Effort: body.Effort, Alias: body.Alias, Subscribe: sub, Resume: session, LarkRequestTrigger: request})
	if err != nil {
		writeJSON(w, 400, launchErrorResponse(err.Error(), err, ""))
		return
	}
	// Most failures (the computer's herdr down, a bad directory) show in the
	// first seconds: say them now, so nobody hears "started" first.
	status := "starting"
	select {
	case err := <-started:
		if err != nil {
			writeJSON(w, 502, launchErrorResponse("worker "+wk.Name+" failed to start: "+err.Error(), err, wk.PaneID))
			return
		}
		status = "started"
	case <-time.After(8 * time.Second):
	}
	res := map[string]any{"worker": wk.Name, "kind": wk.Kind, "status": status, "thread": wk.Thread, "cwd": wk.Cwd,
		"note": "its agent is starting; you will get a [collie] event when it reports, finishes, gets blocked or fails. Tell the human it is on its way, not that it is done"}
	if wk.CwdFallback != "" {
		res["cwd_fallback"] = wk.CwdFallback
	}
	if body.Model != "" && wk.Alias != nil && *wk.Alias != "" {
		res["model_ignored"] = fmt.Sprintf("alias %s starts it with the alias's own model, so --model %s was ignored; spawn with --no-alias to pick a model", *wk.Alias, body.Model)
	}
	if body.Name != "" && wk.Name != cleanWorkerName(body.Name) {
		res["renamed"] = fmt.Sprintf("%q was taken, so this worker is %s: use that name to send to it, stop it or resume it", body.Name, wk.Name)
	}
	writeJSON(w, 202, res)
}

func (s *Server) superSend(w http.ResponseWriter, r *http.Request) {
	var body struct {
		To     string `json:"to"`
		Text   string `json:"text"`
		Thread string `json:"thread"`
	}
	if !decode(w, r, &body) {
		return
	}
	sp := s.sup
	sp.mu.Lock()
	wk := sp.st.Workers[body.To]
	if wk == nil || wk.Ended {
		sp.mu.Unlock()
		writeJSON(w, 404, map[string]any{"error": "no running worker named " + body.To})
		return
	}
	if body.Thread == "" {
		body.Thread = wk.Thread
	}
	t, th := sp.prepareTriggerLocked("router", body.Thread, routerName, body.Text, "", body.To, "")
	var e *Entry
	if body.Thread == mainThread {
		e = &Entry{ID: sp.st.nextID("e"), Role: "event", Thread: mainThread, Ref: wk.Name, Tone: "send", At: t.At,
			Text: fmt.Sprintf("发给 %s：%s", wk.Name, clip(firstLine(body.Text), 120))}
		trackReceipt(e, t, wk.Name, wk.Machine)
	}
	err := sp.commitTriggerLocked(t, th, e, nil)
	sp.mu.Unlock()
	if err != nil {
		queuedWriteError(w, err)
		return
	}
	writeJSON(w, 202, map[string]any{"trigger": t.ID, "note": "queued; delivered when the worker is free"})
}

func (s *Server) superReport(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Worker string `json:"worker"`
		Pane   string `json:"pane"`
		Text   string `json:"text"`
		Re     string `json:"re"`
	}
	if !decode(w, r, &body) {
		return
	}
	name := body.Worker
	if name == "" && body.Pane != "" {
		// A worker on another computer reports through that computer's token.
		if _, d := s.identity(r); d != nil && d.Kind == "machine" {
			body.Pane = join(body.Pane, d.ID)
		}
		name = s.sup.workerByPane(body.Pane)
	}
	if name == "" {
		writeJSON(w, 400, map[string]any{"error": "could not tell which worker you are; pass --worker <name>"})
		return
	}
	if err := s.sup.report(r.Context(), name, strings.TrimSpace(body.Text), body.Re); err != nil {
		if errors.Is(err, errUnknownWorker) {
			writeJSON(w, 404, map[string]any{"error": err.Error()})
		} else {
			queuedWriteError(w, err)
		}
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) superSubscribe(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Worker string `json:"worker"`
		Thread string `json:"thread"`
		Off    bool   `json:"off"`
	}
	if !decode(w, r, &body) {
		return
	}
	sp := s.sup
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st.Workers[body.Worker] == nil || body.Thread == "" {
		writeJSON(w, 400, map[string]any{"error": "worker and thread are required"})
		return
	}
	if body.Thread == mainThread && !body.Off {
		writeJSON(w, 400, map[string]any{"error": "chat:main always routes to the router"})
		return
	}
	th := sp.threadLocked(body.Thread)
	if body.Off {
		th.Subscribers = remove(th.Subscribers, body.Worker)
	} else if !slices.Contains(th.Subscribers, body.Worker) {
		th.Subscribers = append(th.Subscribers, body.Worker)
	}
	sp.changed()
	writeJSON(w, 200, map[string]any{"thread": th.ID, "subscribers": th.Subscribers})
}

func (s *Server) superStop(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Worker string `json:"worker"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := s.stopWorker(r.Context(), body.Worker); err != nil {
		if errors.Is(err, errUnknownWorker) {
			writeJSON(w, 404, map[string]any{"error": err.Error()})
		} else {
			queuedWriteError(w, err)
		}
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

var errUnknownWorker = errors.New("unknown worker")

// stopWorker ends a worker's turn and closes its pane.
func (s *Server) stopWorker(ctx context.Context, name string) error {
	sp := s.sup
	sp.mu.Lock()
	wk := sp.st.Workers[name]
	if wk == nil {
		sp.mu.Unlock()
		return errUnknownWorker
	}
	if wk.Stopped {
		err := sp.flushLocked()
		sp.mu.Unlock()
		return err
	}
	old := *wk
	wk.Stopped, wk.Ended, wk.Status = true, true, "gone"
	wk.PaneID, wk.WorkspaceID = "", ""
	wk.Background, wk.BotAgentRetiring = nil, false
	wk.clearResume()
	wk.resumeSending = false
	delete(sp.noAgent, name)
	for _, th := range sp.st.Threads {
		th.Subscribers = remove(th.Subscribers, name)
	}
	for _, t := range sp.st.Triggers {
		if t.Status == "queued" && slices.Contains(t.Targets, name) && t.Deliveries[name].Pane == "" {
			t.cancelWorkerDelivery(name)
		}
	}
	sp.addEntryLocked("event", wk.Thread, name+" 已停止", name, "info")
	saveErr := sp.flushLocked()
	sp.mu.Unlock()

	if old.Session == "" && old.PaneID != "" {
		// herdr does not always know (Antigravity): ask the pane's machine.
		local, m := split(old.PaneID)
		if ps := s.titlesFor(m, ctx)[local]; ps.Session != "" {
			old.Session = ps.Session
			sp.mu.Lock()
			wk.setSession(old.Session)
			sp.changed()
			err := sp.flushLocked()
			saveErr = errors.Join(saveErr, err)
			sp.mu.Unlock()
		}
	}
	if old.PaneID != "" {
		// Esc stops the turn it is on, the way you would before closing it:
		// Codex's turn lives in a shared daemon and would carry on without
		// its window.
		if err := s.herdr.SendKeys(ctx, old.PaneID, "esc"); err != nil {
			log.Printf("stop %s: interrupt its pane: %v", name, err)
		}
		time.Sleep(700 * time.Millisecond)
	}
	if kinds[old.Kind] == "codex" && old.Session != "" {
		// Its turn runs in Codex's shared daemon and outlives the terminal.
		if err := s.stopCodexTurn(ctx, old.Machine, old.Session); err != nil {
			log.Printf("stop %s: interrupt its codex turn: %v", name, err)
		}
	}
	if old.WorkspaceID != "" && sp.closeWorkspace(ctx, old.WorkspaceID) {
		s.herdr.forgetLiveName(old.PaneID, name)
	}
	return saveErr
}

func (s *Server) superShow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.sup.flush() // a thread's listing reads the DB
	if out, ok := s.sup.Show(id, idNum(r.URL.Query().Get("before"))); ok {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, out)
		return
	}
	http.Error(w, "nothing found for "+id+" (ids look like t12, a thread like chat:main, or a worker name)", 404)
}

func (s *Server) superList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, s.sup.List())
}

func (s *Server) superTriggers(w http.ResponseWriter, r *http.Request) {
	sp := s.sup
	sp.flush() // thread counts come from the DB
	sp.mu.Lock()
	ts := sp.st.Triggers
	if len(ts) > 120 {
		ts = ts[len(ts)-120:]
	}
	out := make([]*Trigger, 0, len(ts))
	for i := len(ts) - 1; i >= 0; i-- {
		cp := *ts[i]
		cp.Text = clip(cp.Text, 600)
		cp.LarkText = ""
		out = append(out, &cp)
	}
	ths := make([]Thread, 0, len(sp.st.Threads))
	for _, th := range sp.st.Threads {
		cp := *th
		cp.Subscribers = append([]string(nil), th.Subscribers...)
		cp.Triggers = append([]string(nil), th.Triggers...)
		ths = append(ths, cp)
	}
	sp.mu.Unlock()
	sort.Slice(ths, func(i, j int) bool { return ths[i].LastAt.After(ths[j].LastAt) })
	if len(ths) > 40 {
		ths = ths[:40]
	}
	// Memory keeps only a thread's latest ids; the DB has them all.
	ids := make([]string, len(ths))
	for i, th := range ths {
		ids[i] = th.ID
	}
	counts, err := threadTriggerCounts(sp.db, ids)
	if err != nil {
		log.Printf("count thread triggers: %v", err)
		counts = map[string]int{}
	}
	result := map[string]any{"triggers": out, "threads": ths, "counts": counts}
	if master, device := s.identity(r); s.ext != nil && (master || device != nil && device.Kind == "browser") {
		result["lark_threads"] = s.larkThreadSummaries(ths)
	}
	writeJSON(w, 200, result)
}

// ---------------------------------------------------------------- timers

func (s *Server) superTimers(w http.ResponseWriter, r *http.Request) {
	sp := s.sup
	sp.mu.Lock()
	defer sp.mu.Unlock()
	writeJSON(w, 200, map[string]any{"timers": sortedTimers(sp.st.Timers)})
}

func sortedTimers(ts []*Timer) []*Timer {
	out := slices.Clone(ts)
	endAt := func(t *Timer) time.Time {
		if t.LastRun != nil && !t.LastRun.IsZero() {
			return *t.LastRun
		}
		return t.NextRun
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Enabled != b.Enabled {
			return a.Enabled
		}
		if a.Enabled {
			if a.NextRun.IsZero() != b.NextRun.IsZero() {
				return !a.NextRun.IsZero()
			}
			if !a.NextRun.Equal(b.NextRun) {
				return a.NextRun.Before(b.NextRun)
			}
			return idNum(a.ID) < idNum(b.ID)
		}
		ta, tb := endAt(a), endAt(b)
		if ta.IsZero() != tb.IsZero() {
			return !ta.IsZero()
		}
		if !ta.Equal(tb) {
			return ta.After(tb)
		}
		return idNum(a.ID) > idNum(b.ID)
	})
	return out
}

func (s *Server) superAddTimer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Spec   string `json:"spec"`
		Text   string `json:"text"`
		Thread string `json:"thread"`
		Target string `json:"target"`
		Owner  string `json:"owner"`
	}
	if !decode(w, r, &body) {
		return
	}
	next, err := parseSpec(body.Spec, time.Now())
	if err != nil || strings.TrimSpace(body.Text) == "" {
		msg := "text is required"
		if err != nil {
			msg = err.Error()
		}
		writeJSON(w, 400, map[string]any{"error": msg})
		return
	}
	if body.Thread == "" {
		body.Thread = mainThread
	}
	sp := s.sup
	sp.mu.Lock()
	t := &Timer{ID: sp.st.nextID("m"), Spec: strings.TrimSpace(body.Spec), Thread: body.Thread, Target: body.Target,
		Text: body.Text, NextRun: next, Enabled: true, Owner: body.Owner}
	sp.st.Timers = append(sp.st.Timers, t)
	sp.changed()
	sp.mu.Unlock()
	writeJSON(w, 200, t)
}

func (s *Server) superDeleteTimer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sp := s.sup
	sp.mu.Lock()
	defer sp.mu.Unlock()
	for i, t := range sp.st.Timers {
		if t.ID == id {
			sp.st.Timers = append(sp.st.Timers[:i], sp.st.Timers[i+1:]...)
			sp.deletedTimers = append(sp.deletedTimers, id)
			sp.changed()
			writeJSON(w, 200, map[string]any{"ok": true})
			return
		}
	}
	writeJSON(w, 404, map[string]any{"error": "no timer " + id})
}

// ---------------------------------------------------------------- settings

func (s *Server) hookKey() string {
	h := sha256.Sum256([]byte("collie-hooks:" + s.token))
	return hex.EncodeToString(h[:12])
}

func (s *Server) superSettings(w http.ResponseWriter, r *http.Request) {
	sp := s.sup
	dir, bin := sp.routerTarget(sp.routerOn())
	if dir == "" {
		dir = sp.routerDir() // that computer not synced with yet
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	st := sp.st.Settings
	st.WorkerTitle = normalizeWorkerTitle(st.WorkerTitle)
	st.AutoArchiveHours = normalizeAutoArchiveHours(st.AutoArchiveHours)
	writeJSON(w, 200, map[string]any{
		"settings": st, "policies": sp.st.Policies,
		"hook_key": s.hookKey(), "router_dir": dir, "bin": bin,
	})
}

// superSeen: a page of Collie is open in front of you. Its origin goes in
// the notifications' link.
func (s *Server) superSeen(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL  string `json:"url"`
		Page string `json:"page"` // which page, so it can say it went to the background
		Away bool   `json:"away"`
		Idle int    `json:"idle"` // seconds since you last used it
	}
	if !decode(w, r, &body) {
		return
	}
	if !strings.HasPrefix(body.URL, "http://") && !strings.HasPrefix(body.URL, "https://") || len(body.URL) > 200 {
		body.URL = ""
	}
	s.sup.seenPage(clip(body.Page, 40), body.URL, body.Away, time.Duration(max(body.Idle, 0))*time.Second)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// superEarlier is Collie's chat before a given entry, a page at a time,
// oldest first: what the page shows when you scroll back past what it has.
// Optional `until=<entryID>` jumps straight down to a target message (plus a
// small context cushion before it) in a single round-trip.
func (s *Server) superEarlier(w http.ResponseWriter, r *http.Request) {
	before := idNum(r.URL.Query().Get("before"))
	if before <= 0 {
		writeJSON(w, 400, map[string]any{"error": "before?"})
		return
	}
	sp := s.sup
	sp.flush() // what memory has but the DB not yet
	const page = 120
	var es []*Entry
	var more bool
	if until := idNum(r.URL.Query().Get("until")); until > 0 && until < before {
		es, more = entryHistoryUntil(sp.db, mainThread, before, until, 24, 10000)
	} else {
		es = entryHistory(sp.db, mainThread, before, page+1)
		more = len(es) > page
		if more {
			es = es[:page]
		}
	}
	if es == nil {
		es = []*Entry{}
	}
	for i, j := 0, len(es)-1; i < j; i, j = i+1, j-1 {
		es[i], es[j] = es[j], es[i]
	}
	machines := s.receiptMachines()
	stored := sp.historicalReceiptTriggers(es)
	sp.mu.Lock()
	es = sp.receiptEntriesLocked(es, machines, stored)
	sp.mu.Unlock()
	writeJSON(w, 200, map[string]any{"entries": es, "more": more})
}

// superSearch searches conversation history and optionally matches main-chat workers.
func (s *Server) superSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	thread := r.URL.Query().Get("thread")
	limit := defaultSearchLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	result := s.sup.Search(thread, q, limit)
	if r.URL.Query().Get("workers") == "1" && (thread == "" || thread == mainThread) && result.Query != "" {
		result.Workers = s.searchWorkerTasks(result.Query)
	}
	writeJSON(w, 200, result)
}

// superLark says whom the hub's lark-cli would write to.
func (s *Server) superLark(w http.ResponseWriter, r *http.Request) {
	_, _, who, problem := lark.get(r.URL.Query().Has("fresh"))
	writeJSON(w, 200, map[string]any{"ready": problem == "", "who": who, "problem": problem})
}

func (s *Server) superSaveSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Settings *Settings `json:"settings"`
		Policies []Policy  `json:"policies"`
	}
	if !decode(w, r, &body) {
		return
	}
	sp := s.sup
	sp.mu.Lock()
	if body.Settings != nil {
		ns := *body.Settings
		if _, ok := kinds[ns.RouterKind]; !ok {
			ns.RouterKind = sp.st.Settings.RouterKind
		}
		if _, ok := kinds[ns.WorkerKind]; !ok {
			ns.WorkerKind = sp.st.Settings.WorkerKind
		}
		if ns.NotifyLevel != "normal" {
			ns.NotifyLevel = "quiet"
		}
		ns.WorkerTitle = normalizeWorkerTitle(ns.WorkerTitle)
		ns.AutoArchiveHours = normalizeAutoArchiveHours(ns.AutoArchiveHours)
		for _, p := range []*string{&ns.RouterModel, &ns.RouterEffort, &ns.WorkerModel, &ns.WorkerEffort} {
			if *p = strings.TrimSpace(*p); !modelNameRe.MatchString(*p) {
				*p = ""
			}
		}
		for _, p := range []*string{&ns.RouterAlias, &ns.WorkerAlias} {
			if *p = strings.TrimSpace(*p); !aliasNameRe.MatchString(*p) {
				*p = ""
			}
		}
		ns.aliasesOwnModels()
		ns.RouterMachine = s.machineByName(ns.RouterMachine)
		ns.migrateReply()
		if ns.DreamAt != "off" {
			var h, m int
			if _, err := fmt.Sscanf(ns.DreamAt, "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 {
				ns.DreamAt = ""
			} else {
				ns.DreamAt = fmt.Sprintf("%02d:%02d", h, m)
			}
		}
		if ns.RotatePct > 95 || (ns.RotatePct > 0 && ns.RotatePct < 20) {
			ns.RotatePct = 0
		} else if ns.RotatePct < 0 {
			ns.RotatePct = -1
		}
		ns.WorkerMachine = s.machineByName(ns.WorkerMachine)
		// Kept as written, "~" unless given: it is resolved on the computer
		// the work runs on, against that computer's home, so it still fits
		// when the work moves to another computer.
		if ns.WorkerCwd = strings.TrimSpace(ns.WorkerCwd); ns.WorkerMachine == "" {
			ns.WorkerCwd = s.tilde(ns.WorkerCwd)
		}
		if ns.WorkerCwd == "" {
			ns.WorkerCwd = "~"
		}
		prev := sp.st.Settings
		if !slices.Equal(prev.RouterArgs, ns.RouterArgs) || prev.AskPermissions != ns.AskPermissions {
			// Older launch records lack these options. Use the saved values
			// before the first edit until the next launch records fresh ones.
			if launch := sp.routerLaunchLocked(); launch.Options == nil {
				launch.Options = routerOptions(prev)
				sp.saveRouterLaunchLocked(launch)
			}
		}
		sp.st.Settings = ns
	}
	if body.Policies != nil {
		valid := []Policy{}
		for _, p := range body.Policies {
			if p.Source != "" && (p.Action == "respond" || p.Action == "candidate" || p.Action == "ignore") {
				valid = append(valid, p)
			}
		}
		sp.st.Policies = valid
	}
	sp.changed()
	settings, policies := sp.st.Settings, sp.st.Policies
	sp.mu.Unlock()

	if body.Policies != nil && s.ext != nil {
		s.ext.pushSettings() // an ignored source has its requests no longer marked 在做了
	}
	if body.Settings != nil {
		go func() { // ROUTER.md quotes some settings (reply length, where workers go)
			if err := sp.writeRouterFiles(); err != nil {
				log.Printf("router files: %v", err)
			}
		}()
	}
	writeJSON(w, 200, map[string]any{"settings": settings, "policies": policies})
}

func (s *Server) superRestartRouter(w http.ResponseWriter, r *http.Request) {
	if err := s.sup.RestartRouter(r.Context()); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 202, map[string]any{"ok": true})
}

// ---------------------------------------------------------------- webhooks

// webhook ingests external events (GitHub, Feishu/Lark, anything that can
// POST JSON). It acknowledges the stored event; delivery happens in the inbox.
func (s *Server) webhook(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("key")
	want := s.hookKey()
	if subtle.ConstantTimeCompare([]byte(key), []byte(want)) != 1 && !s.authed(r) {
		writeJSON(w, 401, map[string]any{"error": "bad hook key"})
		return
	}
	src := strings.ToLower(r.PathValue("source"))
	if !nameRe.MatchString(src) {
		writeJSON(w, 400, map[string]any{"error": "bad source name"})
		return
	}
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	var payload map[string]any
	json.Unmarshal(raw, &payload)

	// Feishu/Lark URL verification handshake.
	if payload["type"] == "url_verification" {
		writeJSON(w, 200, map[string]any{"challenge": payload["challenge"]})
		return
	}

	thread, from, text, idem := genericEvent(src, payload, raw, r)
	switch {
	case r.Header.Get("X-GitHub-Event") != "":
		thread, from, text = githubEvent(r.Header.Get("X-GitHub-Event"), payload)
		idem = r.Header.Get("X-GitHub-Delivery")
	case payload["header"] != nil && payload["event"] != nil:
		thread, from, text, idem = feishuEvent(payload)
	}
	if text == "" {
		writeJSON(w, 202, map[string]any{"ok": true, "ignored": "empty event"})
		return
	}
	s.acceptWebhook(w, src, thread, from, text, idem)
}

func (s *Server) acceptWebhook(w http.ResponseWriter, src, thread, from, text, idem string) {
	t, err := s.sup.ingestDurable("webhook:"+src, thread, from, text, idem, "", "")
	writeWebhookReceipt(w, t, err)
}

func writeWebhookReceipt(w http.ResponseWriter, t *Trigger, err error) {
	if err != nil {
		queuedWriteError(w, err)
		return
	}
	res := map[string]any{"ok": true}
	if t != nil {
		res["trigger"], res["action"] = t.ID, t.Action
	} else {
		res["duplicate"] = true
	}
	writeJSON(w, 202, res)
}

func queuedWriteError(w http.ResponseWriter, err error) {
	log.Printf("save queued event: %v", err)
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "could not save queued event", "code": "queue_write_failed"})
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return fmt.Sprintf("%.0f", x)
	}
	return ""
}

func dig(m map[string]any, path ...string) any {
	var cur any = m
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[p]
	}
	return cur
}

func genericEvent(src string, p map[string]any, raw []byte, r *http.Request) (thread, from, text, idem string) {
	thread = r.Header.Get("X-Collie-Thread")
	if thread == "" {
		thread = str(p["thread"])
	}
	if thread == "" {
		thread = src
	}
	if !strings.Contains(thread, ":") {
		thread = src + ":" + thread
	}
	from = str(p["from"])
	text = str(p["text"])
	if text == "" {
		text = clip(string(raw), 4000)
	}
	idem = r.Header.Get("X-Idempotency-Key")
	if idem == "" {
		idem = str(p["id"])
	}
	return
}

// githubEvent formats manually configured hooks. The managed route filters by
// repository, action and verified reviewer before formatting the delivery.
func githubEvent(kind string, p map[string]any) (thread, from, text string) {
	repo := str(dig(p, "repository", "full_name"))
	num := str(dig(p, "issue", "number"))
	if num == "" {
		num = str(dig(p, "pull_request", "number"))
	}
	if num == "" {
		num = str(p["number"])
	}
	thread = "github:" + repo
	if num != "" {
		thread += "#" + num
	}
	from = str(dig(p, "sender", "login"))
	title := str(dig(p, "issue", "title"))
	if title == "" {
		title = str(dig(p, "pull_request", "title"))
	}
	body := str(dig(p, "comment", "body"))
	if body == "" {
		body = str(dig(p, "review", "body"))
	}
	if body == "" {
		body = str(dig(p, "issue", "body"))
	}
	if body == "" {
		body = str(dig(p, "pull_request", "body"))
	}
	url := str(dig(p, "comment", "html_url"))
	if url == "" {
		url = str(dig(p, "issue", "html_url"))
	}
	if url == "" {
		url = str(dig(p, "pull_request", "html_url"))
	}
	if kind == "check_run" || kind == "workflow_run" || kind == "check_suite" {
		name := str(dig(p, kind, "name"))
		concl := str(dig(p, kind, "conclusion"))
		branch := str(dig(p, kind, "head_branch"))
		url = str(dig(p, kind, "html_url"))
		if concl == "" {
			return thread, from, ""
		}
		return thread, from, fmt.Sprintf("GitHub %s %q on %s: %s\n%s", kind, name, branch, concl, url)
	}
	text = fmt.Sprintf("GitHub %s/%s on %s: %s\n%s\n%s", kind, str(p["action"]), thread, title, clip(body, 2500), url)
	return thread, from, strings.TrimSpace(text)
}

func feishuEvent(p map[string]any) (thread, from, text, idem string) {
	idem = str(dig(p, "header", "event_id"))
	msg, _ := dig(p, "event", "message").(map[string]any)
	if msg == nil {
		return "feishu:events", "", clip(fmt.Sprint(p["event"]), 2000), idem
	}
	chat := str(msg["chat_id"])
	root := str(msg["root_id"])
	if root == "" {
		root = str(msg["message_id"])
	}
	thread = "feishu:" + chat + ":" + root
	from = str(dig(p, "event", "sender", "sender_id", "open_id"))
	var content struct {
		Text string `json:"text"`
	}
	json.Unmarshal([]byte(str(msg["content"])), &content)
	text = content.Text
	if text == "" {
		text = "[" + str(msg["message_type"]) + " message]"
	}
	return thread, from, "Feishu message in " + chat + ":\n" + text, idem
}

// machineByName accepts a machine id or its display name ("" or "hub" = the
// hub's own machine).
func (s *Server) machineByName(n string) string {
	n = strings.TrimSpace(n)
	if n == "" || n == "hub" || n == "local" {
		return ""
	}
	for _, m := range s.herdr.Machines() {
		if m.ID == n || strings.EqualFold(m.Name, n) {
			return m.ID
		}
	}
	return n
}

// aliasesOwnModels: an alias brings its own model (the Router's, its own
// arguments too); the effort is still chosen with one.
func (ns *Settings) aliasesOwnModels() {
	if ns.RouterAlias != "" {
		ns.RouterArgs, ns.RouterModel = nil, ""
	}
	ns.WorkerAgentSettings.aliasOwnsModel()
}

// modelNameRe: model ids and effort names go onto a command line as one argument.
var modelNameRe = regexp.MustCompile(`^[A-Za-z0-9._:/@\[\]-]{0,120}$`)

// superAnswer: the router answers a dialog a worker is stuck on, by choice
// number, label words or "esc". The human sees what it picked.
func (s *Server) superAnswer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Worker string `json:"worker"`
		Choice string `json:"choice"`
	}
	if !decode(w, r, &body) {
		return
	}
	sp := s.sup
	sp.mu.Lock()
	wk := sp.st.Workers[body.Worker]
	var pane string
	if wk != nil && !wk.Ended {
		pane = wk.PaneID
	}
	sp.mu.Unlock()
	if pane == "" {
		writeJSON(w, 404, map[string]any{"error": "no running worker " + body.Worker})
		return
	}
	label, err := sp.answerPane(r.Context(), pane, byCollie, dialogSelection{Choice: body.Choice})
	var none noChoiceError
	switch {
	case errors.Is(err, errNotAsking):
		writeJSON(w, 409, map[string]any{"error": body.Worker + " isn't showing a dialog now"})
		return
	case errors.As(err, &none):
		var list []string
		for i, c := range none.choices {
			list = append(list, fmt.Sprintf("%d. %s", i+1, c))
		}
		writeJSON(w, 400, map[string]any{"error": "no single choice matches " + strconv.Quote(body.Choice), "choices": list})
		return
	case err != nil:
		fail(w, err)
		return
	}
	sp.mu.Lock()
	sp.addEntryLocked("event", wk.Thread, "替 "+wk.Name+" 选了："+clip(label, 80), wk.Name, "info")
	sp.mu.Unlock()
	writeJSON(w, 200, map[string]any{"ok": true, "picked": label})
}
