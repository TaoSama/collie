package collie

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBuildIngressEventCountsSelfMentionAsAtMe(t *testing.T) {
	c := InboxConv{ID: convID(larkxID, "oc_g"), Ext: larkxID, Chat: "oc_g", Name: "G", Kind: chatGroup}
	base := incomingMsg{Chat: "oc_g", ChatKind: chatGroup, ID: "m1", Sender: "u_me", Mine: true, Text: "hi", At: time.Now(), Live: true}

	selfMention := base
	selfMention.Mention = true // extension switch on: own @-mention, legacy adapter sends no at_me
	ev := buildIngressEvent(c, selfMention, "", false, true, false, nil)
	if !ev.AtMe || !ev.FromYou {
		t.Fatalf("self mention must be AtMe, got AtMe=%v FromYou=%v", ev.AtMe, ev.FromYou)
	}

	switchOff := base
	switchOff.ID = "m2"
	ev2 := buildIngressEvent(c, switchOff, "", false, true, false, nil)
	if ev2.AtMe {
		t.Fatal("with the switch off the own message must not count as AtMe")
	}

	other := base
	other.ID = "m3"
	other.Sender, other.Mine, other.AtMe = "u_a", false, true
	ev3 := buildIngressEvent(c, other, "", false, true, false, nil)
	if !ev3.AtMe || ev3.FromYou {
		t.Fatalf("someone else @-ing you stays AtMe and not FromYou: %+v", ev3)
	}
}

