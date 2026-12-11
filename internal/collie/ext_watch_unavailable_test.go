package collie

import (
	"strings"
	"testing"
	"time"
)

func v7UnavailableRuleSpec() watchCreateSpec {
	return watchCreateSpec{
		Kind: "rule", Name: "No Model Rule", Enabled: boolPtr(true), Action: "semantic",
		Filter: WatchFilter{Channel: "larkx", Scopes: []string{"group"}, Chats: []string{"oc_duty"}},
		Semantic: map[string]any{
			"provider_id": "sm_missing", "model": "gpt-luna-mini",
			"filter_prompt": "only urgent", "llm_prompt": "draft reply", "reply_mode": "approval",
		},
	}
}

// The rule page must see why a v7 semantic rule cannot run instead of only
// learning it from missing replies.
func TestSemanticReadinessReportsUnavailableReason(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	larkM := fakeManifest("larkx", "archive")
	authorizeLarkGroupForTest(t, h, "oc_duty", "Duty Group")

	rule, _, err := sp.addWatch(v7UnavailableRuleSpec())
	if err != nil {
		t.Fatalf("v7 rule without a provider should still save: %v", err)
	}
	enableSmallModelForTest(t, h) // feature on, but the rule's provider is still missing
	if got := sp.semanticReadiness()[rule.ID]; got != watchSemanticReasonNoModel {
		t.Fatalf("readiness=%q, want %q", got, watchSemanticReasonNoModel)
	}

	pid := addTestSmallModelProvider(t, h)
	cp := rule.clone()
	cp.Semantic["provider_id"] = pid
	if _, _, err := sp.updateWatch(rule.ID, watchUpdateSpec{Semantic: cp.Semantic}); err != nil {
		t.Fatal(err)
	}
	if reason, ok := sp.semanticReadiness()[rule.ID]; ok {
		t.Fatalf("rule with a working provider should be ready, got reason %q", reason)
	}

	if _, err := h.configure(featureSmallModel, func(x *ExtSetting) { x.Enabled = false }); err != nil {
		t.Fatal(err)
	}
	if got := sp.semanticReadiness()[rule.ID]; got != watchSemanticReasonDisabled {
		t.Fatalf("readiness after disable=%q, want %q", got, watchSemanticReasonDisabled)
	}

	// Non-v7 and non-semantic rules never appear in the readiness map.
	legacy, _, err := sp.addWatch(watchCreateSpec{
		Kind: "watch", Name: "Legacy", Enabled: boolPtr(true), Action: "notify",
		Filter: WatchFilter{Channel: "larkx", Scopes: []string{"group"}, Chats: []string{"oc_duty"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := sp.semanticReadiness()[legacy.ID]; ok {
		t.Fatal("legacy rules must not carry a semantic readiness reason")
	}
	_ = larkM
}

// A message matching a v7 rule whose classifier cannot run lands in the error
// ledger with a fixed reason, but the rule is neither consumed nor disabled and
// no Router trigger is produced.
func TestUnavailableSemanticRuleRecordsErrorWithoutConsuming(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	larkM := fakeManifest("larkx", "archive")
	authorizeLarkGroupForTest(t, h, "oc_duty", "Duty Group")

	spec := v7UnavailableRuleSpec()
	spec.Once = true
	rule, _, err := sp.addWatch(spec)
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := h.fileIncoming(larkM, incomingMsg{
		Chat: "oc_duty", ChatName: "Duty Group", ChatKind: "group",
		ID: "m_skip", Sender: "u_other", SenderName: "Bob",
		Text: "urgent alert: replica lag 3s", At: time.Now(), Live: true,
	}); err != nil {
		t.Fatalf("fileIncoming: %v", err)
	}

	errHits, err := sp.listWatchHits(rule.ID, watchVerdictError, "all", 20)
	if err != nil || len(errHits) != 1 {
		t.Fatalf("want one error ledger row, got %+v err=%v", errHits, err)
	}
	if !strings.Contains(errHits[0].Summary, "缺少可用模型") {
		t.Fatalf("error summary %q does not explain the missing model", errHits[0].Summary)
	}

	sp.mu.Lock()
	idx, cur := sp.watchByIDLocked(rule.ID)
	_ = idx
	enabled := cur != nil && cur.Enabled
	hitCount := cur.HitCount
	var watchTriggers int
	for _, tr := range sp.st.Triggers {
		if tr.Source == watchSource && tr.WatchRuleID == rule.ID {
			watchTriggers++
		}
	}
	sp.mu.Unlock()
	if !enabled {
		t.Fatal("an once rule must stay enabled when its classifier never ran")
	}
	if hitCount != 0 {
		t.Fatalf("HitCount=%d, want 0: the rule must not be consumed", hitCount)
	}
	if watchTriggers != 0 {
		t.Fatalf("an unavailable classifier must not publish triggers, got %d", watchTriggers)
	}

	// A repeated delivery must not duplicate the ledger row or overwrite a
	// later real hit.
	if _, _, err := h.fileIncoming(larkM, incomingMsg{
		Chat: "oc_duty", ChatName: "Duty Group", ChatKind: "group",
		ID: "m_skip", Sender: "u_other", SenderName: "Bob",
		Text: "urgent alert: replica lag 3s", At: time.Now(), Live: true,
	}); err != nil {
		t.Fatalf("repeated fileIncoming: %v", err)
	}
	errHits, err = sp.listWatchHits(rule.ID, watchVerdictError, "all", 20)
	if err != nil || len(errHits) != 1 {
		t.Fatalf("repeated delivery duplicated the error row: %+v err=%v", errHits, err)
	}
}
