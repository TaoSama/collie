package collie

import (
	"context"
	"crypto/sha256"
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

// drainDue processes every pending outbox event. It is bounded per call and
// safe to re-enter after a crash because receipts reject replayed lines.
func (in *kbIngest) drainDue(ctx context.Context, limit int) error {
	if in == nil || in.engine == nil || !in.engine.sp.kbOn() {
		return nil
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := in.engine.sp.db.Query(`SELECT event_id,payload_json FROM kb_outbox WHERE status='pending' ORDER BY created_at LIMIT ?`, limit)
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
		return false, nil // a corrupt row is dropped, not retried forever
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
	if err != nil || seen {
		return false, err // already archived: replay keeps the pipeline idempotent
	}

	objectID := kbObjectIDFor(ev)
	now := time.Now().Unix()
	kind := kbKindChat
	if ev.IsDoc {
		kind = kbKindDoc
	}
	rel := in.relPath(ev)
	if err := in.engine.store.appendText(rel, kbLine(ev)); err != nil {
		return true, err
	}
	obj := &kbObject{
		ID: objectID, Kind: kind, Path: rel, Title: kbTitle(ev),
		Status: kbObjectActive, LastSeenAt: now, UpdatedAt: now,
	}
	if err := store.upsert(obj); err != nil {
		return true, err
	}
	inserted, err := store.addReceipt(kbReceipt{
		Source: ev.Source, Ref: ev.Ref, ObjectID: objectID, Path: rel,
		LineHash: lineHash, BodyHash: bodyHash, RuleSet: decision.Rule, TS: now,
	})
	if err != nil {
		return true, err
	}
	if !inserted {
		return false, nil
	}
	if err := store.addProvenance(objectID, ev.Source, ev.Ref, ev.MsgID, now); err != nil {
		return true, err
	}
	return false, in.indexObject(obj, ev, sel)
}

// indexObject writes the internal FTS doc and, only for non-private derived
// objects, a separate sanitized public doc. Raw material never enters the
// public index regardless of its stored flags.
func (in *kbIngest) indexObject(obj *kbObject, ev kbEvent, sel *kbSelection) error {
	internal := searchDoc{
		DocID: "kb:" + obj.Kind + ":" + obj.ID,
		Kind:  searchKindKB,
		Title: obj.Title,
		Body:  ev.Text,
		Meta:  ev.Source + " · " + ev.Ref,
		RouteJSON: kbRouteJSON(obj, ev),
		TS:    obj.UpdatedAt,
	}.withHash()
	tx, err := in.engine.sp.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := upsertSearchDoc(tx, internal); err != nil {
		return err
	}
	if !obj.forcedPrivate() {
		public := searchDoc{
			DocID: "kbpub:" + obj.Kind + ":" + obj.ID,
			Kind:  searchKindKBPublic,
			Title: obj.Title,
			Body:  kbPublicBody(ev),
			Meta:  ev.Source,
			RouteJSON: kbRouteJSON(obj, ev),
			TS:    obj.UpdatedAt,
		}.withHash()
		if err := upsertSearchDoc(tx, public); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (in *kbIngest) markDone(id string) {
	if _, err := in.engine.sp.db.Exec(`UPDATE kb_outbox SET status='done', next_at=0 WHERE event_id=?`, id); err != nil {
		log.Printf("knowledge-base: mark done: %v", err)
	}
}

func (in *kbIngest) markAttempt(id string, retry bool, cause error) {
	log.Printf("knowledge-base: ingest %s failed (retry=%v): %v", id, retry, cause)
	if !retry {
		if _, err := in.engine.sp.db.Exec(`UPDATE kb_outbox SET status='failed', next_at=0 WHERE event_id=?`, id); err == nil {
			return
		}
	}
	if _, err := in.engine.sp.db.Exec(`UPDATE kb_outbox SET attempt=attempt+1, next_at=? WHERE event_id=?`,
		time.Now().Add(30*time.Second).Unix(), id); err != nil {
		log.Printf("knowledge-base: mark attempt: %v", err)
	}
}

func (in *kbIngest) relPath(ev kbEvent) string {
	return "chats/" + kbSafeID(ev.Source) + "/" + kbSafeID(ev.Ref) + "/messages.md"
}

func (in *kbIngest) currentRules() kbRules {
	in.engine.mu.Lock()
	defer in.engine.mu.Unlock()
	return in.engine.rules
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

// kbPublicBody strips message bodies for the sanitized index: only the title
// and a non-revealing descriptor are searchable externally.
func kbPublicBody(ev kbEvent) string {
	return ""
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
		Source:     "ext:" + ev.Channel,
		Ref:        ev.ConvID,
		MsgID:      ev.MsgID,
		Sender:     ev.SenderName,
		Mine:       ev.FromYou,
		Muted:      ev.ChatMuted,
		ChatKind:   kind,
		Mentioned:  ev.AtMe,
		MentionAll: ev.AtMe,
		Text:       ev.Text,
	}
	if err := sp.kb.ingest.enqueue(kbEv); err != nil {
		log.Printf("knowledge-base: enqueue: %v", err)
	}
}
