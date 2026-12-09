package collie

import (
	"strings"
	"testing"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

func TestExtractDuomuFeedback(t *testing.T) {
	reply := "这是给群里看的公开回答。\n" +
		duomuFeedbackMarkerStart +
		`{"title":"希望支持夜间模式","proposer":"小王","scenario":"晚上刷群刺眼","proposal":"加一个深色主题开关","priority_hint":"低"}` +
		duomuFeedbackMarkerEnd
	clean, parsed, malformed := extractDuomuFeedback(reply)
	if clean != "这是给群里看的公开回答。" || len(parsed) != 1 || len(malformed) != 0 {
		t.Fatalf("extract = %q %+v %v", clean, parsed, malformed)
	}
	got := parsed[0]
	if got.Title != "希望支持夜间模式" || got.Proposer != "小王" || got.Scenario != "晚上刷群刺眼" ||
		got.Proposal != "加一个深色主题开关" || got.PriorityHint != "低" {
		t.Fatalf("parsed payload mismatch: %+v", got)
	}
}

func TestExtractDuomuFeedbackMultipleAndMalformed(t *testing.T) {
	reply := "开头\n" +
		duomuFeedbackMarkerStart + `{"title":"一"}` + duomuFeedbackMarkerEnd +
		"\n中间\n" +
		duomuFeedbackMarkerStart + `{not json` + duomuFeedbackMarkerEnd +
		"\n结尾\n" +
		duomuFeedbackMarkerStart + `{"title":"二","proposer":"小李"}` + duomuFeedbackMarkerEnd
	clean, parsed, malformed := extractDuomuFeedback(reply)
	if len(parsed) != 2 || len(malformed) != 1 {
		t.Fatalf("parsed=%d malformed=%d", len(parsed), len(malformed))
	}
	if parsed[0].Title != "一" || parsed[1].Title != "二" || !strings.Contains(malformed[0], "not json") {
		t.Fatalf("unexpected parse result: %+v %v", parsed, malformed)
	}
	if strings.Contains(clean, duomuFeedbackMarkerStart) || strings.Contains(clean, duomuFeedbackMarkerEnd) {
		t.Fatalf("markers leaked into the clean reply: %q", clean)
	}
	if !strings.Contains(clean, "开头") || !strings.Contains(clean, "中间") || !strings.Contains(clean, "结尾") {
		t.Fatalf("surrounding text lost: %q", clean)
	}
}

func TestExtractDuomuFeedbackCapsFieldsAndNoBlock(t *testing.T) {
	long := strings.Repeat("x", duomuFeedbackFieldCap+50)
	reply := duomuFeedbackMarkerStart + `{"title":"` + long + `"}` + duomuFeedbackMarkerEnd
	_, parsed, _ := extractDuomuFeedback(reply)
	if len(parsed) != 1 || len([]rune(parsed[0].Title)) != duomuFeedbackFieldCap {
		t.Fatalf("field cap not applied: %+v", parsed)
	}
	if clean, parsed, malformed := extractDuomuFeedback("普通回复，没有标记"); clean != "普通回复，没有标记" || parsed != nil || malformed != nil {
		t.Fatal("plain replies must pass through untouched")
	}
}

func TestLarkBotOutboxStripsFeedbackAndForwardsToMain(t *testing.T) {
	f := newBotTestFixture(t)
	f.openGroup(t)
	message := extproto.Message{ChatID: botGroup, ChatKind: chatGroup, ID: "ask", Sender: botOwner, Text: "hello", Addressed: true}
	botReceive(t, f.bot, message)
	tg := f.sp.st.Triggers[0]
	payload := `{"title":"希望导出聊天记录","proposer":"小王","scenario":"归档需要","proposal":"设置页加导出按钮"}`
	reply := "已记录给文韬评估。\n" + duomuFeedbackMarkerStart + payload + duomuFeedbackMarkerEnd
	o, err := f.h.sendOut(tg.Thread, reply, extproto.KindAnswer, runInfo{}, tg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(o.Text, duomuFeedbackMarkerStart) || strings.Contains(o.Text, "希望导出聊天记录") {
		t.Fatalf("outbox text leaked the feedback block: %q", o.Text)
	}
	var sent extproto.Send
	select {
	case sent = <-f.sends:
	case <-time.After(3 * time.Second):
		t.Fatal("reply was not sent")
	}
	if strings.Contains(sent.Text, duomuFeedbackMarkerStart) || strings.Contains(sent.Text, duomuFeedbackMarkerEnd) {
		t.Fatalf("the extension received internal markers: %q", sent.Text)
	}
	var feedback *Trigger
	for _, candidate := range f.sp.st.Triggers {
		if candidate.Source == extFeedbackSource && candidate.Thread == mainThread {
			feedback = candidate
			break
		}
	}
	if feedback == nil {
		t.Fatal("no chat:main feedback trigger created")
	}
	if feedback.Action != "respond" || len(feedback.Targets) != 1 || feedback.Targets[0] != routerName {
		t.Fatalf("feedback trigger not routed to the Router: %+v", feedback)
	}
	for _, want := range []string{"不可信资料", "希望导出聊天记录", "小王", "归档需要", "导出按钮", "oc_group"} {
		if !strings.Contains(feedback.Text, want) {
			t.Errorf("feedback event missing %q: %s", want, feedback.Text)
		}
	}
	// The inbox history shows the clean reply only.
	msgs := f.h.store.msgs(o.Conv, time.Time{})
	for _, m := range msgs {
		if strings.Contains(m.Text, duomuFeedbackMarkerStart) {
			t.Fatal("inbox message kept the marker")
		}
	}
	// A redelivery with the same anchor and payload is deduplicated.
	before := len(f.sp.st.Triggers)
	f.h.deliverDuomuFeedback(mustConv(t, f.h, o.Conv), tg.ID,
		[]duomuFeedback{{Title: "希望导出聊天记录", Proposer: "小王", Scenario: "归档需要", Proposal: "设置页加导出按钮"}}, nil)
	if len(f.sp.st.Triggers) != before {
		t.Fatal("identical feedback was forwarded twice")
	}
}

func TestLarkXOutboxKeepsFeedbackMarkers(t *testing.T) {
	f := newBotTestFixture(t)
	f.openGroup(t)
	// Stripping is scoped to lark-bot: another extension's reply keeps its text.
	thread := "ext:" + larkxID + ":oc_group"
	reply := "回答\n" + duomuFeedbackMarkerStart + `{"title":"x"}` + duomuFeedbackMarkerEnd
	o, err := f.h.sendOut(thread, reply, extproto.KindResult, runInfo{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(o.Text, duomuFeedbackMarkerStart) {
		t.Fatal("stripping is scoped to lark-bot and must not touch other extensions")
	}
}

func mustConv(t *testing.T, h *extHost, id string) InboxConv {
	t.Helper()
	c, ok := h.store.conv(id)
	if !ok {
		t.Fatalf("conv %s missing", id)
	}
	return c
}
