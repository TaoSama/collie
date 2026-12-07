package collie

import "strings"

// topicChainMaxHops bounds quote-chain walks (in edges) for topic inheritance,
// backfill, and topic-reader expansion so read and write share one exact budget.
const topicChainMaxHops = 12

// topicQueryBatch bounds IN (...) variable counts for SQLite queries.
const topicQueryBatch = 200

// triggerLocked finds a trigger in memory, else in the database.
func (sp *Super) triggerLocked(id string) *Trigger {
	if t := sp.st.trigger(id); t != nil {
		return t
	}
	if sp.db != nil {
		if t, err := triggerByID(sp.db, id); err == nil && t != nil {
			return t
		}
	}
	return nil
}

// topicChatQuoteLocked recovers a main-chat user Quote from SQLite when a
// topic reply references a message or chat trigger that was already trimmed
// out of the in-memory window. Worker/timer triggers return nil so their
// existing Quote is never overwritten.
func (sp *Super) topicChatQuoteLocked(reID string) *Quote {
	ref := strings.TrimPrefix(strings.TrimSpace(reID), "#")
	if ref == "" {
		return nil
	}
	userQuote := func(eid string) *Quote {
		e, _ := sp.entryLocked(eid)
		if e != nil && !e.Removed && isMainThread(e.Thread) && e.Role == "user" {
			return &Quote{Entry: e.ID, Who: "你", Text: humanText(e.Text)}
		}
		return nil
	}
	if q := userQuote(ref); q != nil {
		return q
	}
	if t := sp.triggerLocked(ref); t != nil && t.Source == "chat" && t.Ref != "" {
		return userQuote(t.Ref)
	}
	return nil
}

func (sp *Super) mainMemLocked() map[string]*Entry {
	mem := make(map[string]*Entry, len(sp.st.Entries))
	for _, e := range sp.st.Entries {
		if isMainThread(e.Thread) {
			mem[e.ID] = e
		}
	}
	return mem
}

// entryTopicLocked resolves an entry's topic using the same bounded edge
// budget as the topic reader: explicit topic wins; otherwise walk up up to
// topicChainMaxHops edges; if confirmed unanchored (no tagged ancestor and
// did not hit the hop limit), fall back to unambiguous downward attribution.
func (sp *Super) entryTopicLocked(e *Entry) string {
	seen := map[string]bool{}
	var untagged []*Entry
	resolved := true
	for cur, edges := e, 0; cur != nil; edges++ {
		if cur.Topic != "" {
			return cur.Topic
		}
		if cur.ID != "" {
			if seen[cur.ID] {
				break
			}
			seen[cur.ID] = true
		}
		if isTopicTalkEntry(cur) && cur.ID != "" {
			untagged = append(untagged, cur)
		}
		if cur.Re != nil {
			if cur.Re.Entry != "" {
				if edges == topicChainMaxHops {
					resolved = false
					break
				}
				cur, _ = sp.entryLocked(cur.Re.Entry)
				continue
			}
			if cur.Re.Worker != "" {
				if w := sp.st.Workers[cur.Re.Worker]; w != nil && w.Topic != "" {
					return w.Topic
				}
			}
		}
		if cur.Role == "event" && cur.Ref != "" {
			if w := sp.st.Workers[cur.Ref]; w != nil && w.Topic != "" {
				return w.Topic
			}
		}
		break
	}
	if !resolved || len(untagged) == 0 {
		return ""
	}
	mem := sp.mainMemLocked()
	for _, u := range untagged {
		unique, conflict, complete := scanDescendantTopics(sp.db, mem, u.ID, "")
		if conflict || !complete {
			return ""
		}
		if unique != "" {
			return unique
		}
	}
	return ""
}

