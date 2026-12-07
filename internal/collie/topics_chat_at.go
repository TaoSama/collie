package collie

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"time"
)

const (
	topicChatAtKVKey        = "topic_chat_at"
	topicChatRecomputeKVKey = "topic_chat_recompute"
	keepTopicChatAt         = 500
)

func (sp *Super) loadTopicChatAt() error {
	if sp.db == nil {
		return nil
	}
	var raw string
	err := sp.db.QueryRow(`SELECT v FROM kv WHERE k = ?`, topicChatAtKVKey).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		var loaded map[string]time.Time
		if err := json.Unmarshal([]byte(raw), &loaded); err != nil {
			log.Printf("load topic chat times: %v", err)
		} else {
			sp.topicChatAt = make(map[string]time.Time, len(loaded))
			for name, at := range loaded {
				if name != "" && !at.IsZero() {
					sp.topicChatAt[name] = at
				}
			}
		}
	}
	var pendingRaw string
	err = sp.db.QueryRow(`SELECT v FROM kv WHERE k = ?`, topicChatRecomputeKVKey).Scan(&pendingRaw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		var pending []string
		if err := json.Unmarshal([]byte(pendingRaw), &pending); err != nil {
			log.Printf("load pending topic chat recomputes: %v", err)
		} else {
			for _, topic := range pending {
				if topic = strings.TrimSpace(topic); topic != "" {
					sp.invalidateTopicChatAtLocked(topic)
				}
			}
		}
	}
	if len(sp.topicChatRecompute) > 0 {
		if err := sp.flushTopicChatAtLocked(); err != nil {
			log.Printf("recover pending topic chat times: %v", err)
		}
	}
	return nil
}

// invalidatePersistedTopicChatTx removes invalidated topics from kv['topic_chat_at']
// and records them in kv['topic_chat_recompute'] inside the same SQLite transaction
// that commits Removed=true, so a restart before recompute never serves stale cache.
func invalidatePersistedTopicChatTx(tx *sql.Tx, topics []string) error {
	if len(topics) == 0 {
		return nil
	}
	clean := make([]string, 0, len(topics))
	seen := make(map[string]bool, len(topics))
	for _, topic := range topics {
		if topic = strings.TrimSpace(topic); topic != "" && !seen[topic] {
			seen[topic] = true
			clean = append(clean, topic)
		}
	}
	if len(clean) == 0 {
		return nil
	}
	var raw string
	err := tx.QueryRow(`SELECT v FROM kv WHERE k = ?`, topicChatAtKVKey).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		var cached map[string]time.Time
		if json.Unmarshal([]byte(raw), &cached) == nil {
			changed := false
			for _, topic := range clean {
				if _, ok := cached[topic]; ok {
					delete(cached, topic)
					changed = true
				}
			}
			if changed {
				b, err := json.Marshal(cached)
				if err != nil {
					return err
				}
				if _, err := tx.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, topicChatAtKVKey, string(b)); err != nil {
					return err
				}
			}
		}
	}
	pendingSet := make(map[string]bool, len(clean))
	for _, topic := range clean {
		pendingSet[topic] = true
	}
	var pendingRaw string
	err = tx.QueryRow(`SELECT v FROM kv WHERE k = ?`, topicChatRecomputeKVKey).Scan(&pendingRaw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		var existing []string
		if json.Unmarshal([]byte(pendingRaw), &existing) == nil {
			for _, topic := range existing {
				if topic = strings.TrimSpace(topic); topic != "" {
					pendingSet[topic] = true
				}
			}
		}
	}
	merged := make([]string, 0, len(pendingSet))
	for topic := range pendingSet {
		merged = append(merged, topic)
	}
	slices.Sort(merged)
	b, err := json.Marshal(merged)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, topicChatRecomputeKVKey, string(b))
	return err
}

