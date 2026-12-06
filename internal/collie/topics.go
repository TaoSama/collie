package collie

import (
	"cmp"
	"hash/fnv"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Topics and goals (话题与目标) is an experimental hub setting, off by
// default. While it is on, Collie files replies and workers under short
// topics and keeps the human's goals in memory/okr.md; the browser groups the
// chat by topic and shows the goals in the task panel. While it is off the
// prompts, the chat and the data written are what they were without it; topics
// already saved stay in the entries, unused, until it is on again.

const (
	// topicMaxRunes caps a topic title; the manual asks for 4–12 characters.
	topicMaxRunes = 24
	// activeTopicsWindow and activeTopicsMax bound the reuse list in messages.md.
	activeTopicsWindow = 24 * time.Hour
	activeTopicsMax    = 12
	// topicColors is how many topic colors the browser has (--topic-1…6).
	topicColors = 6
	// topicReadLimit bounds the messages one topic read returns.
	topicReadLimit = 300
)

// Topic states shown in the browser.
const (
	topicPending = "pending" // a message in it waits on the human
	topicDoing   = "doing"   // a worker on it is still running
	topicDone    = "done"
)

func cleanTopic(s string) string {
	s = oneLine(s)
	if r := []rune(s); len(r) > topicMaxRunes {
		s = strings.TrimSpace(string(r[:topicMaxRunes]))
	}
	return s
}

func (sp *Super) topicsOnLocked() bool { return sp.st.Settings.TopicsGoals }

func (sp *Super) topicsOn() bool {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.topicsOnLocked()
}

// topicOfLocked is the topic of a chat entry, a worker or an event (trigger) id.
func (sp *Super) topicOfLocked(id string) string {
	id = strings.TrimPrefix(strings.TrimSpace(id), "#")
	if id == "" {
		return ""
	}
	if e := sp.memEntryLocked(id); e != nil {
		return e.Topic
	}
	if w := sp.st.Workers[id]; w != nil {
		return w.Topic
	}
	if t := sp.st.trigger(id); t != nil {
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
		if e := sp.memEntryLocked(id); e != nil && e.Topic != "" {
			return e.Topic
		}
		if w := sp.st.Workers[id]; w != nil && w.Topic != "" {
			return w.Topic
		}
	}
	return ""
}

// memEntryLocked finds an entry still in memory (no DB read: callers run
// while the hub is busy and older entries keep the topic they were saved with).
func (sp *Super) memEntryLocked(id string) *Entry {
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if e := sp.st.Entries[i]; e.ID == id {
			return e
		}
	}
	return nil
}

// tagEntryLocked gives a new entry the topic it inherits: a worker's events
// are about that worker's topic.
func (sp *Super) tagEntryLocked(e *Entry) {
	if e == nil || e.Topic != "" || !sp.topicsOnLocked() {
		return
	}
	if e.Role == "event" && e.Ref != "" {
		if w := sp.st.Workers[e.Ref]; w != nil {
			e.Topic = w.Topic
		}
	}
}

// replyTopicLocked is the topic of Collie's reply: the one it named, else the
// one of what it answers. Naming one also files the human's quoted message
// under it, so the question and its answer read together.
func (sp *Super) replyTopicLocked(topic, reID string, re *Quote) string {
	if !sp.topicsOnLocked() {
		return ""
	}
	topic = cleanTopic(topic)
	if topic == "" {
		return sp.topicOfLocked(reID)
	}
	if re != nil && re.Entry != "" {
		if q := sp.memEntryLocked(re.Entry); q != nil && q.Role == "user" && q.Topic == "" {
			q.Topic = topic
		}
	}
	return topic
}

// recentTopicsLocked lists the topics used since `since`, newest first.
func (sp *Super) recentTopicsLocked(since time.Time, max int) []string {
	var out []string
	for i := len(sp.st.Entries) - 1; i >= 0 && len(out) < max; i-- {
		e := sp.st.Entries[i]
		if e.At.Before(since) {
			break
		}
		if e.Topic != "" && !e.Removed && !slices.Contains(out, e.Topic) {
			out = append(out, e.Topic)
		}
	}
	return out
}

// topicView is one topic of the main chat, for the browser's topic bar.
type topicView struct {
	Name   string    `json:"name"`
	Color  int       `json:"color"` // 1…topicColors
	State  string    `json:"state"` // pending | doing | done
	Count  int       `json:"count"`
	Latest time.Time `json:"latest"`
	Worker string    `json:"worker,omitempty"` // the latest worker on it
}

