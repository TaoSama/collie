package collie

import (
	"database/sql"
	"encoding/json"
	"log"
	"math"
	"os"
	"path/filepath"
	"time"
)

const (
	// recentMessages is how many recent human+Collie conversation turns
	// messages.md keeps so a fresh session preserves multi-turn context;
	// older history stays in SQLite.
	recentMessages = 10
	// recentMessagesSQLPage / recentMessagesMaxSQLPages bound indexed SQLite
	// cursor pagination when backfilling older turns outside Super.mu.
	recentMessagesSQLPage     = 64
	recentMessagesMaxSQLPages = 32
)

const recentConvPageQuery = `SELECT n, data FROM entries
	WHERE n < ?
	  AND json_valid(data)
	  AND data->>'role' IN ('user', 'collie')
	  AND COALESCE(json_extract(data, '$.removed'), 0) = 0
	  AND thread != 'workbench:asks'
	  AND trim(COALESCE(data->>'text', '')) != ''
	ORDER BY n DESC
	LIMIT ?`

type messagesSnapshot struct {
	active      []string
	db          *sql.DB
	memDir      string
	memEntries  []*Entry            // deep-copied valid in-memory conversation entries (chronological)
	shadowedIDs map[string]struct{} // all in-memory entry IDs (including Removed) to shadow stale SQLite rows
	minMemN     int64               // smallest positive numeric ID in memory (MaxInt64 if none)
	byEntry     map[string]userDeliveryMeta
	byTrigger   map[string]userDeliveryMeta
}

func cloneEntryForMemory(e *Entry) *Entry {
	cp := *e
	if e.Re != nil {
		re := *e.Re
		cp.Re = &re
	}
	return &cp
}

func (sp *Super) snapshotForMessagesLocked() messagesSnapshot {
	snap := messagesSnapshot{
		active:  sp.recentTopicsLocked(time.Now().Add(-activeTopicsWindow), activeTopicsMax),
		db:      sp.db,
		memDir:  sp.memDir(),
		minMemN: math.MaxInt64,
	}
	snap.byEntry, snap.byTrigger = sp.snapshotUserDeliveryMetaLocked()
	if len(sp.st.Entries) > 0 {
		snap.shadowedIDs = make(map[string]struct{}, len(sp.st.Entries))
		for _, e := range sp.st.Entries {
			if e == nil {
				continue
			}
			if e.ID != "" {
				snap.shadowedIDs[e.ID] = struct{}{}
				if n := idNum(e.ID); n > 0 && n < snap.minMemN {
					snap.minMemN = n
				}
			}
			if isConversationEntryForMemory(e) {
				snap.memEntries = append(snap.memEntries, cloneEntryForMemory(e))
			}
		}
	}
	return snap
}

func fetchConversationPage(db *sql.DB, beforeN int64, limit int) (entries []*Entry, minN int64, fetched int, err error) {
	rows, err := db.Query(recentConvPageQuery, beforeN, limit)
	if err != nil {
		return nil, beforeN, 0, err
	}
	defer rows.Close()
	minN = beforeN
	for rows.Next() {
		var n int64
		var raw string
		if err := rows.Scan(&n, &raw); err != nil {
			return nil, minN, fetched, err
		}
		fetched++
		if n < minN {
			minN = n
		}
		var e Entry
		if err := json.Unmarshal([]byte(raw), &e); err != nil {
			continue
		}
		cp := e
		entries = append(entries, &cp)
	}
	if err := rows.Err(); err != nil {
		return nil, minN, fetched, err
	}
	return entries, minN, fetched, nil
}

func lookupEntryByID(db *sql.DB, id string) (*Entry, error) {
	var raw string
	err := db.QueryRow(`SELECT data FROM entries WHERE id = ?`, id).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var e Entry
	if err := json.Unmarshal([]byte(raw), &e); err != nil {
		return nil, err
	}
	return &e, nil
}

// needsHistoryBackfill reports whether older SQLite pages may still contribute
// turns or missing preceding Human prompts for any kept unquoted Collie reply
// whose thread has not yet encountered an earlier same-thread Collie reply
// inside the loaded window.
func needsHistoryBackfill(candidates []*Entry, turns []conversationTurn, maxTurns int) bool {
	if len(turns) < maxTurns {
		return true
	}
	kept := selectAndOrderTurns(turns, maxTurns)
	for _, t := range kept {
		if t.Collie == nil || len(t.Users) > 0 || collieReplyTargetKind(t.Collie) != collieTargetAdjacency {
			continue
		}
		th := normalizeConversationThread(t.Collie.Thread)
		closedInWindow := false
		for j := t.lastPos - 1; j >= 0; j-- {
			if normalizeConversationThread(candidates[j].Thread) == th && candidates[j].Role == "collie" {
				closedInWindow = true
				break
			}
		}
		if !closedInWindow {
			return true
		}
	}
	return false
}

