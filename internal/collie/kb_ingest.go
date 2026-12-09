package collie

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"log"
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

// Outbox lifecycle states. Only "stored" rows (and legacy "done" rows from
// earlier builds) may feed aggregate indexes and materialized files: a row
// the collection rules blocked ("skipped"), a dead letter ("failed") or a
// retention-purged generation ("expired") can never leak into the archive.
const (
	kbOutboxPending = "pending"
	kbOutboxStored  = "stored"
	kbOutboxSkipped = "skipped"
	kbOutboxFailed  = "failed"
	kbOutboxExpired = "expired"
	// kbOutboxLegacyDone is the terminal state written by earlier builds; it
	// meant "archived", so rebuild queries treat it identically to stored.
	kbOutboxLegacyDone = "done"
)

// kbProcessOutcome tells the drain how to settle one outbox row.
type kbProcessOutcome int

const (
	kbOutcomeRetry kbProcessOutcome = iota
	kbOutcomeStored
	kbOutcomeSkipped
	kbOutcomeFailed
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
		WHERE status=? AND next_at<=? ORDER BY created_at LIMIT ?`, kbOutboxPending, now, limit)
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
		outcome, err := in.process(item.id, item.payload)
		switch outcome {
		case kbOutcomeRetry:
			in.markAttempt(item.id, true, err)
		case kbOutcomeFailed:
			in.markTerminal(item.id, kbOutboxFailed, err)
		case kbOutcomeSkipped:
			in.markTerminal(item.id, kbOutboxSkipped, nil)
		case kbOutcomeStored:
			in.markTerminal(item.id, kbOutboxStored, nil)
		}
	}
	return nil
}

func (in *kbIngest) process(eventID, payload string) (kbProcessOutcome, error) {
	var ev kbEvent
	if err := json.Unmarshal([]byte(payload), &ev); err != nil {
		// A corrupt payload can never become valid: terminal dead letter.
		return kbOutcomeFailed, err
	}
	rules := in.currentRules()
	sel := newKBSelection(rules)
	decision := sel.Evaluate(ev)
	if ev.IsDoc {
		decision = sel.EvaluateDoc(ev)
	}
	if !decision.Store {
		return kbOutcomeSkipped, nil
	}

	lineHash := kbHash(ev.Source, ev.Ref, ev.MsgID, ev.Text)
	bodyHash := kbHash(ev.Text)
	store := &kbObjectStore{db: in.engine.sp.db}
	seen, err := store.hasReceipt(ev.Source, ev.Ref, lineHash)
	if err != nil {
		// A transient database error must retry, never terminal-fail the row.
		return kbOutcomeRetry, err
	}
	rel := in.relPath(ev)
	if seen {
		// Replay keeps the pipeline idempotent, but a previous attempt may have
		// crashed between the DB commit and the file write. Reconcile the
		// materialized file here instead of letting the receipt short-circuit
		// the only rebuild path.
		if !in.engine.store.exists(rel) {
			if err := in.rebuildObjectFile(ev.Source, ev.Ref, rel); err != nil {
				return kbOutcomeRetry, err
			}
		}
		return kbOutcomeStored, nil
	}

	objectID := kbObjectIDFor(ev)
	now := time.Now().Unix()
	kind := kbKindChat
	if ev.IsDoc {
		kind = kbKindDoc
	}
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
		return kbOutcomeRetry, err
	}
	defer tx.Rollback()
	if err := store.upsertFromIngestTx(tx, obj); err != nil {
		return kbOutcomeRetry, err
	}
	inserted, err := store.addReceiptTx(tx, kbReceipt{
		Source: ev.Source, Ref: ev.Ref, ObjectID: objectID, Path: rel,
		LineHash: lineHash, BodyHash: bodyHash, RuleSet: decision.Rule, TS: now,
	})
	if err != nil {
		return kbOutcomeRetry, err
	}
	if !inserted {
		// A concurrent drain already archived this line; commit nothing.
		return kbOutcomeStored, nil
	}
	if err := store.addProvenanceTx(tx, objectID, ev.Source, ev.Ref, ev.MsgID, now); err != nil {
		return kbOutcomeRetry, err
	}
	// Mark this outbox row stored inside the same transaction, before the
	// aggregate rebuild: the row must already count as archived when the
	// aggregate and file materializations read the stored set. A rollback
	// leaves it pending, so the status can never lead the data.
	if _, err := tx.Exec(`UPDATE kb_outbox SET status=?, next_at=0 WHERE event_id=?`, kbOutboxStored, eventID); err != nil {
		return kbOutcomeRetry, err
	}
	if err := in.indexObjectTx(tx, obj, ev); err != nil {
		return kbOutcomeRetry, err
	}
	if err := tx.Commit(); err != nil {
		return kbOutcomeRetry, err
	}

	// The file tree is a derived, rebuildable materialization. A write
	// failure is retryable: the database is already the source of truth and
	// the next pass rebuilds the same content idempotently.
	if err := in.rebuildObjectFile(ev.Source, ev.Ref, rel); err != nil {
		return kbOutcomeRetry, err
	}

	// Production scheduling for the deterministic compression lane: the job
	// is keyed on the frozen input hash, so unchanged content is ignored and
	// new content queues one bounded model task. A missing executor simply
	// leaves the job pending.
	if err := in.enqueueJob(kbLaneCompress, objectID, bodyHash); err != nil {
		log.Printf("knowledge-base: enqueue compress job: %v", err)
	}
	return kbOutcomeStored, nil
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

// storedOutboxClause is the filter that limits rebuilds to lines that
// actually passed the collection rules. Legacy "done" rows were written by
// builds whose stored state used that label.
const storedOutboxClause = `status IN ('` + kbOutboxStored + `','` + kbOutboxLegacyDone + `')`

// aggregateDoc rebuilds the conversation-level search body from the archived
// (stored) outbox payloads for the source/ref pair, so blocked, failed and
// expired lines can never enter the index. It reads through the caller's
// querier: on the single-connection pool a second pool query inside an open
// transaction would deadlock.
func (in *kbIngest) aggregateDoc(q kbQuerier, obj *kbObject, ev kbEvent) (searchDoc, error) {
	rows, err := q.Query(`SELECT payload_json FROM kb_outbox
		WHERE source=? AND ref=? AND `+storedOutboxClause+` ORDER BY created_at`, ev.Source, ev.Ref)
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

// rebuildObjectFile materializes the authoritative messages/materials file
// for one conversation from the archived outbox payloads only. It is
// idempotent: the same stored payload set always renders the same file, so
// retries after a crash cannot duplicate lines or resurrect blocked text.
func (in *kbIngest) rebuildObjectFile(source, ref, rel string) error {
	rows, err := in.engine.sp.db.Query(`SELECT payload_json FROM kb_outbox
		WHERE source=? AND ref=? AND `+storedOutboxClause+` ORDER BY created_at`, source, ref)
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

// reconcileMaterializedFiles is the nightly safety net for the file tree:
// every object whose materialized file went missing is rebuilt from its
// stored outbox rows.
func (in *kbIngest) reconcileMaterializedFiles() error {
	rows, err := in.engine.sp.db.Query(`SELECT DISTINCT source, ref, path FROM kb_receipts`)
	if err != nil {
		return err
	}
	type target struct{ source, ref, path string }
	var due []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.source, &t.ref, &t.path); err != nil {
			rows.Close()
			return err
		}
		due = append(due, t)
	}
	rows.Close()
	for _, t := range due {
		if in.engine.store.exists(t.path) {
			continue
		}
		if err := in.rebuildObjectFile(t.source, t.ref, t.path); err != nil {
			return err
		}
	}
	return nil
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

// markTerminal settles a row into one of the terminal states without touching
// its attempt counter.
func (in *kbIngest) markTerminal(id, status string, cause error) {
	if cause != nil {
		log.Printf("knowledge-base: outbox %s -> %s: %v", id, status, cause)
	}
	if _, err := in.engine.sp.db.Exec(`UPDATE kb_outbox SET status=?, next_at=0 WHERE event_id=?`, status, id); err != nil {
		log.Printf("knowledge-base: mark %s: %v", status, err)
	}
}

// markAttempt applies a bounded backoff; once the attempt cap is reached the
// row becomes a failed dead letter.
func (in *kbIngest) markAttempt(id string, retry bool, cause error) {
	log.Printf("knowledge-base: ingest %s failed (retry=%v): %v", id, retry, cause)
	var attempt int
	if err := in.engine.sp.db.QueryRow(`SELECT attempt FROM kb_outbox WHERE event_id=?`, id).Scan(&attempt); err != nil {
		log.Printf("knowledge-base: read attempt: %v", err)
		return
	}
	if !retry || attempt+1 >= kbOutboxMaxAttempts {
		if _, err := in.engine.sp.db.Exec(`UPDATE kb_outbox SET status=?, attempt=attempt+1, next_at=0 WHERE event_id=?`, kbOutboxFailed, id); err != nil {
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
