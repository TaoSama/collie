package collie

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"time"
)

const topicChatRecomputeKVKey = "topic_chat_recompute"

func (sp *Super) loadPendingTopicChatRecomputesLocked() error {
	var pendingRaw string
	err := sp.db.QueryRow(`SELECT v FROM kv WHERE k = ?`, topicChatRecomputeKVKey).Scan(&pendingRaw)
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
	unique := make([]string, 0, len(topics))
	seen := make(map[string]bool, len(topics))
	for _, topic := range topics {
		topic = strings.TrimSpace(topic)
		if topic != "" && !seen[topic] {
			seen[topic] = true
			unique = append(unique, topic)
		}
	}
	if len(unique) == 0 {
		return nil
	}

	var cacheRaw string
	err := tx.QueryRow(`SELECT v FROM kv WHERE k = ?`, topicChatAtKVKey).Scan(&cacheRaw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		var cached map[string]time.Time
		if json.Unmarshal([]byte(cacheRaw), &cached) == nil {
			changed := false
			for _, topic := range unique {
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
				if _, err := tx.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`,
					topicChatAtKVKey, string(b)); err != nil {
					return err
				}
			}
		}
	}

	pendingSet := make(map[string]bool, len(unique))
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
	for _, topic := range unique {
		pendingSet[topic] = true
	}
	pending := make([]string, 0, len(pendingSet))
	for topic := range pendingSet {
		pending = append(pending, topic)
	}
	slices.Sort(pending)
	pb, err := json.Marshal(pending)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`,
		topicChatRecomputeKVKey, string(pb))
	return err
}

func (sp *Super) topicChatRecomputeJSONLocked() (string, error) {
	if len(sp.topicChatRecompute) == 0 {
		return "", nil
	}
	pending := make([]string, 0, len(sp.topicChatRecompute))
	for topic := range sp.topicChatRecompute {
		pending = append(pending, topic)
	}
	slices.Sort(pending)
	pb, err := json.Marshal(pending)
	if err != nil {
		return "", err
	}
	return string(pb), nil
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
	pendingJSON, err := sp.topicChatRecomputeJSONLocked()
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
	if pendingJSON == "" {
		if _, err := tx.Exec(`DELETE FROM kv WHERE k = ?`, topicChatRecomputeKVKey); err != nil {
			return err
		}
	} else {
		if _, err := tx.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, topicChatRecomputeKVKey, pendingJSON); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	sp.topicChatDirty = false
	return nil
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
	return sp.recomputeTopicChatAtBatchLocked([]string{topic})
}

func (sp *Super) recomputeTopicChatAtBatchLocked(topics []string) error {
	batch := make([]string, 0, len(topics))
	seen := make(map[string]bool, len(topics))
	for _, topic := range topics {
		topic = strings.TrimSpace(topic)
		if topic == "" || seen[topic] {
			continue
		}
		seen[topic] = true
		batch = append(batch, topic)
		sp.invalidateTopicChatAtLocked(topic)
	}
	if len(batch) == 0 {
		return nil
	}
	var readErr error
	for _, topic := range batch {
		best, err := sp.lookupTopicChatInDBLocked(topic)
		if err != nil {
			log.Printf("recompute topic chat time %q: %v", topic, err)
			if readErr == nil {
				readErr = err
			}
			continue
		}
		delete(sp.topicChatRecompute, topic)
		sp.topicChatDirty = true
		sp.applyTopicChatAtLocked(topic, best)
	}
	var saveErr error
	if sp.topicChatDirty {
		saveErr = sp.saveTopicChatAtLocked()
	}
	return errors.Join(readErr, saveErr)
}

func (sp *Super) topicChatNeedsFlushLocked() bool {
	return sp.topicChatDirty || len(sp.topicChatRecompute) > 0
}

func (sp *Super) flushTopicChatIfNeededLocked() error {
	if !sp.topicChatNeedsFlushLocked() {
		return nil
	}
	return sp.flushTopicChatAtLocked()
}

func (sp *Super) flushTopicChatAtLocked() error {
	// Derived topic-chat read failures are logged and kept pending for future
	// retries; they must not block unrelated state flushes or withdrawals.
	_ = sp.recomputePendingTopicChatAtLocked()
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
		sp.topicChatDirty = true
		sp.applyTopicChatAtLocked(topic, best)
	}
	return firstErr
}
