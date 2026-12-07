package collie

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func TestTopicDoneAtAuthoritativeAndStableAcrossOrdinaryChat(t *testing.T) {
	sp := topicsGoldenSuper(t)
	setTopics(sp, true)
	t1 := time.Date(2026, 12, 8, 1, 1, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 8, 2, 1, 0, 0, time.UTC)
	t3 := time.Date(2026, 12, 8, 3, 1, 0, 0, time.UTC)

	sp.mu.Lock()
	sp.st.Entries = []*Entry{
		{ID: "e1", Role: "collie", Thread: mainThread, Text: "start", At: t1, Topic: "worker-topic"},
		{ID: "e2", Role: "collie", Thread: mainThread, Text: "chat only", At: t1, Topic: "chat-only"},
		{ID: "e3", Role: "collie", Thread: mainThread, Text: "legacy", At: t1, Topic: "legacy-worker"},
	}
	wDone := &Worker{Name: "w-done", Status: "gone", CreatedAt: t1, Topic: "worker-topic"}
	wDone.markEnded(t2)
	sp.st.Workers = map[string]*Worker{
		"w-done":   wDone,
		"w-legacy": {Name: "w-legacy", Status: "done", Ended: true, CreatedAt: t1, Topic: "legacy-worker"},
	}
	views := sp.topicViewsLocked(nil)
	sp.mu.Unlock()

	byName := map[string]topicView{}
	for _, v := range views {
		byName[v.Name] = v
	}
	if got := byName["worker-topic"]; got.State != topicDone || !got.LastChatAt.Equal(t1) || !got.DoneAt.Equal(t2) {
		t.Fatalf("worker-topic = %+v, want state=done last=%v done=%v", got, t1, t2)
	}
	if got := byName["chat-only"]; got.State != topicDone || !got.DoneAt.IsZero() {
		t.Fatalf("chat-only should omit DoneAt: %+v", got)
	}
	if got := byName["legacy-worker"]; got.State != topicDone || !got.DoneAt.IsZero() {
		t.Fatalf("legacy-worker without EndedAt should omit DoneAt: %+v", got)
	}
	raw, err := json.Marshal(byName["chat-only"])
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "" && json.Valid(raw) {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		if _, exists := m["done_at"]; exists {
			t.Fatalf("chat-only JSON must omit done_at: %s", raw)
		}
	}

	// Appending an ordinary message at t3 updates LastChatAt, never DoneAt.
	sp.mu.Lock()
	sp.appendEntryLocked(&Entry{ID: "e4", Role: "user", Thread: mainThread, Text: "thanks", At: t3, Topic: "worker-topic"})
	viewsAfter := sp.topicViewsLocked(nil)
	sp.mu.Unlock()
	for _, v := range viewsAfter {
		if v.Name == "worker-topic" {
			if v.State != topicDone || !v.LastChatAt.Equal(t3) || !v.DoneAt.Equal(t2) {
				t.Fatalf("ordinary message drifted DoneAt: %+v (want last=%v done=%v)", v, t3, t2)
			}
		}
	}

	// Reopening with a running worker clears DoneAt; ending that worker sets the newer DoneAt.
	t4 := t3.Add(30 * time.Minute)
	sp.mu.Lock()
	wNew := &Worker{Name: "w-new", Status: "working", CreatedAt: t3, Topic: "worker-topic"}
	sp.st.Workers["w-new"] = wNew
	whileDoing := sp.topicViewsLocked(nil)
	wNew.markEnded(t4)
	wNew.Status = "gone"
	afterSecondEnd := sp.topicViewsLocked(nil)
	sp.mu.Unlock()

	for _, v := range whileDoing {
		if v.Name == "worker-topic" && (v.State != topicDoing || !v.DoneAt.IsZero()) {
			t.Fatalf("reopened doing topic kept DoneAt: %+v", v)
		}
	}
	for _, v := range afterSecondEnd {
		if v.Name == "worker-topic" && (v.State != topicDone || !v.DoneAt.Equal(t4)) {
			t.Fatalf("second worker end did not update DoneAt: %+v (want %v)", v, t4)
		}
	}
}