func TestExtWatchSelfMentionReachesAtMeRulesBySwitch(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	pid := addTestSmallModelProvider(t, h)
	larkM := fakeManifest("larkx", "archive")
	authorizeLarkGroupForTest(t, h, "oc_g", "Duty Group")

	var calls atomic.Int32
	sp.mu.Lock()
	sp.semanticHook = func(ctx context.Context, rule ExtWatchRule, ev IngressEvent) (IngressSemanticResult, error) {
		calls.Add(1)
		return IngressSemanticResult{Verdict: watchActionWake, Summary: "hit"}, nil
	}
	sp.mu.Unlock()

	rule, _, err := sp.addWatch(watchCreateSpec{
		Kind: "rule", Name: "AtMe Only", Enabled: boolPtr(true), Action: "semantic",
		Filter: WatchFilter{Channel: "larkx", Scopes: []string{"group"}, Chats: []string{"oc_g"}, AtMe: true},
		Semantic: map[string]any{
			"provider_id": pid, "model": "gpt-luna-mini",
			"filter_prompt": "at me only", "llm_prompt": "handle", "reply_mode": "approval",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The rule intentionally has no include_self flag, like every UI-created rule.
	if rule.IncludeSelf {
		t.Fatal("test rule must keep IncludeSelf=false")
	}

	incoming := func(msgID string, mine, atMe, mention bool, sender string) {
		if _, _, err := h.fileIncoming(larkM, incomingMsg{
			Chat: "oc_g", ChatName: "Duty Group", ChatKind: "group",
			ID: msgID, Sender: sender, SenderName: sender, Mine: mine,
			AtMe: atMe, Mention: mention, Text: "/help", At: time.Now(), Live: true,
		}); err != nil {
			t.Fatalf("fileIncoming %s: %v", msgID, err)
		}
	}

	// Switch ON, legacy adapter wire shape: mention only, no at_me flag.
	incoming("self_on_legacy", true, false, true, "u_me")
	// Switch ON, updated adapter: both flags arrive.
	incoming("self_on_new", true, true, true, "u_me")
	// Switch OFF: neither flag — the rule must not see the own message.
	incoming("self_off", true, false, false, "u_me")
	// Someone else @-ing you keeps working.
	incoming("other_at", false, true, false, "u_a")
	sp.semanticWg.Wait()

	if got := calls.Load(); got != 3 {
		t.Fatalf("semantic calls=%d, want 3 (two self-mention states on + one other @)", got)
	}
	perRule, _, err := sp.watchStatsByWindow([]string{rule.ID}, "all")
	if err != nil {
		t.Fatal(err)
	}
	if perRule[rule.ID].Matched != 3 {
		t.Fatalf("matched=%d, want 3; stats=%+v", perRule[rule.ID].Matched, perRule[rule.ID])
	}
}

func TestExtWatchSelfMentionLegacyReplayAfterRuleVerdict(t *testing.T) {
	cases := []struct {
		name        string
		verdict     string
		hookErr     error
		wantLegacy  bool
		wantWakeTrg bool
	}{
		{name: "llm ignore replays legacy", verdict: watchActionIgnore, wantLegacy: true},
		{name: "regex miss replays legacy", verdict: watchActionIgnore, wantLegacy: true},
		{name: "hook error replays legacy", hookErr: errors.New("gateway down"), wantLegacy: true},
		{name: "wake takes over without duplicate legacy", verdict: watchActionWake, wantWakeTrg: true},
		{name: "notify takes over without duplicate legacy", verdict: watchActionNotify},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sp, h, _ := newExtTestHub(t)
			pid := addTestSmallModelProvider(t, h)
			larkM := fakeManifest("larkx", "archive")
			authorizeLarkGroupForTest(t, h, "oc_g", "Duty Group")
			sp.mu.Lock()
			sp.semanticHook = func(ctx context.Context, rule ExtWatchRule, ev IngressEvent) (IngressSemanticResult, error) {
				if tc.hookErr != nil {
					return IngressSemanticResult{}, tc.hookErr
				}
				return IngressSemanticResult{Verdict: tc.verdict, Summary: tc.name}, nil
			}
			sp.mu.Unlock()

			if _, _, err := sp.addWatch(watchCreateSpec{
				Kind: "rule", Name: "AtMe Rule", Enabled: boolPtr(true), Action: "semantic",
				Filter: WatchFilter{Channel: "larkx", Scopes: []string{"group"}, Chats: []string{"oc_g"}, AtMe: true},
				Semantic: map[string]any{
					"provider_id": pid, "model": "gpt-luna-mini",
					"filter_prompt": "at me", "llm_prompt": "handle", "reply_mode": "approval",
				},
			}); err != nil {
				t.Fatal(err)
			}

			msgID := "self_" + tc.name
			if _, _, err := h.fileIncoming(larkM, incomingMsg{
				Chat: "oc_g", ChatName: "Duty Group", ChatKind: "group",
				ID: msgID, Sender: "u_me", SenderName: "Me", Mine: true,
				AtMe: false, Mention: true, Text: "/help look at this", At: time.Now(), Live: true,
			}); err != nil {
				t.Fatal(err)
			}
			sp.semanticWg.Wait()

			sp.mu.Lock()
			legacyKey := "ext:larkx:oc_g:" + msgID
			hasLegacy := false
			legacyText := ""
			watchCount := 0
			for _, tr := range sp.st.Triggers {
				if tr.Key == legacyKey {
					hasLegacy = true
					legacyText = tr.Text
				}
				if strings.HasPrefix(tr.Key, "watch:") {
					watchCount++
				}
			}
			_, pending := sp.selfMentionTakeovers[msgID]
			sp.mu.Unlock()

			if hasLegacy != tc.wantLegacy {
				t.Fatalf("legacy trigger present=%v want %v", hasLegacy, tc.wantLegacy)
			}
			if tc.wantLegacy {
				// The replay must use the assembled legacy prompt with the
				// extension/conversation header, not the bare message body.
				if !strings.HasPrefix(legacyText, "[larkx ·") || !strings.Contains(legacyText, "/help look at this") {
					t.Fatalf("replayed legacy text lost context assembly: %q", legacyText)
				}
			}
			if (watchCount > 0) != tc.wantWakeTrg {
				t.Fatalf("watch trigger count=%d, want wake=%v", watchCount, tc.wantWakeTrg)
			}
			if pending {
				t.Fatal("self-mention takeover state must be cleaned up after all verdicts")
			}
		})
	}
}

func TestExtWatchSelfMentionOneWakeAmongIgnoresSuppressesLegacy(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	pid := addTestSmallModelProvider(t, h)
	larkM := fakeManifest("larkx", "archive")
	authorizeLarkGroupForTest(t, h, "oc_g", "Duty Group")
	var ruleCounter atomic.Int32
	sp.mu.Lock()
	sp.semanticHook = func(ctx context.Context, rule ExtWatchRule, ev IngressEvent) (IngressSemanticResult, error) {
		// The second rule wakes; the first one ignores.
		if ruleCounter.Add(1)%2 == 0 {
			return IngressSemanticResult{Verdict: watchActionWake}, nil
		}
		return IngressSemanticResult{Verdict: watchActionIgnore}, nil
	}
	sp.mu.Unlock()

	spec := func(name string) watchCreateSpec {
		return watchCreateSpec{
			Kind: "rule", Name: name, Enabled: boolPtr(true), Action: "semantic",
			Filter: WatchFilter{Channel: "larkx", Scopes: []string{"group"}, Chats: []string{"oc_g"}, AtMe: true},
			Semantic: map[string]any{
				"provider_id": pid, "model": "gpt-luna-mini",
				"filter_prompt": "at me", "llm_prompt": "handle", "reply_mode": "approval",
			},
		}
	}
	if _, _, err := sp.addWatch(spec("Rule A")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := sp.addWatch(spec("Rule B")); err != nil {
		t.Fatal(err)
	}

	msgID := "self_multi"
	if _, _, err := h.fileIncoming(larkM, incomingMsg{
		Chat: "oc_g", ChatName: "Duty Group", ChatKind: "group",
		ID: msgID, Sender: "u_me", SenderName: "Me", Mine: true,
		AtMe: true, Mention: true, Text: "/help", At: time.Now(), Live: true,
	}); err != nil {
		t.Fatal(err)
	}
	sp.semanticWg.Wait()

	sp.mu.Lock()
	legacyKey := "ext:larkx:oc_g:" + msgID
	hasLegacy, watchCount := false, 0
	for _, tr := range sp.st.Triggers {
		if tr.Key == legacyKey {
			hasLegacy = true
		}
		if strings.HasPrefix(tr.Key, "watch:") {
			watchCount++
		}
	}
	_, pending := sp.selfMentionTakeovers[msgID]
	sp.mu.Unlock()

	if hasLegacy {
		t.Fatal("one waking rule must take over; the legacy wake stays suppressed")
	}
	if watchCount == 0 {
		t.Fatal("the waking rule must produce a watch trigger")
	}
	if pending {
		t.Fatal("takeover state must be cleaned up")
	}
}

// TestExtWatchSelfMentionRegexMissReplaysLegacyWithoutModel reproduces the P1
// review scenario through the real zero-token regex hook (no model provider):
// a self @-mention that the regex does not match must still wake the agent.
func TestExtWatchSelfMentionRegexMissReplaysLegacyWithoutModel(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	larkM := fakeManifest("larkx", "archive")
	authorizeLarkGroupForTest(t, h, "oc_g", "Duty Group")

	// No small-model extension/provider is configured: the regex hook is local.
	if _, _, err := sp.addWatch(watchCreateSpec{
		Kind: "rule", Name: "Deploy Regex", Enabled: boolPtr(true), Action: "semantic",
		Filter: WatchFilter{Channel: "larkx", Scopes: []string{"group"}, Chats: []string{"oc_g"}, AtMe: true},
		Semantic: map[string]any{
			"filter_mode": "regex", "filter_pattern": `^/deploy\b`,
			"llm_prompt": "run the deploy", "reply_mode": "approval",
		},
	}); err != nil {
		t.Fatal(err)
	}

	msgID := "self_regex_miss"
	if _, _, err := h.fileIncoming(larkM, incomingMsg{
		Chat: "oc_g", ChatName: "Duty Group", ChatKind: "group",
		ID: msgID, Sender: "u_me", SenderName: "Me", Mine: true,
		AtMe: false, Mention: true, Text: "帮我看下这个 bug", At: time.Now(), Live: true,
	}); err != nil {
		t.Fatal(err)
	}
	sp.semanticWg.Wait()

	sp.mu.Lock()
	legacyKey := "ext:larkx:oc_g:" + msgID
	hasLegacy, watchCount := false, 0
	for _, tr := range sp.st.Triggers {
		if tr.Key == legacyKey {
			hasLegacy = true
		}
		if strings.HasPrefix(tr.Key, "watch:") {
			watchCount++
		}
	}
	_, pending := sp.selfMentionTakeovers[msgID]
	sp.mu.Unlock()

	if !hasLegacy {
		t.Fatal("a regex miss must replay the explicit self @-mention legacy wake")
	}
	if watchCount != 0 {
		t.Fatal("the non-matching regex rule must not produce a watch trigger")
	}
	if pending {
		t.Fatal("takeover state must be cleaned up")
	}

	// And when the regex matches, the rule takes over with no duplicate legacy.
	hitID := "self_regex_hit"
	if _, _, err := h.fileIncoming(larkM, incomingMsg{
		Chat: "oc_g", ChatName: "Duty Group", ChatKind: "group",
		ID: hitID, Sender: "u_me", SenderName: "Me", Mine: true,
		AtMe: false, Mention: true, Text: "/deploy now", At: time.Now(), Live: true,
	}); err != nil {
		t.Fatal(err)
	}
	sp.semanticWg.Wait()
	sp.mu.Lock()
	hasLegacyHit := false
	watchHits := 0
	for _, tr := range sp.st.Triggers {
		if tr.Key == "ext:larkx:oc_g:"+hitID {
			hasLegacyHit = true
		}
		if strings.HasPrefix(tr.Key, "watch:") {
			watchHits++
		}
	}
	sp.mu.Unlock()
	if hasLegacyHit {
		t.Fatal("a regex match must take over and suppress the duplicate legacy wake")
	}
	if watchHits != 1 {
		t.Fatalf("want exactly one regex watch trigger, got %d", watchHits)
	}
}

func TestExtWatchSelfMentionOffLeavesPrivateChatAndOtherRulesUntouched(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	pid := addTestSmallModelProvider(t, h)
	larkM := fakeManifest("larkx", "archive")

	// A DM-scoped rule without the @me gate: private chats never depended on it.
	dmConv := InboxConv{
		ID: convID(larkxID, "oc_dm"), Ext: larkxID, Chat: "oc_dm",
		Name: "Alice", Kind: "dm", On: true, Anyone: true,
	}
	tx, err := h.store.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := putInboxConv(tx, &dmConv); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	h.store.mu.Lock()
	h.store.convs[dmConv.ID] = &dmConv
	h.store.mu.Unlock()

	var calls atomic.Int32
	sp.mu.Lock()
	sp.semanticHook = func(ctx context.Context, rule ExtWatchRule, ev IngressEvent) (IngressSemanticResult, error) {
		calls.Add(1)
		return IngressSemanticResult{Verdict: watchActionWake}, nil
	}
	sp.mu.Unlock()

	dmRule, _, err := sp.addWatch(watchCreateSpec{
		Kind: "rule", Name: "DM Rule", Enabled: boolPtr(true), Action: "semantic",
		Filter: WatchFilter{Channel: "larkx", Scopes: []string{"dm"}},
		Semantic: map[string]any{
			"provider_id": pid, "model": "gpt-luna-mini",
			"filter_prompt": "dm", "llm_prompt": "handle", "reply_mode": "approval",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := h.fileIncoming(larkM, incomingMsg{
		Chat: "oc_dm", ChatName: "Alice", ChatKind: "dm",
		ID: "dm1", Sender: "u_a", SenderName: "Alice", Mine: false,
		Text: "hello", At: time.Now(), Live: true,
	}); err != nil {
		t.Fatal(err)
	}
	// Own DM message with the switch off: self messages still skip rules without include_self.
	if _, _, err := h.fileIncoming(larkM, incomingMsg{
		Chat: "oc_dm", ChatName: "Alice", ChatKind: "dm",
		ID: "dm2", Sender: "u_me", SenderName: "Me", Mine: true,
		Text: "note to self", At: time.Now(), Live: true,
	}); err != nil {
		t.Fatal(err)
	}
	sp.semanticWg.Wait()

	if calls.Load() != 1 {
		t.Fatalf("dm rule calls=%d, want 1 (other people's DM only)", calls.Load())
	}
	perRule, _, err := sp.watchStatsByWindow([]string{dmRule.ID}, "all")
	if err != nil {
		t.Fatal(err)
	}
	if perRule[dmRule.ID].Matched != 1 {
		t.Fatalf("dm matched=%d, want 1", perRule[dmRule.ID].Matched)
	}
}
