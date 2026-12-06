package main

import (
	"context"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCLICommandDispatch(t *testing.T) {
	if os.Getenv("COLLIE_TEST_CLI") == "1" {
		os.Args = append(os.Args[:1:1], flag.Args()...)
		flag.CommandLine = flag.NewFlagSet(os.Args[0], flag.ExitOnError)
		flag.CommandLine.Usage = func() { flag.Usage() }
		main()
		return
	}

	for _, tc := range []struct {
		name string
		args []string
		code int
		want string
	}{
		{"unknown", []string{"alias"}, 2, `unknown command "alias"`},
		{"unknown help", []string{"alias", "--help"}, 2, `unknown command "alias"`},
		{"unknown after hub flag", []string{"--addr", "invalid-address", "alias"}, 2, `unknown command "alias"`},
		{"long help", []string{"--help"}, 0, "usage: collie"},
		{"short help", []string{"-h"}, 0, "usage: collie"},
		{"serve help", []string{"serve", "--help"}, 0, "usage: collie"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			dir := filepath.Join(home, ".collie")
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			args := append([]string{"-test.run=^TestCLICommandDispatch$", "--"}, tc.args...)
			cmd := exec.CommandContext(ctx, os.Args[0], args...)
			cmd.Env = []string{
				"COLLIE_TEST_CLI=1",
				"HOME=" + home,
				"COLLIE_HOME=" + dir,
				"COLLIE_ADDR=invalid-address",
			}
			out, err := cmd.CombinedOutput()
			code := 0
			if err != nil {
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) {
					t.Fatalf("run collie %v: %v", tc.args, err)
				}
				code = exitErr.ExitCode()
			}
			if code != tc.code || !strings.Contains(string(out), tc.want) {
				t.Errorf("collie %v exited %d, want %d and %q in output:\n%s", tc.args, code, tc.code, tc.want, out)
			}
			if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("hub data directory must be absent: stat %s: %v", dir, err)
			}
		})
	}
}