func TestTopicDoneAtFromDecisionResolutionPersistsAcrossRestart(t *testing.T) {
	sp := topicsGoldenSuper(t)
	setTopics(sp, true)
	t1 := time.Date(2026, 12, 8, 4, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 8, 4, 15, 0, 0, time.UTC)
	t3 := time.Date(2026, 12, 8, 5, 0, 0, 0, time.UTC)

	sp.mu.Lock()
	sp.st.Entries = []*Entry{
		{ID: "e1", Role: "collie", Thread: mainThread, Text: "pick one", At: t1, Topic: "dec-topic", Options: []string{"Go", "Wait"}},
	}
	sp.st.Workers = map[string]*Worker{}
	before := sp.topicViewsLocked(sp.pendingLocked(t1))
	if len(before) != 1 || before[0].State != topicPending || !before[0].DoneAt.IsZero() {
		sp.mu.Unlock()
		t.Fatalf("before answer = %+v", before)
	}
	// Answering the sole pending decision closes the topic at t2.
	sp.appendEntryLocked(&Entry{
		ID: "e2", Role: "user", Thread: mainThread, Text: "Go", At: t2, Topic: "dec-topic",
		Re: &Quote{Entry: "e1"}, Answer: true,
	})
	afterAnswer := sp.topicViewsLocked(sp.pendingLocked(t2))
	// Subsequent ordinary message at t3 must not move DoneAt.
	sp.appendEntryLocked(&Entry{ID: "e3", Role: "collie", Thread: mainThread, Text: "noted", At: t3, Topic: "dec-topic"})
	afterChat := sp.topicViewsLocked(sp.pendingLocked(t3))
	sp.mu.Unlock()
	sp.flush()

	if len(afterAnswer) != 1 || afterAnswer[0].State != topicDone || !afterAnswer[0].DoneAt.Equal(t2) {
		t.Fatalf("after answer = %+v, want done at %v", afterAnswer, t2)
	}
	if len(afterChat) != 1 || !afterChat[0].DoneAt.Equal(t2) || !afterChat[0].LastChatAt.Equal(t3) {
		t.Fatalf("after chat = %+v, want done=%v last=%v", afterChat, t2, t3)
	}

	// Restart reloads persisted kv['topic_done_at'].
	restarted, err := newSuper(sp.s, sp.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.db.Close()
	setTopics(restarted, true)
	restarted.mu.Lock()
	reloaded := restarted.topicViewsLocked(restarted.pendingLocked(t3))
	restarted.mu.Unlock()
	if len(reloaded) != 1 || reloaded[0].State != topicDone || !reloaded[0].DoneAt.Equal(t2) {
		t.Fatalf("after restart = %+v, want done at %v", reloaded, t2)
	}
}

func TestTopicPendingIDsIncludeHeldOutOfWindowAndMultiplePending(t *testing.T) {
	sp := topicsGoldenSuper(t)
	setTopics(sp, true)
	base := time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)

	heldSolo := &Entry{
		ID: "e10", Role: "collie", Thread: mainThread, Text: "old solo decision",
		At: base, Topic: "远端待拍板", Options: []string{"继续"},
	}
	heldFirst := &Entry{
		ID: "e11", Role: "collie", Thread: mainThread, Text: "first decision",
		At: base.Add(time.Minute), Topic: "双待拍板", Options: []string{"A", "B"},
	}
	inWinSecond := &Entry{
		ID: "e12", Role: "collie", Thread: mainThread, Text: "second decision",
		At: base.Add(2 * time.Minute), Topic: "双待拍板", Options: []string{"X", "Y"},
	}

	sp.mu.Lock()
	sp.st.Entries = []*Entry{heldSolo, heldFirst, inWinSecond}
	sp.st.Workers = map[string]*Worker{}
	if err := saveState(sp.db, sp.st, nil); err != nil {
		sp.mu.Unlock()
		t.Fatal(err)
	}
	// Evict held entries out of the in-memory window.
	sp.st.Entries = []*Entry{inWinSecond}
	sp.st.Held = []string{heldSolo.ID, heldFirst.ID}
	pending := sp.pendingLocked(base.Add(5 * time.Minute))
	views := sp.topicViewsLocked(pending)
	sp.mu.Unlock()

	byName := map[string]topicView{}
	for _, v := range views {
		byName[v.Name] = v
	}
	solo := byName["远端待拍板"]
	if solo.State != topicPending || solo.PendingID != "e10" || !slices.Equal(solo.PendingIDs, []string{"e10"}) {
		t.Fatalf("solo held pending view = %+v, want pending_id=e10 pending_ids=[e10]", solo)
	}
	multi := byName["双待拍板"]
	if multi.State != topicPending || multi.PendingID != "e12" || !slices.Equal(multi.PendingIDs, []string{"e11", "e12"}) {
		t.Fatalf("multi pending view = %+v, want pending_id=e12 pending_ids=[e11 e12]", multi)
	}
}

