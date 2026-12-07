package collie

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
)

// Exact 12-hop and >12-hop historical cross-topic boundaries must never let an
// untagged entry belong to two topics or let a cross-topic reply mutate SQLite
// and shrink the original topic's chain.
func TestTopicsTwelfthHopAndBeyondCrossTopicBoundary(t *testing.T) {
	sp := newRouterTestSuper(t, newFakeHerdr(t))
	call := topicsAPI(t, sp)
	setTopics(sp, true)

	// Build e1[Alpha] <- e2[""] <- ... <- e13[""] <- e14[Beta] (e13 is 12 edges from e1).
	sp.mu.Lock()
	sp.st.Entries = nil
	alphaWant := make([]string, 0, 13)
	for i := 1; i <= 14; i++ {
		id := fmt.Sprintf("e%d", i)
		role := "collie"
		if i%2 == 0 {
			role = "user"
		}
		e := &Entry{ID: id, Role: role, Thread: mainThread, Text: fmt.Sprintf("hop-%d", i)}
		if i == 1 {
			e.Topic = "Alpha"
		} else if i == 14 {
			e.Topic = "Beta"
		}
		if i > 1 {
			e.Re = &Quote{Entry: fmt.Sprintf("e%d", i-1), Who: "你", Text: fmt.Sprintf("hop-%d", i-1)}
		}
		if i <= 13 {
			alphaWant = append(alphaWant, id)
		}
		sp.st.Entries = append(sp.st.Entries, e)
	}
	// Also build a 13-hop chain u1[Gamma] <- u2[""] <- ... <- u14[""] <- u15[Delta]
	// where u14 is beyond the 12-edge scan bound from Gamma.
	for i := 1; i <= 15; i++ {
		id := fmt.Sprintf("e%d", 20+i)
		e := &Entry{ID: id, Role: "collie", Thread: mainThread, Text: fmt.Sprintf("deep-%d", i)}
		if i == 1 {
			e.Topic = "Gamma"
		} else if i == 15 {
			e.Topic = "Delta"
		}
		if i > 1 {
			e.Re = &Quote{Entry: fmt.Sprintf("e%d", 20+i-1), Who: "Collie", Text: fmt.Sprintf("deep-%d", i-1)}
		}
		sp.st.Entries = append(sp.st.Entries, e)
	}
	sp.st.Seq = 40
	sp.dirty = true
	sp.mu.Unlock()
	pushFillers(sp, keepEntries+10, 0) // roll all e1..e35 out of memory into SQLite

	if got := readTopicIDs(t, call, "Alpha"); !slices.Equal(got, alphaWant) {
		t.Fatalf("Alpha = %v, want %v", got, alphaWant)
	}
	if got := readTopicIDs(t, call, "Beta"); !slices.Equal(got, []string{"e14"}) {
		t.Fatalf("Beta = %v, want [e14] (12th-hop e13 must not join Beta)", got)
	}
	if got := readTopicIDs(t, call, "Delta"); !slices.Equal(got, []string{"e35"}) {
		t.Fatalf("Delta = %v, want [e35] (unbounded 13th-hop e34 must not join Delta)", got)
	}

	// Cross-topic reply quoting #e13 under Beta must NOT rewrite e13 in SQLite or shrink Alpha.
	betaReply, _, err := sp.reply("", "Beta 跟进", "#e13", nil, false, nil, nil, "", "", "Beta")
	if err != nil {
		t.Fatal(err)
	}
	sp.mu.Lock()
	gotE13, _ := sp.entryLocked("e13")
	sp.mu.Unlock()
	if gotE13 == nil || gotE13.Topic != "" {
		t.Fatalf("cross-topic reply mutated 12th-hop e13 in SQLite: %+v", gotE13)
	}
	if got := readTopicIDs(t, call, "Alpha"); !slices.Equal(got, alphaWant) {
		t.Fatalf("Alpha shrank after Beta reply: got %v, want %v", got, alphaWant)
	}
	if got := readTopicIDs(t, call, "Beta"); !slices.Equal(got, []string{"e14", betaReply.ID}) {
		t.Fatalf("Beta after reply = %v, want [e14 %s]", got, betaReply.ID)
	}

	// Cross-topic reply quoting 13th-hop #e34 under Delta must also refuse to mutate e34.
	if _, _, err := sp.reply("", "Delta 跟进", "#e34", nil, false, nil, nil, "", "", "Delta"); err != nil {
		t.Fatal(err)
	}
	sp.mu.Lock()
	gotE34, _ := sp.entryLocked("e34")
	sp.mu.Unlock()
	if gotE34 == nil || gotE34.Topic != "" {
		t.Fatalf("cross-topic reply mutated bounded-unknown 13th-hop e34: %+v", gotE34)
	}
}

