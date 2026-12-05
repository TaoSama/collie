package collie

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The model an alias actually runs, for showing it: what it pins, else what
// the configuration it points the agent at says, with Claude's family
// aliases ("sonnet") followed to what the alias remaps them to.

// aliasRuns is that model, or "" when only the agent's own default is known.
func aliasRuns(home string, a *LauncherAlias) string {
	env := func(k string) string {
		if v := a.rawEnv[k]; v != "" && !strings.HasPrefix(v, "$") {
			return expandIn(home, v)
		}
		return ""
	}
	model := a.Model
	switch a.Kind {
	case "claude":
		cfg := claudeSettingsAt(cmp.Or(env("CLAUDE_CONFIG_DIR"), claudeRoot(home)))
		model = cmp.Or(model, cfg.Model)
		base, oneM := strings.CutSuffix(model, "[1m]")
		if bareAlias.MatchString(base) {
			k := "ANTHROPIC_DEFAULT_" + strings.ToUpper(base) + "_MODEL"
			if to := cmp.Or(a.rawEnv[k], cfg.Env[k]); to != "" && !strings.HasPrefix(to, "$") {
				model = to
				if oneM && !strings.HasSuffix(to, "[1m]") {
					model += "[1m]"
				}
			}
		}
	case "agy":
		if model == "" {
			// The list as last asked: asking takes longer than the hub waits.
			list, id := agyKnownVariants(), ""
			if v := flagValue(a.launchArgs(), "--settings"); v != "" {
				id = agySettingsModel(home, v, list)
			}
			model, _ = agySplit(cmp.Or(id, agyDefault(home, list)))
		}
	case "codex":
		if model == "" {
			model = codexConfigModel(filepath.Join(cmp.Or(env("CODEX_HOME"), codexRoot(home)), "config.toml"), flagValue(a.launchArgs(), "-p", "--profile"))
		}
	}
	return model
}

// claudeSettingsAt reads settings.json in a Claude Code config directory.
func claudeSettingsAt(root string) claudeSettings {
	return claudeSettingsFile(filepath.Join(root, "settings.json"))
}

func claudeSettingsFile(path string) claudeSettings {
	var c claudeSettings
	if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &c) == nil {
		return c
	}
	return claudeSettings{}
}

// flagValue: the value a command line gives a flag under any of its names
// ("-p x", "--profile=x").
func flagValue(args []string, names ...string) string {
	for i, w := range args {
		if f, v, ok := strings.Cut(w, "="); ok && slices.Contains(names, f) {
			return v
		}
		if slices.Contains(names, w) && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// codexConfigModel: the model in Codex's config.toml, the profile's when it
// sets one, else the top-level one.
func codexConfigModel(file, profile string) string {
	return codexConfigValue(file, profile, codexModelKey)
}

func codexConfigValue(file, profile, key string) string {
	b, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	top, prof, section := "", "", ""
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "[") {
			section = strings.Trim(l, "[] ")
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok || strings.TrimSpace(k) != key {
			continue
		}
		switch section {
		case "":
			top = tomlString(v)
		case "profiles." + profile:
			prof = tomlString(v)
		}
	}
	if profile != "" && prof != "" {
		return prof
	}
	return top
}
