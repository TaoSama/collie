package collie

import (
	"database/sql"
	"errors"
	"time"
)

// kbMergeManifest is the durable record of every association moved during a
// merge plus the merged object's pre-merge lifecycle state, so unmerge can
// reverse the operation exactly instead of guessing active/empty-parent.
type kbMergeManifest struct {
	MergeID    string            `json:"merge_id"`
	Kind       string            `json:"kind"`
	Primary    string            `json:"primary"`
	Merged     string            `json:"merged"`
	MergedPath string            `json:"merged_path"`
	At         int64             `json:"at"`
	Receipts   []kbReceiptKey    `json:"receipts"`
	Provenance []kbProvenanceKey `json:"provenance"`
	Links      []kbLinkKey       `json:"links"`
	// Exact pre-merge object fields for a precise inverse.
	OriginalStatus    string `json:"original_status"`
	OriginalParentID  string `json:"original_parent_id"`
	OriginalDeletedAt int64  `json:"original_deleted_at"`
}

type kbReceiptKey struct {
	Source   string `json:"source"`
	Ref      string `json:"ref"`
	LineHash string `json:"line_hash"`
}

type kbProvenanceKey struct {
	Source  string `json:"source"`
	Ref     string `json:"ref"`
	Locator string `json:"locator"`
}

type kbLinkKey struct {
	FromID   string `json:"from_id"`
	ToID     string `json:"to_id"`
	Relation string `json:"relation"`
}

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

	// Collect the objects (and all their product paths) before the rows are
	// deleted: reading them after the transaction would always miss.
	var orphanObjs []*kbObject
	for _, id := range orphans {
		obj, err := (&kbObjectStore{db: db}).get(id)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		orphanObjs = append(orphanObjs, obj)
	}

	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Internal and public aggregate doc ids end in ":" + object id, while
	// per-message docs are "<prefix>:<id>:m:<hash>". Both patterns must go;
	// wildcards inside the id itself are escaped.
	for _, id := range orphans {
		if _, err := tx.Exec(`DELETE FROM search_fts WHERE rowid IN (SELECT id FROM search_docs WHERE doc_id LIKE ? ESCAPE '\' OR doc_id LIKE ? ESCAPE '\')`,
			kbSuffixPattern(id), kbMessagePattern(id)); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`DELETE FROM search_docs WHERE doc_id LIKE ? ESCAPE '\' OR doc_id LIKE ? ESCAPE '\'`,
			kbSuffixPattern(id), kbMessagePattern(id)); err != nil {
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

	// File cleanup outside the DB transaction. This covers the raw material
	// and every derived artifact (summaries, notes); the paths live strictly
	// under the KB root, so inbox/task/workbench files are unreachable here.
	var fileErrs []string
	for _, obj := range orphanObjs {
		n, err := sp.kb.store.removeObjectProducts(obj)
		if err != nil {
			fileErrs = append(fileErrs, obj.ID+": "+err.Error())
			continue
		}
		report["files"] += n
	}
	op := map[string]any{
		"at": time.Now().Unix(), "action": "forget_source", "source": source,
		"report": report, "file_errors": fileErrs,
	}
	_ = sp.kb.store.writeJSON(".ops/forget-"+kbSafeID(source)+"-"+randomToken()[:8]+".json", op)
	if len(fileErrs) > 0 {
		return report, errors.New("部分 KB 文件删除失败: " + joinStrings(fileErrs, "; "))
	}
	return report, nil
}

func joinStrings(in []string, sep string) string {
	out := ""
	for i, s := range in {
		if i > 0 {
			out += sep
		}
		out += s
	}
	return out
}

