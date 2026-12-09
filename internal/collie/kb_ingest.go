package collie

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"log"
	"slices"
	"strings"
	"time"
)

// kbIngest is the deterministic, model-free pipeline. Every public entry
// point short-circuits while the experiment is off and never propagates an
// error to the originating transaction: a KB fault must not break the inbox.
type kbIngest struct {
	engine *kbEngine
}

const (
	// kbOutboxMaxAttempts bounds retries for one outbox row. Once exhausted
	// the row becomes a visible dead letter instead of silently dropping the
	// event or starving the queue forever.
	kbOutboxMaxAttempts = 8
	kbOutboxBackoff     = 30 * time.Second
	// kbAggregateMaxBytes bounds the rebuilt per-conversation search body.
	kbAggregateMaxBytes = 64 << 10
)

// enqueue parks one normalized event. event_id is unique per external event,
// so redelivered events collapse instead of duplicating; line-level
// idempotency is enforced again by receipts when the row is processed.
func (in *kbIngest) enqueue(ev kbEvent) error {
	if in == nil || in.engine == nil || !in.engine.sp.kbOn() {
		return nil
	}
	if ev.Source == "" || ev.Ref == "" || ev.MsgID == "" {
		return nil
	}
	payload, err := json.Marshal(ev)
	if err != nil {
		return nil
	}
	eventID := ev.Source + ":" + ev.Ref + ":" + ev.MsgID
	_, err = in.engine.sp.db.Exec(`INSERT OR IGNORE INTO kb_outbox(event_id,source,ref,payload_json,status,attempt,next_at,created_at)
		VALUES(?,?,?,?,'pending',0,0,?)`, eventID, ev.Source, ev.Ref, string(payload), time.Now().Unix())
	if err != nil {
		log.Printf("knowledge-base: enqueue failed (origin unaffected): %v", err)
	}
	return nil
}

// drainDue processes pending outbox events whose backoff has elapsed. The
// due-time filter and created_at ordering give every row a fair turn instead
// of letting a fixed set of poison rows occupy every batch.
func (in *kbIngest) drainDue(ctx context.Context, limit int) error {
	if in == nil || in.engine == nil || !in.engine.sp.kbOn() {
		return nil
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	now := time.Now().Unix()
	rows, err := in.engine.sp.db.Query(`SELECT event_id,payload_json FROM kb_outbox
		WHERE status='pending' AND next_at<=? ORDER BY created_at LIMIT ?`, now, limit)
	if err != nil {
		return err
	}
	type pending struct {
		id      string
		payload string
	}
	var items []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.id, &p.payload); err != nil {
			rows.Close()
			return err
		}
		items = append(items, p)
	}
	rows.Close()
	for _, item := range items {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		retry, err := in.process(item.id, item.payload)
		if err != nil {
			in.markAttempt(item.id, retry, err)
			continue
		}
		in.markDone(item.id)
	}
	return nil
}

func (in *kbIngest) process(eventID, payload string) (bool, error) {
	var ev kbEvent
	if err := json.Unmarshal([]byte(payload), &ev); err != nil {
		// A corrupt payload can never become valid: terminal dead letter.
		return false, nil
	}
	rules := in.currentRules()
	sel := newKBSelection(rules)
	decision := sel.Evaluate(ev)
	if ev.IsDoc {
		decision = sel.EvaluateDoc(ev)
	}
	if !decision.Store {
		return false, nil
	}

	lineHash := kbHash(ev.Source, ev.Ref, ev.MsgID, ev.Text)
	bodyHash := kbHash(ev.Text)
	store := &kbObjectStore{db: in.engine.sp.db}
	seen, err := store.hasReceipt(ev.Source, ev.Ref, lineHash)
	if err != nil {
		// A transient database error must retry, never terminal-fail the row.
		return true, err
	}
	if seen {
		return false, nil // replay keeps the pipeline idempotent
	}

	objectID := kbObjectIDFor(ev)
	now := time.Now().Unix()
	kind := kbKindChat
	if ev.IsDoc {
		kind = kbKindDoc
	}
	rel := in.relPath(ev)
	obj := &kbObject{
		ID: objectID, Kind: kind, Path: rel, Title: kbTitle(ev),
		Status: kbObjectActive, LastSeenAt: now, UpdatedAt: now,
		InputHash: bodyHash, ExpireAt: in.expireAt(decision, now),
	}

	// One transaction covers object, receipt, provenance and both FTS docs,
	// so a crash can never leave a receipt without its index or an object
	// without the idempotency record.
	tx, err := in.engine.sp.db.Begin()
	if err != nil {
		return true, err
	}
	defer tx.Rollback()
	if err := store.upsertFromIngestTx(tx, obj); err != nil {
		return true, err
	}
	inserted, err := store.addReceiptTx(tx, kbReceipt{
		Source: ev.Source, Ref: ev.Ref, ObjectID: objectID, Path: rel,
		LineHash: lineHash, BodyHash: bodyHash, RuleSet: decision.Rule, TS: now,
	})
	if err != nil {
		return true, err
	}
	if !inserted {
		// A concurrent drain already archived this line; commit nothing.
		return false, nil
	}
	if err := store.addProvenanceTx(tx, objectID, ev.Source, ev.Ref, ev.MsgID, now); err != nil {
		return true, err
	}
	if err := in.indexObjectTx(tx, obj, ev); err != nil {
		return true, err
	}
	if err := tx.Commit(); err != nil {
		return true, err
	}

	// The file tree is a derived, rebuildable materialization. A write
	// failure is retryable: the database is already the source of truth and
	// the next pass rebuilds the same content idempotently.
	if err := in.rebuildObjectFile(ev.Source, ev.Ref, rel); err != nil {
		return true, err
	}

	// Production scheduling for the deterministic compression lane: the job
	// is keyed on the frozen input hash, so unchanged content is ignored and
	// new content queues one bounded model task. A missing executor simply
	// leaves the job pending.
	if err := in.enqueueJob(kbLaneCompress, objectID, bodyHash); err != nil {
		log.Printf("knowledge-base: enqueue compress job: %v", err)
	}
	return false, nil
}