// Retracting a quiet_chat SilentAck on a trimmed topic user message must commit
// the reply's restored re.entry directly in the retraction transaction (before
// any subsequent flush).
func TestTopicsQuietChatRetractPersistsQuoteAtomically(t *testing.T) {
	sp := newRouterTestSuper(t, newFakeHerdr(t))
	setTopics(sp, true)
	sp.mu.Lock()
	sp.st.Settings.QuietChat = true
	sp.mu.Unlock()

	ask, _, err := sp.reply("", "静默前的问题", "", nil, false, nil, nil, "", "", "静默话题")
	if err != nil {
		t.Fatal(err)
	}
	sp.mu.Lock()
	userMsg, trig, err := sp.sayLocked("收到先忙", ask.ID, "", "")
	if err == nil {
		userMsg.SilentAck = true
		trig.Status = "delivered"
	}
	sp.dirty = true
	sp.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	pushFillers(sp, keepEntries+10, keepTriggers+10)

	sp.mu.Lock()
	if _, idx := sp.entryLocked(userMsg.ID); idx >= 0 {
		sp.mu.Unlock()
		t.Fatalf("expected userMsg %s trimmed out of memory", userMsg.ID)
	}
	if sp.st.trigger(trig.ID) != nil {
		sp.mu.Unlock()
		t.Fatalf("expected trigger %s trimmed out of memory", trig.ID)
	}
	sp.mu.Unlock()

	reply, warn, err := sp.reply(mainThread, "正式答复", "#"+trig.ID, nil, false, nil, nil, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if warn != "" || reply.Topic != "静默话题" || reply.ClearedAck != userMsg.ID || reply.Re == nil || reply.Re.Entry != userMsg.ID {
		t.Fatalf("in-memory reply = %+v warn=%q", reply, warn)
	}

	// Read SQLite DIRECTLY BEFORE any sp.flush(): the retraction tx must already
	// hold the complete reply (including re.entry) and cleared SilentAck.
	var rawReply, rawUser string
	if err := sp.db.QueryRow(`SELECT data FROM entries WHERE id = ?`, reply.ID).Scan(&rawReply); err != nil {
		t.Fatalf("reply %s missing in SQLite before flush: %v", reply.ID, err)
	}
	if err := sp.db.QueryRow(`SELECT data FROM entries WHERE id = ?`, userMsg.ID).Scan(&rawUser); err != nil {
		t.Fatalf("userMsg %s missing in SQLite: %v", userMsg.ID, err)
	}
	var dbReply, dbUser Entry
	if err := json.Unmarshal([]byte(rawReply), &dbReply); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(rawUser), &dbUser); err != nil {
		t.Fatal(err)
	}
	if dbReply.Re == nil || dbReply.Re.Entry != userMsg.ID || dbReply.ClearedAck != userMsg.ID || dbReply.Topic != "静默话题" {
		t.Fatalf("SQLite reply before flush lost quote: %+v", dbReply)
	}
	if dbUser.SilentAck {
		t.Fatalf("SQLite userMsg still has SilentAck=true: %+v", dbUser)
	}
}

