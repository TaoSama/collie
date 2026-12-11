package collie

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

// This file owns the deterministic regex (RE2) path of semantic message rules:
// pattern readiness, the per-rule compiled matcher and the zero-token hook that
// stands in for the small-model classifier. Go's regexp is RE2-based, so pattern
// matching cannot catastrophically backtrack. LLM-based semantic rules and their
// config/validation stay in ext_watch_semantic.go.

var leadingAtMentionRe = regexp.MustCompile(`^(?:@\S+\s*)+`)

// directFilterReady reports whether a deterministic filter rule carries a
// compilable pattern, so it can run without any model provider.
func directFilterReady(cfg WatchSemanticConfig) bool {
	if !cfg.isDirectFilter() {
		return false
	}
	if strings.TrimSpace(cfg.FilterPattern) == "" {
		return false
	}
	_, err := regexp.Compile(cfg.FilterPattern)
	return err == nil
}

// compileDirectFilterRe builds the cached RE2 matcher for a regex rule, or
// nil for LLM rules / empty or invalid patterns. The compiled pointer is
// read-only and safe to share across rule clones.
func compileDirectFilterRe(sem map[string]any) *regexp.Regexp {
	cfg := parseWatchSemanticConfig(sem)
	if !cfg.isDirectFilter() || strings.TrimSpace(cfg.FilterPattern) == "" {
		return nil
	}
	re, err := regexp.Compile(cfg.FilterPattern)
	if err != nil {
		return nil
	}
	return re
}

// evalDirectWatchFilter is the zero-token IngressSemanticHook used in place of
// the small-model classifier: the RE2 pattern is tested against the message
// body (and the same body with leading @-mentions stripped), and a match is an
// immediate wake while anything else is ignored.
func evalDirectWatchFilter(_ context.Context, r ExtWatchRule, ev IngressEvent) (IngressSemanticResult, error) {
	cfg := parseWatchSemanticConfig(r.Semantic)
	// Defense in depth: this hook is only ever resolved for deterministic regex
	// rules. Refuse anything else so an LLM rule can never be matched by an empty
	// pattern if a dispatch ever routes it here by mistake.
	if !cfg.isDirectFilter() {
		return IngressSemanticResult{}, fmt.Errorf("正则判别器被错误用于非正则规则 %q", cfg.FilterMode)
	}
	re := r.compiledDirectRe
	if re == nil {
		// Rules loaded before the cache existed still compile on demand.
		var err error
		re, err = regexp.Compile(cfg.FilterPattern)
		if err != nil {
			return IngressSemanticResult{}, fmt.Errorf("正则表达式无效：%w", err)
		}
	}
	body := strings.TrimSpace(firstNonEmpty(ev.Text, ev.Preview))
	candidates := make([]string, 0, 2)
	if body != "" {
		candidates = append(candidates, body)
		if stripped := strings.TrimSpace(leadingAtMentionRe.ReplaceAllString(body, "")); stripped != "" && stripped != body {
			candidates = append(candidates, stripped)
		}
	}
	for _, cand := range candidates {
		if re.MatchString(cand) {
			return IngressSemanticResult{Verdict: watchActionWake, Summary: "正则规则命中"}, nil
		}
	}
	return IngressSemanticResult{Verdict: watchActionIgnore, Summary: "未命中正则规则，已跳过（0 模型消耗）"}, nil
}
