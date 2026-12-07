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
	"strings"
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

// claudeStateFile is the default location where Claude Code stores per-project
// trust acceptance when CLAUDE_CONFIG_DIR is unset.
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

// resolveTrustFileTarget follows symlinks so atomic updates write to the
// underlying target file without replacing the symlink itself.
func resolveTrustFileTarget(file string) (string, error) {
	cur := filepath.Clean(file)
	for range 16 {
		fi, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			return cur, nil
		}
		if err != nil {
			return "", err
		}
		if fi.Mode()&os.ModeSymlink == 0 {
			return cur, nil
		}
		link, err := os.Readlink(cur)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(link) {
			link = filepath.Join(filepath.Dir(cur), link)
		}
		cur = filepath.Clean(link)
	}
	return "", fmt.Errorf("%s: too many symlink levels", file)
}

// acquireTrustLock coordinates cross-process updates using the same sibling
// .lock directory convention used by Claude Code's lockfile library. An active
// lock is never stolen: callers fall back to the interactive trust dialog.
func acquireTrustLock(target string) (func(), error) {
	lockDir := target + ".lock"
	for attempt := range 5 {
		err := os.Mkdir(lockDir, 0o700)
		if err == nil {
			return func() { _ = os.Remove(lockDir) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if attempt < 4 {
			time.Sleep(40 * time.Millisecond)
		}
	}
	return nil, fmt.Errorf("%s: lock busy", lockDir)
}

func sameFileSnapshot(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func writeTempFile0600(dir string, data []byte) (string, error) {
	tmp, err := os.CreateTemp(dir, ".collie-trust-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return "", err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	return tmpName, nil
}

func unmarshalJSONObject(label string, b []byte) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("%s: expected JSON object", label)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return nil, fmt.Errorf("%s: %w", label, err)
	}
	if obj == nil {
		return nil, fmt.Errorf("%s: expected JSON object", label)
	}
	return obj, nil
}

// updateTrustJSON merges edits into a JSON object config file while preserving
// symlinks, respecting cross-process locks, rejecting non-object/null JSON, and
// detecting concurrent external modifications before commit.
func updateTrustJSON(file string, mutate func(cfg map[string]json.RawMessage) (bool, error)) error {
	trustFileMu.Lock()
	defer trustFileMu.Unlock()

	target, err := resolveTrustFileTarget(file)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	unlock, err := acquireTrustLock(target)
	if err != nil {
		return err
	}
	defer unlock()

	for range 3 {
		curTarget, err := resolveTrustFileTarget(file)
		if err != nil {
			return err
		}
		if curTarget != target {
			return fmt.Errorf("%s: target changed concurrently", file)
		}
		beforeStat, beforeErr := os.Lstat(target)
		cfg := map[string]json.RawMessage{}
		var beforeBytes []byte
		if beforeErr == nil {
			if beforeStat.IsDir() {
				return fmt.Errorf("%s: is a directory", target)
			}
			if beforeStat.Mode()&os.ModeSymlink != 0 {
				continue
			}
			b, err := os.ReadFile(target)
			if err != nil {
				return err
			}
			beforeBytes = b
			cfg, err = unmarshalJSONObject(target, b)
			if err != nil {
				return err
			}
		} else if !errors.Is(beforeErr, os.ErrNotExist) {
			return beforeErr
		}

		changed, err := mutate(cfg)
		if err != nil || !changed {
			return err
		}
		out, err := json.MarshalIndent(cfg, "", "  ")
		if err != nil {
			return err
		}
		out = append(out, '\n')

		afterStat, afterErr := os.Lstat(target)
		if errors.Is(beforeErr, os.ErrNotExist) {
			if afterErr == nil {
				continue
			}
			if !errors.Is(afterErr, os.ErrNotExist) {
				return afterErr
			}
			tmpName, err := writeTempFile0600(filepath.Dir(target), out)
			if err != nil {
				return err
			}
			linkErr := os.Link(tmpName, target)
			_ = os.Remove(tmpName)
			if linkErr == nil {
				return nil
			}
			if errors.Is(linkErr, os.ErrExist) {
				continue
			}
			return linkErr
		}

		if afterErr != nil {
			continue
		}
		if afterStat.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s: replaced with symlink concurrently", target)
		}
		if !afterStat.Mode().IsRegular() {
			return fmt.Errorf("%s: refusing to overwrite non-regular file", target)
		}
		if !beforeStat.Mode().IsRegular() || !sameFileSnapshot(beforeStat, afterStat) {
			continue
		}
		curBytes, err := os.ReadFile(target)
		if err != nil || !bytes.Equal(curBytes, beforeBytes) {
			continue
		}
		tmpName, err := writeTempFile0600(filepath.Dir(target), out)
		if err != nil {
			return err
		}
		finalStat, err := os.Lstat(target)
		if err != nil || !sameFileSnapshot(beforeStat, finalStat) {
			_ = os.Remove(tmpName)
			continue
		}
		if err := os.Rename(tmpName, target); err != nil {
			_ = os.Remove(tmpName)
			return err
		}
		return nil
	}
	return fmt.Errorf("%s: modified concurrently", target)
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
	file := agySettings(home)
	return updateTrustJSON(file, func(cfg map[string]json.RawMessage) (bool, error) {
		var trusted []string
		if raw, ok := cfg["trustedWorkspaces"]; ok && !isBlankOrNullJSON(raw) {
			if err := json.Unmarshal(raw, &trusted); err != nil {
				return false, fmt.Errorf("%s: trustedWorkspaces: %w", file, err)
			}
		}
		added := false
		for _, p := range want {
			if !slices.Contains(trusted, p) {
				trusted, added = append(trusted, p), true
			}
		}
		if !added {
			return false, nil
		}
		cfg["trustedWorkspaces"], _ = json.Marshal(trusted)
		return true, nil
	})
}

// trustClaudeFolder merges "hasTrustDialogAccepted": true into the default
// ~/.claude.json state file for dir (and its symlink target when different).
func trustClaudeFolder(home, dir string) error {
	if home == "" {
		return fmt.Errorf("empty home directory")
	}
	return trustClaudeFolderAt(claudeStateFile(home), dir)
}

func trustClaudeFolderAt(stateFile, dir string) error {
	if stateFile == "" {
		return fmt.Errorf("empty claude state file")
	}
	want, err := trustPaths(dir)
	if err != nil {
		return err
	}
	return updateTrustJSON(stateFile, func(cfg map[string]json.RawMessage) (bool, error) {
		projects := map[string]json.RawMessage{}
		if raw, ok := cfg["projects"]; ok && !isBlankOrNullJSON(raw) {
			var err error
			projects, err = unmarshalJSONObject(stateFile+": projects", raw)
			if err != nil {
				return false, err
			}
		}
		changed := false
		for _, p := range want {
			entry := map[string]json.RawMessage{}
			if raw, ok := projects[p]; ok && !isBlankOrNullJSON(raw) {
				var err error
				entry, err = unmarshalJSONObject(fmt.Sprintf("%s: projects[%q]", stateFile, p), raw)
				if err != nil {
					return false, err
				}
			}
			var accepted bool
			if raw, ok := entry["hasTrustDialogAccepted"]; ok && json.Unmarshal(raw, &accepted) == nil && accepted {
				continue
			}
			entry["hasTrustDialogAccepted"] = json.RawMessage("true")
			b, err := json.Marshal(entry)
			if err != nil {
				return false, err
			}
			projects[p] = b
			changed = true
		}
		if !changed {
			return false, nil
		}
		projRaw, err := json.Marshal(projects)
		if err != nil {
			return false, err
		}
		cfg["projects"] = projRaw
		return true, nil
	})
}

func isBlankOrNullJSON(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

func isPreTrustKind(kind string) bool {
	return kind == "agy" || kind == "claude"
}

func (s *Server) resolveClaudeStateFile(ctx context.Context, aliasName string, localAlias *LauncherAlias, explicitConfigDir string) (string, error) {
	if s.home == "" {
		return "", fmt.Errorf("empty home directory")
	}
	resolveConfigDir := func(raw string) (string, error) {
		raw = strings.TrimSpace(raw)
		if raw == "" || shellOnly(raw) {
			return "", fmt.Errorf("unconfirmed CLAUDE_CONFIG_DIR %q", raw)
		}
		cfgDir := expandTilde(raw, s.home)
		if !filepath.IsAbs(cfgDir) {
			return "", fmt.Errorf("non-absolute CLAUDE_CONFIG_DIR %q", raw)
		}
		return filepath.Join(filepath.Clean(cfgDir), ".claude.json"), nil
	}
	if localAlias == nil && aliasName != "" {
		a, err := s.aliasOn(ctx, "", aliasName, "claude")
		if err != nil {
			return "", fmt.Errorf("resolve alias %q: %w", aliasName, err)
		}
		localAlias = a
	}
	if localAlias != nil {
		raw, hasRaw := localAlias.rawEnv["CLAUDE_CONFIG_DIR"]
		hasEnv := slices.Contains(localAlias.Env, "CLAUDE_CONFIG_DIR")
		if hasEnv && !hasRaw && localAlias.Name != "" {
			if a, err := s.aliasOn(ctx, "", localAlias.Name, "claude"); err == nil {
				localAlias = a
				raw, hasRaw = localAlias.rawEnv["CLAUDE_CONFIG_DIR"]
			}
		}
		if hasRaw || hasEnv {
			if !hasRaw {
				return "", fmt.Errorf("alias %q sets CLAUDE_CONFIG_DIR without a local value", localAlias.Name)
			}
			return resolveConfigDir(raw)
		}
	}
	if strings.TrimSpace(explicitConfigDir) != "" {
		return resolveConfigDir(explicitConfigDir)
	}
	if envDir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); envDir != "" {
		return resolveConfigDir(envDir)
	}
	return claudeStateFile(s.home), nil
}

func (s *Server) trustLocalForStart(ctx context.Context, kind, dir, aliasName string, localAlias *LauncherAlias, explicitConfigDir string) error {
	switch kind {
	case "agy":
		return trustAgyFolder(s.home, dir)
	case "claude":
		stateFile, err := s.resolveClaudeStateFile(ctx, aliasName, localAlias, explicitConfigDir)
		if err != nil {
			return err
		}
		return trustClaudeFolderAt(stateFile, dir)
	default:
		return fmt.Errorf("unsupported trust kind: %q", kind)
	}
}

// trustForStart trusts cwd for an agy or claude agent about to start with
// bypassed permissions, on the machine it runs on. Strictly gated on
// --dangerously-skip-permissions so AskPermissions mode never pre-writes trust.
// Failures only get logged: the worst case is the dialog Collie already shows
// as "needs you".
func (s *Server) trustForStart(ctx context.Context, machine, herdrKind, cwd string, alias *LauncherAlias, env map[string]string, args []string) {
	if !isPreTrustKind(herdrKind) || !slices.Contains(args, "--dangerously-skip-permissions") {
		return
	}
	aliasName := ""
	if alias != nil {
		aliasName = alias.Name
	}
	configDir := ""
	if env != nil {
		configDir = env["CLAUDE_CONFIG_DIR"]
	}
	var err error
	if mc, e := s.herdr.machine(machine); e != nil {
		err = e
	} else if mc.Local {
		err = s.trustLocalForStart(ctx, herdrKind, s.expand(cwd), aliasName, alias, configDir)
	} else {
		err = s.trustRemote(ctx, machine, herdrKind, cwd, aliasName, configDir)
	}
	if err != nil {
		log.Printf("%s 目录信任没写上（%s %s）：%v", herdrKind, machine, cwd, err)
	}
}

func (s *Server) trustRemote(ctx context.Context, machine, kind, cwd, aliasName, configDir string) error {
	client, err := s.herdr.Client(machine)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	in := map[string]string{"kind": kind, "dir": cwd}
	if aliasName != "" {
		in["alias"] = aliasName
	}
	if configDir != "" {
		in["config_dir"] = configDir
	}
	return nodeJSONWithStatusError(ctx, client, http.MethodPost, "/api/trust", in, nil, func(resp *http.Response) error {
		return fmt.Errorf("node: %s", resp.Status) // an older node: 404 or 400
	})
}

// trustFolder is the node side of trustRemote.
func (s *Server) trustFolder(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind      string `json:"kind"`
		Dir       string `json:"dir"`
		Alias     string `json:"alias"`
		ConfigDir string `json:"config_dir"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !isPreTrustKind(body.Kind) {
		writeJSON(w, 400, map[string]any{"error": "want {kind: agy|claude, dir}"})
		return
	}
	if err := s.trustLocalForStart(r.Context(), body.Kind, s.expand(body.Dir), body.Alias, nil, body.ConfigDir); err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
