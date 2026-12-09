package collie

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// kbObject is one archive row. Raw-material kinds are forced private on every
// write; derived kinds may opt into the sanitized public index.
type kbObject struct {
	ID             string `json:"object_id"`
	Kind           string `json:"kind"`
	Path           string `json:"path"`
	Title          string `json:"title"`
	ParentID       string `json:"parent_id,omitempty"`
	Status         string `json:"status"`
	Revision       int    `json:"revision"`
	Hash           string `json:"hash,omitempty"`
	Pinned         bool   `json:"pinned,omitempty"`
	Private        bool   `json:"private,omitempty"`
	Sensitive      bool   `json:"sensitive,omitempty"`
	LastSeenAt     int64  `json:"last_seen_at"`
	LastConfirmedAt int64 `json:"last_confirmed_at,omitempty"`
	UpdatedAt      int64  `json:"updated_at"`
	DeletedAt      int64  `json:"deleted_at,omitempty"`
}

func (o kbObject) forcedPrivate() bool {
	return o.Private || kbRawKinds[o.Kind] || o.Sensitive
}

// kbObjectStore wraps the short SQL transactions for archive rows. The single
// connection means callers must not hold these across file/network work.
type kbObjectStore struct {
	db *sql.DB
}

func (store *kbObjectStore) upsert(o *kbObject) error {
	if o.ID == "" || o.Kind == "" || o.Path == "" {
		return errors.New("kb object requires id, kind and path")
	}
	if o.Status == "" {
		o.Status = kbObjectActive
	}
	if o.Revision == 0 {
		o.Revision = 1
	}
	o.Private = o.forcedPrivate()
	now := time.Now().Unix()
	if o.UpdatedAt == 0 {
		o.UpdatedAt = now
	}
	if o.LastSeenAt == 0 {
		o.LastSeenAt = now
	}
	tx, err := store.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`INSERT INTO kb_objects(object_id,kind,path,title,parent_id,status,revision,hash,pinned,private,sensitive,last_seen_at,last_confirmed_at,updated_at,deleted_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(object_id) DO UPDATE SET kind=excluded.kind,path=excluded.path,title=excluded.title,parent_id=excluded.parent_id,
			status=excluded.status,revision=excluded.revision,hash=excluded.hash,pinned=excluded.pinned,private=excluded.private,sensitive=excluded.sensitive,
			last_seen_at=excluded.last_seen_at,last_confirmed_at=excluded.last_confirmed_at,updated_at=excluded.updated_at,deleted_at=excluded.deleted_at`,
		o.ID, o.Kind, o.Path, o.Title, o.ParentID, o.Status, o.Revision, o.Hash,
		boolInt(o.Pinned), boolInt(o.Private), boolInt(o.Sensitive), o.LastSeenAt, o.LastConfirmedAt, o.UpdatedAt, o.DeletedAt)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (store *kbObjectStore) get(id string) (*kbObject, error) {
	row := store.db.QueryRow(`SELECT object_id,kind,path,title,parent_id,status,revision,hash,pinned,private,sensitive,last_seen_at,last_confirmed_at,updated_at,deleted_at
		FROM kb_objects WHERE object_id=?`, id)
	return scanKBObject(row)
}

// list returns active objects of the given kinds (empty kind means all),
// newest updated first, bounded by limit.
func (store *kbObjectStore) list(kinds []string, limit int) ([]kbObject, error) {
	if limit <= 0 || limit > 200 {
		limit = kbSearchDefaultLimit
	}
	q := `SELECT object_id,kind,path,title,parent_id,status,revision,hash,pinned,private,sensitive,last_seen_at,last_confirmed_at,updated_at,deleted_at
		FROM kb_objects WHERE status=?`
	args := []any{kbObjectActive}
	if len(kinds) > 0 {
		q += ` AND kind IN (` + placeholders(len(kinds)) + `)`
		for _, k := range kinds {
			args = append(args, k)
		}
	}
	q += ` ORDER BY updated_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := store.db.Query(q, args...)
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

func (store *kbObjectStore) softDelete(id string, at int64) error {
	res, err := store.db.Exec(`UPDATE kb_objects SET status=?, deleted_at=?, updated_at=? WHERE object_id=? AND status<>?`,
		kbObjectTrashed, at, at, id, kbObjectTrashed)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

type kbRowScanner interface {
	Scan(dest ...any) error
}

func scanKBObject(row kbRowScanner) (*kbObject, error) {
	var o kbObject
	var pinned, private, sensitive int
	if err := row.Scan(&o.ID, &o.Kind, &o.Path, &o.Title, &o.ParentID, &o.Status, &o.Revision, &o.Hash,
		&pinned, &private, &sensitive, &o.LastSeenAt, &o.LastConfirmedAt, &o.UpdatedAt, &o.DeletedAt); err != nil {
		return nil, err
	}
	o.Pinned, o.Private, o.Sensitive = pinned != 0, private != 0, sensitive != 0
	return &o, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// addReceipt records that one source line was archived, making replay
// idempotent. The (source, ref, line_hash) primary key rejects duplicates.
func (store *kbObjectStore) addReceipt(r kbReceipt) (bool, error) {
	res, err := store.db.Exec(`INSERT OR IGNORE INTO kb_receipts(source,ref,object_id,path,line_hash,body_hash,rule_set,ts)
		VALUES(?,?,?,?,?,?,?,?)`, r.Source, r.Ref, r.ObjectID, r.Path, r.LineHash, r.BodyHash, r.RuleSet, r.TS)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (store *kbObjectStore) hasReceipt(source, ref, lineHash string) (bool, error) {
	var x int
	err := store.db.QueryRow(`SELECT 1 FROM kb_receipts WHERE source=? AND ref=? AND line_hash=?`, source, ref, lineHash).Scan(&x)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

// kbReceipt is the idempotency record for one archived line.
type kbReceipt struct {
	Source   string
	Ref      string
	ObjectID string
	Path     string
	LineHash string
	BodyHash string
	RuleSet  string
	TS       int64
}

// addProvenance upserts the back-link proving where an object came from.
func (store *kbObjectStore) addProvenance(objectID, source, ref, locator string, at int64) error {
	_, err := store.db.Exec(`INSERT INTO kb_provenance(object_id,source,ref,locator,first_seen_at,last_seen_at)
		VALUES(?,?,?,?,?,?) ON CONFLICT(object_id,source,ref,locator) DO UPDATE SET last_seen_at=excluded.last_seen_at`,
		objectID, source, ref, locator, at, at)
	return err
}

func (store *kbObjectStore) provenance(objectID string) ([]map[string]string, error) {
	rows, err := store.db.Query(`SELECT source,ref,locator FROM kb_provenance WHERE object_id=? ORDER BY first_seen_at`, objectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]string
	for rows.Next() {
		var source, ref, locator string
		if err := rows.Scan(&source, &ref, &locator); err != nil {
			return nil, err
		}
		out = append(out, map[string]string{"source": source, "ref": ref, "locator": locator})
	}
	return out, rows.Err()
}