// kbQuerier is the read side shared by *sql.DB and *sql.Tx.
type kbQuerier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

// indexObjectTx writes one per-message search document plus the refreshed
// conversation aggregate inside the caller's transaction. Every message gets
// its own doc id, so older messages stay searchable after newer ones arrive.
// Raw material is private and never reaches the sanitized public index.
func (in *kbIngest) indexObjectTx(tx *sql.Tx, obj *kbObject, ev kbEvent) error {
	messageDoc := searchDoc{
		DocID: "kb:" + obj.Kind + ":" + obj.ID + ":m:" + kbHash(ev.MsgID, ev.Text)[:16],
		Kind:  searchKindKB,
		Title: obj.Title,
		Body:  ev.Text,
		Meta:  ev.Source + " · " + ev.Ref,
		RouteJSON: kbRouteJSON(obj, ev),
		TS:    obj.UpdatedAt,
	}.withHash()
	if err := upsertSearchDoc(tx, messageDoc); err != nil {
		return err
	}
	aggregate, err := in.aggregateDoc(tx, obj, ev)
	if err != nil {
		return err
	}
	return upsertSearchDoc(tx, aggregate)
}

// aggregateDoc rebuilds the conversation-level search body from every outbox
// payload for the source/ref pair, so the aggregate always covers the full
// retained history rather than only the latest message. It reads through the
// caller's querier: on the single-connection pool a second pool query inside
// an open transaction would deadlock.
func (in *kbIngest) aggregateDoc(q kbQuerier, obj *kbObject, ev kbEvent) (searchDoc, error) {
	rows, err := q.Query(`SELECT payload_json FROM kb_outbox
		WHERE source=? AND ref=? ORDER BY created_at`, ev.Source, ev.Ref)
	if err != nil {
		return searchDoc{}, err
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err != nil {
			return searchDoc{}, err
		}
		var stored kbEvent
		if err := json.Unmarshal([]byte(payload), &stored); err != nil {
			continue // a corrupt sibling row must not block indexing
		}
		lines = append(lines, strings.TrimSpace(stored.Text))
	}
	if err := rows.Err(); err != nil {
		return searchDoc{}, err
	}
	body := truncateUTF8Bytes(strings.Join(lines, "\n"), kbAggregateMaxBytes)
	return searchDoc{
		DocID: "kb:" + obj.Kind + ":" + obj.ID,
		Kind:  searchKindKB,
		Title: obj.Title,
		Body:  body,
		Meta:  ev.Source + " · " + ev.Ref,
		RouteJSON: kbRouteJSON(obj, ev),
		TS:    obj.UpdatedAt,
	}.withHash(), nil
}

