package collie

import (
	"database/sql"
	"strconv"
)

// kbSchema is created lazily, only when the experiment is switched on, so a
// closed install never grows KB tables. Append-only migrations are tracked in
// kv[kb_schema_version].
const kbSchema = `
CREATE TABLE IF NOT EXISTS kb_objects (
  object_id TEXT PRIMARY KEY,
  kind TEXT NOT NULL,
  path TEXT NOT NULL UNIQUE,
  title TEXT NOT NULL DEFAULT '',
  parent_id TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'active',
  revision INTEGER NOT NULL DEFAULT 1,
  hash TEXT NOT NULL DEFAULT '',
  pinned INTEGER NOT NULL DEFAULT 0,
  private INTEGER NOT NULL DEFAULT 0,
  sensitive INTEGER NOT NULL DEFAULT 0,
  last_seen_at INTEGER NOT NULL DEFAULT 0,
  last_confirmed_at INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL,
  deleted_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS kb_objects_kind ON kb_objects(kind, status, updated_at);
CREATE INDEX IF NOT EXISTS kb_objects_parent ON kb_objects(parent_id);

CREATE TABLE IF NOT EXISTS kb_receipts (
  source TEXT NOT NULL,
  ref TEXT NOT NULL,
  object_id TEXT NOT NULL,
  path TEXT NOT NULL,
  line_hash TEXT NOT NULL,
  body_hash TEXT NOT NULL,
  rule_set TEXT NOT NULL DEFAULT '',
  ts INTEGER NOT NULL,
  PRIMARY KEY(source, ref, line_hash)
);
CREATE INDEX IF NOT EXISTS kb_receipts_object ON kb_receipts(object_id, ts);

CREATE TABLE IF NOT EXISTS kb_provenance (
  object_id TEXT NOT NULL,
  source TEXT NOT NULL,
  ref TEXT NOT NULL,
  locator TEXT NOT NULL DEFAULT '',
  first_seen_at INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,
  PRIMARY KEY(object_id, source, ref, locator)
);

CREATE TABLE IF NOT EXISTS kb_links (
  from_id TEXT NOT NULL,
  to_id TEXT NOT NULL,
  relation TEXT NOT NULL,
  state TEXT NOT NULL DEFAULT 'active',
  holder TEXT NOT NULL DEFAULT 'pipeline',
  evidence TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL,
  PRIMARY KEY(from_id, to_id, relation)
);

CREATE TABLE IF NOT EXISTS kb_merges (
  merge_id TEXT PRIMARY KEY,
  kind TEXT NOT NULL,
  primary_id TEXT NOT NULL,
  manifest_path TEXT NOT NULL,
  split INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  undone_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS kb_outbox (
  event_id TEXT PRIMARY KEY,
  source TEXT NOT NULL,
  ref TEXT NOT NULL,
  payload_json TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending',
  attempt INTEGER NOT NULL DEFAULT 0,
  next_at INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS kb_outbox_status ON kb_outbox(status, next_at);

CREATE TABLE IF NOT EXISTS kb_jobs (
  job_id TEXT PRIMARY KEY,
  lane TEXT NOT NULL,
  object_id TEXT NOT NULL,
  dedupe_key TEXT NOT NULL UNIQUE,
  status TEXT NOT NULL DEFAULT 'pending',
  attempt INTEGER NOT NULL DEFAULT 0,
  next_run_at INTEGER NOT NULL DEFAULT 0,
  lease_until INTEGER NOT NULL DEFAULT 0,
  input_hash TEXT NOT NULL DEFAULT '',
  last_error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS kb_jobs_due ON kb_jobs(status, next_run_at);
`

const kbSchemaVersion = 1

// ensureKBSchema creates the KB tables once and records the schema revision.
// It is safe to call repeatedly; the single-connection database serializes it.
func ensureKBSchema(db *sql.DB) error {
	if _, err := db.Exec(kbSchema); err != nil {
		return err
	}
	_, err := db.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`,
		kbSchemaKey, strconv.Itoa(kbSchemaVersion))
	return err
}

// kbTablesCreated reports whether the lazy schema has ever been initialized,
// which lets tests prove a closed install has no KB tables.
func kbTablesCreated(db *sql.DB) (bool, error) {
	var name string
	err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='kb_objects'`).Scan(&name)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}
