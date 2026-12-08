package collie

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestLaunchHerdrServerOnLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd is Linux-only")
	}
	for _, tc := range []struct {
		name  string
		scope string
	}{
		{name: "scope", scope: "shift 6\nexec \"$@\"\n"},
		{name: "missing systemd-run"},
		{name: "unreachable user bus", scope: "exit 1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			bin := writeHerdrTestCommand(t, dir, "herdr", "printf '%s\\n' \"$@\" > herdr.args\n")
			if tc.scope != "" {
				writeHerdrTestCommand(t, dir, "systemd-run", "printf '%s\\n' \"$@\" > scope.args\n"+tc.scope)
			}
			if !launchHerdrServer(bin, dir) {
				t.Fatal("herdr server did not start")
			}
			waitUntil(t, 5*time.Second, func() bool {
				args, err := os.ReadFile(filepath.Join(dir, "herdr.args"))
				return err == nil && string(args) == "server\n"
			})
			if tc.scope != "" {
				want := strings.Join([]string{"--user", "--scope", "--collect", "--quiet",
					"--description=herdr server", "--", bin, "server", ""}, "\n")
				args, err := os.ReadFile(filepath.Join(dir, "scope.args"))
				if err != nil || string(args) != want {
					t.Fatalf("scope invocation = %q, err = %v; want %q", args, err, want)
				}
			}
		})
	}
}

func TestHerdrScopeRetriesOnlyEarlyFailure(t *testing.T) {
	for _, tc := range []struct {
		name      string
		command   string
		window    time.Duration
		wantRetry bool
	}{
		{name: "early failure", command: "exit 1", window: time.Hour, wantRetry: true},
		{name: "late failure", command: "exit 1", window: -time.Hour},
		{name: "successful exit", command: "exit 0", window: time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command("/bin/sh", "-c", tc.command)
			if err := startDetachedHerdrCommand(cmd, t.TempDir()); err != nil {
				t.Fatal(err)
			}
			if got := herdrScopeFailedEarly(cmd, time.Now().Add(tc.window)); got != tc.wantRetry {
				t.Fatalf("retry = %v; want %v", got, tc.wantRetry)
			}
		})
	}
}

func TestLinuxInstallerReloadsKillModeBeforeStoppingNode(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd is Linux-only")
	}
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	config := filepath.Join(home, "config")
	for _, dir := range []string{bin, filepath.Join(home, ".collie")} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".collie", "node.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	binary := writeHerdrTestCommand(t, home, "collie-build", "printf 'collie test\\n'\n")
	writeHerdrTestCommand(t, bin, "herdr", "printf 'status: running\\n'\n")
	writeHerdrTestCommand(t, bin, "loginctl", "printf 'Linger=yes\\n'\n")
	writeHerdrTestCommand(t, bin, "systemctl", `
printf '%s\n' "$*" >> "$HOME/systemctl.log"
if [ "$2" = daemon-reload ]; then
	grep -qx 'KillMode=process' "$XDG_CONFIG_HOME/systemd/user/collie-node.service"
fi
`)

	cmd := exec.Command("/bin/sh", "../../docs/install.sh", "node")
	cmd.Env = append(os.Environ(),
		"HOME="+home, "PATH="+bin+":/usr/bin:/bin", "TMPDIR="+home,
		"XDG_CONFIG_HOME="+config, "COLLIE_BINARY="+binary,
		"COLLIE_BIN_DIR="+bin, "COLLIE_NO_HERDR=1", "COLLIE_NO_OPEN=1", "COLLIE_DRY_SERVICE=",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("install node: %v\n%s", err, out)
	}
	calls, err := os.ReadFile(filepath.Join(home, "systemctl.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calls), "--user daemon-reload\n--user stop collie-node\n") {
		t.Fatalf("installer did not apply KillMode before stopping the old service:\n%s", calls)
	}
}