// POST /api/super/say quoting an untagged historical source that is attributed
// to one topic purely via downstream replies persists and acknowledges that
// topic, while leaving conflicted multi-topic sources untagged.
func TestTopicsSayQuotingDownstreamAttributedHistoricalSource(t *testing.T) {
	sp := newRouterTestSuper(t, newFakeHerdr(t))
	call := topicsAPI(t, sp)
	setTopics(sp, true)

	sp.mu.Lock()
	sp.st.Entries = nil
	e1 := &Entry{ID: "e1", Role: "collie", Thread: mainThread, Text: "无标历史原问"}
	e2 := &Entry{ID: "e2", Role: "collie", Thread: mainThread, Text: "后续纳入话题", Re: &Quote{Entry: "e1", Who: "Collie", Text: "无标历史原问"}, Topic: "下游归属"}
	c1 := &Entry{ID: "e3", Role: "collie", Thread: mainThread, Text: "冲突历史源"}
	c2 := &Entry{ID: "e4", Role: "user", Thread: mainThread, Text: "分支甲", Re: &Quote{Entry: "e3", Who: "Collie"}, Topic: "冲突甲"}
	c3 := &Entry{ID: "e5", Role: "user", Thread: mainThread, Text: "分支乙", Re: &Quote{Entry: "e3", Who: "Collie"}, Topic: "冲突乙"}
	sp.st.Entries = []*Entry{e1, e2, c1, c2, c3}
	sp.st.Seq = 5
	sp.dirty = true
	sp.mu.Unlock()
	pushFillers(sp, keepEntries+10, 0) // roll e1..e5 out of memory into SQLite

	if got := readTopicIDs(t, call, "下游归属"); !slices.Equal(got, []string{"e1", "e2"}) {
		t.Fatalf("precondition topic read = %v, want [e1 e2]", got)
	}

	rec := call("POST", "/api/super/say", map[string]any{
		"text":      "从阅读器追问 e1",
		"re":        "e1",
		"client_id": "cid-downstream-1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("say status %d %s", rec.Code, rec.Body)
	}
	var ack struct {
		Entry   string `json:"entry"`
		Trigger string `json:"trigger"`
		Topic   string `json:"topic"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ack); err != nil {
		t.Fatal(err)
	}
	if ack.Topic != "下游归属" {
		t.Fatalf("ACK topic = %q, want 下游归属 (body=%s)", ack.Topic, rec.Body)
	}
	// Idempotent duplicate with same client_id also returns topic.
	dup := call("POST", "/api/super/say", map[string]any{
		"text":      "从阅读器追问 e1",
		"re":        "e1",
		"client_id": "cid-downstream-1",
	})
	var dupAck struct {
		Entry string `json:"entry"`
		Topic string `json:"topic"`
	}
	if err := json.Unmarshal(dup.Body.Bytes(), &dupAck); err != nil {
		t.Fatal(err)
	}
	if dupAck.Entry != ack.Entry || dupAck.Topic != "下游归属" {
		t.Fatalf("idempotent ACK = %+v, want entry=%s topic=下游归属", dupAck, ack.Entry)
	}

	sp.mu.Lock()
	saved, _ := sp.entryLocked(ack.Entry)
	tr := sp.triggerLocked(ack.Trigger)
	sp.mu.Unlock()
	if saved == nil || saved.Topic != "下游归属" || saved.Re == nil || saved.Re.Entry != "e1" {
		t.Fatalf("saved entry = %+v, want topic=下游归属 re.entry=e1", saved)
	}
	if dt := sp.deliveryTopics(routerName, []*Trigger{tr}); dt[ack.Trigger] != "下游归属" {
		t.Fatalf("delivery topic = %q, want 下游归属", dt[ack.Trigger])
	}
	if got := readTopicIDs(t, call, "下游归属"); !slices.Equal(got, []string{"e1", "e2", ack.Entry}) {
		t.Fatalf("topic read after say = %v, want [e1 e2 %s]", got, ack.Entry)
	}

	// Quoting conflicted historical source c1 must NOT claim either topic.
	crec := call("POST", "/api/super/say", map[string]any{"text": "追问冲突源", "re": "e3"})
	if crec.Code != http.StatusOK {
		t.Fatalf("conflict say status %d %s", crec.Code, crec.Body)
	}
	var cack struct {
		Entry string `json:"entry"`
		Topic string `json:"topic"`
	}
	if err := json.Unmarshal(crec.Body.Bytes(), &cack); err != nil {
		t.Fatal(err)
	}
	sp.mu.Lock()
	csaved, _ := sp.entryLocked(cack.Entry)
	sp.mu.Unlock()
	if cack.Topic != "" || csaved == nil || csaved.Topic != "" {
		t.Fatalf("conflicted source should stay untagged: ack=%+v entry=%+v", cack, csaved)
	}
}