// rebuildObjectFile materializes the authoritative messages.md for one
// conversation from the outbox payloads. It is idempotent: the same payload
// set always renders the same file, so retries after a crash cannot duplicate
// lines.
func (in *kbIngest) rebuildObjectFile(source, ref, rel string) error {
	rows, err := in.engine.sp.db.Query(`SELECT payload_json FROM kb_outbox
		WHERE source=? AND ref=? ORDER BY created_at`, source, ref)
	if err != nil {
		return err
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err != nil {
			return err
		}
		var stored kbEvent
		if err := json.Unmarshal([]byte(payload), &stored); err != nil {
			continue
		}
		b.WriteString(kbLine(stored))
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return in.engine.store.writeText(rel, b.String())
}

func (in *kbIngest) expireAt(decision kbDecision, now int64) int64 {
	days := decision.Days
	if days <= 0 {
		days = in.currentRules().Retention.TextDays
	}
	if days <= 0 {
		return 0
	}
	return now + int64(days)*24*60*60
}

func (in *kbIngest) markDone(id string) {
	if _, err := in.engine.sp.db.Exec(`UPDATE kb_outbox SET status='done', next_at=0 WHERE event_id=?`, id); err != nil {
		log.Printf("knowledge-base: mark done: %v", err)
	}
}

// markAttempt either schedules a bounded backoff or moves the row to the
// failed dead letter. retry=false means a terminal condition (corrupt payload
// or exhausted attempts); transient errors keep the row pending.
func (in *kbIngest) markAttempt(id string, retry bool, cause error) {
	log.Printf("knowledge-base: ingest %s failed (retry=%v): %v", id, retry, cause)
	var attempt int
	if err := in.engine.sp.db.QueryRow(`SELECT attempt FROM kb_outbox WHERE event_id=?`, id).Scan(&attempt); err != nil {
		log.Printf("knowledge-base: read attempt: %v", err)
		return
	}
	if !retry || attempt+1 >= kbOutboxMaxAttempts {
		if _, err := in.engine.sp.db.Exec(`UPDATE kb_outbox SET status='failed', attempt=attempt+1, next_at=0 WHERE event_id=?`, id); err != nil {
			log.Printf("knowledge-base: dead-letter %s: %v", id, err)
		}
		return
	}
	next := time.Now().Add(kbOutboxBackoff).Unix()
	if _, err := in.engine.sp.db.Exec(`UPDATE kb_outbox SET attempt=attempt+1, next_at=? WHERE event_id=?`, next, id); err != nil {
		log.Printf("knowledge-base: mark attempt: %v", err)
	}
}

func (in *kbIngest) relPath(ev kbEvent) string {
	if ev.IsDoc {
		return "docs/" + kbSafeID(ev.Source) + "/" + kbSafeID(ev.Ref) + "/materials.md"
	}
	return "chats/" + kbSafeID(ev.Source) + "/" + kbSafeID(ev.Ref) + "/messages.md"
}

func (in *kbIngest) currentRules() kbRules {
	return in.engine.currentRules()
}

func kbObjectIDFor(ev kbEvent) string {
	return kbSafeID(ev.Source + "-" + ev.Ref)
}

func kbTitle(ev kbEvent) string {
	if ev.Ref != "" {
		return ev.Ref
	}
	return clip(ev.Text, 60)
}

func kbLine(ev kbEvent) string {
	who := ev.Sender
	if ev.Mine {
		who = "me"
	}
	return "- " + who + ": " + strings.TrimSpace(ev.Text) + "\n"
}

func kbRouteJSON(obj *kbObject, ev kbEvent) string {
	b, _ := json.Marshal(map[string]string{"kind": obj.Kind, "id": obj.ID, "source": ev.Source})
	return string(b)
}

func kbHash(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// kbEnqueueFromIngress maps a normalized extension event into the KB pipeline.
// It is called only after the origin event has committed and its locks
// released, and it never surfaces an error to the originating flow.
func (sp *Super) kbEnqueueFromIngress(ev IngressEvent) {
	if !sp.kbOn() {
		return
	}
	kind := ev.ChatKind
	if ev.BotDedicated || slices.Contains(ev.ChatTags, "bot") {
		kind = "bot"
	}
	kbEv := kbEvent{
		Source:    "ext:" + ev.Channel,
		Ref:       ev.ConvID,
		MsgID:     ev.MsgID,
		Sender:    ev.SenderName,
		Mine:      ev.FromYou,
		Muted:     ev.ChatMuted,
		Collapsed: ev.ChatFolded,
		ChatKind:  kind,
		Mentioned: ev.AtMe,
		// MentionAll is only set by adapters that can distinguish an @all
		// mention from a direct @-mention; conflating them would bypass the
		// include_all collection rule. No current adapter carries that fact,
		// so the safe default is false. NearMine likewise needs a sliding
		// context window that no adapter produces yet; it stays false here and
		// remains available to an adapter that computes the window.
		MentionAll: false,
		Text:       ev.Text,
	}
	if err := sp.kb.ingest.enqueue(kbEv); err != nil {
		log.Printf("knowledge-base: enqueue: %v", err)
	}
}
