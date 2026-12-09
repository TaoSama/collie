package collie

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const (
	restrictedWorkerRoot = "ext-sandbox"
	restrictedWorkerPath = "/api/restricted-worker/dir"
)

type restrictedWorkerDirRequest struct {
	Key string `json:"key"`
}

type restrictedWorkerDirResult struct {
	Dir string `json:"dir"`
}

func restrictedWorkerKey(conv string) string { return sha256Hex([]byte(conv)) }

func matchesRestrictedWorkerDir(dir, key string) bool {
	return filepath.IsAbs(dir) && filepath.Base(dir) == key && filepath.Base(filepath.Dir(dir)) == restrictedWorkerRoot
}

func (w *Worker) hasRestrictedLaunch() bool {
	return w.Restricted && w.RestrictedLaunch && matchesRestrictedWorkerDir(w.Cwd, restrictedWorkerKey(w.Conv))
}

// The account's ordinary CLI defaults can bypass approvals, even without an alias.
func restrictedWorkerArgs(kind string) []string {
	switch kind {
	case "codex":
		return []string{"--sandbox", "workspace-write", "--ask-for-approval", "on-request"}
	case "claude":
		return []string{"--permission-mode", "default", "--settings", `{"permissions":{"defaultMode":"default","disableBypassPermissionsMode":"disable"}}`}
	case "agy":
		return []string{"--sandbox", "--dangerously-skip-permissions=false"}
	}
	return nil
}

func (s *Server) restrictedWorkerDir(m *Machine, conv string) (string, error) {
	if conv == "" {
		return "", fmt.Errorf("restricted worker has no conversation")
	}
	key := restrictedWorkerKey(conv)
	if m.Local {
		return makeRestrictedWorkerDir(key)
	}
	client, err := s.herdr.Client(m.ID)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var out restrictedWorkerDirResult
	if err := nodeJSON(ctx, client, http.MethodPost, restrictedWorkerPath, restrictedWorkerDirRequest{Key: key}, &out); err != nil {
		return "", err
	}
	if !matchesRestrictedWorkerDir(out.Dir, key) {
		return "", fmt.Errorf("unexpected restricted worker directory on %s", m.Name)
	}
	return out.Dir, nil
}

// The node creates the workspace beneath its own Collie data directory.
func makeRestrictedWorkerDir(key string) (string, error) {
	data, err := filepath.Abs(collieDir())
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(data)
	if err != nil {
		return "", err
	}
	defer root.Close()
	dir := filepath.Join(restrictedWorkerRoot, key)
	for _, path := range []string{restrictedWorkerRoot, dir} {
		if err := root.MkdirAll(path, 0o700); err != nil {
			return "", err
		}
		info, err := root.Lstat(path)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("restricted worker directory is not a directory: %s", path)
		}
	}
	sandboxDir := filepath.Join(data, dir)
	if err := mountRestrictedKnowledge(sandboxDir); err != nil {
		return "", err
	}
	return sandboxDir, nil
}

func (s *Server) nodeRestrictedWorkerDir(w http.ResponseWriter, r *http.Request) {
	var req restrictedWorkerDirRequest
	if !decode(w, r, &req) {
		return
	}
	if key, err := hex.DecodeString(req.Key); err != nil || len(key) != 32 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid restricted workspace key"})
		return
	}
	dir, err := makeRestrictedWorkerDir(req.Key)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, restrictedWorkerDirResult{Dir: dir})
}