// topicOfLocked is the topic of a chat entry, a worker or an event (trigger) id.
func (sp *Super) topicOfLocked(id string) string {
	id = strings.TrimPrefix(strings.TrimSpace(id), "#")
	if id == "" {
		return ""
	}
	if e, _ := sp.entryLocked(id); e != nil {
		return sp.entryTopicLocked(e)
	}
	if w := sp.st.Workers[id]; w != nil {
		return w.Topic
	}
	if t := sp.triggerLocked(id); t != nil {
		return sp.triggerTopicLocked(t)
	}
	return ""
}

// triggerTopicLocked: an event is about the message or the worker it refers to.
func (sp *Super) triggerTopicLocked(t *Trigger) string {
	for _, id := range []string{t.Ref, t.From} {
		if id == "" {
			continue
		}
		if e, _ := sp.entryLocked(id); e != nil {
			if topic := sp.entryTopicLocked(e); topic != "" {
				return topic
			}
		}
		if w := sp.st.Workers[id]; w != nil && w.Topic != "" {
			return w.Topic
		}
	}
	return ""
}

type quotedCandidate struct {
	entry *Entry
	inMem bool
}

// fileQuotedLocked files untagged messages in the quoted chain under named,
// never crossing another topic's ancestor, never mutating when the edge
// budget expires before confirming an anchor/root, and never claiming an
// untagged ancestor that branches into another topic.
func (sp *Super) fileQuotedLocked(named string, re *Quote, reID ...string) {
	named = cleanTopic(named)
	if !sp.topicsOnLocked() || named == "" {
		return
	}
	rawRef := ""
	if len(reID) > 0 {
		rawRef = reID[0]
	}
	startID := ""
	if re != nil && re.Entry != "" {
		startID = re.Entry
	} else if ref := strings.TrimPrefix(strings.TrimSpace(rawRef), "#"); ref != "" {
		if e, _ := sp.entryLocked(ref); e != nil {
			startID = e.ID
		} else if t := sp.triggerLocked(ref); t != nil && t.Source == "chat" && t.Ref != "" {
			startID = t.Ref
		}
	}
	if startID == "" {
		return
	}
	seen := map[string]bool{}
	var candidates []quotedCandidate
	stopTopic, resolved := "", true
	for curID, edges := startID, 0; curID != ""; edges++ {
		if seen[curID] {
			break
		}
		seen[curID] = true
		q, idx := sp.entryLocked(curID)
		if !isTopicTalkEntry(q) {
			break
		}
		if q.Topic != "" {
			stopTopic = q.Topic
			break
		}
		candidates = append(candidates, quotedCandidate{entry: q, inMem: idx >= 0})
		if q.Re == nil || q.Re.Entry == "" {
			break
		}
		if edges == topicChainMaxHops {
			resolved = false
			break
		}
		curID = q.Re.Entry
	}
	if len(candidates) == 0 || !resolved || (stopTopic != "" && stopTopic != named) {
		return
	}
	claim := len(candidates)
	if stopTopic == "" {
		mem := sp.mainMemLocked()
		for i, c := range candidates {
			if _, conflict, complete := scanDescendantTopics(sp.db, mem, c.entry.ID, named); conflict || !complete {
				claim = i
				break
			}
		}
	}
	var dbUpdated []*Entry
	for _, c := range candidates[:claim] {
		c.entry.Topic = named
		sp.recordTopicChatEntryLocked(c.entry)
		if !c.inMem {
			dbUpdated = append(dbUpdated, c.entry)
		}
	}
	if len(dbUpdated) > 0 && sp.db != nil {
		if tx, err := sp.db.Begin(); err == nil {
			ok := true
			for _, u := range dbUpdated {
				if writeEntry(tx, u) != nil {
					ok = false
					break
				}
			}
			if ok {
				_ = tx.Commit()
			} else {
				_ = tx.Rollback()
			}
		}
	}
}

func isTopicTalkEntry(e *Entry) bool {
	return e != nil && !e.Removed && isMainThread(e.Thread) && (e.Role == "user" || e.Role == "collie")
}
