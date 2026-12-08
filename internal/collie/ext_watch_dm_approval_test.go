package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

func TestWatchRuleLarkDMApprovalBoundaries(t *testing.T) {
	tests := []struct {
		name       string
		chatKind   string
		replyMode  string
		scopes     []string
		fromYou    bool
		authorized bool
		want       bool
	}{
		{
			name:      "unauthorized dm approval",
			chatKind:  watchScopeDM,
			replyMode: watchReplyModeApproval,
			scopes:    []string{watchScopeDM},
			want:      true,
		},
		{
			name:      "unauthorized dm auto remains closed",
			chatKind:  watchScopeDM,
			replyMode: watchReplyModeAuto,
			scopes:    []string{watchScopeDM},
		},
		{
			name:      "unauthorized group approval remains closed",
			chatKind:  chatGroup,
			replyMode: watchReplyModeApproval,
			scopes:    []string{watchScopeDM, watchScopeGroup},
		},
		{
			name:      "unauthorized doc approval remains closed",
			chatKind:  watchScopeDoc,
			replyMode: watchReplyModeApproval,
			scopes:    []string{watchScopeDoc},
		},
		{
			name:       "self chat remains excluded",
			chatKind:   chatSelf,
			replyMode:  watchReplyModeApproval,
			scopes:     []string{watchScopeDM},
			fromYou:    true,
			authorized: true,
		},
		{
			name:      "dm event must match dm rule scope",
			chatKind:  watchScopeDM,
			replyMode: watchReplyModeApproval,
			scopes:    []string{watchScopeGroup},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rule := &ExtWatchRule{
				Action: watchActionSemantic,
				Filter: WatchFilter{
					Channel: larkxID,
					Scopes:  tc.scopes,
					Chats:   []string{"chat"},
				},
				Semantic: map[string]any{
					"filter_prompt": "match",
					"reply_mode":    tc.replyMode,
				},
			}
			ev := IngressEvent{
				Channel:        larkxID,
				Chat:           "chat",
				ChatKind:       tc.chatKind,
				FromYou:        tc.fromYou,
				LarkAuthorized: tc.authorized,
			}
			got := watchRuleAllowed(ev, rule) && rule.Filter.matches(ev, nil)
			if got != tc.want {
				t.Fatalf("authorized semantic match = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestExtWatchLarkDMApprovalDraftFlow(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	providerID := addTestSmallModelProvider(t, h)
	manifest := fakeManifest(larkxID, "archive")

	var calls atomic.Int32
	sp.SetIngressSemanticHook(func(_ context.Context, _ ExtWatchRule, _ IngressEvent) (IngressSemanticResult, error) {
		calls.Add(1)
		return IngressSemanticResult{Verdict: watchActionWake, Summary: "matched", LatencyMs: 20}, nil
	})
	rule, _, err := sp.addWatch(watchCreateSpec{
		Kind:    watchKindRule,
		Name:    "DM approval",
		Enabled: boolPtr(true),
		Action:  watchActionSemantic,
		Filter:  WatchFilter{Channel: larkxID, Scopes: []string{watchScopeDM}},
		Semantic: map[string]any{
			"provider_id": providerID, "model": "m1",
			"filter_prompt": "match", "llm_prompt": "draft a reply",
			"reply_mode": watchReplyModeApproval, "include_ai_footer": false,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	const messageText = "想确认周五的行程安排"
	conv, legacy, err := h.fileIncoming(manifest, incomingMsg{
		Chat: "new-peer", ChatName: "New Peer", ChatKind: watchScopeDM,
		ID: "message-1", Sender: "sender-1", SenderName: "Peer",
		Text: messageText, At: time.Now(), Live: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if legacy != nil {
		t.Fatalf("closed DM created a legacy trigger: %+v", legacy)
	}
	if conv.On || conv.Anyone || conv.AllowDangerous {
		t.Fatalf("test requires an unopened restricted DM: %+v", conv)
	}
	sp.semanticWg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("semantic calls = %d, want 1", calls.Load())
	}

	sp.mu.Lock()
	var trig *Trigger
	for _, candidate := range sp.st.Triggers {
		if candidate.WatchRuleID == rule.ID {
			trig = candidate
			break
		}
	}
	var delivery larkDelivery
	deliveryOK := false
	if trig != nil {
		delivery, deliveryOK = sp.larkDeliveryLocked(trig)
	}
	sp.mu.Unlock()
	if trig == nil {
		t.Fatal("semantic match did not create a watch trigger")
	}
	if trig.Thread != mainThread || trig.Source != watchSource || trig.WatchReplyMode != watchReplyModeApproval {
		t.Fatalf("unexpected watch trigger: %+v", trig)
	}
	if trig.WatchOriginSource != larkSource || trig.WatchOriginThread != "ext:larkx:new-peer" ||
		trig.LarkRequest == nil || trig.LarkRequest.Actor != larkMember || trig.LarkRequest.Grant != 0 {
		t.Fatalf("unexpected origin or elevated grant: %+v req=%+v", trig, trig.LarkRequest)
	}
	if !deliveryOK || delivery.mode != larkRestricted || delivery.actor != larkMember || delivery.grant != 0 {
		t.Fatalf("delivery = %+v, ok=%v; want restricted member without a grant", delivery, deliveryOK)
	}
	const href = "#/inbox/larkx/new-peer"
	for _, fragment := range []string{messageText, "inbox: " + href, "--draft", "严禁直接外发"} {
		if !strings.Contains(trig.Text, fragment) {
			t.Errorf("trigger text is missing %q:\n%s", fragment, trig.Text)
		}
	}

	if _, err := h.sendOut(trig.WatchOriginThread, "must not auto-send", extproto.KindAnswer, runInfo{}, trig.ID); err == nil || !strings.Contains(err.Error(), "人工审批") {
		t.Fatalf("approval trigger direct send error = %v", err)
	}
	if outs := h.store.outs("conv = ?", conv.ID); len(outs) != 0 {
		t.Fatalf("direct send created outbox items: %+v", outs)
	}

	payload, err := json.Marshal(map[string]any{
		"thread": mainThread,
		"text":   "草稿已准备好，请确认。",
		"re":     trig.ID,
		"inbox":  href,
		"draft":  "周五的安排没有问题。",
	})
	if err != nil {
		t.Fatal(err)
	}
	replyRec := httptest.NewRecorder()
	sp.s.superReply(replyRec, httptest.NewRequest(http.MethodPost, "/api/super/reply", bytes.NewReader(payload)))
	if replyRec.Code != http.StatusOK {
		t.Fatalf("draft reply status = %d, body = %s", replyRec.Code, replyRec.Body)
	}
	var replyBody struct {
		Entry string `json:"entry"`
	}
	if err := json.Unmarshal(replyRec.Body.Bytes(), &replyBody); err != nil || replyBody.Entry == "" {
		t.Fatalf("draft reply response = %+v, err=%v", replyBody, err)
	}

	sp.mu.Lock()
	entry, _ := sp.entryLocked(replyBody.Entry)
	var reminder inboxReminder
	hasReminder := entry != nil && entry.InboxReminder != nil
	if hasReminder {
		reminder = *entry.InboxReminder
	}
	sp.mu.Unlock()
	if !hasReminder || entry.Thread != mainThread {
		t.Fatalf("draft entry or reminder missing: entry=%+v", entry)
	}
	if reminder.Href != href || reminder.Draft != "周五的安排没有问题。" ||
		reminder.WatchRuleID != rule.ID || reminder.WatchMsgKey != trig.WatchMsgKey || !reminder.WatchNoAIFooter {
		t.Fatalf("incomplete draft reminder: %+v", reminder)
	}

	draftRec := httptest.NewRecorder()
	sp.s.inboxReminderDraft(draftRec, httptest.NewRequest(http.MethodGet, "/api/inbox/reminder?id="+replyBody.Entry, nil))
	var fetched inboxReminder
	if draftRec.Code != http.StatusOK || json.Unmarshal(draftRec.Body.Bytes(), &fetched) != nil || fetched != reminder {
		t.Fatalf("fetch draft status=%d reminder=%+v body=%s", draftRec.Code, fetched, draftRec.Body)
	}
	if outs := h.store.outs("conv = ?", conv.ID); len(outs) != 0 {
		t.Fatalf("draft submission must not auto-send: %+v", outs)
	}
}
