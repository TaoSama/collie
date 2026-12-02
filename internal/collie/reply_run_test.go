package collie

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

func TestWorkerReplyModelFromCurrentSession(t *testing.T) {
	sp, _, home := newExtTestHub(t)
	session := "test-session"
	t.Setenv("CODEX_HOME", home)
	writeFiles(t, home, map[string]string{
		"sessions/2026/12/02/rollout-fixture-" + session + ".jsonl": `{"type":"turn_context","payload":{"model":"test-live-model","effort":"high"}}` + "\n",
	})
	sp.s.herdr.RememberRun("test-pane", "test-config-model", "low")
	info := sp.workerRunInfo(t.Context(), &Worker{Kind: "codex", PaneID: "test-pane", Session: session})
	if info.Model != "test-live-model" || info.Effort != "high" {
		t.Fatalf("run info = %+v", info)
	}
}

func TestRouterReplyUsesLiveModelAndExplicitLarkAnchor(t *testing.T) {
	f := newBotTestFixture(t)
	sp := f.sp
	pane := f.terminal.add("router-workspace", routerLabel, sp.routerAgent(), "claude", sp.routerCwd(""))
	f.terminal.panes[pane].log = "router-session"
	writeFiles(t, claudeRoot(sp.s.home), map[string]string{
		filepath.Join("projects", "fixture", "router-session.jsonl"): `{"type":"assistant","message":{"model":"test-router-live","usage":{"input_tokens":1}}}` + "\n",
	})
	sp.s.herdr.RememberRun(pane, "test-router-config", "")
	yes := true
	botReceive(t, f.account, extproto.Message{
		ID: "ask", ChatID: "chat", ChatKind: "dm", Owner: &yes, Text: "/ai question",
	})
	request := extTriggers(sp, larkSource)[0]
	sp.Ingest("timer", request.Thread, "timer", "unrelated timer", "", "", "timer")
	reply := httptest.NewRecorder()
	sp.s.superReply(reply, httptest.NewRequest(http.MethodPost, "/api/super/reply",
		strings.NewReader(fmt.Sprintf(`{"thread":%q,"text":"answer","re":%q}`, request.Thread, request.ID))))
	if reply.Code != http.StatusOK {
		t.Fatalf("reply = %d %s", reply.Code, reply.Body)
	}
	select {
	case sent := <-f.sends:
		if sent.Kind != extproto.KindAnswer || sent.ReplyTo != request.Ref ||
			!strings.Contains(sent.Footer, "Claude Code · test-router-live") {
			t.Fatalf("sent %+v", sent)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("reply did not reach the connector")
	}
}

func TestLastTurnReplyRequiresPromptAndReturnsFinalText(t *testing.T) {
	old := &Message{Kind: "assistant", Text: "old answer"}
	request := &Message{Kind: "user", Text: "[collie] 1 new event\n\n#t2 · ext:larkx · 10:00\n  question"}
	progress := &Message{Kind: "assistant", Text: "checking"}
	final := &Message{Kind: "assistant", Text: "first paragraph\n\nsecond paragraph"}
	for _, tt := range []struct {
		name string
		msgs []*Message
		want string
	}{
		{name: "stale transcript", msgs: []*Message{old}},
		{name: "empty turn", msgs: []*Message{old, request}},
		{name: "final text", msgs: []*Message{old, request, progress, final}, want: final.Text},
		{name: "other prompt", msgs: []*Message{request, final, {Kind: "user", Text: "manual"}, old}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := lastTurnReply(tt.msgs, "t2"); got != tt.want {
				t.Fatalf("lastTurnReply = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestQueuedLarkxReplyChecksOriginalPublicAccess(t *testing.T) {
	f := newBotTestFixture(t)
	m := f.h.manifest(larkxID)
	c, _, err := f.h.fileIncoming(m, incomingMsg{ID: "seed", Chat: "test-chat", ChatKind: chatGroup, At: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	update := func(on bool) {
		t.Helper()
		_, ok, err := f.h.store.changeConv(c.ID, func(c *InboxConv) error {
			prev := *c
			c.On, c.Anyone = on, on
			return c.setLarkAccess(prev, nil)
		})
		if !ok || err != nil {
			t.Fatalf("update conversation: %t %v", ok, err)
		}
	}
	update(true)
	yes, no := true, false
	_, request, err := f.h.fileIncoming(m, incomingMsg{
		ID: "request", Chat: c.Chat, ChatKind: chatGroup, Sender: "test-member", Text: "/ai question", At: time.Now(), Live: true,
		HumanSender: &yes, OtherMention: &no,
	})
	if err != nil || request == nil {
		t.Fatalf("submit request: %+v %v", request, err)
	}
	run := f.h.run(larkxID)
	f.h.mu.Lock()
	delete(f.h.runs, larkxID) // leave the send pending until access changes
	f.h.mu.Unlock()
	o, err := f.h.sendOut(request.Thread, "answer", extproto.KindAnswer, runInfo{}, request.ID)
	if err != nil {
		t.Fatal(err)
	}
	update(false)
	update(true)
	f.h.trySend(run, o)
	saved, err := f.h.store.readOut(o.Ref)
	if err != nil || saved == nil || saved.State != extproto.DeliveryFailed {
		t.Fatalf("pending reply after revocation: %+v %v", saved, err)
	}
	select {
	case sent := <-f.sends:
		t.Fatalf("revoked reply reached connector: %+v", sent)
	default:
	}
}
