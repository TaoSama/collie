package collie

import (
	"strings"
	"testing"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

func directedTestMention(t *testing.T, text, target, token string) extproto.MessageMention {
	t.Helper()
	i := strings.Index(text, token)
	if i < 0 {
		t.Fatalf("mention token %q is not in %q", token, text)
	}
	return extproto.MessageMention{Target: target, Start: len([]rune(text[:i])), End: len([]rune(text[:i+len(token)]))}
}

func directedMentionToken(target string) string {
	switch target {
	case mentionTargetOther:
		return "@同事"
	case mentionTargetAll:
		return "@所有人"
	default:
		return "@我"
	}
}

func TestDirectedTriggerMentionRequest(t *testing.T) {
	for _, tc := range []struct {
		name, text, request string
		mention             bool
		target              string
		triggered           bool
	}{
		{name: "mention first touching", text: "@我/ai 问题", request: "问题", mention: true, triggered: true},
		{name: "mention first spaces", text: "@我   /ai   问题", request: "问题", mention: true, triggered: true},
		{name: "mention first wide space", text: "@我　/ai　问题", request: "问题", mention: true, triggered: true},
		{name: "mention first tab newline", text: "@我\t/ai\n问题", request: "问题", mention: true, triggered: true},
		{name: "mention first colons", text: "@我：/ai 问题", request: "问题", mention: true, triggered: true},
		{name: "trigger first touching", text: "/ai@我 问题", request: "问题", mention: true, triggered: true},
		{name: "trigger first spaces", text: "/ai   @我 问题", request: "问题", mention: true, triggered: true},
		{name: "trigger first wide space", text: "/ai　@我　问题", request: "问题", mention: true, triggered: true},
		{name: "trigger first newline", text: "/ai\n@我 问题", request: "问题", mention: true, triggered: true},
		{name: "trigger first colon", text: "/ai：@我：问题", request: "问题", mention: true, triggered: true},
		{name: "other word mention first", text: "@我 /aiq 问题", request: "问题", mention: true, triggered: true},
		{name: "other word trigger first", text: "/aiq @我 问题", request: "问题", mention: true, triggered: true},
		{name: "empty request", text: "/ai @我", mention: true, triggered: true},
		{name: "case insensitive", text: "/AI @我 问题", request: "问题", mention: true, triggered: true},
		{name: "typed mention", text: "@我 /ai 问题"},
		{name: "everyone", text: "@所有人 /ai 问题", mention: true, target: mentionTargetAll},
		{name: "other person", text: "@同事 /ai 问题", mention: true, target: mentionTargetOther},
		{name: "mention in sentence", text: "/ai 帮我回复 @我", mention: true},
		{name: "extra text before mention", text: "/ai:补充 @我 问题", mention: true},
		{name: "unknown word", text: "/aide @我 问题", mention: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mentions []extproto.MessageMention
			if tc.mention {
				target := tc.target
				if target == "" {
					target = mentionTargetSelf
				}
				mentions = []extproto.MessageMention{directedTestMention(t, tc.text, target, directedMentionToken(target))}
			}
			request, triggered := directedMentionRequest(tc.text, mentions, "/ai", "/aiq")
			if triggered != tc.triggered || request != tc.request {
				t.Fatalf("directedMentionRequest(%q) = %q, %t; want %q, %t", tc.text, request, triggered, tc.request, tc.triggered)
			}
		})
	}
}