// mergeObjects folds the merged object into the primary, recording a manifest
// so the move can later be reversed exactly. A merged object is trashed, not
// deleted.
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

	// Snapshot every row that is about to move so unmerge can restore it by
	// primary key instead of guessing which primary-owned rows originated here.
	manifest := kbMergeManifest{
		MergeID: mergeID, Kind: kind, Primary: primaryID, Merged: mergedID,
		MergedPath: merged.Path, At: time.Now().Unix(),
		OriginalStatus:    merged.Status,
		OriginalParentID:  merged.ParentID,
		OriginalDeletedAt: merged.DeletedAt,
	}
	receiptRows, err := db.Query(`SELECT source,ref,line_hash FROM kb_receipts WHERE object_id=?`, mergedID)
	if err != nil {
		return "", err
	}
	for receiptRows.Next() {
		var k kbReceiptKey
		if err := receiptRows.Scan(&k.Source, &k.Ref, &k.LineHash); err != nil {
			receiptRows.Close()
			return "", err
		}
		manifest.Receipts = append(manifest.Receipts, k)
	}
	receiptRows.Close()
	provRows, err := db.Query(`SELECT source,ref,locator FROM kb_provenance WHERE object_id=?`, mergedID)
	if err != nil {
		return "", err
	}
	for provRows.Next() {
		var k kbProvenanceKey
		if err := provRows.Scan(&k.Source, &k.Ref, &k.Locator); err != nil {
			provRows.Close()
			return "", err
		}
		manifest.Provenance = append(manifest.Provenance, k)
	}
	provRows.Close()
	linkRows, err := db.Query(`SELECT from_id,to_id,relation FROM kb_links WHERE from_id=? OR to_id=?`, mergedID, mergedID)
	if err != nil {
		return "", err
	}
	for linkRows.Next() {
		var k kbLinkKey
		if err := linkRows.Scan(&k.FromID, &k.ToID, &k.Relation); err != nil {
			linkRows.Close()
			return "", err
		}
		manifest.Links = append(manifest.Links, k)
	}
	linkRows.Close()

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
	// A self-referential link only moves once: applying both updates would
	// collapse it into a primary-to-primary row that can no longer be reversed.
	if _, err := tx.Exec(`UPDATE kb_links SET from_id=? WHERE from_id=? AND to_id<>?`, primaryID, mergedID, mergedID); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`UPDATE kb_links SET to_id=? WHERE to_id=? AND from_id<>?`, primaryID, mergedID, mergedID); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`UPDATE kb_links SET from_id=? WHERE from_id=? AND to_id=?`, primaryID, mergedID, mergedID); err != nil {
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

// unmerge reverses a recorded merge in one idempotent transaction: the
// association rows return to the merged object and the object itself is
// restored to active. Calling it twice is a no-op.
func (sp *Super) unmerge(mergeID string) error {
	db := sp.db
	var kind, primaryID, manifestPath string
	err := db.QueryRow(`SELECT kind,primary_id,manifest_path FROM kb_merges WHERE merge_id=?`, mergeID).
		Scan(&kind, &primaryID, &manifestPath)
	if err != nil {
		return err
	}
	var manifest kbMergeManifest
	if err := sp.kb.store.readJSON(manifestPath, &manifest); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE kb_merges SET split=1, undone_at=? WHERE merge_id=? AND split=0`,
		time.Now().Unix(), mergeID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Already reversed: make the idempotent call succeed without touching
		// anything, so a retried request cannot double-migrate the rows.
		return tx.Rollback()
	}
	for _, k := range manifest.Receipts {
		if _, err := tx.Exec(`UPDATE kb_receipts SET object_id=? WHERE source=? AND ref=? AND line_hash=?`,
			manifest.Merged, k.Source, k.Ref, k.LineHash); err != nil {
			return err
		}
	}
	for _, k := range manifest.Provenance {
		if _, err := tx.Exec(`UPDATE kb_provenance SET object_id=? WHERE source=? AND ref=? AND locator=?`,
			manifest.Merged, k.Source, k.Ref, k.Locator); err != nil {
			return err
		}
	}
	for _, k := range manifest.Links {
		if k.FromID == manifest.Merged && k.ToID == manifest.Merged {
			// Restore the self link directly: its merged form is primary→merged
			// and does not match the directional reverse updates below.
			if _, err := tx.Exec(`DELETE FROM kb_links WHERE from_id=? AND to_id=? AND relation=?`, primaryID, manifest.Merged, k.Relation); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT OR IGNORE INTO kb_links(from_id,to_id,relation,state,holder,evidence,updated_at)
				VALUES(?,?,?,?,?,?,?)`, k.FromID, k.ToID, k.Relation, kbLinkActive, kbWriterUser, "", time.Now().Unix()); err != nil {
				return err
			}
			continue
		}
		if k.FromID == manifest.Merged {
			if _, err := tx.Exec(`UPDATE kb_links SET from_id=? WHERE from_id=? AND to_id=? AND relation=?`,
				manifest.Merged, primaryID, k.ToID, k.Relation); err != nil {
				return err
			}
		}
		if k.ToID == manifest.Merged {
			if _, err := tx.Exec(`UPDATE kb_links SET to_id=? WHERE to_id=? AND from_id=? AND relation=?`,
				manifest.Merged, primaryID, k.FromID, k.Relation); err != nil {
				return err
			}
		}
	}
	// Restore the exact pre-merge lifecycle and tree placement.
	if _, err := tx.Exec(`UPDATE kb_objects SET status=?, parent_id=?, deleted_at=?, updated_at=? WHERE object_id=?`,
		manifest.OriginalStatus, manifest.OriginalParentID, manifest.OriginalDeletedAt, time.Now().Unix(), manifest.Merged); err != nil {
		return err
	}
	_ = kind
	return tx.Commit()
}
