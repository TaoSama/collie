package collie

import (
	"database/sql"
	"errors"
	"time"
)

// forgetSource removes everything the knowledge-base derived from one source.
// It never touches the original inbox, tasks or workbench, and it bumps the
// search delete generation so a stale snapshot cannot resurrect the rows.
func (sp *Super) forgetSource(source string) (map[string]int, error) {
	if !sp.kbOn() {
		return nil, errKBOff
	}
	db := sp.db
	report := map[string]int{}

	// Objects whose only provenance is this source lose every supporting fact.
	rows, err := db.Query(`SELECT DISTINCT object_id FROM kb_provenance WHERE source=?
		AND object_id NOT IN (SELECT object_id FROM kb_provenance WHERE source<>?)`, source, source)
	if err != nil {
		return nil, err
	}
	var orphans []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		orphans = append(orphans, id)
	}
	rows.Close()

	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Internal and public doc ids both end in ":" + object id after the kind
	// segment, so a suffix match covers every index row for the object.
	for _, id := range orphans {
		if _, err := tx.Exec(`DELETE FROM search_fts WHERE rowid IN (SELECT id FROM search_docs WHERE doc_id LIKE ?)`,
			"%:"+id); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`DELETE FROM search_docs WHERE doc_id LIKE ?`, "%:"+id); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`DELETE FROM kb_objects WHERE object_id=?`, id); err != nil {
			return nil, err
		}
		report["objects"]++
	}
	if _, err := tx.Exec(`DELETE FROM kb_receipts WHERE source=?`, source); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM kb_provenance WHERE source=?`, source); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM kb_outbox WHERE source=?`, source); err != nil {
		return nil, err
	}
	if _, err := bumpSearchDeleteGenTx(tx); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	// File cleanup happens outside the DB transaction.
	for _, id := range orphans {
		store := &kbObjectStore{db: db}
		if obj, err := store.get(id); err == nil {
			_ = sp.kb.store.remove(obj.Path)
		}
	}
	op := map[string]any{"at": time.Now().Unix(), "action": "forget_source", "source": source, "report": report}
	_ = sp.kb.store.writeJSON(".ops/forget-"+kbSafeID(source)+"-"+randomToken()[:8]+".json", op)
	return report, nil
}

// mergeObjects folds the merged object into the primary, recording a manifest
// so the move can later be reversed. A merged object is trashed, not deleted.
func (sp *Super) mergeObjects(primaryID, mergedID, kind string) (string, error) {
	if !sp.kbOn() {
		return "", errKBOff
	}
	if primaryID == mergedID {
		return "", errors.New("cannot merge an object into itself")
	}
	db := sp.db
	store := &kbObjectStore{db: db}
	primary, err := store.get(primaryID)
	if err != nil {
		return "", err
	}
	merged, err := store.get(mergedID)
	if err != nil {
		return "", err
	}
	mergeID := "merge-" + randomToken()[:12]
	manifest := map[string]any{
		"merge_id": mergeID, "kind": kind, "primary": primaryID, "merged": mergedID,
		"merged_path": merged.Path, "at": time.Now().Unix(),
	}
	manifestPath := "merges/" + mergeID + ".json"
	if err := sp.kb.store.writeJSON(manifestPath, manifest); err != nil {
		return "", err
	}
	tx, err := db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE kb_receipts SET object_id=? WHERE object_id=?`, primaryID, mergedID); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`UPDATE kb_provenance SET object_id=? WHERE object_id=?`, primaryID, mergedID); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`UPDATE kb_links SET from_id=? WHERE from_id=?`, primaryID, mergedID); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`UPDATE kb_links SET to_id=? WHERE to_id=?`, primaryID, mergedID); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`INSERT INTO kb_merges(merge_id,kind,primary_id,manifest_path,created_at) VALUES(?,?,?,?,?)`,
		mergeID, kind, primaryID, manifestPath, time.Now().Unix()); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`UPDATE kb_objects SET status=?, parent_id=?, updated_at=? WHERE object_id=?`,
		kbObjectTrashed, primaryID, time.Now().Unix(), mergedID); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	_ = primary
	return mergeID, nil
}

// unmerge marks a recorded merge as split; callers restore the merged object
// separately so the operation stays explicit and recoverable.
func (sp *Super) unmerge(mergeID string) error {
	res, err := sp.db.Exec(`UPDATE kb_merges SET split=1, undone_at=? WHERE merge_id=? AND split=0`,
		time.Now().Unix(), mergeID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