func TestLarkDirectedRequestSettingsAndOwnerYield(t *testing.T) {
	for _, tc := range []struct {
		name, text, kind, request       string
		enabled, owner, mention, selfAt bool
		target                          string
		triggered                       bool
	}{
		{name: "legacy other main", text: "/ai 问题", kind: "dm", request: "问题", triggered: true},
		{name: "legacy group bare main", text: "/ai 问题", kind: chatGroup, request: "问题", triggered: true},
		{name: "legacy owner other mention", text: "/ai @同事 问题", kind: chatGroup, owner: true, mention: true, target: mentionTargetOther, request: "@同事 问题", triggered: true},
		{name: "owner main", text: "/ai 问题", kind: chatGroup, enabled: true, owner: true, request: "问题", triggered: true},
		{name: "owner self mention", text: "看看", kind: chatGroup, enabled: true, owner: true, selfAt: true, request: "看看", triggered: true},
		{name: "owner yields to immediate other", text: "/ai   @同事 问题", kind: chatGroup, enabled: true, owner: true, mention: true, target: mentionTargetOther},
		{name: "owner yields without space", text: "/ai@同事 问题", kind: chatGroup, enabled: true, owner: true, mention: true, target: mentionTargetOther},
		{name: "owner yields with newline", text: "/ai\n@同事 问题", kind: chatGroup, enabled: true, owner: true, mention: true, target: mentionTargetOther},
		{name: "owner keeps mention in sentence", text: "/ai 帮我回复 @同事", kind: chatGroup, enabled: true, owner: true, mention: true, target: mentionTargetOther, request: "帮我回复 @同事", triggered: true},
		{name: "owner keeps everyone mention", text: "/ai @所有人 问题", kind: chatGroup, enabled: true, owner: true, mention: true, target: mentionTargetAll, request: "@所有人 问题", triggered: true},
		{name: "dm other word", text: "/aiq 问题", kind: "dm", enabled: true, request: "问题", triggered: true},
		{name: "dm bare main", text: "/ai 问题", kind: "dm", enabled: true},
		{name: "group bare main", text: "/ai 问题", kind: chatGroup, enabled: true},
		{name: "group bare other", text: "/aiq 问题", kind: chatGroup, enabled: true},
		{name: "group directed main", text: "@我 /ai 问题", kind: chatGroup, enabled: true, mention: true, request: "问题", triggered: true},
		{name: "group directed other", text: "/aiq @我 问题", kind: chatGroup, enabled: true, mention: true, request: "问题", triggered: true},
		{name: "group typed mention", text: "@我 /ai 问题", kind: chatGroup, enabled: true},
		{name: "group everyone", text: "@所有人 /ai 问题", kind: chatGroup, enabled: true, mention: true, target: mentionTargetAll},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := incomingMsg{ChatKind: tc.kind, Text: tc.text, Owner: tc.owner, Mention: tc.selfAt}
			if tc.mention {
				target := tc.target
				if target == "" {
					target = mentionTargetSelf
				}
				in.Mentions = []extproto.MessageMention{directedTestMention(t, tc.text, target, directedMentionToken(target))}
			}
			set := Settings{ExtOtherTriggerEnabled: tc.enabled}
			request, triggered := in.requestWithSettings(larkxID, set)
			if triggered != tc.triggered || request != tc.request {
				t.Fatalf("requestWithSettings(%q) = %q, %t; want %q, %t", tc.text, request, triggered, tc.request, tc.triggered)
			}
		})
	}
}

