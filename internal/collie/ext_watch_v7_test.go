package collie

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
	"github.com/TaoSama/collie/web"
)

func boolPtr(v bool) *bool { return &v }

func enableSmallModelForTest(t *testing.T, h *extHost) {
	t.Helper()
	h.mu.Lock()
	if h.cat[featureSmallModel] == nil {
		m := &ExtManifest{ManifestVersion: 1, ID: featureSmallModel, Name: "小模型接入", Version: "1.0.0"}
		m.Runtime.Feature = featureSmallModel
		h.cat[featureSmallModel] = m
	}
	h.mu.Unlock()
	if _, err := h.configure(featureSmallModel, func(x *ExtSetting) { x.Enabled = true }); err != nil {
		t.Fatalf("enable small-model: %v", err)
	}
}

func addTestSmallModelProvider(t *testing.T, h *extHost) string {
	t.Helper()
	enableSmallModelForTest(t, h)
	p, err := h.smallModel.upsertProvider(SmallModelUpsert{
		Name:         "Test SM",
		Protocol:     smallModelProtoOpenAIChat,
		BaseURL:      "https://api.example.invalid/v1",
		Models:       []string{"gpt-luna-mini", "m1"},
		DefaultModel: "gpt-luna-mini",
		APIKey:       "sk-test-key",
	})
	if err != nil {
		t.Fatal(err)
	}
	return p.ID
}

