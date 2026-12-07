package collie

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestTrustClaudeConcurrentExternalWriteDoesNotClobber(t *testing.T) {
	home := t.TempDir()
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	stateFile := claudeStateFile(home)
	if err := syscall.Mkfifo(stateFile, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- trustClaudeFolder(home, proj)
	}()

	// Open the FIFO write end once trustClaudeFolder starts reading, feed the
	// old content, and atomically replace ~/.claude.json with a newer external
	// preference before closing the FIFO so Collie's first read sees stale data.
	wf, err := os.OpenFile(stateFile, os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open fifo writer: %v", err)
	}
	if _, err := wf.WriteString(`{"pref":"old"}`); err != nil {
		_ = wf.Close()
		t.Fatalf("write fifo: %v", err)
	}
	replacement := filepath.Join(home, ".claude.json.ext")
	if err := os.WriteFile(replacement, []byte(`{"pref":"new","keep":true}`+"\n"), 0o600); err != nil {
		_ = wf.Close()
		t.Fatal(err)
	}
	if err := os.Rename(replacement, stateFile); err != nil {
		_ = wf.Close()
		t.Fatal(err)
	}
	if err := wf.Close(); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("trustClaudeFolder failed after concurrent external update: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("trustClaudeFolder timed out")
	}

	b, err := os.ReadFile(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Pref     string `json:"pref"`
		Keep     bool   `json:"keep"`
		Projects map[string]struct {
			HasTrustDialogAccepted bool `json:"hasTrustDialogAccepted"`
		} `json:"projects"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("unmarshal %s: %v", b, err)
	}
	if got.Pref != "new" || !got.Keep {
		t.Fatalf("external preference clobbered: pref=%q keep=%v raw=%s", got.Pref, got.Keep, b)
	}
	if !got.Projects[proj].HasTrustDialogAccepted {
		t.Fatalf("expected trust merged after retry: %s", b)
	}
}

func TestTrustClaudeRespectsExternalLockDir(t *testing.T) {
	home := t.TempDir()
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	stateFile := claudeStateFile(home)
	orig := `{"pref":"locked"}` + "\n"
	if err := os.WriteFile(stateFile, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	lockDir := stateFile + ".lock"
	if err := os.Mkdir(lockDir, 0o700); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(lockDir)

	if err := trustClaudeFolder(home, proj); err == nil {
		t.Fatal("expected busy lock error when external .lock directory is held")
	}
	if _, err := os.Stat(lockDir); err != nil {
		t.Fatalf("external lock dir was removed: %v", err)
	}
	if b, err := os.ReadFile(stateFile); err != nil || string(b) != orig {
		t.Fatalf("state file changed while locked: %q (err=%v)", b, err)
	}
}

func TestTrustClaudePreservesConfigSymlinkAndUpdatesTarget(t *testing.T) {
	for _, dangling := range []bool{false, true} {
		name := "existing target"
		if dangling {
			name = "dangling symlink"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			sharedDir := t.TempDir()
			target := filepath.Join(sharedDir, "shared-claude.json")
			if !dangling {
				if err := os.WriteFile(target, []byte(`{"theme":"dark"}`+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			link := claudeStateFile(home)
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			proj := filepath.Join(home, "repo")
			if err := os.MkdirAll(proj, 0o755); err != nil {
				t.Fatal(err)
			}

			if err := trustClaudeFolder(home, proj); err != nil {
				t.Fatalf("trustClaudeFolder through symlink: %v", err)
			}
			fi, err := os.Lstat(link)
			if err != nil {
				t.Fatalf("lstat link: %v", err)
			}
			if fi.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("config symlink was replaced by a regular file: mode=%v", fi.Mode())
			}
			gotDest, err := os.Readlink(link)
			if err != nil || gotDest != target {
				t.Fatalf("symlink target changed: got %q want %q (err=%v)", gotDest, target, err)
			}
			b, err := os.ReadFile(target)
			if err != nil {
				t.Fatalf("read shared target: %v", err)
			}
			if !strings.Contains(string(b), `"hasTrustDialogAccepted": true`) {
				t.Fatalf("shared target missing trust update: %s", b)
			}
			if !dangling && !strings.Contains(string(b), `"theme": "dark"`) {
				t.Fatalf("shared target lost existing theme field: %s", b)
			}
		})
	}
}

func TestTrustRejectsNullAndNonObjectJSONWithoutPanic(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	badInputs := []struct {
		name string
		raw  string
	}{
		{"null", "null\n"},
		{"array", "[]\n"},
		{"number", "42\n"},
		{"string", `"hello"` + "\n"},
		{"empty", ""},
		{"malformed", "{bad"},
	}

	for _, tc := range badInputs {
		t.Run("claude_"+tc.name, func(t *testing.T) {
			home := t.TempDir()
			proj := filepath.Join(home, "proj")
			if err := os.MkdirAll(proj, 0o755); err != nil {
				t.Fatal(err)
			}
			file := claudeStateFile(home)
			if err := os.WriteFile(file, []byte(tc.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := trustClaudeFolder(home, proj); err == nil {
				t.Fatalf("expected error for %s input, got nil", tc.name)
			}
			if b, err := os.ReadFile(file); err != nil || string(b) != tc.raw {
				t.Fatalf("file modified on invalid input: got %q want %q (err=%v)", b, tc.raw, err)
			}
		})
		t.Run("agy_"+tc.name, func(t *testing.T) {
			home := t.TempDir()
			proj := filepath.Join(home, "proj")
			if err := os.MkdirAll(proj, 0o755); err != nil {
				t.Fatal(err)
			}
			file := agySettings(home)
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(tc.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := trustAgyFolder(home, proj); err == nil {
				t.Fatalf("expected error for %s input, got nil", tc.name)
			}
			if b, err := os.ReadFile(file); err != nil || string(b) != tc.raw {
				t.Fatalf("file modified on invalid input: got %q want %q (err=%v)", b, tc.raw, err)
			}
		})
	}

	// Verify Server.trustForStart handles top-level null gracefully without panicking.
	home := t.TempDir()
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	file := claudeStateFile(home)
	if err := os.WriteFile(file, []byte("null\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := &Server{herdr: newHerdr("", "test", t.TempDir()), home: home}
	srv.trustForStart(t.Context(), "", "claude", proj, nil, nil, []string{"--dangerously-skip-permissions"})
	if b, err := os.ReadFile(file); err != nil || string(b) != "null\n" {
		t.Fatalf("trustForStart altered null file: %q (err=%v)", b, err)
	}
}

func TestTrustForStartResolvesClaudeConfigDirLocalAndRemote(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	t.Run("local alias with CLAUDE_CONFIG_DIR writes alias state file only", func(t *testing.T) {
		home := t.TempDir()
		proj := filepath.Join(home, "repo")
		if err := os.MkdirAll(proj, 0o755); err != nil {
			t.Fatal(err)
		}
		a, ok := parseLauncher("ccw", `CLAUDE_CONFIG_DIR=~/.claude-work claude --dangerously-skip-permissions`)
		if !ok {
			t.Fatal("parseLauncher failed")
		}
		srv := &Server{herdr: newHerdr("", "test", t.TempDir()), home: home}
		srv.aliases.put("", aliasReport{Aliases: []LauncherAlias{a}}, nil)

		srv.trustForStart(t.Context(), "", "claude", proj, &a, nil, []string{"--dangerously-skip-permissions"})

		if _, err := os.Stat(claudeStateFile(home)); !os.IsNotExist(err) {
			t.Fatalf("default ~/.claude.json should not be created for alias with CLAUDE_CONFIG_DIR: err=%v", err)
		}
		altFile := filepath.Join(home, ".claude-work", ".claude.json")
		b, err := os.ReadFile(altFile)
		if err != nil {
			t.Fatalf("alias state file missing: %v", err)
		}
		if !strings.Contains(string(b), `"hasTrustDialogAccepted": true`) {
			t.Fatalf("alias state file missing trust flag: %s", b)
		}
	})

	t.Run("remote alias resolves CLAUDE_CONFIG_DIR on target node", func(t *testing.T) {
		localHome := t.TempDir()
		remoteHome := t.TempDir()
		projRemote := filepath.Join(remoteHome, "repo")
		if err := os.MkdirAll(projRemote, 0o755); err != nil {
			t.Fatal(err)
		}
		remoteAlias, ok := parseLauncher("ccr", `CLAUDE_CONFIG_DIR=~/.claude-remote claude`)
		if !ok {
			t.Fatal("parseLauncher failed")
		}
		nodeSrv := &Server{home: remoteHome, node: true}
		nodeSrv.aliases.put("", aliasReport{Aliases: []LauncherAlias{remoteAlias}}, nil)

		h, m := remoteNode(t, newFakeHerdr(t), nodeSrv.NodeRoutes(), true)
		m.Home, h.local.Home = remoteHome, localHome
		hubSrv := &Server{herdr: h, home: localHome}

		// Hub sees the JSON-redacted alias without rawEnv, just like over HTTP.
		hubAlias := LauncherAlias{Name: remoteAlias.Name, Kind: remoteAlias.Kind, Env: remoteAlias.Env}
		hubSrv.trustForStart(t.Context(), m.ID, "claude", projRemote, &hubAlias, nil, []string{"--dangerously-skip-permissions"})

		if _, err := os.Stat(claudeStateFile(remoteHome)); !os.IsNotExist(err) {
			t.Fatalf("remote default ~/.claude.json should not be created: err=%v", err)
		}
		altFile := filepath.Join(remoteHome, ".claude-remote", ".claude.json")
		b, err := os.ReadFile(altFile)
		if err != nil {
			t.Fatalf("remote alias state file missing: %v", err)
		}
		if !strings.Contains(string(b), `"hasTrustDialogAccepted": true`) {
			t.Fatalf("remote alias state file missing trust flag: %s", b)
		}
	})

	t.Run("unconfirmed dynamic CLAUDE_CONFIG_DIR skips pre-trust safely", func(t *testing.T) {
		home := t.TempDir()
		proj := filepath.Join(home, "repo")
		if err := os.MkdirAll(proj, 0o755); err != nil {
			t.Fatal(err)
		}
		a, ok := parseLauncher("ccv", `CLAUDE_CONFIG_DIR="$WORK_DIR" claude`)
		if !ok {
			t.Fatal("parseLauncher failed")
		}
		srv := &Server{herdr: newHerdr("", "test", t.TempDir()), home: home}
		srv.trustForStart(t.Context(), "", "claude", proj, &a, nil, []string{"--dangerously-skip-permissions"})

		if _, err := os.Stat(claudeStateFile(home)); !os.IsNotExist(err) {
			t.Fatalf("dynamic CLAUDE_CONFIG_DIR alias must not write default ~/.claude.json: err=%v", err)
		}
	})
}
