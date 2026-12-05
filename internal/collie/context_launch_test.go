package collie

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestClaudeSessionContextUsesLaunch(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	writeFiles(t, dir, map[string]string{"session.jsonl": `{"type":"assistant","requestedModel":"claude-sonnet-4-6","message":{"model":"claude-sonnet-4-6","usage":{"input_tokens":2000,"cache_read_input_tokens":38000}}}
`})
	s := &Server{home: t.TempDir()}
	t.Setenv("CLAUDE_CODE_DISABLE_1M_CONTEXT", "1")
	t.Setenv("CLAUDE_CODE_AUTO_COMPACT_WINDOW", "100000")
	t.Setenv("CLAUDE_AUTOCOMPACT_PCT_OVERRIDE", "50")
	const oneM = "claude-sonnet-4-6[1m]"
	for _, tc := range []struct {
		name   string
		args   []string
		env    map[string]string
		window int
	}{
		{"launch suffix stripped in the log", []string{"--model", oneM}, nil, 1_000_000},
		{"alias environment", []string{"--model", oneM}, map[string]string{"CLAUDE_CODE_AUTO_COMPACT_WINDOW": "500000", "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE": "95"}, 475_000},
		{"beta flag", []string{"--betas", claudeExtendedBeta}, nil, 1_000_000},
		{"launch flag", []string{"--model", oneM, "--autocompact", "500k"}, nil, 500_000},
		{"disable 1M", []string{"--model", oneM, "--autocompact", "500k"}, map[string]string{"CLAUDE_CODE_DISABLE_1M_CONTEXT": "1"}, 200_000},
		{"disabled compaction", []string{"--model", oneM, "--autocompact", "500k"}, map[string]string{"DISABLE_COMPACT": "1"}, 1_000_000},
		{"switched model", []string{"--model", "claude-opus-4-6[1m]"}, nil, 200_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := s.usageFromLaunch(path, "claude", "", 0, &procLaunch{args: tc.args, env: tc.env})
			if u.Used != 40_000 || u.Window != tc.window {
				t.Fatalf("usage = %+v, want 40000/%d", u, tc.window)
			}
		})
	}
}

func TestClaudeNativeExtendedContext(t *testing.T) {
	s := &Server{home: t.TempDir()}
	for _, model := range []string{"claude-opus-5-5", "claude-fable-5-2", "claude-haiku-5-5", "claude-sonnet-5"} {
		u := s.claudeContext(ctxUsage{Model: model}, &procLaunch{}, "")
		if u.Window != 1_000_000 {
			t.Errorf("%s window = %d", model, u.Window)
		}
	}
}

func TestCodexContextUsesRolloutAndCompactionConfig(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"config.toml": "model_catalog_json = 'models.json'\nmodel_context_window = 500_000\n[profiles.short]\nmodel_auto_compact_token_limit = 300_000\n",
		"models.json": `{"models":[{"slug":"test-model","context_window":400000,"max_context_window":500000,"effective_context_window_percent":95,"auto_compact_token_limit":420000}]}`,
		"rollout.jsonl": `{"type":"turn_context","payload":{"model":"test-model"}}
{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":47500},"model_context_window":475000}}}
`,
	})
	s := &Server{home: t.TempDir()}
	for _, tc := range []struct {
		name   string
		args   []string
		window int
	}{
		{"catalog default", nil, 420_000},
		{"selected profile", []string{"--profile=short"}, 300_000},
		{"CLI override", []string{"-p", "short", "-c", "model_auto_compact_token_limit=525000"}, 450_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := s.usageFromLaunch(filepath.Join(dir, "rollout.jsonl"), "codex", t.TempDir(), 0, &procLaunch{args: tc.args, env: map[string]string{"CODEX_HOME": dir}})
			if u.Used != 47_500 || u.Window != tc.window || u.Pct() != 47_500*100/tc.window {
				t.Fatalf("usage = %+v, wanted 47500/%d", u, tc.window)
			}
		})
	}
}

func TestPaneContextUsesSessionConfigDirectory(t *testing.T) {
	s := &Server{home: t.TempDir()}
	for _, kind := range []string{"claude", "codex"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			var key, path, transcript string
			var want int
			switch kind {
			case "claude":
				key, path, want = "CLAUDE_CONFIG_DIR", "projects/sample/session.jsonl", 350_000
				transcript = `{"type":"assistant","message":{"model":"claude-opus-5-5","usage":{"input_tokens":1234}}}` + "\n"
				writeFiles(t, dir, map[string]string{"settings.json": `{"autoCompactWindow":450000,"modelSettings":{"CLAUDE-OPUS-5-5[1M]":{"autoCompactWindow":350000}}}`})
				writeFiles(t, filepath.Join(dir, ".claude"), map[string]string{"settings.json": `{"autoCompactWindow":null}`})
			case "codex":
				key, path, want = "CODEX_HOME", "sessions/2026/12/02/rollout-fixture-session.jsonl", 400_000
				transcript = `{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":1234},"model_context_window":475000}}}` + "\n"
				writeFiles(t, dir, map[string]string{"config.toml": "profile = 'short'\n[profiles.short]\nmodel_auto_compact_token_limit = 400000\n"})
			}
			writeFiles(t, dir, map[string]string{path: transcript})
			s.contextLaunches.Store("pane", contextLaunch{pid: os.Getpid(), kind: kind, session: "session", at: time.Now(), launch: &procLaunch{env: map[string]string{key: dir}}})
			if launch := s.paneLaunch(t.Context(), "pane", kind, ""); launch == nil || launch.env[key] != dir {
				t.Fatalf("launch without a session ID = %+v", launch)
			}
			for range 2 {
				gotPath, u := s.paneContext(t.Context(), kind, "session", "pane", dir, 0)
				if wantPath := filepath.Join(dir, path); gotPath != wantPath || u.Window != want || u.Used != 1234 {
					t.Fatalf("path = %q, usage = %+v; want %q and 1234/%d", gotPath, u, wantPath, want)
				}
			}
		})
	}
}

func TestContextConfigCacheInvalidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	writeFiles(t, dir, map[string]string{"config.toml": "model_context_window = 500000\n"})
	value := func() string { return readCodexConfig(path).value("", "model_context_window") }
	if got := value(); got != "500000" {
		t.Fatalf("initial value = %q", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFiles(t, dir, map[string]string{"config.toml": "model_context_window = 600000\n"})
	if err := os.Chtimes(path, info.ModTime(), info.ModTime().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if got := value(); got != "600000" {
		t.Fatalf("after mtime change = %q", got)
	}
	writeFiles(t, dir, map[string]string{"config.toml": "model_context_window = 700000\n\n"})
	mtime := info.ModTime().Add(time.Second)
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	if got := value(); got != "700000" {
		t.Fatalf("after size change = %q", got)
	}
}

func TestContextPrefersOuterCLIProcess(t *testing.T) {
	group := []proc{{pid: 13, args: []string{"/bin/codex"}}, {pid: 11, args: []string{"node", "/bin/codex.js", "-c", "model_context_window=500000"}}}
	tree := map[int]*proc{0: {pid: 0}, 2: {pid: 2}, 11: {pid: 11, ppid: 2}, 12: {pid: 12, ppid: 11}, 13: {pid: 13, ppid: 12}}
	if got := outerForeground(group, tree); got == nil || got.pid != 11 {
		t.Fatalf("wrapped launch: %+v", got)
	}
	tree[13].ppid = 2
	if got := outerForeground(group, tree); got != nil {
		t.Fatalf("chose one of two unrelated launches: %+v", got)
	}
}
