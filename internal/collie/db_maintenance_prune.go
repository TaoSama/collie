package collie

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// pruneTerminalTriggersBatched deletes terminal ('delivered', 'ignored')
// triggers older than cutoff. Each batch is its own transaction so write
// locks stay brief and live hub traffic can interleave between batches.
// Queued/active/recent triggers are never touched.
func pruneTerminalTriggersBatched(db *sql.DB, cutoff time.Time, batchSize int) ([]string, error) {
	if db == nil {
		return nil, nil
	}
	if batchSize <= 0 {
		batchSize = dbMaintDeleteBatchSize
	}
	cutoffUnix := cutoff.Unix()
	var deleted []string
	for {
		tx, err := db.Begin()
		if err != nil {
			return deleted, err
		}
		rows, err := tx.Query(
			`SELECT id FROM triggers
			 WHERE status IN ('delivered', 'ignored') AND at < ?
			 ORDER BY at ASC LIMIT ?`,
			cutoffUnix, batchSize,
		)
		if err != nil {
			tx.Rollback()
			return deleted, err
		}
		batch := make([]string, 0, batchSize)
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				tx.Rollback()
				return deleted, err
			}
			batch = append(batch, id)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			tx.Rollback()
			return deleted, err
		}
		rows.Close()
		if len(batch) == 0 {
			tx.Rollback()
			break
		}
		stmt, err := tx.Prepare(`DELETE FROM triggers WHERE id = ? AND status IN ('delivered', 'ignored')`)
		if err != nil {
			tx.Rollback()
			return deleted, err
		}
		for _, id := range batch {
			if _, err := stmt.Exec(id); err != nil {
				stmt.Close()
				tx.Rollback()
				return deleted, err
			}
		}
		stmt.Close()
		if err := tx.Commit(); err != nil {
			return deleted, err
		}
		deleted = append(deleted, batch...)
		if len(batch) < batchSize {
			break
		}
	}
	return deleted, nil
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

// pruneStaleDisabledTimersBatched scans timer payloads and deletes disabled
// completed one-shot timers whose last activity predates cutoff.
func pruneStaleDisabledTimersBatched(db *sql.DB, cutoff time.Time, batchSize int) ([]string, error) {
	if db == nil {
		return nil, nil
	}
	if batchSize <= 0 {
		batchSize = dbMaintDeleteBatchSize
	}
	rows, err := db.Query(`SELECT id, data FROM timers`)
	if err != nil {
		return nil, err
	}
	var staleIDs []string
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			rows.Close()
			return nil, err
		}
		var tm Timer
		if err := json.Unmarshal([]byte(raw), &tm); err != nil {
			continue
		}
		if isStaleDisabledTimer(&tm, cutoff) {
			staleIDs = append(staleIDs, id)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(staleIDs) == 0 {
		return nil, nil
	}

	var deleted []string
	for start := 0; start < len(staleIDs); start += batchSize {
		end := min(start+batchSize, len(staleIDs))
		chunk := staleIDs[start:end]
		tx, err := db.Begin()
		if err != nil {
			return deleted, err
		}
		stmt, err := tx.Prepare(`DELETE FROM timers WHERE id = ?`)
		if err != nil {
			tx.Rollback()
			return deleted, err
		}
		for _, id := range chunk {
			if _, err := stmt.Exec(id); err != nil {
				stmt.Close()
				tx.Rollback()
				return deleted, err
			}
		}
		stmt.Close()
		if err := tx.Commit(); err != nil {
			return deleted, err
		}
		deleted = append(deleted, chunk...)
	}
	return deleted, nil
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

// reconcilePrunedState drops pruned rows from the in-memory working set so the
// next state save cannot resurrect rows that maintenance deleted in SQLite.
func (sp *Super) reconcilePrunedState(delTrigs, delTimers []string) {
	if sp == nil || (len(delTrigs) == 0 && len(delTimers) == 0) {
		return
	}
	trigSet := make(map[string]bool, len(delTrigs))
	for _, id := range delTrigs {
		trigSet[id] = true
	}
	timerSet := make(map[string]bool, len(delTimers))
	for _, id := range delTimers {
		timerSet[id] = true
	}

	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return
	}
	if len(trigSet) > 0 && len(sp.st.Triggers) > 0 {
		kept := sp.st.Triggers[:0]
		for _, t := range sp.st.Triggers {
			if t != nil && trigSet[t.ID] && (t.Status == "delivered" || t.Status == "ignored") {
				continue
			}
			kept = append(kept, t)
		}
		sp.st.Triggers = kept
	}
	if len(timerSet) > 0 && len(sp.st.Timers) > 0 {
		kept := sp.st.Timers[:0]
		for _, tm := range sp.st.Timers {
			if tm != nil && timerSet[tm.ID] && !tm.Enabled {
				continue
			}
			kept = append(kept, tm)
		}
		sp.st.Timers = kept
	}
}
