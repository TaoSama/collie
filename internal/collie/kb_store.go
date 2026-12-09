package collie

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// kbStore owns the authoritative file tree under COLLIE_HOME/kb. This tree is
// never placed under router/: that directory is mirrored whole to every node,
// which would leak raw material and bloat sync traffic. Directories are 0700
// and files 0600; every write is a temp file plus an atomic rename.
type kbStore struct {
	root string
}

func newKBStore(home string) *kbStore {
	return &kbStore{root: filepath.Join(home, "kb")}
}

// kbManifest is the small header written once at the tree root.
type kbManifest struct {
	SchemaVersion int    `json:"schema_version"`
	Revision      uint64 `json:"revision"`
	Zone          string `json:"zone"`
}

func (s *kbStore) mkdir(rel string) (string, error) {
	dir := s.path(rel)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// path resolves a relative KB path and rejects traversal outside the root.
func (s *kbStore) path(rel string) string {
	clean := filepath.Clean(string(filepath.Separator) + rel)
	return filepath.Join(s.root, clean)
}

// kbSafeID reduces an arbitrary identifier to a stable, filesystem-safe token.
// Callers that already hold a random ID may pass it through unchanged. When
// the input contains no safe character at all (e.g. a fully non-ASCII name),
// a domain-separated content hash keeps the mapping stable instead of drawing
// a fresh random value on every call.
func kbSafeID(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ', r == '/', r == ':', r == '.':
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-_")
	if out == "" {
		return "h" + kbHash("kb-safe-id", raw)[:16]
	}
	if len(out) > 80 {
		out = out[:80]
	}
	return out
}

// tmpPath gives each write a process-unique temp name so concurrent writers
// of the same destination can never overwrite each other's temp file.
func (s *kbStore) tmpPath(full string) string {
	return full + ".tmp-" + randomToken()[:12]
}

// writeText atomically replaces a UTF-8 file with 0600 permissions.
func (s *kbStore) writeText(rel, content string) error {
	full := s.path(rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		return err
	}
	tmp := s.tmpPath(full)
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, full)
}

func (s *kbStore) writeJSON(rel string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return s.writeText(rel, string(b)+"\n")
}

func (s *kbStore) readJSON(rel string, v any) error {
	b, err := os.ReadFile(s.path(rel))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func (s *kbStore) exists(rel string) bool {
	_, err := os.Stat(s.path(rel))
	return err == nil
}

// appendText adds a line to an existing file (or creates it) atomically.
// Only a missing file is treated as empty; every other read error surfaces.
func (s *kbStore) appendText(rel, line string) error {
	full := s.path(rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		return err
	}
	var existing []byte
	if b, err := os.ReadFile(full); err == nil {
		existing = b
	} else if !os.IsNotExist(err) {
		return err
	}
	tmp := s.tmpPath(full)
	if err := os.WriteFile(tmp, append(existing, []byte(line)...), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, full)
}

func (s *kbStore) remove(rel string) error {
	return os.RemoveAll(s.path(rel))
}

// ensureRoot creates the directory skeleton, manifest and README. It is only
// ever called while the experiment is switching on.
func (s *kbStore) ensureRoot(zone string, revision uint64) error {
	for _, dir := range []string{
		".", "chats", "projects", "topics", "people", "docs",
		"attachments", "history", "merges", ".ops", ".trash",
	} {
		if _, err := s.mkdir(dir); err != nil {
			return err
		}
	}
	readme, err := RenderKBReadme()
	if err != nil {
		return err
	}
	if err := s.writeText("README.md", readme); err != nil {
		return err
	}
	if !s.exists("manifest.json") {
		if err := s.writeJSON("manifest.json", kbManifest{SchemaVersion: kbSchemaVersion, Revision: revision, Zone: zone}); err != nil {
			return err
		}
	}
	return nil
}

// handlesKey loads the local HMAC key, generating it once with crypto/rand.
// The key never leaves this file and must never be logged or embedded in a
// prompt, search document or router projection.
func (s *kbStore) handlesKey() ([]byte, error) {
	const rel = ".handles-key"
	if b, err := os.ReadFile(s.path(rel)); err == nil {
		key, err := hex.DecodeString(strings.TrimSpace(string(b)))
		if err != nil || len(key) != 32 {
			return nil, fmt.Errorf("knowledge-base handle key is malformed")
		}
		return key, nil
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := s.writeText(rel, hex.EncodeToString(key)); err != nil {
		return nil, err
	}
	return key, nil
}