func (sp *Super) saveTopicChatAtLocked() error {
	if sp.db == nil || !sp.topicChatDirty {
		return nil
	}
	sp.pruneTopicChatAtLocked()
	b, err := json.Marshal(sp.topicChatAt)
	if err != nil {
		return err
	}
	tx, err := sp.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, topicChatAtKVKey, string(b)); err != nil {
		return err
	}
	if len(sp.topicChatRecompute) == 0 {
		if _, err := tx.Exec(`DELETE FROM kv WHERE k = ?`, topicChatRecomputeKVKey); err != nil {
			return err
		}
	} else {
		pending := make([]string, 0, len(sp.topicChatRecompute))
		for topic := range sp.topicChatRecompute {
			pending = append(pending, topic)
		}
		slices.Sort(pending)
		pb, err := json.Marshal(pending)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, topicChatRecomputeKVKey, string(pb)); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	sp.topicChatDirty = false
	return nil
}

func (sp *Super) pruneTopicChatAtLocked() {
	if len(sp.topicChatAt) <= keepTopicChatAt {
		return
	}
	type pair struct {
		name string
		at   time.Time
	}
	items := make([]pair, 0, len(sp.topicChatAt))
	for name, at := range sp.topicChatAt {
		if name != "" && !at.IsZero() {
			items = append(items, pair{name: name, at: at})
		}
	}
	slices.SortFunc(items, func(a, b pair) int {
		if c := b.at.Compare(a.at); c != 0 {
			return c
		}
		return cmp.Compare(a.name, b.name)
	})
	kept := make(map[string]time.Time, keepTopicChatAt)
	for _, item := range items[:min(len(items), keepTopicChatAt)] {
		kept[item.name] = item.at
	}
	if sp.topicChatChecked != nil {
		for name := range sp.topicChatAt {
			if _, ok := kept[name]; !ok {
				delete(sp.topicChatChecked, name)
			}
		}
	}
	sp.topicChatAt = kept
}

func (sp *Super) recordTopicChatEntryLocked(e *Entry) {
	if e == nil || e.Topic == "" || e.Removed || !isMainThread(e.Thread) || !isTopicChatEntry(e) || e.At.IsZero() {
		return
	}
	if sp.topicChatRecompute[e.Topic] {
		return
	}
	if sp.topicChatAt == nil {
		sp.topicChatAt = map[string]time.Time{}
	}
	if e.At.After(sp.topicChatAt[e.Topic]) {
		sp.topicChatAt[e.Topic] = e.At
		sp.topicChatDirty = true
	}
	if sp.topicChatChecked != nil {
		delete(sp.topicChatChecked, e.Topic)
	}
}

func (sp *Super) preserveTopicChatBeforeTrimLocked() {
	for _, e := range sp.st.Entries {
		sp.recordTopicChatEntryLocked(e)
	}
}

func (sp *Super) lookupTopicChatInDBLocked(topic string) (time.Time, error) {
	var best time.Time
	mem := make(map[string]*Entry, len(sp.st.Entries))
	for _, e := range sp.st.Entries {
		if !isMainThread(e.Thread) {
			continue
		}
		mem[e.ID] = e
		if e.Topic == topic && !e.Removed && isTopicChatEntry(e) && e.At.After(best) {
			best = e.At
		}
	}
	if sp.db == nil {
		return best, nil
	}
	err := loadRows(sp.db, `SELECT data FROM entries
		WHERE data->>'topic' = ? AND (thread = ? OR thread = '')
			AND COALESCE(data->>'removed', 0) = 0
			AND data->>'role' IN ('user', 'collie')`,
		func(e *Entry) {
			if m := mem[e.ID]; m != nil {
				return
			}
			if e.Topic == topic && !e.Removed && isTopicChatEntry(e) && e.At.After(best) {
				best = e.At
			}
		}, topic, mainThread)
	return best, err
}

func (sp *Super) invalidateTopicChatAtLocked(topic string) {
	if sp.topicChatAt != nil {
		delete(sp.topicChatAt, topic)
	}
	if sp.topicChatChecked != nil {
		delete(sp.topicChatChecked, topic)
	}
	if sp.topicChatRecompute == nil {
		sp.topicChatRecompute = map[string]bool{}
	}
	sp.topicChatRecompute[topic] = true
	sp.topicChatDirty = true
}