func TestLarkDirectedIncomingAuthorizationAndThreads(t *testing.T) {
	for _, tc := range []struct {
		name, text                                string
		on, anyone, directed, structured, coexist bool
		otherMention                              *bool
		want                                      int
	}{
		{name: "closed chat", text: "@我 /ai 问题", directed: true, structured: true},
		{name: "only me", text: "@我 /ai 问题", on: true, directed: true, structured: true},
		{name: "directed", text: "@我 /ai 问题", on: true, anyone: true, directed: true, structured: true, want: 1},
		{name: "legacy when off", text: "/ai 问题", on: true, anyone: true, want: 1},
		{name: "bare main blocked", text: "/ai 问题", on: true, anyone: true, directed: true},
		{name: "bare other blocked", text: "/aiq 问题", on: true, anyone: true, directed: true},
		{name: "typed mention blocked", text: "@我 /ai 问题", on: true, anyone: true, directed: true},
		{name: "bot coexistence yields", text: "@我 /ai 问题", on: true, anyone: true, directed: true, structured: true, coexist: true, otherMention: boolPtr(true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sp, h, _ := newExtTestHub(t)
			sp.st.Settings.ExtOtherTriggerEnabled = tc.directed
			m := fakeManifest(larkxID, "archive")
			seed := incomingMsg{Chat: "g", ChatName: "项目群", ChatKind: chatGroup, ID: "seed", Text: "背景", At: time.Now(), Live: true}
			if err := h.incoming(m, seed); err != nil {
				t.Fatal(err)
			}
			if _, _, err := h.store.changeConv(convID(larkxID, "g"), func(c *InboxConv) error {
				c.On, c.Anyone = tc.on, tc.anyone
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if tc.coexist {
				set := h.setting(larkBotID)
				set.Enabled = true
				h.sets[larkBotID] = set
			}
			in := incomingMsg{Chat: "g", ChatName: "项目群", ChatKind: chatGroup, ID: "m1", Sender: "ou_other", SenderName: "同事", Text: tc.text, Topic: "root", At: time.Now(), Live: true, OtherMention: tc.otherMention}
			if tc.structured {
				in.Mentions = []extproto.MessageMention{directedTestMention(t, tc.text, mentionTargetSelf, "@我")}
			}
			if err := h.incoming(m, in); err != nil {
				t.Fatal(err)
			}
			triggers := extTriggers(sp, larkSource)
			if len(triggers) != tc.want {
				t.Fatalf("got %d triggers, want %d", len(triggers), tc.want)
			}
			if tc.want == 0 {
				return
			}
			if !strings.HasSuffix(triggers[0].Thread, "#root") {
				t.Fatalf("directed request left its original topic: %+v", triggers[0])
			}
			if tc.directed && triggers[0].LarkText != "问题" {
				t.Fatalf("request text = %q", triggers[0].LarkText)
			}
			sp.mu.Lock()
			delivery, ok := sp.larkDeliveryLocked(triggers[0])
			sp.mu.Unlock()
			if tc.directed && (!ok || delivery.mode != larkRestricted) {
				t.Fatalf("other sender did not keep restricted delivery: %+v, %t", delivery, ok)
			}
		})
	}
}

func TestLarkDirectedTopicFollowupRequiresTrigger(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	sp.st.Settings.ExtOtherTriggerEnabled = true
	m := fakeManifest(larkxID, "archive")
	seed := incomingMsg{Chat: "g", ChatKind: chatGroup, ID: "seed", Text: "背景", At: time.Now(), Live: true}
	if err := h.incoming(m, seed); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.store.changeConv(convID(larkxID, "g"), func(c *InboxConv) error {
		c.On, c.Anyone = true, true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, in := range []incomingMsg{
		{Chat: "g", ChatKind: chatGroup, ID: "first", Sender: "ou_other", Text: "@我 /ai 第一问", Topic: "root", At: time.Now(), Live: true},
		{Chat: "g", ChatKind: chatGroup, ID: "plain", Sender: "ou_other", Text: "不带词的讨论", Topic: "root", At: time.Now(), Live: true},
		{Chat: "g", ChatKind: chatGroup, ID: "second", Sender: "ou_other", Text: "/aiq@我 追问", Topic: "root", At: time.Now(), Live: true},
	} {
		if strings.Contains(in.Text, "@我") {
			in.Mentions = []extproto.MessageMention{directedTestMention(t, in.Text, mentionTargetSelf, "@我")}
		}
		if err := h.incoming(m, in); err != nil {
			t.Fatal(err)
		}
	}
	triggers := extTriggers(sp, larkSource)
	if len(triggers) != 2 || triggers[0].Thread != triggers[1].Thread || triggers[0].LarkText != "第一问" || triggers[1].LarkText != "追问" {
		t.Fatalf("topic follow-up routing = %+v", triggers)
	}
}

func TestLarkDirectedOwnerAlwaysWorks(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	sp.st.Settings.ExtOtherTriggerEnabled = true
	m := fakeManifest(larkxID, "archive")
	for i, in := range []incomingMsg{
		{Chat: "g", ChatKind: chatGroup, ID: "main", Owner: true, Text: "/ai 问题", At: time.Now(), Live: true},
		{Chat: "d", ChatKind: "dm", ID: "mention", Owner: true, Mention: true, Text: "看看", At: time.Now(), Live: true},
	} {
		if err := h.incoming(m, in); err != nil {
			t.Fatalf("message %d: %v", i, err)
		}
	}
	if got := len(extTriggers(sp, larkSource)); got != 2 {
		t.Fatalf("owner triggers = %d, want 2", got)
	}
}
