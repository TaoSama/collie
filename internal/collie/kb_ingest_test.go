package collie

import (
	"context"
	"testing"
)

func startKBEngine(t *testing.T, sp *Super) {
	t.Helper()
	sp.kb.mu.Lock()
	sp.kb.settings.Enabled = true
	sp.kb.mu.Unlock()
	sp.kb.start()
	if !sp.kbOn() {
		t.Fatal("engine did not reach on state")
	}
	t.Cleanup(sp.kb.stop)
}

func TestKBIngestStoresPrivateChatAndReplayIsIdempotent(t *testing.T) {
	sp, _ := newKBTestEnv(t)
	startKBEngine(t, sp)
	ingest := sp.kb.ingest

	ev := kbEvent{
		Source: "ext:larkx", Ref: "conv-1", MsgID: "m1", Sender: "Alex",
		ChatKind: "dm", Text: "quarterly-secret-word-42",
	}
	if err := ingest.enqueue(ev); err != nil {
		t.Fatal(err)
	}
	if err := ingest.drainDue(context.Background(), 10); err != nil {
		t.Fatal(err)
	}

	store := &kbObjectStore{db: sp.db}
	objs, err := store.list(nil, 20)
	if err != nil || len(objs) != 1 {
		t.Fatalf("expected one object, got %d err=%v", len(objs), err)
	}
	obj := objs[0]
	if !obj.forcedPrivate() {
		t.Fatal("raw chat material must be forced private")
	}
	// Internal FTS holds one per-message doc plus the conversation aggregate;
	// the public index stays empty because raw chat is forced private.
	var internalCount, publicCount int
	sp.db.QueryRow(`SELECT count(*) FROM search_docs WHERE kind=?`, searchKindKB).Scan(&internalCount)
	sp.db.QueryRow(`SELECT count(*) FROM search_docs WHERE kind=?`, searchKindKBPublic).Scan(&publicCount)
	if internalCount != 2 || publicCount != 0 {
		t.Fatalf("fts docs internal=%d public=%d, want 2 and 0", internalCount, publicCount)
	}
	var body string
	sp.db.QueryRow(`SELECT body FROM search_docs WHERE kind=?`, searchKindKB).Scan(&body)
	if body != ev.Text {
		t.Fatalf("internal body = %q, want full text", body)
	}
	// The private word is absent from the public index entirely.
	var publicHit int
	sp.db.QueryRow(`SELECT count(*) FROM search_docs WHERE kind=? AND body LIKE ?`, searchKindKBPublic, "%quarterly-secret-word-42%").Scan(&publicHit)
	if publicHit != 0 {
		t.Fatal("private message text must never appear in the public index")
	}
	// The authoritative file line was written once.
	rel := "chats/" + kbSafeID(ev.Source) + "/" + kbSafeID(ev.Ref) + "/messages.md"
	if !sp.kb.store.exists(rel) {
		t.Fatal("chat message file was not written")
	}

	// Replay the identical event: receipts keep it from duplicating.
	if err := ingest.enqueue(ev); err != nil {
		t.Fatal(err)
	}
	if err := ingest.drainDue(context.Background(), 10); err != nil {
		t.Fatal(err)
	}
	var receiptCount, objCount int
	sp.db.QueryRow(`SELECT count(*) FROM kb_receipts`).Scan(&receiptCount)
	sp.db.QueryRow(`SELECT count(*) FROM kb_objects`).Scan(&objCount)
	if receiptCount != 1 || objCount != 1 {
		t.Fatalf("replay duplicated data: receipts=%d objects=%d", receiptCount, objCount)
	}
}

func TestKBIngestChatNameBecomesRawObjectTitle(t *testing.T) {
	sp, _ := newKBTestEnv(t)
	startKBEngine(t, sp)
	ingest := sp.kb.ingest

	// First arrival without a human name: the protocol ref is the title.
	ev := kbEvent{
		Source: "ext:larkx", Ref: "conv-42", MsgID: "m1", Sender: "Alex",
		ChatKind: "dm", Text: "first line",
	}
	if err := ingest.enqueue(ev); err != nil {
		t.Fatal(err)
	}
	if err := ingest.drainDue(context.Background(), 10); err != nil {
		t.Fatal(err)
	}
	id := kbObjectIDFor(ev)
	store := &kbObjectStore{db: sp.db}
	if obj, err := store.get(id); err != nil || obj.Title != "conv-42" {
		t.Fatalf("without ChatName title=%q err=%v, want the ref", objTitle(obj), err)
	}

	// A later event carries the conversation display name: upsert self-heals
	// the stored title instead of leaving the internal ref on show.
	named := ev
	named.MsgID = "m2"
	named.Text = "second line"
	named.ChatName = "前端平台周会"
	if err := ingest.enqueue(named); err != nil {
		t.Fatal(err)
	}
	if err := ingest.drainDue(context.Background(), 10); err != nil {
		t.Fatal(err)
	}
	obj, err := store.get(id)
	if err != nil {
		t.Fatal(err)
	}
	if obj.Title != "前端平台周会" {
		t.Fatalf("title=%q, want the human ChatName", obj.Title)
	}
}

func objTitle(o *kbObject) string {
	if o == nil {
		return ""
	}
	return o.Title
}

func TestKBIngestBlockedEventCreatesNothing(t *testing.T) {
	sp, _ := newKBTestEnv(t)
	startKBEngine(t, sp)
	// Group chats are off in the default rules.
	err := sp.kb.ingest.enqueue(kbEvent{Source: "ext:larkx", Ref: "g1", MsgID: "m9", ChatKind: "group", Text: "noise"})
	if err != nil {
		t.Fatal(err)
	}
	if err := sp.kb.ingest.drainDue(context.Background(), 10); err != nil {
		t.Fatal(err)
	}
	var n int
	sp.db.QueryRow(`SELECT count(*) FROM kb_objects`).Scan(&n)
	if n != 0 {
		t.Fatalf("blocked event must not create an object, got %d", n)
	}
	var status string
	sp.db.QueryRow(`SELECT status FROM kb_outbox`).Scan(&status)
	if status != kbOutboxSkipped {
		t.Fatalf("blocked event should be marked skipped, got %q", status)
	}
}

func TestKBIngestOffWritesNothingAndNeverErrors(t *testing.T) {
	sp, _ := newKBTestEnv(t)
	// Engine stays off: enqueue is a silent no-op and the origin flow is unaffected.
	if err := sp.kb.ingest.enqueue(kbEvent{Source: "ext:larkx", Ref: "c", MsgID: "m", ChatKind: "dm", Text: "x"}); err != nil {
		t.Fatalf("enqueue while off must not error: %v", err)
	}
	var n int
	sp.db.QueryRow(`SELECT count(*) FROM kb_outbox`).Scan(&n)
	if n != 0 {
		t.Fatalf("closed experiment must not write the outbox, got %d rows", n)
	}
	if err := sp.kb.ingest.drainDue(context.Background(), 10); err != nil {
		t.Fatalf("drain while off must be inert, got %v", err)
	}
}
