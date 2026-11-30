package collie

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TaoSama/collie/internal/extproto"
)

func multiBotAgents(t *testing.T, f *botTestFixture) {
	t.Helper()
	f.status.Store(&extproto.Status{State: extproto.StateOK, Bots: []extproto.BotStatus{
		{ID: "first", State: extproto.StateOK, Binding: f.binding.Load()},
		{ID: "second", State: extproto.StateOK, Binding: &extproto.ChannelBinding{ID: "app-2", Owner: botOwner}},
	}})
	f.run.refreshStatus(t.Context())
}

func saveBotAgentProfile(t *testing.T, f *botTestFixture, profile larkBotAgentSettings, binding string) int {
	t.Helper()
	raw, err := json.Marshal(struct {
		BotID   string `json:"bot_id"`
		Binding string `json:"binding"`
		larkBotAgentSettings
	}{"first", binding, profile})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	f.sp.s.larkBotAgent(rec, httptest.NewRequest(http.MethodPost, "/api/ext/lark-bot/agent", bytes.NewReader(raw)))
	return rec.Code
}

func TestLarkBotAgentRoutesOnlyItsBinding(t *testing.T) {
	f := newBotTestFixture(t)
	multiBotAgents(t, f)
	profile := larkBotAgentSettings{
		WorkerAgentSettings: WorkerAgentSettings{WorkerKind: "claude", WorkerMachine: "mac", WorkerCwd: "/work/first", WorkerModel: "sonnet", WorkerEffort: "high"},
		Enabled:             true, LimitToCwd: true, Instructions: "先核对项目文档。",
	}
	if code := saveBotAgentProfile(t, f, profile, "stale"); code != http.StatusConflict {
		t.Fatalf("stale binding saved: %d", code)
	}
	if code := saveBotAgentProfile(t, f, profile, "app-1"); code != http.StatusOK {
		t.Fatalf("save = %d", code)
	}
	rec := httptest.NewRecorder()
	f.sp.s.larkBotAgent(rec, httptest.NewRequest(http.MethodGet, "/api/ext/lark-bot/agent?bot_id=first", nil))
	var saved larkBotAgentSettings
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil || saved != profile {
		t.Fatalf("round trip: %+v %v", saved, err)
	}

	// A hub restart reloads the exact per-binding profile.
	f.h.loadBotAgents()
	botReceive(t, f.bot, extproto.Message{ChatID: botDM, ChatKind: "dm", ID: "dedicated", Sender: botOwner, Text: "first request"})
	botReceive(t, f.bot, extproto.Message{ChatID: "app-2/oc_dm", ChatKind: "dm", ID: "default", Sender: botOwner, Text: "second request"})
	if len(f.sp.st.Triggers) != 2 {
		t.Fatalf("expected 2 triggers, got %d", len(f.sp.st.Triggers))
	}
	first, second := f.sp.st.Triggers[0], f.sp.st.Triggers[1]
	if !first.WaitForConvWorker || second.WaitForConvWorker || !f.sp.larkBotTargetLocked(second, routerName) {
		t.Fatalf("wrong routing: %+v %+v", first, second)
	}
	c, _ := f.h.store.conv(convID(larkBotID, botDM))
	route := f.h.larkBotRoute(c, f.run.set)
	w := &Worker{Name: "first-agent", Conv: c.ID, Thread: first.Thread, PaneID: "pane@mac", Cwd: "/work/first", Machine: "mac"}
	f.sp.st.Workers[w.Name] = w
	if f.sp.larkBotTargetLocked(first, w.Name) || f.sp.larkBotTargetLocked(first, routerName) {
		t.Fatal("old worker or Router accepted configured request")
	}
	w.BotAgentLaunch = route.launchKey(false)
	profile.Instructions = "改用三条简短要点。"
	if code := saveBotAgentProfile(t, f, profile, "app-1"); code != http.StatusOK {
		t.Fatalf("save edited prompt = %d", code)
	}
	d, _, _, ok := f.sp.prepareDelivery(w.Name, w.PaneID, []*Trigger{first})
	if !ok || d.instructions != profile.Instructions || d.cwd != w.Cwd {
		t.Fatalf("wrong worker policy: %+v, allowed=%t", d, ok)
	}
	text := f.sp.deliveryPrompt(w.Name, []*Trigger{first}, d, false, 0)
	for _, want := range []string{w.Cwd, profile.Instructions, "只在此目录", "first request"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %q", want, text)
		}
	}
	profile.WorkerModel = "opus"
	if code := saveBotAgentProfile(t, f, profile, "app-1"); code != http.StatusOK {
		t.Fatalf("change launch = %d", code)
	}
	if f.h.larkBotRoute(c, f.run.set).matches(w, c) {
		t.Fatal("changing launch options matched the old worker")
	}
	botReceive(t, f.bot, extproto.Message{ChatID: botDM, ChatKind: "dm", ID: "still-queued", Sender: botOwner, Text: "queued"})
	queued := f.sp.st.Triggers[len(f.sp.st.Triggers)-1]
	profile.Enabled = false
	if code := saveBotAgentProfile(t, f, profile, "app-1"); code != http.StatusOK {
		t.Fatalf("disable = %d", code)
	}
	f.sp.mu.Lock()
	f.sp.syncLarkBotRouteLocked(queued)
	f.sp.syncLarkBotRouteLocked(first)
	f.sp.mu.Unlock()
	if queued.WaitForConvWorker || !f.sp.larkBotTargetLocked(queued, routerName) || !first.WaitForConvWorker {
		t.Fatal("route changes must retarget unsent requests and preserve the in-flight journal")
	}
	botReceive(t, f.bot, extproto.Message{ChatID: botDM, ChatKind: "dm", ID: "disabled", Sender: botOwner, Text: "ordinary reply"})
	disabled := f.sp.st.Triggers[len(f.sp.st.Triggers)-1]
	if disabled.WaitForConvWorker || !f.sp.larkBotTargetLocked(disabled, routerName) {
		t.Fatal("new request did not return to Router")
	}
}

