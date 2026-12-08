package collie

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// P0-1 regression: deterministic kind=watch / action=wake must not panic on a
// brand-new target thread, and must not overwrite committed trigger lists on an
// existing thread (including after saveState).
func TestExtWatchDeterministicWakeNewAndExistingThreadSaveState(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	startExt(t, h, "fake")
	fakeM := h.cat["fake"]

	// Case 1: brand-new target thread not yet in sp.st.Threads.
	rNew, err := sp.addWatch(WatchCreateSpec{
		Kind:         watchKindWatch,
		Action:       watchActionWake,
		TargetThread: "chat:brand-new",
		Enabled:      boolPtr(true),
		Filter:       WatchFilter{Channel: "fake", Scopes: []string{"dm"}, Keywords: []string{"alpha"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := h.fileIncoming(fakeM, incomingMsg{
		Chat: "c_det_1", ChatName: "Alice", ChatKind: "dm",
		ID: "det_m1", Sender: "u1", SenderName: "Alice", Text: "trigger alpha now", At: time.Now(), Live: true,
	}); err != nil {
		t.Fatalf("fileIncoming new thread: %v", err)
	}

	sp.mu.Lock()
	newTh := sp.st.Threads["chat:brand-new"]
	var newTrigID string
	for _, tr := range sp.st.Triggers {
		if tr.WatchRuleID == rNew.ID {
			newTrigID = tr.ID
		}
	}
	sp.mu.Unlock()
	if newTrigID == "" || newTh == nil || !slices.Contains(newTh.Triggers, newTrigID) {
		t.Fatalf("brand-new thread missing trigger %q in memory: th=%+v", newTrigID, newTh)
	}
	sp.mu.Lock()
	err = saveState(sp.db, sp.st, nil)
	sp.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := loadState(sp.db)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Threads["chat:brand-new"] == nil || !slices.Contains(reloaded.Threads["chat:brand-new"].Triggers, newTrigID) {
		t.Fatalf("brand-new thread missing trigger %q in DB after save: %+v", newTrigID, reloaded.Threads["chat:brand-new"])
	}

	// Case 2: existing thread with prior trigger + TWO wake rules matching same message.
	sp.Ingest("chat", "chat:existing", "you", "prior chat", "k_prior", "", "")
	sp.mu.Lock()
	err = saveState(sp.db, sp.st, nil)
	sp.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	rExist1, err := sp.addWatch(WatchCreateSpec{
		Kind:         watchKindWatch,
		Action:       watchActionWake,
		TargetThread: "chat:existing",
		Enabled:      boolPtr(true),
		Filter:       WatchFilter{Channel: "fake", Scopes: []string{"dm"}, Keywords: []string{"beta"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rExist2, err := sp.addWatch(WatchCreateSpec{
		Kind:         watchKindWatch,
		Action:       watchActionWake,
		TargetThread: "chat:existing",
		Enabled:      boolPtr(true),
		Filter:       WatchFilter{Channel: "fake", Scopes: []string{"dm"}, Keywords: []string{"beta"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := h.fileIncoming(fakeM, incomingMsg{
		Chat: "c_det_2", ChatName: "Alice", ChatKind: "dm",
		ID: "det_m2", Sender: "u1", SenderName: "Alice", Text: "trigger beta now", At: time.Now(), Live: true,
	}); err != nil {
		t.Fatalf("fileIncoming existing thread: %v", err)
	}

	sp.mu.Lock()
	var id1, id2 string
	for _, tr := range sp.st.Triggers {
		if tr.WatchRuleID == rExist1.ID {
			id1 = tr.ID
		}
		if tr.WatchRuleID == rExist2.ID {
			id2 = tr.ID
		}
	}
	existTh := sp.st.Threads["chat:existing"]
	memTriggers := slices.Clone(existTh.Triggers)
	sp.mu.Unlock()
	if id1 == "" || id2 == "" || !slices.Contains(memTriggers, id1) || !slices.Contains(memTriggers, id2) || len(memTriggers) < 3 {
		t.Fatalf("existing thread lost triggers in memory: id1=%q id2=%q triggers=%v", id1, id2, memTriggers)
	}

	// Subsequent saveState must NOT overwrite committed thread trigger list!
	sp.mu.Lock()
	err = saveState(sp.db, sp.st, nil)
	sp.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	reloaded2, err := loadState(sp.db)
	if err != nil {
		t.Fatal(err)
	}
	dbTriggers := reloaded2.Threads["chat:existing"].Triggers
	if !slices.Contains(dbTriggers, id1) || !slices.Contains(dbTriggers, id2) || len(dbTriggers) < 3 {
		t.Fatalf("existing thread lost triggers in DB after save: id1=%q id2=%q db=%v", id1, id2, dbTriggers)
	}
}

// P1-1 regression: semantic & deterministic watch triggers from Feishu must
// enforce group authorization, restricted delivery prompt isolation, single-turn
// batching, router/workbench isolation, and epoch revocation.
func TestExtWatchFeishuGuardAuthorizationAndRestrictedIsolation(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	pid := addTestSmallModelProvider(t, h)
	larkM := fakeManifest("larkx", "archive")

	var calls atomic.Int32
	sp.mu.Lock()
	sp.semanticHook = func(ctx context.Context, rule ExtWatchRule, ev IngressEvent) (IngressSemanticResult, error) {
		calls.Add(1)
		return IngressSemanticResult{Verdict: watchActionWake, Summary: "hit", LatencyMs: 40}, nil
	}
	sp.mu.Unlock()

	rule, err := sp.addWatch(WatchCreateSpec{
		Kind: "rule", Name: "Guarded Group Rule", Enabled: boolPtr(true), Action: "semantic",
		Filter: WatchFilter{Channel: "larkx", Scopes: []string{"group"}, Chats: []string{"oc_closed", "oc_public"}},
		Semantic: map[string]any{
			"provider_id": pid, "model": "gpt-luna-mini",
			"filter_prompt": "match alert", "llm_prompt": "read local guide", "reply_mode": "approval",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Closed / unauthorized group: non-owner message must NOT invoke small model or create wake trigger.
	if _, _, err := h.fileIncoming(larkM, incomingMsg{
		Chat: "oc_closed", ChatName: "Closed Group", ChatKind: "group",
		ID: "m_closed", Sender: "u_member", SenderName: "Member", Text: "alert leak secret", At: time.Now(), Live: true,
	}); err != nil {
		t.Fatal(err)
	}
	sp.semanticWg.Wait()
	if calls.Load() != 0 {
		t.Fatalf("unauthorized Feishu group invoked small model %d times, want 0", calls.Load())
	}

	// Direct guard parity check: a watch trigger pointing at the closed group is rejected identically to legacy ext:larkx.
	sp.mu.Lock()
	closedWatch := &Trigger{
		ID: "t_closed_watch", Source: watchSource, Thread: mainThread, Action: "respond",
		WatchRuleID: rule.ID, WatchOriginSource: larkSource, WatchOriginThread: "ext:larkx:oc_closed",
		LarkRequest: &larkRequest{Actor: larkMember},
	}
	dClosed, okClosed := sp.larkDeliveryLocked(closedWatch)
	sp.mu.Unlock()
	if okClosed || dClosed.mode != larkRestricted {
		t.Fatalf("closed group watch guard mismatch: ok=%v delivery=%+v", okClosed, dClosed)
	}

	// 2. Authorized public group (On=true, Anyone=true, AllowDangerous=false):
	//    runs small model, creates watch trigger WITH LarkRequest, and enforces restricted isolation.
	authorizeLarkGroupForTest(t, h, "oc_public", "Public Group")
	if _, _, err := h.fileIncoming(larkM, incomingMsg{
		Chat: "oc_public", ChatName: "Public Group", ChatKind: "group",
		ID: "m_pub", Sender: "u_member", SenderName: "Member", Text: "alert check status", At: time.Now(), Live: true,
	}); err != nil {
		t.Fatal(err)
	}
	sp.semanticWg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("authorized group calls=%d, want 1", calls.Load())
	}

	sp.mu.Lock()
	var pubTrig *Trigger
	for _, tr := range sp.st.Triggers {
		if tr.WatchRuleID == rule.ID && tr.WatchMsgKey == "larkx:oc_public:m_pub" {
			pubTrig = tr
		}
	}
	if pubTrig == nil || pubTrig.LarkRequest == nil || pubTrig.LarkRequest.Actor != larkMember {
		sp.mu.Unlock()
		t.Fatalf("expected watch trigger with LarkRequest(member), got %+v", pubTrig)
	}
	dPub, okPub := sp.larkDeliveryLocked(pubTrig)
	sp.mu.Unlock()
	if !okPub || dPub.actor != larkMember || dPub.mode != larkRestricted {
		t.Fatalf("public group watch should deliver in restricted mode, got ok=%v d=%+v", okPub, dPub)
	}

	// Verify delivery prompt includes Collie Feishu delivery tag & restricted rules.
	prompt := sp.deliveryPrompt(routerName, "collie", []*Trigger{pubTrig}, dPub, false, 200)
	if !strings.Contains(prompt, "Collie 飞书投递标记") || !strings.Contains(prompt, "当前是受限请求") {
		t.Fatalf("watch delivery prompt missing Feishu restricted guard:\n%s", prompt)
	}
	// Verify batching isolates watch Feishu trigger into a single-event turn.
	other := &Trigger{ID: "t_other", Source: "timer", Thread: mainThread, Text: "tick"}
	batch, _ := deliveryBatch([]*Trigger{pubTrig, other}, routerName)
	if len(batch) != 1 || batch[0].ID != pubTrig.ID {
		t.Fatalf("expected Feishu watch trigger isolated into single-event batch, got %d", len(batch))
	}
	if !privateRouterEvent(pubTrig) {
		t.Fatalf("expected privateRouterEvent=true for Feishu watch trigger")
	}

	// Verify Workbench isolation treats an active Router turn carrying pubTrig as external.
	sp.mu.Lock()
	now := time.Now()
	sp.routerTurn = &routerTurn{Pane: "p1", StartedAt: now, LastAt: now, Triggers: []string{pubTrig.ID}}
	extRead := sp.routerOnExternalLocked(false)
	extWrite := sp.routerOnExternalLocked(true)
	sp.routerTurn = nil
	sp.mu.Unlock()
	if !extRead || !extWrite {
		t.Fatalf("expected routerOnExternalLocked=true for Feishu watch turn, got read=%v write=%v", extRead, extWrite)
	}

	// 3. Revoking group authorization immediately blocks delivery & outbox reply.
	if _, _, err := h.store.changeConv(convID(larkxID, "oc_public"), func(c *InboxConv) error {
		prev := *c
		c.On = false
		return c.setLarkAccess(prev, nil)
	}); err != nil {
		t.Fatal(err)
	}
	sp.mu.Lock()
	_, okAfterRevoke := sp.larkDeliveryLocked(pubTrig)
	sp.mu.Unlock()
	if okAfterRevoke {
		t.Fatalf("expected larkDeliveryLocked=false after revoking group authorization")
	}
	allowedOut, err := h.larkxReplyAllowed(&OutboxItem{Trigger: pubTrig.ID})
	if err != nil || allowedOut {
		t.Fatalf("expected larkxReplyAllowed=false after revoke, got allowed=%v err=%v", allowedOut, err)
	}
}

// P1-2 & P1-3 regression: semantic rules disallow doc scope, require non-empty
// group chats when group scope is chosen, and single/multi group scope matching
// behave identically (fail-closed on empty chats).
func TestExtWatchDocRejectionAndEmptyGroupValidation(t *testing.T) {
	sp, _, _ := newExtTestHub(t)

	// P1-2: doc scope rejected for semantic rules (both scopes and scope).
	if _, err := sp.addWatch(WatchCreateSpec{
		Kind: "rule", Name: "Doc Rule", Action: "semantic",
		Filter:   WatchFilter{Channel: "larkx", Scopes: []string{"doc"}},
		Semantic: map[string]any{"provider_id": "sm_1", "model": "m1", "filter_prompt": "x"},
	}); err == nil {
		t.Fatalf("expected semantic rule with scopes=[doc] to be rejected")
	}
	if _, err := sp.addWatch(WatchCreateSpec{
		Kind: "rule", Name: "Doc Rule Legacy", Action: "semantic",
		Filter:   WatchFilter{Channel: "larkx", Scope: "doc"},
		Semantic: map[string]any{"provider_id": "sm_1", "model": "m1", "filter_prompt": "x"},
	}); err == nil {
		t.Fatalf("expected semantic rule with scope=doc to be rejected")
	}

	// P1-3: empty group list rejected for semantic rules (both scopes and scope).
	if _, err := sp.addWatch(WatchCreateSpec{
		Kind: "rule", Name: "Empty Group", Action: "semantic",
		Filter:   WatchFilter{Channel: "larkx", Scopes: []string{"group"}, Chats: nil},
		Semantic: map[string]any{"provider_id": "sm_1", "model": "m1", "filter_prompt": "x"},
	}); err == nil {
		t.Fatalf("expected semantic rule with scopes=[group] and empty chats to be rejected")
	}
	if _, err := sp.addWatch(WatchCreateSpec{
		Kind: "rule", Name: "Empty Group Single", Action: "semantic",
		Filter:   WatchFilter{Channel: "larkx", Scope: "group", Chats: nil},
		Semantic: map[string]any{"provider_id": "sm_1", "model": "m1", "filter_prompt": "x"},
	}); err == nil {
		t.Fatalf("expected semantic rule with scope=group and empty chats to be rejected")
	}

	// Single-scope and multi-scope matching must agree: both fail-closed on empty chats.
	ev := IngressEvent{Channel: "larkx", ChatKind: chatGroup, Chat: "oc_any", ConvID: "larkx:oc_any"}
	multi := WatchFilter{Channel: "larkx", Scopes: []string{"group"}}
	single := WatchFilter{Channel: "larkx", Scope: "group"}
	if multi.matches(ev, nil) || single.matches(ev, nil) {
		t.Fatalf("empty group chats must not match: multi=%v single=%v", multi.matches(ev, nil), single.matches(ev, nil))
	}
}

// P1-4 regression: enabling lark-bot coexistence must NOT bypass the unified
// watch funnel for larkx group messages.
func TestExtWatchLarkBotCoexistenceDoesNotSkipFunnel(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	pid := addTestSmallModelProvider(t, h)
	larkM := fakeManifest("larkx", "archive")
	authorizeLarkGroupForTest(t, h, "oc_coexist", "Coexist Group")

	// Enable lark-bot coexistence.
	h.mu.Lock()
	h.sets[larkBotID] = ExtSetting{ID: larkBotID, Enabled: true, EnabledAt: time.Now().Add(time.Minute)}
	h.mu.Unlock()

	var calls atomic.Int32
	sp.mu.Lock()
	sp.semanticHook = func(ctx context.Context, rule ExtWatchRule, ev IngressEvent) (IngressSemanticResult, error) {
		calls.Add(1)
		return IngressSemanticResult{Verdict: watchActionWake, Summary: "coexist hit", LatencyMs: 35}, nil
	}
	sp.mu.Unlock()

	rule, err := sp.addWatch(WatchCreateSpec{
		Kind: "rule", Name: "Coexist Rule", Enabled: boolPtr(true), Action: "semantic",
		Filter:   WatchFilter{Channel: "larkx", Scopes: []string{"group"}, Chats: []string{"oc_coexist"}},
		Semantic: map[string]any{"provider_id": pid, "model": "gpt-luna-mini", "filter_prompt": "match", "llm_prompt": "handle", "reply_mode": "approval"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// OtherMention=nil & HumanSender=nil previously triggered deferToBot=true and skipped watches.
	if _, _, err := h.fileIncoming(larkM, incomingMsg{
		Chat: "oc_coexist", ChatName: "Coexist Group", ChatKind: "group",
		ID: "m_coex_1", Sender: "u_member", SenderName: "Alice", Text: "hello group alert", At: time.Now(), Live: true,
	}); err != nil {
		t.Fatal(err)
	}
	sp.semanticWg.Wait()

	if calls.Load() != 1 {
		t.Fatalf("lark-bot coexistence skipped watch funnel: calls=%d, want 1", calls.Load())
	}
	perRule, _, err := sp.watchStatsByWindow([]string{rule.ID}, "all")
	if err != nil || perRule[rule.ID].Consumed != 1 || perRule[rule.ID].Matched != 1 {
		t.Fatalf("unexpected stats under coexistence: %+v err=%v", perRule[rule.ID], err)
	}
}

// P1-5 / -race regression: concurrent stats queries across today/7d/all windows
// while hits and reply attributions are concurrently written.
func TestExtWatchConcurrentStatsWindowsAndReplies(t *testing.T) {
	sp, _, _ := newExtTestHub(t)
	rule, err := sp.addWatch(WatchCreateSpec{
		Kind: "rule", Name: "Race Rule", Enabled: boolPtr(true), Action: "semantic",
		Filter:   WatchFilter{Channel: "larkx", Scopes: []string{"dm"}},
		Semantic: map[string]any{"provider_id": "sm_1", "model": "m1", "filter_prompt": "x"},
	})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UnixMilli()
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			key := "larkx:dm:m_" + string(rune('a'+idx))
			_, _ = sp.db.Exec(
				`INSERT OR IGNORE INTO ext_watch_hits(rule_id, msg_key, at, verdict, reply_kind, latency_ms, summary, source_label, msg_preview, created_at)
				 VALUES(?, ?, ?, 'hit', '', 20, 'ok', 'dm', 'hi', ?)`,
				rule.ID, key, now/1000, now,
			)
			_, _ = sp.recordWatchReplySent(rule.ID, key, watchReplyKindAuto)
		}(i)
	}
	for _, win := range []string{"today", "7d", "all", "today", "7d", "all"} {
		wg.Add(1)
		go func(w string) {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				if _, _, err := sp.watchStatsByWindow([]string{rule.ID}, w); err != nil {
					t.Errorf("watchStatsByWindow(%s): %v", w, err)
				}
			}
		}(win)
	}
	wg.Wait()

	perRule, _, err := sp.watchStatsByWindow([]string{rule.ID}, "today")
	if err != nil || perRule[rule.ID].Matched != 6 || perRule[rule.ID].AutoReplied != 6 {
		t.Fatalf("unexpected final concurrent stats: %+v err=%v", perRule[rule.ID], err)
	}
}

// P2-1 regression: crypto/rand failures abort ID generation and do not write DB/KV.
func TestWatchAndSmallModelRandErrorFailsClosed(t *testing.T) {
	sp, h, _ := newExtTestHub(t)

	origWatchRand := watchRandRead
	watchRandRead = func([]byte) (int, error) { return 0, errors.New("entropy unavailable") }
	t.Cleanup(func() { watchRandRead = origWatchRand })

	if _, err := sp.addWatch(WatchCreateSpec{
		Kind: "rule", Name: "Should Fail", Action: "semantic",
		Filter:   WatchFilter{Channel: "larkx", Scopes: []string{"dm"}},
		Semantic: map[string]any{"provider_id": "sm_1", "model": "m1", "filter_prompt": "x"},
	}); err == nil {
		t.Fatalf("expected addWatch to fail when rand.Read fails")
	}
	if len(sp.listWatches(true, "", "")) != 0 {
		t.Fatalf("failed addWatch must not persist rule")
	}

	origSMRand := smallModelRandRead
	smallModelRandRead = func([]byte) (int, error) { return 0, errors.New("entropy unavailable") }
	t.Cleanup(func() { smallModelRandRead = origSMRand })

	if _, err := h.smallModel.upsertProvider(SmallModelUpsert{
		Name: "Should Fail", Protocol: smallModelProtoOpenAIChat, BaseURL: "https://api.example.invalid/v1",
	}); err == nil {
		t.Fatalf("expected upsertProvider to fail when rand.Read fails")
	}
	if len(h.smallModel.listProviders()) != 0 {
		t.Fatalf("failed upsertProvider must not persist provider")
	}
}