// Repro P1-1 & P1-2:
// 1. Answering the sole decision via sayAnswerLocked persists done_at atomically (survives immediate restart before flush).
// 2. A second client answering the same already-resolved decision 60s later must NOT push done_at forward.
func TestTopicDoneAtDuplicateAnswerIdempotentAndAtomicRestart(t *testing.T) {
	sp := topicsGoldenSuper(t)
	setTopics(sp, true)
	t0 := time.Date(2026, 12, 8, 6, 0, 0, 0, time.UTC)
	t1 := t0.Add(2 * time.Minute)
	t2 := t1.Add(60 * time.Second)
	curNow := t0
	sp.nowFn = func() time.Time { return curNow }

	sp.mu.Lock()
	sp.st.Entries = []*Entry{
		{ID: "e1", Role: "collie", Thread: mainThread, Text: "choose one", At: t0, Topic: "idemp-topic", Options: []string{"A", "B"}},
	}
	sp.st.Workers = map[string]*Worker{}
	if err := saveState(sp.db, sp.st, nil); err != nil {
		sp.mu.Unlock()
		t.Fatal(err)
	}
	// Client 1 answers at t1 via real sayAnswerLocked (commits atomically without calling flush!).
	curNow = t1
	if _, _, err := sp.sayAnswerLocked("A", "e1", "", "client-1", true); err != nil {
		sp.mu.Unlock()
		t.Fatal(err)
	}
	sp.mu.Unlock()

	// Immediate restart BEFORE any periodic flush must preserve done_at == t1.
	restarted1, err := newSuper(sp.s, sp.dir)
	if err != nil {
		t.Fatal(err)
	}
	setTopics(restarted1, true)
	restarted1.mu.Lock()
	v1 := restarted1.topicViewsLocked(restarted1.pendingLocked(t1))
	restarted1.mu.Unlock()
	restarted1.db.Close()
	if len(v1) != 1 || v1[0].State != topicDone || !v1[0].DoneAt.Equal(t1) {
		t.Fatalf("immediate restart after sayAnswerLocked = %+v, want state=done done_at=%v", v1, t1)
	}

	// Client 2 submits a second answer to the same already-resolved card 60s later with a different client ID.
	sp.mu.Lock()
	curNow = t2
	if _, _, err := sp.sayAnswerLocked("B", "e1", "", "client-2", true); err != nil {
		sp.mu.Unlock()
		t.Fatal(err)
	}
	vAfterDup := sp.topicViewsLocked(sp.pendingLocked(t2))
	sp.mu.Unlock()
	sp.flush()

	if len(vAfterDup) != 1 || vAfterDup[0].State != topicDone || !vAfterDup[0].DoneAt.Equal(t1) {
		t.Fatalf("duplicate answer pushed done_at: got %+v, want %v", vAfterDup, t1)
	}
	restarted2, err := newSuper(sp.s, sp.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted2.db.Close()
	setTopics(restarted2, true)
	restarted2.mu.Lock()
	v2 := restarted2.topicViewsLocked(restarted2.pendingLocked(t2))
	restarted2.mu.Unlock()
	if len(v2) != 1 || v2[0].State != topicDone || !v2[0].DoneAt.Equal(t1) {
		t.Fatalf("after duplicate answer + restart = %+v, want done_at=%v", v2, t1)
	}
}

// Repro P1-2: if SQLite rejects topic_done_at during Dismiss, dismissed must roll back atomically
// (never leaving state=done with missing done_at on restart), and retrying flush after recovery commits both.
func TestTopicDoneAtDismissAtomicWithSQLiteFailure(t *testing.T) {
	sp := topicsGoldenSuper(t)
	setTopics(sp, true)
	t0 := time.Date(2026, 12, 8, 7, 0, 0, 0, time.UTC)
	tDismiss := t0.Add(5 * time.Minute)
	sp.nowFn = func() time.Time { return tDismiss }

	sp.mu.Lock()
	sp.st.Entries = []*Entry{
		{ID: "e1", Role: "collie", Thread: mainThread, Text: "confirm?", At: t0, Topic: "dismiss-topic", Check: true},
	}
	sp.st.Workers = map[string]*Worker{}
	if err := saveState(sp.db, sp.st, nil); err != nil {
		sp.mu.Unlock()
		t.Fatal(err)
	}
	sp.mu.Unlock()

	// Inject a SQLite trigger rejecting writes to kv['topic_done_at'].
	if _, err := sp.db.Exec(`CREATE TEMP TRIGGER fail_topic_done BEFORE INSERT ON kv WHEN NEW.k = 'topic_done_at' BEGIN SELECT RAISE(ABORT, 'injected topic_done_at failure'); END;`); err != nil {
		t.Fatal(err)
	}
	sp.Dismiss("e1")

	// Restarting from DB while the write failed must NOT observe dismissed without done_at.
	restartedFail, err := newSuper(sp.s, sp.dir)
	if err != nil {
		t.Fatal(err)
	}
	setTopics(restartedFail, true)
	restartedFail.mu.Lock()
	vFail := restartedFail.topicViewsLocked(restartedFail.pendingLocked(tDismiss))
	restartedFail.mu.Unlock()
	restartedFail.db.Close()
	if len(vFail) != 1 || vFail[0].State != topicPending {
		t.Fatalf("after failed topic_done_at write, DB must stay pending (not split-brain done): %+v", vFail)
	}

	// Remove injected failure and retry flush in original process: both dismissed and done_at commit atomically.
	if _, err := sp.db.Exec(`DROP TRIGGER temp.fail_topic_done;`); err != nil {
		t.Fatal(err)
	}
	sp.flush()

	restartedOK, err := newSuper(sp.s, sp.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer restartedOK.db.Close()
	setTopics(restartedOK, true)
	restartedOK.mu.Lock()
	vOK := restartedOK.topicViewsLocked(restartedOK.pendingLocked(tDismiss))
	restartedOK.mu.Unlock()
	if len(vOK) != 1 || vOK[0].State != topicDone || !vOK[0].DoneAt.Equal(tDismiss) {
		t.Fatalf("after recovery flush + restart = %+v, want state=done done_at=%v", vOK, tDismiss)
	}
}