func (sp *Super) applyTopicChatAtLocked(topic string, best time.Time) {
	if sp.topicChatAt == nil {
		sp.topicChatAt = map[string]time.Time{}
	}
	prev, had := sp.topicChatAt[topic]
	if best.IsZero() {
		if had {
			delete(sp.topicChatAt, topic)
			sp.topicChatDirty = true
		}
		if sp.topicChatChecked == nil {
			sp.topicChatChecked = map[string]bool{}
		}
		sp.topicChatChecked[topic] = true
		return
	}
	if !had || !prev.Equal(best) {
		sp.topicChatAt[topic] = best
		sp.topicChatDirty = true
	}
	if sp.topicChatChecked != nil {
		delete(sp.topicChatChecked, topic)
	}
}

func (sp *Super) recomputeTopicChatAtLocked(topic string) error {
	topic = strings.TrimSpace(topic)
	if topic == "" {
		return nil
	}
	sp.invalidateTopicChatAtLocked(topic)
	best, err := sp.lookupTopicChatInDBLocked(topic)
	if err != nil {
		return err
	}
	delete(sp.topicChatRecompute, topic)
	sp.applyTopicChatAtLocked(topic, best)
	if sp.topicChatDirty && len(sp.topicChatRecompute) == 0 {
		return sp.saveTopicChatAtLocked()
	}
	return nil
}

func (sp *Super) topicChatNeedsFlushLocked() bool {
	return sp.topicChatDirty || len(sp.topicChatRecompute) > 0
}

func (sp *Super) flushTopicChatAtLocked() error {
	if err := sp.recomputePendingTopicChatAtLocked(); err != nil {
		return err
	}
	return sp.saveTopicChatAtLocked()
}

func (sp *Super) recomputePendingTopicChatAtLocked() error {
	if len(sp.topicChatRecompute) == 0 {
		return nil
	}
	topics := make([]string, 0, len(sp.topicChatRecompute))
	for topic := range sp.topicChatRecompute {
		topics = append(topics, topic)
	}
	slices.Sort(topics)
	var firstErr error
	for _, topic := range topics {
		best, err := sp.lookupTopicChatInDBLocked(topic)
		if err != nil {
			log.Printf("recompute topic chat time %q: %v", topic, err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		delete(sp.topicChatRecompute, topic)
		sp.applyTopicChatAtLocked(topic, best)
	}
	return firstErr
}

func (sp *Super) topicChatAtLocked(topic string, memLatest time.Time) time.Time {
	if sp.topicChatRecompute[topic] {
		best := memLatest
		found, err := sp.lookupTopicChatInDBLocked(topic)
		if err != nil {
			log.Printf("recompute topic chat time %q: %v", topic, err)
			return best
		}
		if found.After(best) {
			best = found
		}
		delete(sp.topicChatRecompute, topic)
		sp.applyTopicChatAtLocked(topic, best)
		return best
	}
	best := memLatest
	if cached, ok := sp.topicChatAt[topic]; ok {
		if cached.After(best) {
			best = cached
		} else if best.After(cached) {
			sp.topicChatAt[topic] = best
			sp.topicChatDirty = true
		}
		return best
	}
	if best.IsZero() && sp.db != nil && !sp.topicChatChecked[topic] {
		found, err := sp.lookupTopicChatInDBLocked(topic)
		if err != nil {
			log.Printf("lookup topic chat time %q: %v", topic, err)
		} else if found.IsZero() {
			if sp.topicChatChecked == nil {
				sp.topicChatChecked = map[string]bool{}
			}
			sp.topicChatChecked[topic] = true
		} else {
			best = found
		}
	}
	if !best.IsZero() {
		if sp.topicChatAt == nil {
			sp.topicChatAt = map[string]time.Time{}
		}
		sp.topicChatAt[topic] = best
		sp.topicChatDirty = true
		if sp.topicChatChecked != nil {
			delete(sp.topicChatChecked, topic)
		}
	}
	return best
}
