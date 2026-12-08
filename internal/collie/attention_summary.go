package collie

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// AttentionSummary aggregates lightweight 7-day / 30-day attention metrics
// directly from existing entries and task_followups without new tables.
type AttentionSummary struct {
	Days              int       `json:"days"`
	From              time.Time `json:"from"`
	To                time.Time `json:"to"`
	CollieHandled     int       `json:"collie_handled"`
	CollieDialogs     int       `json:"collie_dialogs"`
	SilentAcks        int       `json:"silent_acks"`
	HumanDecisions    int       `json:"human_decisions"`
	ClosedTasks       int       `json:"closed_tasks"`
	ResponseMedianSec *int64    `json:"response_median_sec"`
	ResponseSamples   int       `json:"response_samples"`
	PendingTotal      int       `json:"pending_total"`
	PendingOver24h    int       `json:"pending_over_24h"`
}

func (s *Server) superAttentionSummary(w http.ResponseWriter, r *http.Request) {
	days := 7
	if raw := strings.TrimSpace(r.URL.Query().Get("days")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || (n != 7 && n != 30) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "days must be 7 or 30"})
			return
		}
		days = n
	}
	summary, err := s.sup.attentionSummary(r.Context(), days)
	if err != nil {
		log.Printf("collie: attention summary: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取注意力汇总"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, summary)
}

func cloneEntrySnapshot(e *Entry) *Entry {
	if e == nil {
		return nil
	}
	c := *e
	if len(e.Options) > 0 {
		c.Options = slices.Clone(e.Options)
	}
	if e.Re != nil {
		re := *e.Re
		c.Re = &re
	}
	if e.Ask != nil {
		ask := *e.Ask
		if len(e.Ask.Choices) > 0 {
			ask.Choices = slices.Clone(e.Ask.Choices)
		}
		if e.Ask.Done != nil {
			done := *e.Ask.Done
			ask.Done = &done
		}
		c.Ask = &ask
	}
	return &c
}

func inAttentionWindow(t, from, to time.Time) bool {
	return !t.IsZero() && !t.Before(from) && !t.After(to)
}

func attentionEntryRelevant(e *Entry, from, to time.Time) bool {
	if e == nil {
		return false
	}
	if e.Ask != nil && e.Ask.Done != nil && inAttentionWindow(e.Ask.Done.At, from, to) {
		return true
	}
	if inAttentionWindow(e.At, from, to) {
		return e.SilentAck || e.Ask != nil || askEntry(e) || chatQuote(e) != ""
	}
	return false
}

const (
	attentionDecisionQuery = `SELECT data FROM entries
		WHERE (at >= ? AND at <= ? AND data->>'role' = 'user' AND data->>'$.re.entry' IS NOT NULL)
		   OR (unixepoch(data->>'$.ask.done.at') >= ? AND unixepoch(data->>'$.ask.done.at') <= ?)`

	attentionCreatedQuery = `SELECT data FROM entries
		WHERE at >= ? AND at <= ?
		  AND (data->>'silent_ack' = 1
		    OR data->>'$.ask' IS NOT NULL
		    OR (data->>'role' = 'collie' AND (data->>'$.options' IS NOT NULL OR data->>'$.check' = 1)))`

	attentionSQLBatchSize = 500
)

func (sp *Super) attentionSummary(ctx context.Context, days int) (AttentionSummary, error) {
	now := sp.now()
	return sp.attentionSummaryAt(ctx, days, now)
}