func TestInstallerNoHerdrSkipsStoppedHerdrAndPreservesUnit(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "custom-bin")
	localBin := filepath.Join(home, ".local", "bin")
	unitDir := filepath.Join(home, "config", "systemd", "user")
	for _, dir := range []string{bin, localBin, unitDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	unitPath := filepath.Join(unitDir, "collie-hub.service")
	wantUnit := "[Unit]\nDescription=Collie hub\n\n[Service]\nExecStart=\"" + filepath.Join(bin, "collie") + "\" \"serve\" \"-addr\" \"127.0.0.1:17789\" \"-socket\" \"/tmp/custom.sock\" \"-url\" \"https://hub.example.test\"\n"
	if err := os.WriteFile(unitPath, []byte(wantUnit), 0o600); err != nil {
		t.Fatal(err)
	}
	writeHerdrTestCommand(t, bin, "collie", "printf 'collie v2026.1208.15\\n'\n")
	newBin := writeHerdrTestCommand(t, home, "collie-new", "printf 'collie v2026.1208.16\\n'\n")
	wantBin, err := os.ReadFile(newBin)
	if err != nil {
		t.Fatal(err)
	}
	herdrStub := "printf '%s\\n' \"$*\" >> \"$HOME/herdr.log\"\nprintf 'status: stopped\\n'\nexit 1\n"
	writeHerdrTestCommand(t, bin, "herdr", herdrStub)
	writeHerdrTestCommand(t, localBin, "herdr", herdrStub)

	script, err := os.ReadFile("../../docs/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh")
	cmd.Stdin = strings.NewReader(string(script))
	cmd.Env = append(os.Environ(),
		"HOME="+home,
		"PATH="+bin+":"+localBin+":/usr/bin:/bin",
		"TMPDIR="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, "config"),
		"COLLIE_BIN_DIR="+bin,
		"COLLIE_BINARY="+newBin,
		"COLLIE_NO_HERDR=1",
		"COLLIE_NO_INTEGRATION=1",
		"COLLIE_NO_OPEN=1",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("install binary-only: %v\n%s", err, out)
	}
	gotBin, err := os.ReadFile(filepath.Join(bin, "collie"))
	if err != nil || string(gotBin) != string(wantBin) {
		t.Fatalf("binary not replaced: err=%v got=%q want=%q", err, gotBin, wantBin)
	}
	gotUnit, err := os.ReadFile(unitPath)
	if err != nil || string(gotUnit) != wantUnit {
		t.Fatalf("unit changed: err=%v got=%q want=%q", err, gotUnit, wantUnit)
	}
	if calls, err := os.ReadFile(filepath.Join(home, "herdr.log")); err == nil {
		t.Fatalf("COLLIE_NO_HERDR=1 must not invoke stopped herdr, got calls:\n%s", calls)
	}
}

func writeHerdrTestCommand(t *testing.T, dir, name, script string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func newShortHerdrHome(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "collie-herdr-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func listenFakeHerdrSocket(t *testing.T, sock string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		wg.Wait()
	})
}

