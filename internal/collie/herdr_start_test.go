package collie

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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

func writeHerdrTestCommand(t *testing.T, dir, name, script string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}
