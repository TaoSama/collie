package collie

import "testing"

func TestKBSelectionLayerSemantics(t *testing.T) {
	sel := newKBSelection(defaultKBRules())

	// A direct message matches the dm layer (enabled) and is stored.
	dm := sel.Evaluate(kbEvent{ChatKind: "dm"})
	if !dm.Store || dm.Rule != "dm" {
		t.Fatalf("dm decision = %+v, want stored via dm", dm)
	}

	// A group chat is blocked by its default-off layer without falling through.
	group := sel.Evaluate(kbEvent{ChatKind: "group"})
	if group.Store {
		t.Fatalf("group must be blocked by its default-off layer, got %+v", group)
	}

	// A mention lands in the first layer; with mentions enabled it is stored.
	mention := sel.Evaluate(kbEvent{ChatKind: "group", Mentioned: true})
	if !mention.Store {
		t.Fatalf("mentioned group message should be stored, got %+v", mention)
	}

	// Turning every rule in the mentions+mine layer off blocks at that layer.
	rules := defaultKBRules()
	rules.ChatRules[kbRuleMentions] = kbChatRule{Enabled: false}
	rules.ChatRules[kbRuleMine] = kbChatRule{Enabled: false, Context: kbMineContextDefault}
	blocked := newKBSelection(rules).Evaluate(kbEvent{ChatKind: "group", Mentioned: true, Mine: true})
	if blocked.Store {
		t.Fatalf("all-off first layer must block without falling through, got %+v", blocked)
	}
}

func TestKBSelectionOverrideWins(t *testing.T) {
	rules := defaultKBRules()
	rules.Overrides = []kbOverride{{Source: "ext:larkx", Ref: "conv-secret", Mode: "skip"}}
	sel := newKBSelection(rules)
	got := sel.Evaluate(kbEvent{Source: "ext:larkx", Ref: "conv-secret", ChatKind: "dm", Mentioned: true})
	if got.Read || got.Store {
		t.Fatalf("skip override must win over every layer, got %+v", got)
	}
}

func TestKBSelectionDocNoImplicitExpiry(t *testing.T) {
	sel := newKBSelection(defaultKBRules())
	got := sel.EvaluateDoc(kbEvent{Source: "x", Ref: "d1", IsDoc: true, DocSignals: map[string]bool{kbRuleAuthored: true}})
	if !got.Store || got.Days != 0 {
		t.Fatalf("docs default to retention, got %+v", got)
	}
}

func TestKBSelectionAttachmentCapped(t *testing.T) {
	rules := defaultKBRules()
	rules.Retention.TextDays = 10
	rules.Retention.AttachmentDays = 30
	sel := newKBSelection(rules)
	if got := sel.attachmentDays(10); got != 10 {
		t.Fatalf("attachment days must cap at text days, got %d", got)
	}
}
