package collie

import (
	"database/sql"
	"errors"
	"time"
)

// kbCorrect holds the human-directed mutations: links, trash, the project
// tree, fading and the private flag. Every operation is short-transaction and
// leaves an auditable trail.
type kbCorrect struct {
	db *sql.DB
}

// excludeLink marks a relationship as excluded; reallow reverses it without
// deleting the audit row.
func (c *kbCorrect) excludeLink(fromID, toID, relation, holder, evidence string) error {
	return c.upsertLink(fromID, toID, relation, kbLinkExcluded, holder, evidence)
}

func (c *kbCorrect) reallowLink(fromID, toID, relation string) error {
	return c.upsertLink(fromID, toID, relation, kbLinkActive, kbWriterPipeline, "")
}

func (c *kbCorrect) upsertLink(fromID, toID, relation, state, holder, evidence string) error {
	if fromID == "" || toID == "" || relation == "" {
		return errors.New("link requires from, to and relation")
	}
	_, err := c.db.Exec(`INSERT INTO kb_links(from_id,to_id,relation,state,holder,evidence,updated_at)
		VALUES(?,?,?,?,?,?,?) ON CONFLICT(from_id,to_id,relation) DO UPDATE SET state=excluded.state,holder=excluded.holder,evidence=excluded.evidence,updated_at=excluded.updated_at`,
		fromID, toID, relation, state, holder, evidence, time.Now().Unix())
	return err
}

func (c *kbCorrect) links(fromID string, state string) ([]map[string]string, error) {
	q := `SELECT to_id,relation,state,holder FROM kb_links WHERE from_id=?`
	args := []any{fromID}
	if state != "" {
		q += ` AND state=?`
		args = append(args, state)
	}
	rows, err := c.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]string
	for rows.Next() {
		var toID, relation, st, holder string
		if err := rows.Scan(&toID, &relation, &st, &holder); err != nil {
			return nil, err
		}
		out = append(out, map[string]string{"to": toID, "relation": relation, "state": st, "holder": holder})
	}
	return out, rows.Err()
}

// setParent assigns the project tree parent while rejecting cycles.
func (c *kbCorrect) setParent(objectID, parentID string) error {
	if objectID == parentID {
		return errors.New("an object cannot be its own parent")
	}
	store := &kbObjectStore{db: c.db}
	if parentID != "" {
		// Walk the ancestor chain; reaching objectID proves a cycle.
		seen := map[string]bool{objectID: true}
		cursor := parentID
		for cursor != "" {
			if seen[cursor] {
				return errors.New("refusing to create a cycle in the project tree")
			}
			seen[cursor] = true
			obj, err := store.get(cursor)
			if err != nil {
				return errors.New("parent object does not exist")
			}
			cursor = obj.ParentID
		}
	}
	obj, err := store.get(objectID)
	if err != nil {
		return err
	}
	obj.ParentID = parentID
	obj.UpdatedAt = time.Now().Unix()
	return store.upsert(obj)
}

// tree returns the active objects as parent → children adjacency.
func (c *kbCorrect) tree() (map[string][]string, error) {
	rows, err := c.db.Query(`SELECT object_id,parent_id FROM kb_objects WHERE status=? AND parent_id<>''`, kbObjectActive)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var id, parent string
		if err := rows.Scan(&id, &parent); err != nil {
			return nil, err
		}
		out[parent] = append(out[parent], id)
	}
	return out, rows.Err()
}

// moveToTrash soft-deletes; restore reverses it.
func (c *kbCorrect) moveToTrash(objectID string) error {
	return (&kbObjectStore{db: c.db}).softDelete(objectID, time.Now().Unix())
}

func (c *kbCorrect) restore(objectID string) error {
	res, err := c.db.Exec(`UPDATE kb_objects SET status=?, deleted_at=0, updated_at=? WHERE object_id=?`,
		kbObjectActive, time.Now().Unix(), objectID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// trash lists soft-deleted objects.
func (c *kbCorrect) trash() ([]kbObject, error) {
	rows, err := c.db.Query(`SELECT object_id,kind,path,title,parent_id,status,revision,hash,pinned,private,sensitive,last_seen_at,last_confirmed_at,updated_at,deleted_at
		FROM kb_objects WHERE status=? ORDER BY deleted_at DESC LIMIT 100`, kbObjectTrashed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []kbObject
	for rows.Next() {
		o, err := scanKBObject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

// setPrivate controls the opt-in "only me" flag on derived objects. Raw
// material is always private and cannot be exposed here.
func (c *kbCorrect) setPrivate(objectID string, private bool) error {
	store := &kbObjectStore{db: c.db}
	obj, err := store.get(objectID)
	if err != nil {
		return err
	}
	if kbRawKinds[obj.Kind] && !private {
		return errors.New("raw material cannot be made public")
	}
	obj.Private = private
	obj.UpdatedAt = time.Now().Unix()
	return store.upsert(obj)
}

// runKBMaintenance performs the deterministic nightly upkeep inside the
// dream single-flight window. It only writes when the experiment is on.
func (sp *Super) runKBMaintenance() {
	if !sp.kbOn() {
		return
	}
	if _, err := (&kbCorrect{db: sp.db}).markFading(time.Now()); err != nil {
		// Maintenance is best-effort and retried the next night.
	}
}

// markFading flags active, unpinned objects not seen within the fade window.
func (c *kbCorrect) markFading(now time.Time) (int, error) {
	cutoff := now.AddDate(0, 0, -kbFadeDays).Unix()
	res, err := c.db.Exec(`UPDATE kb_objects SET status=?, updated_at=?
		WHERE status=? AND pinned=0 AND last_seen_at < ?`, kbObjectFading, now.Unix(), kbObjectActive, cutoff)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
