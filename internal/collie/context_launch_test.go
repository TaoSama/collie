package collie

import (
	"path/filepath"
	"testing"
)

func TestClaudeSessionContextUsesLaunch(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	writeFiles(t, dir, map[string]string{"session.jsonl": `{"type":"assistant","requestedModel":"claude-sonnet-4-6","message":{"model":"claude-sonnet-4-6","usage":{"input_tokens":2000,"cache_read_input_tokens":38000}}}
`})
	s := &Server{home: t.TempDir()}
	const oneM = "claude-sonnet-4-6[1m]"
	for _, tc := range []struct {
		name                        string
		args                        []string
		env                         map[string]string
		window, compact, compactPct int
	}{
		{"launch suffix stripped in the log", []string{"--model", oneM}, nil, 1_000_000, 0, 0},
		{"alias environment", []string{"--model", oneM}, map[string]string{"CLAUDE_CODE_AUTO_COMPACT_WINDOW": "500000", "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE": "95"}, 1_000_000, 500_000, 95},
		{"beta flag", []string{"--betas", claudeExtendedBeta}, nil, 1_000_000, 0, 0},
		{"launch flag", []string{"--model", oneM, "--autocompact", "500k"}, nil, 1_000_000, 500_000, 0},
		{"disable 1M", []string{"--model", oneM, "--autocompact", "500k"}, map[string]string{"CLAUDE_CODE_DISABLE_1M_CONTEXT": "1"}, 200_000, 200_000, 0},
		{"disabled compaction", []string{"--model", oneM, "--autocompact", "500k"}, map[string]string{"DISABLE_COMPACT": "1"}, 1_000_000, 0, 0},
		{"switched model", []string{"--model", "claude-opus-4-6[1m]"}, nil, 200_000, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := s.usageFromLaunch(path, "claude", "", 0, &procLaunch{args: tc.args, env: tc.env})
			if u.Used != 40_000 || u.Window != tc.window || u.Compact != tc.compact || u.CompactPct != tc.compactPct {
				t.Fatalf("usage = %+v, want 40000/%d, compact %d at %d%%", u, tc.window, tc.compact, tc.compactPct)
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

func TestCodexContextKeepsRolloutWindowAndResolvesCompaction(t *testing.T) {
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
		name    string
		args    []string
		compact int
	}{
		{"catalog default", nil, 420_000},
		{"selected profile", []string{"--profile=short"}, 300_000},
		{"CLI override", []string{"-p", "short", "-c", "model_auto_compact_token_limit=525000"}, 450_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := s.usageFromLaunch(filepath.Join(dir, "rollout.jsonl"), "codex", dir, 0, &procLaunch{args: tc.args, env: map[string]string{"CODEX_HOME": dir}})
			if u.Used != 47_500 || u.Window != 475_000 || u.Compact != tc.compact || u.Pct() != 10 {
				t.Fatalf("usage = %+v, wanted 47500/475000, compact %d", u, tc.compact)
			}
		})
	}
}