// topicViewsLocked summarises the topics of the main chat entries in memory.
func (sp *Super) topicViewsLocked(pending []PendingItem) []topicView {
	index := map[string]int{}
	var out []topicView
	for _, e := range sp.st.Entries {
		if e.Topic == "" || e.Removed || !isMainThread(e.Thread) {
			continue
		}
		i, ok := index[e.Topic]
		if !ok {
			i = len(out)
			index[e.Topic] = i
			out = append(out, topicView{Name: e.Topic, State: topicDone})
		}
		out[i].Count++
		out[i].Latest = e.At
	}
	if len(out) == 0 {
		return nil
	}
	var latestWorker = map[string]time.Time{}
	for _, w := range sp.st.Workers {
		i, ok := index[w.Topic]
		if !ok || w.CreatedAt.Before(latestWorker[w.Topic]) {
			continue
		}
		latestWorker[w.Topic] = w.CreatedAt
		out[i].Worker = w.Name
		if workerRunning(w) {
			out[i].State = topicDoing
		}
	}
	for _, p := range pending {
		if e := sp.memEntryLocked(p.ID); e != nil {
			if i, ok := index[e.Topic]; ok && e.Topic != "" {
				out[i].State = topicPending
			}
		}
	}
	assignTopicColors(out)
	return out
}

func isMainThread(thread string) bool { return thread == mainThread || thread == "" }

func workerRunning(w *Worker) bool {
	if w.Ended {
		return false
	}
	switch w.Status {
	case "done", "gone", "failed":
		return false
	}
	return true
}

// assignTopicColors gives each topic its own color where it can: the one its
// name hashes to, else the next free one, in order of first appearance; so a
// topic keeps its color while the ones before it stay.
func assignTopicColors(list []topicView) {
	used := map[int]bool{}
	for i := range list {
		if len(used) == topicColors {
			clear(used) // all taken: start another round
		}
		h := fnv.New32a()
		h.Write([]byte(list[i].Name))
		c := int(h.Sum32()%topicColors) + 1
		for used[c] {
			c = c%topicColors + 1
		}
		list[i].Color = c
		used[c] = true
	}
}

// superTopic reads one topic's main-chat messages, oldest first, including
// those no longer in memory.
func (s *Server) superTopic(w http.ResponseWriter, r *http.Request) {
	sp := s.sup
	if !sp.topicsOn() {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "topics are off"})
		return
	}
	name := cleanTopic(r.URL.Query().Get("name"))
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "name is required"})
		return
	}
	var entries []*Entry
	err := loadRows(sp.db, `SELECT data FROM entries WHERE (thread = ? OR thread = '') AND data->>'topic' = ? ORDER BY n DESC LIMIT ?`,
		func(e *Entry) {
			if !e.Removed {
				entries = append(entries, e)
			}
		}, mainThread, name, topicReadLimit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "无法读取话题"})
		return
	}
	// Entries not yet saved are in memory only.
	sp.mu.Lock()
	seen := map[string]bool{}
	for _, e := range entries {
		seen[e.ID] = true
	}
	for _, e := range sp.st.Entries {
		if e.Topic == name && !e.Removed && isMainThread(e.Thread) && !seen[e.ID] {
			c := *e
			entries = append(entries, &c)
		}
	}
	sp.mu.Unlock()
	slices.SortStableFunc(entries, func(a, b *Entry) int { return cmp.Compare(idNum(a.ID), idNum(b.ID)) })
	if len(entries) > topicReadLimit {
		entries = entries[len(entries)-topicReadLimit:]
	}
	if entries == nil {
		entries = []*Entry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": name, "entries": entries})
}

// deliveryTopics: the topic of each event delivered to Collie, while topics
// are on, so it can pass it on with --topic.
func (sp *Super) deliveryTopics(target string, list []*Trigger) map[string]string {
	if target != routerName {
		return nil
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if !sp.topicsOnLocked() {
		return nil
	}
	out := map[string]string{}
	for _, t := range list {
		if topic := sp.triggerTopicLocked(t); topic != "" {
			out[t.ID] = topic
		}
	}
	return out
}

// Goal files, in memory/: what the task panel's 目标 tab reads.
const (
	goalsFile     = "okr.md"
	goalsDoneFile = "okr-done.md"
)

// goalFiles reads the goal files that exist, current goals first.
func (sp *Super) goalFiles() []*memFile {
	out := []*memFile{}
	for _, name := range []string{goalsFile, goalsDoneFile} {
		if f := readMemFile(filepath.Join(sp.memDir(), name)); f != nil {
			out = append(out, f)
		}
	}
	return out
}
