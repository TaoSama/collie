package collie

import (
	"database/sql"
	"encoding/json"
	"log"
	"strings"
	"time"
)

// selectTerminalTriggerBatch returns the next batch of terminal trigger ids
// older than cutoff. The status predicate is repeated on DELETE so a row that
// changed state between select and delete is never removed.
func selectTerminalTriggerBatch(tx *sql.Tx, cutoffUnix int64, batchSize int) ([]string, error) {
	rows, err := tx.Query(
		`SELECT id FROM triggers
		 WHERE status IN ('delivered', 'ignored') AND at < ?
		 ORDER BY at ASC LIMIT ?`,
		cutoffUnix, batchSize,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	batch := make([]string, 0, batchSize)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		batch = append(batch, id)
	}
	return batch, rows.Err()
}

func deleteTerminalTriggerBatch(tx *sql.Tx, ids []string) error {
	stmt, err := tx.Prepare(`DELETE FROM triggers WHERE id = ? AND status IN ('delivered', 'ignored')`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, id := range ids {
		if _, err := stmt.Exec(id); err != nil {
			return err
		}
	}
	return nil
}

// timerLastActivity returns the most recent fire or scheduled run evidence.
func timerLastActivity(t *Timer) time.Time {
	if t == nil {
		return time.Time{}
	}
	var latest time.Time
	if t.LastRun != nil && t.LastRun.After(latest) {
		latest = *t.LastRun
	}
	if !t.NextRun.IsZero() && t.NextRun.After(latest) {
		latest = t.NextRun
	}
	return latest
}

// isStaleDisabledTimer reports whether a timer is a completed one-shot
// ("in"/"at") timer that is disabled, has actually fired, and has had no
// activity since cutoff. Enabled timers, user-paused recurring timers
// (daily/weekdays/weekly/every/cron), unfired timers and timers without
// timestamp evidence are always preserved.
func isStaleDisabledTimer(t *Timer, cutoff time.Time) bool {
	if t == nil || t.Enabled {
		return false
	}
	if !isOneShotTimerSpec(strings.ToLower(strings.TrimSpace(t.Spec))) {
		return false
	}
	if t.LastRun == nil {
		return false
	}
	ref := timerLastActivity(t)
	if ref.IsZero() {
		return false
	}
	return ref.Before(cutoff)
}

// pruneMaintenanceData runs every pruning batch under sp.mu so that state
// saves (flush) and timer edits cannot interleave with the DELETEs. Each
// committed batch is reconciled into the in-memory working set inside the
// same critical section, which makes pruned-row resurrection impossible and
// guarantees that a crash after commit leaves memory and SQLite already
// agreeing. Timers are revalidated against their current in-memory object
// right before deletion, so a re-enabled or rescheduled timer survives even
// if it matched the earlier disk scan.
//
// Callers must not hold sp.mu. The maintenance mutexes are held by the
// caller; the lock order is dbMaintMu -> walCheckpointMu -> sp.mu.
func (sp *Super) pruneMaintenanceData(now time.Time, opts dbMaintenanceOpts) (delTrigs, delTimers []string, err error) {
	sp.mu.Lock()
	defer sp.mu.Unlock()

	triggerCutoff := now.Add(-opts.TriggerRetention).Unix()
	for {
		tx, beginErr := sp.db.Begin()
		if beginErr != nil {
			return delTrigs, delTimers, beginErr
		}
		ids, queryErr := selectTerminalTriggerBatch(tx, triggerCutoff, opts.BatchSize)
		if queryErr != nil {
			tx.Rollback()
			return delTrigs, delTimers, queryErr
		}
		if len(ids) == 0 {
			tx.Rollback()
			break
		}
		if delErr := deleteTerminalTriggerBatch(tx, ids); delErr != nil {
			tx.Rollback()
			return delTrigs, delTimers, delErr
		}
		if commitErr := tx.Commit(); commitErr != nil {
			return delTrigs, delTimers, commitErr
		}
		sp.dropTriggersLocked(ids)
		delTrigs = append(delTrigs, ids...)
		if len(ids) < opts.BatchSize {
			break
		}
	}

	timerCutoff := now.Add(-opts.DisabledTimerRetention)
	liveTimers := make(map[string]*Timer, len(sp.st.Timers))
	for _, tm := range sp.st.Timers {
		liveTimers[tm.ID] = tm
	}
	// Timers are user-authored rows, not an event firehose: read the full id
	// list once under the lock, then delete in bounded batches.
	allTimerRows, listErr := sp.db.Query(`SELECT id, data FROM timers ORDER BY id`)
	if listErr != nil {
		return delTrigs, delTimers, listErr
	}
	type candidate struct {
		id string
		tm Timer
	}
	var pending []candidate
	for allTimerRows.Next() {
		var id, raw string
		if scanErr := allTimerRows.Scan(&id, &raw); scanErr != nil {
			allTimerRows.Close()
			return delTrigs, delTimers, scanErr
		}
		var tm Timer
		if err := json.Unmarshal([]byte(raw), &tm); err != nil {
			log.Printf("db maintenance: skip corrupt timer row id=%q: %v", id, err)
			continue
		}
		pending = append(pending, candidate{id: id, tm: tm})
	}
	if rowsErr := allTimerRows.Err(); rowsErr != nil {
		allTimerRows.Close()
		return delTrigs, delTimers, rowsErr
	}
	allTimerRows.Close()

	for start := 0; start < len(pending); start += opts.BatchSize {
		end := min(start+opts.BatchSize, len(pending))
		batch := pending[start:end]
		staleIDs := make([]string, 0, len(batch))
		for _, c := range batch {
			// Revalidate against the authoritative live object: any edit since
			// the disk snapshot (re-enable, reschedule, deletion) is visible here.
			live, ok := liveTimers[c.id]
			if !ok {
				// No in-memory counterpart: the row cannot be correlated with an
				// authoritative object, so it is never pruned. Fail safe.
				continue
			}
			if !isStaleDisabledTimer(live, timerCutoff) {
				continue
			}
			staleIDs = append(staleIDs, c.id)
		}
		if len(staleIDs) == 0 {
			continue
		}
		tx, beginErr := sp.db.Begin()
		if beginErr != nil {
			return delTrigs, delTimers, beginErr
		}
		stmt, prepErr := tx.Prepare(`DELETE FROM timers WHERE id = ?`)
		if prepErr != nil {
			tx.Rollback()
			return delTrigs, delTimers, prepErr
		}
		for _, id := range staleIDs {
			if _, execErr := stmt.Exec(id); execErr != nil {
				stmt.Close()
				tx.Rollback()
				return delTrigs, delTimers, execErr
			}
		}
		stmt.Close()
		if commitErr := tx.Commit(); commitErr != nil {
			return delTrigs, delTimers, commitErr
		}
		sp.dropTimersLocked(staleIDs)
		delTimers = append(delTimers, staleIDs...)
	}
	return delTrigs, delTimers, nil
}

// dropTriggersLocked removes pruned terminal triggers from the in-memory
// working set. Caller must hold sp.mu.
func (sp *Super) dropTriggersLocked(ids []string) {
	if len(ids) == 0 || sp.st == nil {
		return
	}
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	kept := sp.st.Triggers[:0]
	for _, t := range sp.st.Triggers {
		if t != nil && set[t.ID] && (t.Status == "delivered" || t.Status == "ignored") {
			continue
		}
		kept = append(kept, t)
	}
	sp.st.Triggers = kept
}

// dropTimersLocked removes pruned timers from the in-memory working set.
// Caller must hold sp.mu.
func (sp *Super) dropTimersLocked(ids []string) {
	if len(ids) == 0 || sp.st == nil {
		return
	}
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	kept := sp.st.Timers[:0]
	for _, tm := range sp.st.Timers {
		if tm != nil && set[tm.ID] && !tm.Enabled {
			continue
		}
		kept = append(kept, tm)
	}
	sp.st.Timers = kept
}

func optimizeSearchFTS(db *sql.DB) (bool, error) {
	if db == nil {
		return false, nil
	}
	var exists int
	if err := db.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='search_fts'`,
	).Scan(&exists); err != nil {
		return false, err
	}
	if exists == 0 {
		return false, nil
	}
	if _, err := db.Exec(`INSERT INTO search_fts(search_fts) VALUES('optimize')`); err != nil {
		return false, err
	}
	return true, nil
}