func TestDialHerdrAutoStartPolicy(t *testing.T) {
	origStart := startHerdrServerFn
	t.Cleanup(func() { startHerdrServerFn = origStart })

	t.Run("non-default missing socket does not auto-start", func(t *testing.T) {
		home := newShortHerdrHome(t)
		t.Setenv("HOME", home)
		t.Setenv("COLLIE_NO_AUTO_HERDR", "")
		var starts atomic.Int32
		startHerdrServerFn = func() bool {
			starts.Add(1)
			return true
		}

		conn, err := dialHerdr(context.Background(), filepath.Join(home, "missing.sock"))
		if conn != nil {
			conn.Close()
			t.Fatal("expected nil conn for missing non-default socket")
		}
		if !errors.Is(err, syscall.ENOENT) {
			t.Fatalf("err = %v; want ENOENT", err)
		}
		if got := starts.Load(); got != 0 {
			t.Fatalf("auto-start calls = %d; want 0", got)
		}
	})

	t.Run("non-default refused socket does not auto-start", func(t *testing.T) {
		home := newShortHerdrHome(t)
		t.Setenv("HOME", home)
		t.Setenv("COLLIE_NO_AUTO_HERDR", "")
		stale := filepath.Join(home, "stale.sock")
		ln, err := net.Listen("unix", stale)
		if err != nil {
			t.Fatal(err)
		}
		ln.(*net.UnixListener).SetUnlinkOnClose(false)
		ln.Close()

		var starts atomic.Int32
		startHerdrServerFn = func() bool {
			starts.Add(1)
			return true
		}

		conn, err := dialHerdr(context.Background(), stale)
		if conn != nil {
			conn.Close()
			t.Fatal("expected nil conn for refused non-default socket")
		}
		if !errors.Is(err, syscall.ECONNREFUSED) {
			t.Fatalf("err = %v; want ECONNREFUSED", err)
		}
		if got := starts.Load(); got != 0 {
			t.Fatalf("auto-start calls = %d; want 0", got)
		}
	})

	t.Run("default socket disabled by COLLIE_NO_AUTO_HERDR=1", func(t *testing.T) {
		home := newShortHerdrHome(t)
		t.Setenv("HOME", home)
		t.Setenv("COLLIE_NO_AUTO_HERDR", "1")
		var starts atomic.Int32
		startHerdrServerFn = func() bool {
			starts.Add(1)
			return true
		}

		conn, err := dialHerdr(context.Background(), defaultHerdrSocket(home))
		if conn != nil {
			conn.Close()
			t.Fatal("expected nil conn when COLLIE_NO_AUTO_HERDR=1")
		}
		if !errors.Is(err, syscall.ENOENT) {
			t.Fatalf("err = %v; want ENOENT", err)
		}
		if got := starts.Load(); got != 0 {
			t.Fatalf("auto-start calls = %d; want 0", got)
		}
	})

	t.Run("default socket auto-starts and connects", func(t *testing.T) {
		home := newShortHerdrHome(t)
		t.Setenv("HOME", home)
		t.Setenv("COLLIE_NO_AUTO_HERDR", "")
		sock := defaultHerdrSocket(home)
		var starts atomic.Int32
		startHerdrServerFn = func() bool {
			starts.Add(1)
			listenFakeHerdrSocket(t, sock)
			return true
		}

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		conn, err := dialHerdr(ctx, sock)
		if err != nil {
			t.Fatalf("dialHerdr default socket: %v", err)
		}
		conn.Close()
		if got := starts.Load(); got != 1 {
			t.Fatalf("auto-start calls = %d; want 1", got)
		}
	})

	t.Run("default socket uncleaned path auto-starts", func(t *testing.T) {
		home := newShortHerdrHome(t)
		t.Setenv("HOME", home)
		t.Setenv("COLLIE_NO_AUTO_HERDR", "")
		sock := defaultHerdrSocket(home)
		var starts atomic.Int32
		startHerdrServerFn = func() bool {
			starts.Add(1)
			listenFakeHerdrSocket(t, sock)
			return true
		}

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		uncleaned := filepath.Join(home, ".config/herdr") + string(os.PathSeparator) + string(os.PathSeparator) + "herdr.sock"
		conn, err := dialHerdr(ctx, uncleaned)
		if err != nil {
			t.Fatalf("dialHerdr uncleaned default socket: %v", err)
		}
		conn.Close()
		if got := starts.Load(); got != 1 {
			t.Fatalf("auto-start calls = %d; want 1", got)
		}
	})

	t.Run("running non-default socket still dials when auto-start disabled", func(t *testing.T) {
		home := newShortHerdrHome(t)
		t.Setenv("HOME", home)
		t.Setenv("COLLIE_NO_AUTO_HERDR", "1")
		custom := filepath.Join(home, "custom.sock")
		listenFakeHerdrSocket(t, custom)
		var starts atomic.Int32
		startHerdrServerFn = func() bool {
			starts.Add(1)
			return true
		}

		conn, err := dialHerdr(context.Background(), custom)
		if err != nil {
			t.Fatalf("dialHerdr running custom socket: %v", err)
		}
		conn.Close()
		if got := starts.Load(); got != 0 {
			t.Fatalf("auto-start calls = %d; want 0", got)
		}
	})

	t.Run("default socket via symlinked HOME alias auto-starts", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			homeIsLink  bool
			premakeConf bool
		}{
			{name: "HOME is symlink, dial real path", homeIsLink: true, premakeConf: true},
			{name: "HOME is real, dial symlink path", homeIsLink: false, premakeConf: true},
			{name: "HOME is symlink, config dir not created yet", homeIsLink: true, premakeConf: false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				root := newShortHerdrHome(t)
				realHome := filepath.Join(root, "real")
				linkHome := filepath.Join(root, "link")
				if err := os.Mkdir(realHome, 0o700); err != nil {
					t.Fatal(err)
				}
				if tc.premakeConf {
					if err := os.MkdirAll(filepath.Join(realHome, ".config/herdr"), 0o700); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Symlink(realHome, linkHome); err != nil {
					t.Fatal(err)
				}

				var homeEnv, dialSock string
				if tc.homeIsLink {
					homeEnv = linkHome
					dialSock = defaultHerdrSocket(realHome)
				} else {
					homeEnv = realHome
					dialSock = defaultHerdrSocket(linkHome)
				}
				t.Setenv("HOME", homeEnv)
				t.Setenv("COLLIE_NO_AUTO_HERDR", "")

				var starts atomic.Int32
				startHerdrServerFn = func() bool {
					starts.Add(1)
					listenFakeHerdrSocket(t, defaultHerdrSocket(realHome))
					return true
				}

				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				conn, err := dialHerdr(ctx, dialSock)
				if err != nil {
					t.Fatalf("dialHerdr(%q) with HOME=%q: %v", dialSock, homeEnv, err)
				}
				conn.Close()
				if got := starts.Load(); got != 1 {
					t.Fatalf("auto-start calls = %d; want 1", got)
				}
			})
		}
	})

	t.Run("non-default symlink plus dotdot does not auto-start", func(t *testing.T) {
		root := newShortHerdrHome(t)
		home := filepath.Join(root, "home")
		otherSub := filepath.Join(root, "other", "sub")
		for _, dir := range []string{filepath.Join(home, ".config/herdr"), otherSub} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(otherSub, filepath.Join(home, "link")); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOME", home)
		t.Setenv("COLLIE_NO_AUTO_HERDR", "")

		var starts atomic.Int32
		startHerdrServerFn = func() bool {
			starts.Add(1)
			return true
		}

		// Lexically cleans to <home>/.config/herdr/herdr.sock, but resolves to
		// <root>/other/.config/herdr/herdr.sock or <root>/other/herdr.sock through the symlink.
		if err := os.Symlink(otherSub, filepath.Join(home, ".config/herdr/link")); err != nil {
			t.Fatal(err)
		}
		for _, tricky := range []string{
			filepath.Join(home, "link") + "/../.config/herdr/herdr.sock",
			filepath.Join(home, ".config/herdr/link") + "/../herdr.sock",
		} {
			conn, err := dialHerdr(context.Background(), tricky)
			if conn != nil {
				conn.Close()
				t.Fatalf("expected nil conn for symlink+dotdot non-default socket %q", tricky)
			}
			if !errors.Is(err, syscall.ENOENT) {
				t.Fatalf("dial(%q) err = %v; want ENOENT", tricky, err)
			}
		}
		if got := starts.Load(); got != 0 {
			t.Fatalf("auto-start calls = %d; want 0", got)
		}
	})

	t.Run("default socket via parent dir symlink alias auto-starts", func(t *testing.T) {
		root := newShortHerdrHome(t)
		home := filepath.Join(root, "home")
		confDir := filepath.Join(home, ".config/herdr")
		if err := os.MkdirAll(confDir, 0o700); err != nil {
			t.Fatal(err)
		}
		aliasDir := filepath.Join(root, "herdr-alias")
		if err := os.Symlink(confDir, aliasDir); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOME", home)
		t.Setenv("COLLIE_NO_AUTO_HERDR", "")

		var starts atomic.Int32
		startHerdrServerFn = func() bool {
			starts.Add(1)
			listenFakeHerdrSocket(t, defaultHerdrSocket(home))
			return true
		}

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		conn, err := dialHerdr(ctx, filepath.Join(aliasDir, "herdr.sock"))
		if err != nil {
			t.Fatalf("dialHerdr via parent dir symlink alias: %v", err)
		}
		conn.Close()
		if got := starts.Load(); got != 1 {
			t.Fatalf("auto-start calls = %d; want 1", got)
		}
	})

	t.Run("non-default missing dir plus dotdot does not auto-start", func(t *testing.T) {
		home := newShortHerdrHome(t)
		t.Setenv("HOME", home)
		t.Setenv("COLLIE_NO_AUTO_HERDR", "")

		var starts atomic.Int32
		startHerdrServerFn = func() bool {
			starts.Add(1)
			return true
		}

		tricky := filepath.Join(home, "nope") + "/../.config/herdr/herdr.sock"
		conn, err := dialHerdr(context.Background(), tricky)
		if conn != nil {
			conn.Close()
			t.Fatal("expected nil conn for missing-dir+dotdot socket")
		}
		if !errors.Is(err, syscall.ENOENT) {
			t.Fatalf("err = %v; want ENOENT", err)
		}
		if got := starts.Load(); got != 0 {
			t.Fatalf("auto-start calls = %d; want 0", got)
		}
	})

	t.Run("default socket stale refused socket auto-starts", func(t *testing.T) {
		home := newShortHerdrHome(t)
		t.Setenv("HOME", home)
		t.Setenv("COLLIE_NO_AUTO_HERDR", "")
		sock := defaultHerdrSocket(home)
		if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		ln.(*net.UnixListener).SetUnlinkOnClose(false)
		ln.Close()

		var starts atomic.Int32
		startHerdrServerFn = func() bool {
			starts.Add(1)
			os.Remove(sock)
			listenFakeHerdrSocket(t, sock)
			return true
		}

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		conn, err := dialHerdr(ctx, sock)
		if err != nil {
			t.Fatalf("dialHerdr stale default socket: %v", err)
		}
		conn.Close()
		if got := starts.Load(); got != 1 {
			t.Fatalf("auto-start calls = %d; want 1", got)
		}
	})
}