func prependReversed(olderRev, newer []*Entry) []*Entry {
	out := make([]*Entry, 0, len(olderRev)+len(newer))
	for i := len(olderRev) - 1; i >= 0; i-- {
		out = append(out, olderRev[i])
	}
	out = append(out, newer...)
	return out
}

// collectConversationTurns resolves up to maxTurns recent bidirectional turns
// from the in-memory snapshot, backfilling older pages from SQLite via the
// indexed cursor outside Super.mu whenever memory does not cover maxTurns or
// any kept unquoted Collie reply's thread crosses the loaded history boundary.
func collectConversationTurns(snap messagesSnapshot, maxTurns int) ([]conversationTurn, error) {
	candidates := make([]*Entry, 0, len(snap.memEntries))
	seen := make(map[string]struct{}, len(snap.shadowedIDs))
	for id := range snap.shadowedIDs {
		seen[id] = struct{}{}
	}
	candidates = append(candidates, snap.memEntries...)
	turns := groupConversationTurns(candidates, snap.byEntry, snap.byTrigger)

	if snap.db != nil && needsHistoryBackfill(candidates, turns, maxTurns) {
		cursor := snap.minMemN
		var olderRev []*Entry
		for page := 0; page < recentMessagesMaxSQLPages && cursor > 1; page++ {
			rows, nextCursor, fetched, err := fetchConversationPage(snap.db, cursor, recentMessagesSQLPage)
			if err != nil {
				return nil, err
			}
			for _, e := range rows {
				if e.ID != "" {
					if _, dup := seen[e.ID]; dup {
						continue
					}
					seen[e.ID] = struct{}{}
				}
				if !isConversationEntryForMemory(e) {
					continue
				}
				olderRev = append(olderRev, e)
			}
			if len(olderRev) > 0 {
				candidates = prependReversed(olderRev, snap.memEntries)
				turns = groupConversationTurns(candidates, snap.byEntry, snap.byTrigger)
			}
			if fetched < recentMessagesSQLPage || nextCursor >= cursor {
				break
			}
			cursor = nextCursor
			if !needsHistoryBackfill(candidates, turns, maxTurns) {
				break
			}
		}
	}

	ordered := selectAndOrderTurns(turns, maxTurns)

	// Resolve any explicit same-thread Re.Entry on a kept Collie reply that
	// rolled older than the loaded window via an O(log N) primary-key lookup.
	if snap.db != nil {
		for i := range ordered {
			t := &ordered[i]
			if t.Collie == nil || t.refUserID == "" || len(t.Users) > 0 {
				continue
			}
			if _, alreadySeen := seen[t.refUserID]; alreadySeen {
				continue
			}
			e, err := lookupEntryByID(snap.db, t.refUserID)
			if err != nil {
				return nil, err
			}
			if canPairUserWithCollie(e, t.Collie) {
				t.Users = []*Entry{e}
			}
		}
	}
	return ordered, nil
}

// writeMessages records recent Human + Collie conversation turns and appends a
// compact deduplicated list of active topics from the last 24 hours.
func (sp *Super) writeMessages() {
	if sp == nil {
		return
	}
	sp.msgWriteMu.Lock()
	defer sp.msgWriteMu.Unlock()
	sp.mu.Lock()
	if sp.st == nil {
		sp.mu.Unlock()
		return
	}
	snap := sp.snapshotForMessagesLocked()
	sp.mu.Unlock()

	msgPath := filepath.Join(snap.memDir, "messages.md")
	turns, err := collectConversationTurns(snap, recentMessages)
	if err != nil {
		log.Printf("messages.md history fallback: %v", err)
		if _, statErr := os.Stat(msgPath); statErr == nil {
			return // preserve the last known good snapshot on disk
		}
		turns = selectAndOrderTurns(groupConversationTurns(snap.memEntries, snap.byEntry, snap.byTrigger), recentMessages)
	}
	body := renderMessagesMarkdown(turns, true, snap.active, recentMessagesMaxBytes)
	if err := os.WriteFile(msgPath, []byte(body), 0o600); err != nil {
		log.Printf("write messages.md: %v", err)
	}
}
