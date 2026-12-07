package collie

import (
	"cmp"
	"encoding/json"
	"log"
	"slices"
	"strings"
	"time"
)

const (
	topicChatAtKVKey = "topic_chat_at"
	keepTopicChatAt  = 500
)

func (sp *Super) loadTopicChatAt() error {
	if sp.db == nil {
		return nil
	}
	var raw string
	if err := sp.db.QueryRow(`SELECT v FROM kv WHERE k = ?`, topicChatAtKVKey).Scan(&raw); err != nil {
		return nil
	}
	var loaded map[string]time.Time
	if err := json.Unmarshal([]byte(raw), &loaded); err != nil {
		log.Printf("load topic chat times: %v", err)
		return nil
	}
	sp.topicChatAt = make(map[string]time.Time, len(loaded))
	for name, at := range loaded {
		if name != "" && !at.IsZero() {
			sp.topicChatAt[name] = at
		}
	}
	return nil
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
	if _, err := sp.db.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, topicChatAtKVKey, string(b)); err != nil {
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

func (sp *Super) recomputeTopicChatAtLocked(topic string) {
	topic = strings.TrimSpace(topic)
	if topic == "" {
		return
	}
	best, err := sp.lookupTopicChatInDBLocked(topic)
	if err != nil {
		log.Printf("recompute topic chat time %q: %v", topic, err)
		return
	}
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
	} else {
		if !had || !prev.Equal(best) {
			sp.topicChatAt[topic] = best
			sp.topicChatDirty = true
		}
		if sp.topicChatChecked != nil {
			delete(sp.topicChatChecked, topic)
		}
	}
	if sp.topicChatDirty {
		if err := sp.saveTopicChatAtLocked(); err != nil {
			log.Printf("save topic chat times: %v", err)
		}
	}
}

func (sp *Super) topicChatAtLocked(topic string, memLatest time.Time) time.Time {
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
