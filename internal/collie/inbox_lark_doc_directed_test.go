package collie

import (
	"testing"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

func directedDocFixture(t *testing.T, full bool) (*Super, *extHost, InboxConv) {
	t.Helper()
	sp, h, _, c := docAIHub(t, nil)
	if err := h.fileDocSnapshot(c, fixtureSnapshot(), time.Now(), "", true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.store.changeConv(c.ID, func(current *InboxConv) error {
		current.Anyone, current.DocAIAll = true, full
		current.AllowDangerous = full
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	c, _ = h.store.conv(c.ID)
	sp.st.Settings.ExtOtherTriggerEnabled = true
	return sp, h, c
}

func directedDocFloor(id, author, before, shown, target, after string, at time.Time) extproto.LarkDocReply {
	parts := make([]extproto.LarkDocReplyPart, 0, 3)
	for _, part := range []extproto.LarkDocReplyPart{{Text: before}, {Text: shown, Mention: target}, {Text: after}} {
		if part.Text != "" {
			parts = append(parts, part)
		}
	}
	return extproto.LarkDocReply{ID: id, AuthorID: author, Author: "示例成员", Text: before + shown + after, Parts: parts, At: at.Unix()}
}

func docSnapshotWithFloors(floors ...extproto.LarkDocReply) extproto.LarkDocResult {
	result := fixtureSnapshot()
	result.Comments = []extproto.LarkDocComment{{ID: "thread", Quote: "批注原文", Replies: floors}}
	return result
}

func TestLarkDocDirectedTriggerRules(t *testing.T) {
	sp, h, c := directedDocFixture(t, false)
	at := time.Now().Add(2 * time.Second)
	floors := []extproto.LarkDocReply{
		directedDocFloor("main-first", "2002", "", "@我", "self", " /ai 问题", at),
		directedDocFloor("main-reverse", "2002", "/ai　", "@我", "self", "\n问题", at),
		directedDocFloor("other-first", "2002", "", "@我", "self", "：/aiq 别人词", at),
		directedDocFloor("other-reverse", "2002", "/aiq", "@我", "self", " 别人词", at),
		docFloor("bare-main", "2002", "/ai 不应触发", at),
		docFloor("bare-other", "2002", "/aiq 不应触发", at),
		docFloor("typed", "2002", "@我 /ai 手打", at),
		directedDocFloor("everyone", "2002", "", "@所有人", "all", " /ai 不应触发", at),
		docFloor("plain", "2002", "普通评论", at),
		docFloor("owner", "1001", "/ai 自己", at),
		directedDocFloor("owner-yield", "1001", "/ai ", "@同事", "person", " 问题", at),
		directedDocFloor("owner-mid", "1001", "/ai 帮我回 ", "@同事", "person", "", at),
	}
	if err := h.fileDocSnapshot(c, docSnapshotWithFloors(floors...), time.Time{}, "", false); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"main-first": "问题", "main-reverse": "问题", "other-first": "别人词", "other-reverse": "别人词",
		"owner": "自己", "owner-mid": "帮我回 @同事",
	}
	if len(sp.st.Triggers) != len(want) {
		t.Fatalf("got %d document triggers, want %d: %+v", len(sp.st.Triggers), len(want), sp.st.Triggers)
	}
	for _, trigger := range sp.st.Triggers {
		id := trigger.LarkRequest.Doc.Reply
		request, ok := want[id]
		if !ok || trigger.LarkText != request {
			t.Errorf("unexpected document trigger %s with request %q", id, trigger.LarkText)
			continue
		}
		if trigger.LarkRequest.Actor == larkMember {
			if delivery, ok := sp.larkDeliveryLocked(trigger); !ok || delivery.mode != larkRestricted {
				t.Errorf("member delivery = %+v, %t", delivery, ok)
			}
		}
	}
}

func TestLarkDocFullTriggerKeepsPriority(t *testing.T) {
	sp, h, c := directedDocFixture(t, true)
	at := time.Now().Add(2 * time.Second)
	floors := []extproto.LarkDocReply{
		docFloor("plain", "2002", "成员原样交办", at),
		docFloor("bare-main", "2002", "/ai 问题", at),
		docFloor("bare-other", "2002", "/aiq 全量原文", at),
		docFloor("typed", "2002", "@我 /ai 手打也全量", at),
		docFloor("member-alias", "2002", "/ai fast 全量任务", at),
		directedDocFloor("owner-other", "1001", "/ai ", "@同事", "person", " 全量不让路", at),
	}
	if err := h.fileDocSnapshot(c, docSnapshotWithFloors(floors...), time.Time{}, "", false); err != nil {
		t.Fatal(err)
	}
	if len(sp.st.Triggers) != len(floors) {
		t.Fatalf("full mode created %d tasks, want %d", len(sp.st.Triggers), len(floors))
	}
	for _, trigger := range sp.st.Triggers {
		switch trigger.LarkRequest.Doc.Reply {
		case "plain":
			if trigger.LarkText != "成员原样交办" {
				t.Errorf("plain full request = %q", trigger.LarkText)
			}
		case "member-alias":
			if trigger.Alias != "fast" || trigger.LarkText != "全量任务" {
				t.Errorf("full mode alias regressed: %+v", trigger)
			}
		case "owner-other":
			if trigger.LarkText != "@同事 全量不让路" {
				t.Errorf("full mode must precede owner yield: %q", trigger.LarkText)
			}
		}
	}
}

func TestLarkDocDirectedRejectsMismatchedParts(t *testing.T) {
	reply := directedDocFloor("bad", "2002", "", "@我", "self", " /ai 问题", time.Now())
	reply.Text = "被改过 /ai 问题"
	if mentions := docReplyMentions(reply); mentions != nil {
		t.Fatalf("mismatched parts produced trusted mentions: %+v", mentions)
	}
}