func TestExtWatchSemanticHitSkipAndTimeoutFailClosed(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	pid := addTestSmallModelProvider(t, h)
	larkM := fakeManifest("larkx", "archive")

	var calls atomic.Int32
	sp.mu.Lock()
	sp.semanticHook = func(ctx context.Context, rule ExtWatchRule, ev IngressEvent) (IngressSemanticResult, error) {
		calls.Add(1)
		switch {
		case strings.Contains(ev.Text, "urgent"):
			return IngressSemanticResult{Verdict: watchActionWake, Summary: "contains urgent", LatencyMs: 120}, nil
		case strings.Contains(ev.Text, "boom"):
			return IngressSemanticResult{LatencyMs: 300}, errors.New("small model timeout")
		default:
			return IngressSemanticResult{Verdict: watchActionIgnore, Summary: "noise chat", LatencyMs: 80}, nil
		}
	}
	sp.mu.Unlock()

	rule, err := sp.addWatch(WatchCreateSpec{
		Kind:    "rule",
		Name:    "Duty Filter",
		Enabled: boolPtr(true),
		Action:  "semantic",
		Filter:  WatchFilter{Channel: "larkx", Scopes: []string{"group"}, Chats: []string{"oc_duty"}},
		Semantic: map[string]any{
			"provider_id":   pid,
			"model":         "gpt-luna-mini",
			"filter_prompt": "only urgent",
			"llm_prompt":    "read guide.md and draft reply",
			"reply_mode":    "approval",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	inConv := func(chat, msgID, text string) {
		if _, _, err := h.fileIncoming(larkM, incomingMsg{
			Chat:       chat,
			ChatName:   "Duty Group",
			ChatKind:   "group",
			ID:         msgID,
			Sender:     "u_other",
			SenderName: "Bob",
			Text:       text,
			At:         time.Now(),
			Live:       true,
		}); err != nil {
			t.Fatalf("fileIncoming %s: %v", msgID, err)
		}
	}

	// 1. Noise message -> skip (consumed+1, matched+0, 0 triggers)
	inConv("oc_duty", "m_noise", "good morning everyone")
	// 2. Urgent message -> hit (consumed+1, matched+1, 1 trigger)
	inConv("oc_duty", "m_hit", "urgent alert: replica lag 3s")
	// 3. Timeout/error -> fail-closed (verdict='error', consumed+0, matched+0, 0 triggers)
	inConv("oc_duty", "m_err", "boom timeout case")

	sp.semanticWg.Wait()

	if calls.Load() != 3 {
		t.Fatalf("semantic calls=%d, want 3", calls.Load())
	}

	perRule, total, err := sp.watchStatsByWindow([]string{rule.ID}, "all")
	if err != nil {
		t.Fatal(err)
	}
	st := perRule[rule.ID]
	if st.Consumed != 2 || st.Matched != 1 || st.AutoReplied != 0 || st.ManualReplied != 0 {
		t.Fatalf("unexpected rule stats: %+v", st)
	}
	if total.Consumed != 2 || total.Matched != 1 || total.SavedPct != 50 {
		t.Fatalf("unexpected total stats: %+v", total)
	}

	// Exactly 1 trigger queued for the single hit
	sp.mu.Lock()
	var watchTriggers []*Trigger
	for _, tr := range sp.st.Triggers {
		if tr.Source == watchSource && tr.WatchRuleID == rule.ID {
			watchTriggers = append(watchTriggers, tr)
		}
	}
	sp.mu.Unlock()
	if len(watchTriggers) != 1 {
		t.Fatalf("watch triggers=%d, want 1", len(watchTriggers))
	}
	if watchTriggers[0].WatchMsgKey != "larkx:oc_duty:m_hit" || watchTriggers[0].WatchReplyMode != "approval" {
		t.Fatalf("unexpected trigger metadata: %+v", watchTriggers[0])
	}
	if !strings.Contains(watchTriggers[0].Text, "read guide.md and draft reply") {
		t.Fatalf("trigger text missing LLM prompt: %s", watchTriggers[0].Text)
	}

	// Check hits ledger verdicts
	allHits, err := sp.listWatchHits(rule.ID, "all", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(allHits) != 3 {
		t.Fatalf("hits len=%d, want 3", len(allHits))
	}
	hitOnly, err := sp.listWatchHits(rule.ID, "hit", 20)
	if err != nil || len(hitOnly) != 1 || hitOnly[0].MsgKey != "larkx:oc_duty:m_hit" {
		t.Fatalf("hitOnly unexpected: %+v err=%v", hitOnly, err)
	}
}

func TestExtWatchScopeIsolationAndIdempotency(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	pid := addTestSmallModelProvider(t, h)
	larkM := fakeManifest("larkx", "archive")

	var calls atomic.Int32
	sp.mu.Lock()
	sp.semanticHook = func(ctx context.Context, rule ExtWatchRule, ev IngressEvent) (IngressSemanticResult, error) {
		calls.Add(1)
		return IngressSemanticResult{Verdict: watchActionWake, Summary: "ok", LatencyMs: 50}, nil
	}
	sp.mu.Unlock()

	rule, err := sp.addWatch(WatchCreateSpec{
		Kind:    "rule",
		Name:    "Scoped Rule",
		Enabled: boolPtr(true),
		Action:  "semantic",
		Filter:  WatchFilter{Channel: "larkx", Scopes: []string{"group"}, Chats: []string{"oc_selected"}, AtMe: true},
		Semantic: map[string]any{
			"provider_id":   pid,
			"model":         "gpt-luna-mini",
			"filter_prompt": "check",
			"llm_prompt":    "handle",
			"reply_mode":    "approval",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Unselected group -> 0 calls, 0 consumed
	_, _, _ = h.fileIncoming(larkM, incomingMsg{
		Chat: "oc_unselected", ChatName: "Other Group", ChatKind: "group",
		ID: "m1", Sender: "u1", SenderName: "A", Text: "hello", AtMe: true, At: time.Now(), Live: true,
	})
	// 2. Selected group without @me -> 0 calls
	_, _, _ = h.fileIncoming(larkM, incomingMsg{
		Chat: "oc_selected", ChatName: "Selected Group", ChatKind: "group",
		ID: "m2", Sender: "u1", SenderName: "A", Text: "no mention", AtMe: false, At: time.Now(), Live: true,
	})
	// 3. Self message -> 0 calls (anti-loop)
	_, _, _ = h.fileIncoming(larkM, incomingMsg{
		Chat: "oc_selected", ChatName: "Selected Group", ChatKind: "group",
		ID: "m3", Sender: "self", SenderName: "Me", Mine: true, Text: "my own msg", AtMe: true, At: time.Now(), Live: true,
	})
	// 4. Matching message delivered twice -> idempotent deduplication (exactly 1 call, 1 hit)
	msg := incomingMsg{
		Chat: "oc_selected", ChatName: "Selected Group", ChatKind: "group",
		ID: "m4", Sender: "u2", SenderName: "Carol", Text: "@me please check", AtMe: true, At: time.Now(), Live: true,
	}
	_, _, _ = h.fileIncoming(larkM, msg)
	_, _, _ = h.fileIncoming(larkM, msg)

	sp.semanticWg.Wait()

	if calls.Load() != 1 {
		t.Fatalf("semantic calls=%d, want 1", calls.Load())
	}
	perRule, _, err := sp.watchStatsByWindow([]string{rule.ID}, "all")
	if err != nil {
		t.Fatal(err)
	}
	if perRule[rule.ID].Consumed != 1 || perRule[rule.ID].Matched != 1 {
		t.Fatalf("unexpected stats after dedup: %+v", perRule[rule.ID])
	}
}

func TestExtWatchReplyAttributionAndSafetyBoundaries(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	pid := addTestSmallModelProvider(t, h)
	startExt(t, h, "fake")
	h.configure("fake", func(x *ExtSetting) { x.NoWrites = false })
	fakeM := h.cat["fake"]

	sp.mu.Lock()
	sp.semanticHook = func(ctx context.Context, rule ExtWatchRule, ev IngressEvent) (IngressSemanticResult, error) {
		return IngressSemanticResult{Verdict: watchActionWake, Summary: "matched", LatencyMs: 45}, nil
	}
	sp.mu.Unlock()

	autoRule, err := sp.addWatch(WatchCreateSpec{
		Kind: "rule", Name: "Auto Rule", Enabled: boolPtr(true), Action: "semantic",
		Filter:   WatchFilter{Channel: "fake", Scopes: []string{"dm"}},
		Semantic: map[string]any{"provider_id": pid, "model": "m1", "filter_prompt": "yes", "llm_prompt": "auto reply", "reply_mode": "auto"},
	})
	if err != nil {
		t.Fatal(err)
	}
	approvalRule, err := sp.addWatch(WatchCreateSpec{
		Kind: "rule", Name: "Approval Rule", Enabled: boolPtr(true), Action: "semantic",
		Filter:   WatchFilter{Channel: "fake", Scopes: []string{"dm"}},
		Semantic: map[string]any{"provider_id": pid, "model": "m1", "filter_prompt": "yes", "llm_prompt": "draft reply", "reply_mode": "approval"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Verify default include_ai_footer == true when omitted.
	if !parseWatchSemanticConfig(autoRule.Semantic).includeAIFooter() {
		t.Fatalf("expected include_ai_footer default true")
	}

	// Ingest a DM message; both rules hit.
	if _, _, err := h.fileIncoming(fakeM, incomingMsg{
		Chat: "c_dm", ChatName: "Alice", ChatKind: "dm",
		ID: "msg_1", Sender: "u_alice", SenderName: "Alice", Text: "can you check?", At: time.Now(), Live: true,
	}); err != nil {
		t.Fatal(err)
	}
	sp.semanticWg.Wait()

	// Locate the two triggers.
	var autoTrig, apprTrig *Trigger
	sp.mu.Lock()
	for _, tr := range sp.st.Triggers {
		if tr.WatchRuleID == autoRule.ID {
			autoTrig = tr
		}
		if tr.WatchRuleID == approvalRule.ID {
			apprTrig = tr
		}
	}
	sp.mu.Unlock()
	if autoTrig == nil || apprTrig == nil {
		t.Fatalf("expected both triggers, got auto=%v appr=%v", autoTrig, apprTrig)
	}

	// 1. Approval rule MUST reject direct sendOut (safety gate).
	if _, err := h.sendOut("ext:fake:c_dm", "trying to bypass", extproto.KindAnswer, runInfo{}, apprTrig.ID); err == nil {
		t.Fatalf("expected approval-mode rule to reject direct sendOut")
	}

	// 2. Auto rule succeeds with NoWrites=false, includes default AI footer, and increments auto_replied once.
	sent, err := h.sendOut("ext:fake:c_dm", "auto reply text", extproto.KindAnswer, runInfo{}, autoTrig.ID)
	if err != nil {
		t.Fatalf("auto sendOut failed: %v", err)
	}
	if sent.WatchRuleID != autoRule.ID || sent.WatchReplyKind != "auto" {
		t.Fatalf("unexpected outbox watch metadata: %+v", sent)
	}
	if sent.Footer == "" || !strings.Contains(sent.Text, "AI") {
		t.Fatalf("expected default AI footer when include_ai_footer=true, got footer=%q text=%q", sent.Footer, sent.Text)
	}
	// Idempotent double-call must not double count.
	sp.recordWatchReplySent(autoRule.ID, autoTrig.WatchMsgKey, "auto")

	// 3. When NoWrites=true, even auto rule is blocked by backend gate AND new hits downgrade to approval.
	h.configure("fake", func(x *ExtSetting) { x.NoWrites = true })
	if _, err := h.sendOut("ext:fake:c_dm", "blocked when no_writes", extproto.KindAnswer, runInfo{}, autoTrig.ID); err == nil {
		t.Fatalf("expected NoWrites=true to reject auto sendOut")
	}
	if _, _, err := h.fileIncoming(fakeM, incomingMsg{
		Chat: "c_dm", ChatName: "Alice", ChatKind: "dm",
		ID: "msg_2", Sender: "u_alice", SenderName: "Alice", Text: "second question", At: time.Now(), Live: true,
	}); err != nil {
		t.Fatal(err)
	}
	sp.semanticWg.Wait()
	sp.mu.Lock()
	var downgradedMode string
	for _, tr := range sp.st.Triggers {
		if tr.WatchRuleID == autoRule.ID && tr.WatchMsgKey == "fake:c_dm:msg_2" {
			downgradedMode = tr.WatchReplyMode
		}
	}
	sp.mu.Unlock()
	if downgradedMode != "approval" {
		t.Fatalf("expected auto rule downgraded to approval when NoWrites=true, got %q", downgradedMode)
	}

	// 4. Human approval path: Collie reminder entry -> POST /api/inbox/reply with reminder_entry_id.
	h.configure("fake", func(x *ExtSetting) { x.NoWrites = false })
	reminder := &Entry{
		ID: "e_rem_1", Role: "collie", Thread: mainThread, Text: "Draft ready",
		At: time.Now(),
		InboxReminder: &inboxReminder{
			Href:        "#/inbox/fake/c_dm",
			Draft:       "Human-approved draft text",
			WatchRuleID: approvalRule.ID,
			WatchMsgKey: apprTrig.WatchMsgKey,
		},
	}
	sp.mu.Lock()
	sp.st.Entries = append(sp.st.Entries, reminder)
	sp.mu.Unlock()
	sp.s.web = web.FS
	sp.s.auths = newAuth(sp.db, "master")
	mux := http.NewServeMux()
	sp.s.extRoutes(mux)

	replyReq := httptest.NewRequest(http.MethodPost, "/api/inbox/reply", strings.NewReader(`{"id":"fake:c_dm","text":"Approved reply","reminder_entry_id":"e_rem_1"}`))
	replyReq.Header.Set("Authorization", "Bearer master")
	replyRec := httptest.NewRecorder()
	mux.ServeHTTP(replyRec, replyReq)
	if replyRec.Code != http.StatusOK {
		t.Fatalf("inbox reply status=%d body=%s", replyRec.Code, replyRec.Body.String())
	}

	// Verify final 4-metric counts
	perRule, total, err := sp.watchStatsByWindow([]string{autoRule.ID, approvalRule.ID}, "all")
	if err != nil {
		t.Fatal(err)
	}
	if perRule[autoRule.ID].AutoReplied != 1 || perRule[autoRule.ID].ManualReplied != 0 {
		t.Fatalf("unexpected autoRule stats: %+v", perRule[autoRule.ID])
	}
	if perRule[approvalRule.ID].AutoReplied != 0 || perRule[approvalRule.ID].ManualReplied != 1 {
		t.Fatalf("unexpected approvalRule stats: %+v", perRule[approvalRule.ID])
	}
	if total.AutoReplied != 1 || total.ManualReplied != 1 {
		t.Fatalf("unexpected total reply stats: %+v", total)
	}
}

func TestExtWatchIncludeAIFooterSwitchAutoAndApproval(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	pid := addTestSmallModelProvider(t, h)
	startExt(t, h, "fake")
	h.configure("fake", func(x *ExtSetting) { x.NoWrites = false })
	fakeM := h.cat["fake"]

	sp.mu.Lock()
	sp.semanticHook = func(ctx context.Context, rule ExtWatchRule, ev IngressEvent) (IngressSemanticResult, error) {
		return IngressSemanticResult{Verdict: watchActionWake, Summary: "matched", LatencyMs: 30}, nil
	}
	sp.mu.Unlock()

	autoNoFooter, err := sp.addWatch(WatchCreateSpec{
		Kind: "rule", Name: "Auto No Footer", Enabled: boolPtr(true), Action: "semantic",
		Filter: WatchFilter{Channel: "fake", Scopes: []string{"dm"}},
		Semantic: map[string]any{
			"provider_id": pid, "model": "m1", "filter_prompt": "yes", "llm_prompt": "reply",
			"reply_mode": "auto", "include_ai_footer": false,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	apprNoFooter, err := sp.addWatch(WatchCreateSpec{
		Kind: "rule", Name: "Approval No Footer", Enabled: boolPtr(true), Action: "semantic",
		Filter: WatchFilter{Channel: "fake", Scopes: []string{"dm"}},
		Semantic: map[string]any{
			"provider_id": pid, "model": "m1", "filter_prompt": "yes", "llm_prompt": "draft",
			"reply_mode": "approval", "include_ai_footer": false,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	apprWithFooter, err := sp.addWatch(WatchCreateSpec{
		Kind: "rule", Name: "Approval With Footer", Enabled: boolPtr(true), Action: "semantic",
		Filter: WatchFilter{Channel: "fake", Scopes: []string{"dm"}},
		Semantic: map[string]any{
			"provider_id": pid, "model": "m1", "filter_prompt": "yes", "llm_prompt": "draft",
			"reply_mode": "approval", "include_ai_footer": true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := h.fileIncoming(fakeM, incomingMsg{
		Chat: "c_footer", ChatName: "Alice", ChatKind: "dm",
		ID: "msg_f1", Sender: "u_alice", SenderName: "Alice", Text: "check footer behavior", At: time.Now(), Live: true,
	}); err != nil {
		t.Fatal(err)
	}
	sp.semanticWg.Wait()

	var autoT, apprNoT, apprWithT *Trigger
	sp.mu.Lock()
	for _, tr := range sp.st.Triggers {
		switch tr.WatchRuleID {
		case autoNoFooter.ID:
			autoT = tr
		case apprNoFooter.ID:
			apprNoT = tr
		case apprWithFooter.ID:
			apprWithT = tr
		}
	}
	sp.mu.Unlock()
	if autoT == nil || apprNoT == nil || apprWithT == nil {
		t.Fatalf("missing triggers: auto=%v apprNo=%v apprWith=%v", autoT, apprNoT, apprWithT)
	}
	if !autoT.WatchNoAIFooter || !apprNoT.WatchNoAIFooter || apprWithT.WatchNoAIFooter {
		t.Fatalf("unexpected WatchNoAIFooter flags: auto=%v apprNo=%v apprWith=%v", autoT.WatchNoAIFooter, apprNoT.WatchNoAIFooter, apprWithT.WatchNoAIFooter)
	}

	// 1. Auto reply with include_ai_footer=false MUST NOT attach AI footer.
	autoSent, err := h.sendOut("ext:fake:c_footer", "clean auto reply", extproto.KindAnswer, runInfo{}, autoT.ID)
	if err != nil {
		t.Fatalf("auto sendOut: %v", err)
	}
	if autoSent.Footer != "" || autoSent.Text != "clean auto reply" {
		t.Fatalf("auto reply should omit AI footer, got footer=%q text=%q", autoSent.Footer, autoSent.Text)
	}

	// 2. Human-approved reply with include_ai_footer=false MUST NOT attach AI footer (even if ai_footer=true is requested).
	sp.s.web = web.FS
	sp.s.auths = newAuth(sp.db, "master")
	mux := http.NewServeMux()
	sp.s.extRoutes(mux)

	sp.mu.Lock()
	sp.st.Entries = append(sp.st.Entries,
		&Entry{
			ID: "e_rem_nofoot", Role: "collie", Thread: mainThread, Text: "Draft no footer", At: time.Now(),
			InboxReminder: &inboxReminder{Href: "#/inbox/fake/c_footer", Draft: "clean draft", WatchRuleID: apprNoFooter.ID, WatchMsgKey: apprNoT.WatchMsgKey, WatchNoAIFooter: true},
		},
		&Entry{
			ID: "e_rem_withfoot", Role: "collie", Thread: mainThread, Text: "Draft with footer", At: time.Now(),
			InboxReminder: &inboxReminder{Href: "#/inbox/fake/c_footer", Draft: "ai draft", WatchRuleID: apprWithFooter.ID, WatchMsgKey: apprWithT.WatchMsgKey, WatchNoAIFooter: false},
		},
	)
	sp.mu.Unlock()

	postReply := func(payload string) string {
		req := httptest.NewRequest(http.MethodPost, "/api/inbox/reply", strings.NewReader(payload))
		req.Header.Set("Authorization", "Bearer master")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("inbox reply status=%d body=%s", rec.Code, rec.Body.String())
		}
		var out struct {
			Ref string `json:"ref"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out.Ref
	}

	refNo := postReply(`{"id":"fake:c_footer","text":"approved without footer","ai_footer":true,"reminder_entry_id":"e_rem_nofoot"}`)
	outNo, err := h.store.readOut(refNo)
	if err != nil || outNo == nil {
		t.Fatalf("readOut %s: %v", refNo, err)
	}
	if outNo.Footer != "" || outNo.Text != "approved without footer" {
		t.Fatalf("approved reply with include_ai_footer=false must omit AI footer, got footer=%q text=%q", outNo.Footer, outNo.Text)
	}

	// 3. Human-approved reply with include_ai_footer=true preserves default AI footer.
	refWith := postReply(`{"id":"fake:c_footer","text":"approved with footer","reminder_entry_id":"e_rem_withfoot"}`)
	outWith, err := h.store.readOut(refWith)
	if err != nil || outWith == nil {
		t.Fatalf("readOut %s: %v", refWith, err)
	}
	if outWith.Footer == "" || !strings.Contains(outWith.Text, "AI") {
		t.Fatalf("approved reply with include_ai_footer=true should include AI footer, got footer=%q text=%q", outWith.Footer, outWith.Text)
	}
}

func TestExtWatchTimeWindowAggregationAndSWPrecache(t *testing.T) {
	sp, _, _ := newExtTestHub(t)

	rule, err := sp.addWatch(WatchCreateSpec{
		Kind: "rule", Name: "Window Test", Enabled: boolPtr(true), Action: "semantic",
		Filter:   WatchFilter{Channel: "larkx", Scopes: []string{"dm"}},
		Semantic: map[string]any{"provider_id": "sm_1", "model": "m1", "filter_prompt": "x", "llm_prompt": "y", "reply_mode": "approval"},
	})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	todayMS := now.UnixMilli()
	threeDaysMS := now.Add(-72 * time.Hour).UnixMilli()
	twentyDaysMS := now.Add(-20 * 24 * time.Hour).UnixMilli()

	// Insert rows across today, 3d ago, and 20d ago.
	rows := []struct {
		key, verdict, reply string
		ts                  int64
	}{
		{"k_today_hit", "hit", "auto", todayMS},
		{"k_today_skip", "skip", "", todayMS},
		{"k_3d_hit", "hit", "approved", threeDaysMS},
		{"k_20d_skip", "skip", "", twentyDaysMS},
	}
	for _, r := range rows {
		if _, err := sp.db.Exec(
			`INSERT INTO ext_watch_hits(rule_id, msg_key, at, verdict, reply_kind, latency_ms, summary, source_label, msg_preview, created_at)
			 VALUES(?, ?, ?, ?, ?, 100, 'ok', 'src', 'msg', ?)`,
			rule.ID, r.key, r.ts, r.verdict, r.reply, r.ts,
		); err != nil {
			t.Fatal(err)
		}
	}

	_, todayTot, err := sp.watchStatsByWindow([]string{rule.ID}, "today")
	if err != nil {
		t.Fatal(err)
	}
	if todayTot.Consumed != 2 || todayTot.Matched != 1 || todayTot.AutoReplied != 1 || todayTot.ManualReplied != 0 {
		t.Fatalf("today window mismatch: %+v", todayTot)
	}

	_, weekTot, err := sp.watchStatsByWindow([]string{rule.ID}, "7d")
	if err != nil {
		t.Fatal(err)
	}
	if weekTot.Consumed != 3 || weekTot.Matched != 2 || weekTot.AutoReplied != 1 || weekTot.ManualReplied != 1 {
		t.Fatalf("7d window mismatch: %+v", weekTot)
	}

	_, allTot, err := sp.watchStatsByWindow([]string{rule.ID}, "all")
	if err != nil {
		t.Fatal(err)
	}
	if allTot.Consumed != 4 || allTot.Matched != 2 || allTot.SavedPct != 50 {
		t.Fatalf("all window mismatch: %+v", allTot)
	}

	// Verify HTTP /api/super/watches returns stats & hits
	sp.s.web = web.FS
	sp.s.auths = newAuth(sp.db, "master")
	mux := http.NewServeMux()
	sp.s.superRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/super/watches?all=1&kind=rule&channel=larkx&window=7d", nil)
	req.Header.Set("Authorization", "Bearer master")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET watches status=%d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Window     string     `json:"window"`
		TotalStats WatchStats `json:"total_stats"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Window != "7d" || payload.TotalStats.Consumed != 3 {
		t.Fatalf("unexpected HTTP stats payload: %+v", payload)
	}

	// Verify Service Worker SHELL precache includes all new frontend assets.
	indexBytes, err := web.FS.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	shell := shellFiles(indexBytes)
	for _, want := range []string{"/app-msg-triggers.css", "/ext-small-model.js", "/ext-msg-triggers.js"} {
		if !slices.Contains(shell, want) {
			t.Fatalf("SW shellFiles missing %q; got %v", want, shell)
		}
	}
}

func TestExtWatchLiveHubEmptyStateAndCRUD(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	s := sp.s
	s.web = web.FS
	s.token = "e2e-live-token"
	s.auths = newAuth(sp.db, s.token)

	// Register real small-model & larkx manifests in this isolated test hub.
	enableSmallModelForTest(t, h)
	h.mu.Lock()
	h.cat["larkx"] = fakeManifest("larkx", "archive")
	h.cat["larkx"].Name = "飞书（以你本人身份）"
	h.mu.Unlock()

	ts := httptest.NewServer(s.Routes())
	defer ts.Close()

	// Verify fresh hub returns zero metrics (no fake prototype data).
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/super/watches?all=1&kind=rule&channel=larkx&window=7d", nil)
	req.Header.Set("Authorization", "Bearer "+s.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/super/watches status=%d", resp.StatusCode)
	}
	var got struct {
		Watches    []ExtWatchRule `json:"watches"`
		TotalStats WatchStats     `json:"total_stats"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got.Watches) != 0 || got.TotalStats.Consumed != 0 || got.TotalStats.Matched != 0 || got.TotalStats.AutoReplied != 0 || got.TotalStats.ManualReplied != 0 {
		t.Fatalf("fresh hub must return zero watches and zero stats, got: %+v", got)
	}

	if script := os.Getenv("COLLIE_E2E_SCRIPT"); script != "" {
		cmd := exec.Command("node", script)
		cmd.Env = append(os.Environ(),
			"COLLIE_LIVE_URL="+ts.URL,
			"COLLIE_LIVE_TOKEN="+s.token,
		)
		out, err := cmd.CombinedOutput()
		t.Logf("Chromium E2E output:\n%s", string(out))
		if err != nil {
			t.Fatalf("Chromium E2E failed: %v", err)
		}
	}
}
