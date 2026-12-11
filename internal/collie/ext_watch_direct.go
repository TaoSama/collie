package collie

import (
	"context"
	"strings"
)

func directFilterCandidates(ev IngressEvent) []string {
	body := strings.TrimSpace(firstNonEmpty(ev.Text, ev.Preview))
	candidates := make([]string, 0, 2)
	if body != "" {
		candidates = append(candidates, body)
		if stripped := strings.TrimSpace(leadingAtMentionRe.ReplaceAllString(body, "")); stripped != "" && stripped != body {
			candidates = append(candidates, stripped)
		}
	}
	return candidates
}

func watchFilterSkipSummary(mode string) string {
	switch mode {
	case watchFilterModeExact:
		return "未命中完全匹配规则，已跳过（0 模型消耗）"
	case watchFilterModeRegex:
		return "未命中正则规则，已跳过（0 模型消耗）"
	default:
		return "小模型判定为噪音，已跳过（0 大模型消耗）"
	}
}

// evalExactWatchFilter compares the message with newline-delimited candidates.
// Both the message and candidates are trimmed; a group-leading mention is also
// tried without the mention so the same rule works in direct and group chats.
func evalExactWatchFilter(_ context.Context, r ExtWatchRule, ev IngressEvent) (IngressSemanticResult, error) {
	cfg := parseWatchSemanticConfig(r.Semantic)
	wanted := cleanStringList(strings.Split(cfg.FilterExact, "\n"))
	for _, candidate := range directFilterCandidates(ev) {
		for _, want := range wanted {
			if candidate == want {
				return IngressSemanticResult{Verdict: watchActionWake, Summary: "完全匹配命中"}, nil
			}
		}
	}
	return IngressSemanticResult{Verdict: watchActionIgnore, Summary: watchFilterSkipSummary(cfg.filterMode())}, nil
}
