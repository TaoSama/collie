package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// Antigravity and Claude Code ask whether you trust a folder the first time
// they run in it, even with --dangerously-skip-permissions: folder trust is
// its own setting. When Collie starts an agy or claude agent with permissions
// bypassed (the human's choice in settings), it trusts the folder first, so a
// new worker doesn't sit on that dialog.

// agySettings is where agy keeps trustedWorkspaces.
func agySettings(home string) string {
	return filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
}

// claudeStateFile is where Claude Code stores per-project trust acceptance.
func claudeStateFile(home string) string {
	return filepath.Join(home, ".claude.json")
}

var trustFileMu sync.Mutex

func trustPaths(dir string) ([]string, error) {
	if dir == "" || !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("not an absolute folder: %q", dir)
	}
	want := []string{filepath.Clean(dir)}
	if r, err := filepath.EvalSymlinks(dir); err == nil && r != "" {
		r = filepath.Clean(r)
		if !slices.Contains(want, r) {
			want = append(want, r)
		}
	}
	return want, nil
}

func writeFileAtomic0600(file string, data []byte) error {
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".collie-trust-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, file); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// trustAgyFolder adds dir (and the path it resolves to) to agy's trusted
// workspaces on this computer, keeping every other setting as it is.
func trustAgyFolder(home, dir string) error {
	if home == "" {
		return fmt.Errorf("empty home directory")
	}
	want, err := trustPaths(dir)
	if err != nil {
		return err
	}
	// Multiple workers can be launched concurrently on this computer.
	trustFileMu.Lock()
	defer trustFileMu.Unlock()
	file := agySettings(home)
	cfg := map[string]json.RawMessage{}
	if b, err := os.ReadFile(file); err == nil {
		if err := json.Unmarshal(b, &cfg); err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var trusted []string
	if raw, ok := cfg["trustedWorkspaces"]; ok {
		if err := json.Unmarshal(raw, &trusted); err != nil {
			return fmt.Errorf("%s: trustedWorkspaces: %w", file, err)
		}
	}
	added := false
	for _, p := range want {
		if !slices.Contains(trusted, p) {
			trusted, added = append(trusted, p), true
		}
	}
	if !added {
		return nil
	}
	cfg["trustedWorkspaces"], _ = json.Marshal(trusted)
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic0600(file, append(out, '\n'))
}

// trustClaudeFolder merges "hasTrustDialogAccepted": true into ~/.claude.json
// for dir (and its symlink target when different), preserving every other
// top-level and per-project field intact and writing atomically with mode 0600.
func trustClaudeFolder(home, dir string) error {
	if home == "" {
		return fmt.Errorf("empty home directory")
	}
	want, err := trustPaths(dir)
	if err != nil {
		return err
	}
	trustFileMu.Lock()
	defer trustFileMu.Unlock()

	file := claudeStateFile(home)
	cfg := map[string]json.RawMessage{}
	if b, err := os.ReadFile(file); err == nil {
		if err := json.Unmarshal(b, &cfg); err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	projects := map[string]json.RawMessage{}
	if raw, ok := cfg["projects"]; ok && !isBlankOrNullJSON(raw) {
		if err := json.Unmarshal(raw, &projects); err != nil {
			return fmt.Errorf("%s: projects: %w", file, err)
		}
	}
	changed := false
	for _, p := range want {
		entry := map[string]json.RawMessage{}
		if raw, ok := projects[p]; ok && !isBlankOrNullJSON(raw) {
			if err := json.Unmarshal(raw, &entry); err != nil {
				return fmt.Errorf("%s: projects[%q]: %w", file, p, err)
			}
		}
		var accepted bool
		if raw, ok := entry["hasTrustDialogAccepted"]; ok && json.Unmarshal(raw, &accepted) == nil && accepted {
			continue
		}
		entry["hasTrustDialogAccepted"] = json.RawMessage("true")
		b, err := json.Marshal(entry)
		if err != nil {
			return err
		}
		projects[p] = b
		changed = true
	}
	if !changed {
		return nil
	}
	projRaw, err := json.Marshal(projects)
	if err != nil {
		return err
	}
	cfg["projects"] = projRaw
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic0600(file, append(out, '\n'))
}

func isBlankOrNullJSON(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

func isPreTrustKind(kind string) bool {
	return kind == "agy" || kind == "claude"
}

func trustLocalFolder(kind, home, dir string) error {
	switch kind {
	case "agy":
		return trustAgyFolder(home, dir)
	case "claude":
		return trustClaudeFolder(home, dir)
	default:
		return fmt.Errorf("unsupported trust kind: %q", kind)
	}
}

// trustForStart trusts cwd for an agy or claude agent about to start with
// bypassed permissions, on the machine it runs on. Strictly gated on
// --dangerously-skip-permissions so AskPermissions mode never pre-writes trust.
// Failures only get logged: the worst case is the dialog Collie already shows
// as "needs you".
func (s *Server) trustForStart(ctx context.Context, machine, herdrKind, cwd string, args []string) {
	if !isPreTrustKind(herdrKind) || !slices.Contains(args, "--dangerously-skip-permissions") {
		return
	}
	var err error
	if mc, e := s.herdr.machine(machine); e != nil {
		err = e
	} else if mc.Local {
		err = trustLocalFolder(herdrKind, s.home, s.expand(cwd))
	} else {
		err = s.trustRemote(ctx, machine, herdrKind, cwd)
	}
	if err != nil {
		log.Printf("%s 目录信任没写上（%s %s）：%v", herdrKind, machine, cwd, err)
	}
}

func (s *Server) trustRemote(ctx context.Context, machine, kind, cwd string) error {
	client, err := s.herdr.Client(machine)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	in := map[string]string{"kind": kind, "dir": cwd}
	return nodeJSONWithStatusError(ctx, client, http.MethodPost, "/api/trust", in, nil, func(resp *http.Response) error {
		return fmt.Errorf("node: %s", resp.Status) // an older node: 404 or 400
	})
}

// trustFolder is the node side of trustRemote.
func (s *Server) trustFolder(w http.ResponseWriter, r *http.Request) {
	var body struct{ Kind, Dir string }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !isPreTrustKind(body.Kind) {
		writeJSON(w, 400, map[string]any{"error": "want {kind: agy|claude, dir}"})
		return
	}
	if err := trustLocalFolder(body.Kind, s.home, s.expand(body.Dir)); err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