func (sp *Super) attentionSummaryAt(ctx context.Context, days int, now time.Time) (AttentionSummary, error) {
	from := now.Add(-time.Duration(days) * 24 * time.Hour)
	to := now

	byID := map[string]*Entry{}
	if sp.db != nil {
		if err := sp.loadAttentionWindowDB(ctx, from, to, byID); err != nil {
			return AttentionSummary{}, err
		}
	}

	// Snapshot in-memory state under sp.mu so DB reads never hold the lock and
	// unflushed edits / removals in memory always override stale DB rows.
	memByID := map[string]*Entry{}
	memRepliesByOrig := map[string][]*Entry{}
	closedTasks := 0
	pendingTotal := 0
	pendingOver24h := 0

	sp.mu.Lock()
	for _, e := range sp.st.Entries {
		c := cloneEntrySnapshot(e)
		memByID[c.ID] = c
		if _, exists := byID[c.ID]; exists || attentionEntryRelevant(c, from, to) {
			byID[c.ID] = c
		}
		if ref := chatQuote(c); ref != "" {
			memRepliesByOrig[ref] = append(memRepliesByOrig[ref], c)
		}
	}
	for _, task := range sp.st.TaskFollowups {
		if task.Outcome == taskOutcomeDone && inAttentionWindow(task.ClosedAt, from, to) {
			closedTasks++
		}
	}
	pendingItems := sp.pendingLocked(now)
	pendingTotal = len(pendingItems)
	pendingIDs := make(map[string]bool, len(pendingItems))
	for _, p := range pendingItems {
		pendingIDs[p.ID] = true
		if !p.At.IsZero() && now.Sub(p.At) >= remindAge {
			pendingOver24h++
		}
	}
	seenPane := map[string]bool{}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e.Removed || e.Ask == nil || seenPane[e.Ask.Pane] {
			continue
		}
		seenPane[e.Ask.Pane] = true
		if e.Ask.Done != nil || e.quietAsk() || pendingIDs[e.ID] {
			continue
		}
		if w := sp.st.Workers[e.Ref]; w != nil && !w.Ended && w.Status == "blocked" {
			pendingTotal++
			if !e.At.IsZero() && now.Sub(e.At) >= remindAge {
				pendingOver24h++
			}
		}
	}
	sp.mu.Unlock()

	var (
		collieDialogs  int
		silentAcks     int
		humanDecisions int
		samples        []time.Duration
		replyTargets   = map[string]bool{}
	)

	for _, e := range byID {
		if e.Removed {
			continue
		}
		if e.Ask != nil && e.Ask.Done != nil && inAttentionWindow(e.Ask.Done.At, from, to) {
			switch e.Ask.Done.By {
			case byCollie:
				collieDialogs++
			case byYou:
				if !e.At.IsZero() && !e.Ask.Done.At.Before(e.At) {
					samples = append(samples, e.Ask.Done.At.Sub(e.At))
				}
			}
		}
		if e.SilentAck && e.Role == "user" && (e.Thread == "" || e.Thread == mainThread) && inAttentionWindow(e.At, from, to) {
			silentAcks++
		}
		if inAttentionWindow(e.At, from, to) {
			if e.Ask == nil && askEntry(e) {
				humanDecisions++
			} else if e.Ask != nil && !e.quietAsk() && !(e.Ask.Done != nil && e.Ask.Done.By == byCollie) {
				humanDecisions++
			}
			if ref := chatQuote(e); ref != "" {
				replyTargets[ref] = true
			}
		}
	}

	if len(replyTargets) > 0 {
		origMap, allReplies, err := sp.loadReplyContext(ctx, replyTargets, memByID, memRepliesByOrig)
		if err != nil {
			return AttentionSummary{}, err
		}
		for origID := range replyTargets {
			orig := origMap[origID]
			if orig == nil || orig.Removed || orig.Ask != nil || !askEntry(orig) || orig.At.IsZero() {
				continue
			}
			replies := allReplies[origID]
			if len(replies) == 0 {
				continue
			}
			slices.SortFunc(replies, func(a, b *Entry) int {
				if c := a.At.Compare(b.At); c != 0 {
					return c
				}
				return cmp.Compare(idNum(a.ID), idNum(b.ID))
			})
			first := decisionReply(orig, replies)
			if first != nil && inAttentionWindow(first.At, from, to) && !first.At.Before(orig.At) {
				samples = append(samples, first.At.Sub(orig.At))
			}
		}
	}

	res := AttentionSummary{
		Days:            days,
		From:            from,
		To:              to,
		CollieHandled:   collieDialogs + silentAcks,
		CollieDialogs:   collieDialogs,
		SilentAcks:      silentAcks,
		HumanDecisions:  humanDecisions,
		ClosedTasks:     closedTasks,
		ResponseSamples: len(samples),
		PendingTotal:    pendingTotal,
		PendingOver24h:  pendingOver24h,
	}
	if len(samples) > 0 {
		slices.Sort(samples)
		med := int64((samples[(len(samples)-1)/2] + time.Second/2) / time.Second)
		res.ResponseMedianSec = &med
	}
	return res, nil
}

func (sp *Super) loadAttentionWindowDB(ctx context.Context, from, to time.Time, out map[string]*Entry) error {
	fromSec, toSec := from.Unix(), to.Unix()
	if err := sp.queryEntriesInto(ctx, out, attentionDecisionQuery, fromSec, toSec, fromSec-1, toSec+1); err != nil {
		return err
	}
	return sp.queryEntriesInto(ctx, out, attentionCreatedQuery, fromSec, toSec)
}

func (sp *Super) queryEntriesInto(ctx context.Context, out map[string]*Entry, query string, args ...any) error {
	rows, err := sp.db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		var entry Entry
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), &entry); err != nil {
			return fmt.Errorf("decode attention entry: %w", err)
		}
		out[entry.ID] = &entry
	}
	return rows.Err()
}

func (sp *Super) loadReplyContext(ctx context.Context, targets map[string]bool, memByID map[string]*Entry, memReplies map[string][]*Entry) (map[string]*Entry, map[string][]*Entry, error) {
	origMap := make(map[string]*Entry, len(targets))
	var missingOrig []string
	var targetList []string
	for id := range targets {
		targetList = append(targetList, id)
		if e, ok := memByID[id]; ok {
			origMap[id] = e
		} else {
			missingOrig = append(missingOrig, id)
		}
	}

	replyByID := map[string]*Entry{}
	if sp.db != nil {
		if len(missingOrig) > 0 {
			for i := 0; i < len(missingOrig); i += attentionSQLBatchSize {
				batch := missingOrig[i:min(i+attentionSQLBatchSize, len(missingOrig))]
				q, args := inClauseQuery(`SELECT data FROM entries WHERE id IN (`, `)`, batch)
				if err := sp.queryEntriesInto(ctx, origMap, q, args...); err != nil {
					return nil, nil, err
				}
			}
		}
		for i := 0; i < len(targetList); i += attentionSQLBatchSize {
			batch := targetList[i:min(i+attentionSQLBatchSize, len(targetList))]
			q, args := inClauseQuery(`SELECT data FROM entries WHERE data->>'$.re.entry' IN (`, `) ORDER BY n ASC`, batch)
			if err := sp.queryEntriesInto(ctx, replyByID, q, args...); err != nil {
				return nil, nil, err
			}
		}
	}

	// Overlay in-memory entries so unflushed updates or removals win.
	for id := range replyByID {
		if m, ok := memByID[id]; ok {
			replyByID[id] = m
		}
	}
	for id := range targets {
		for _, r := range memReplies[id] {
			replyByID[r.ID] = r
		}
	}

	grouped := make(map[string][]*Entry, len(targets))
	for _, r := range replyByID {
		if ref := chatQuote(r); ref != "" && targets[ref] {
			grouped[ref] = append(grouped[ref], r)
		}
	}
	return origMap, grouped, nil
}

func inClauseQuery(prefix, suffix string, ids []string) (string, []any) {
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	return prefix + strings.Join(placeholders, ",") + suffix, args
}