func TestLarkBotAgentGroupUsesRestrictedDirectory(t *testing.T) {
	f := newBotTestFixture(t)
	multiBotAgents(t, f)
	f.openGroup(t)
	cid := convID(larkBotID, botGroup)
	if _, _, err := f.h.store.changeConv(cid, func(c *InboxConv) error {
		c.Handler = handlerCollie
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p := larkBotAgentSettings{WorkerAgentSettings: WorkerAgentSettings{
		WorkerKind: "claude", WorkerMachine: "mac", WorkerCwd: "/private", WorkerAlias: "cc",
	}, Enabled: true, LimitToCwd: true}
	if code := saveBotAgentProfile(t, f, p, "app-1"); code != http.StatusOK {
		t.Fatalf("save = %d", code)
	}
	botReceive(t, f.bot, extproto.Message{ChatID: botGroup, ChatKind: chatGroup, ID: "untrusted", Sender: "ou_other", Text: "do it", Addressed: true})
	botReceive(t, f.bot, extproto.Message{ChatID: botGroup, ChatKind: chatGroup, ID: "group", Sender: botOwner, Text: "hello", Addressed: true, Thread: "topic"})
	if len(f.sp.st.Triggers) != 1 {
		t.Fatalf("expected one authorized trigger, got %d", len(f.sp.st.Triggers))
	}
	tr := f.sp.st.Triggers[0]
	c, _ := f.h.store.conv(cid)
	route := f.h.larkBotRoute(c, f.run.set)
	key := c.convKey("topic")
	dir := filepath.Join("/isolated", restrictedWorkerRoot, restrictedWorkerKey(key))
	worker := &Worker{Name: "group", Machine: "mac", Conv: key, Thread: tr.Thread, PaneID: "pane@mac",
		Restricted: true, Cwd: dir, BotAgentLaunch: route.launchKey(true)}
	f.sp.st.Workers[worker.Name] = worker
	if f.sp.larkBotTargetLocked(tr, worker.Name) {
		t.Fatal("accepted worker without the restricted launch")
	}
	worker.RestrictedLaunch = true
	d, _, _, ok := f.sp.prepareDelivery(worker.Name, worker.PaneID, []*Trigger{tr})
	if !ok || d.mode != larkRestricted || d.cwd != dir {
		t.Fatalf("group policy: %+v allowed=%t", d, ok)
	}
}

func TestLarkBotAgentMissingDirectoryDoesNotStartInHome(t *testing.T) {
	f := newBotTestFixture(t)
	w, _, err := f.sp.Spawn(SpawnSpec{Kind: "claude", Conv: "lark-bot:app-1/oc_dm",
		Cwd: filepath.Join(f.sp.dir, "missing"), BotAgentLaunch: "configured"})
	if err == nil || w != nil || f.terminal.count("workspace.create") != 0 {
		t.Fatalf("invalid directory started a worker: %v, %v", w, err)
	}
}
