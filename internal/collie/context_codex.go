package collie

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// The rollout's window already reflects Codex's model selection, config
// overrides, and headroom. The compaction limit is a separate budget.
func (s *Server) codexCompactWindow(cwd, model string, window int, launch *procLaunch) int {
	if window <= 0 || launch == nil {
		return 0
	}
	root := cmp.Or(launch.env["CODEX_HOME"], s.codexHome())
	profile := flagValue(launch.args, "-p", "--profile")
	overrides := map[string]string{}
	for i, arg := range launch.args {
		flag, value, inline := strings.Cut(arg, "=")
		if flag != "-c" && flag != "--config" {
			continue
		}
		if !inline && i+1 < len(launch.args) {
			value = launch.args[i+1]
		}
		if key, raw, ok := strings.Cut(value, "="); ok {
			overrides[strings.TrimSpace(key)] = tomlString(raw)
		}
	}
	config := func(key string) string {
		return cmp.Or(overrides[key], codexConfigValue(filepath.Join(root, "config.toml"), profile, key))
	}
	number := func(value string) int {
		n, _ := strconv.Atoi(strings.ReplaceAll(strings.TrimSpace(strings.SplitN(value, "#", 2)[0]), "_", ""))
		return n
	}

	limit := number(config("model_auto_compact_token_limit"))
	rawWindow := number(config("model_context_window"))
	path := config("model_catalog_json")
	if path != "" && !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	for _, path := range []string{path, filepath.Join(root, "models_cache.json")} {
		if path == "" {
			continue
		}
		var catalog struct {
			Models []struct {
				Slug      string `json:"slug"`
				Window    int    `json:"context_window"`
				MaxWindow int    `json:"max_context_window"`
				Compact   int    `json:"auto_compact_token_limit"`
				UsablePct *int   `json:"effective_context_window_percent"`
			} `json:"models"`
		}
		b, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(b, &catalog) != nil {
			continue
		}
		for _, m := range catalog.Models {
			if m.Slug != model {
				continue
			}
			raw := cmp.Or(rawWindow, m.Window, m.MaxWindow)
			if rawWindow > 0 && m.MaxWindow > 0 {
				raw = min(raw, m.MaxWindow)
			}
			percent := 95 // Codex's default when the model leaves headroom unspecified.
			if m.UsablePct != nil {
				percent = *m.UsablePct
			}
			if raw*percent/100 != window {
				continue // This catalog does not describe the recorded turn.
			}
			defaultLimit := raw * 9 / 10
			return min(defaultLimit, cmp.Or(limit, m.Compact, defaultLimit))
		}
	}
	// Below 90% of the usable window, a configured limit is also below
	// 90% of the full window, regardless of the catalog's reserved headroom.
	if limit > 0 && limit <= window*9/10 {
		return limit
	}
	return 0
}
