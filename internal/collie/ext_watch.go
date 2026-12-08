package collie

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Unified ingress watcher and semantic message trigger engine.
//
// Deterministic watches (kind='watch') and persistent small-model message
// trigger rules (kind='rule', action='semantic') share the ext_watch_rules /
// ext_watch_hits tables, the IngressSemanticHook seam, and the single ingress
// funnel (evalIngressInTxLocked).

const (
	watchSource = "watch"

	watchKindWatch = "watch"
	watchKindRule  = "rule"

	watchActionNotify   = "notify"
	watchActionWake     = "wake"
	watchActionSemantic = "semantic"
	watchActionIgnore   = "ignore"

	watchScopeAll   = "all"
	watchScopeDM    = "dm"
	watchScopeGroup = "group"
	watchScopeDoc   = "doc"

	watchReplyModeApproval = "approval"
	watchReplyModeAuto     = "auto"

	watchVerdictPending = "pending"
	watchVerdictSkip    = "skip"
	watchVerdictHit     = "hit"
	watchVerdictError   = "error"

	watchReplyKindAuto     = "auto"
	watchReplyKindApproved = "approved"

	watchRegexMaxLen      = 512
	watchCreatedSkew      = 2 * time.Second
	watchSemanticMaxConc  = 4
	watchHitsDefaultLimit = 50
	watchHitsMaxLimit     = 200
)

const extWatchSchema = `
CREATE TABLE IF NOT EXISTS ext_watch_rules (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL DEFAULT 'watch',
    channel TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 1,
    once INTEGER NOT NULL DEFAULT 0,
    expires_at INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0,
    data TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS ext_watch_rules_active ON ext_watch_rules(enabled, channel, expires_at);
CREATE TABLE IF NOT EXISTS ext_watch_hits (
    rule_id TEXT NOT NULL,
    msg_key TEXT NOT NULL,
    at INTEGER NOT NULL,
    action TEXT NOT NULL DEFAULT '',
    trigger_id TEXT NOT NULL DEFAULT '',
    verdict TEXT NOT NULL DEFAULT 'hit',
    reply_kind TEXT NOT NULL DEFAULT '',
    latency_ms INTEGER NOT NULL DEFAULT 0,
    summary TEXT NOT NULL DEFAULT '',
    source_label TEXT NOT NULL DEFAULT '',
    msg_preview TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (rule_id, msg_key)
);
CREATE INDEX IF NOT EXISTS ext_watch_hits_at ON ext_watch_hits(at);
CREATE INDEX IF NOT EXISTS idx_ext_watch_hits_rule_time ON ext_watch_hits(rule_id, created_at);
`

func migrateExtWatchHits(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(ext_watch_hits)`)
	if err != nil {
		return err
	}
	cols := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err == nil {
			cols[name] = true
		}
	}
	rows.Close()

	alters := []struct {
		col string
		sql string
	}{
		{"verdict", `ALTER TABLE ext_watch_hits ADD COLUMN verdict TEXT NOT NULL DEFAULT 'hit'`},
		{"reply_kind", `ALTER TABLE ext_watch_hits ADD COLUMN reply_kind TEXT NOT NULL DEFAULT ''`},
		{"latency_ms", `ALTER TABLE ext_watch_hits ADD COLUMN latency_ms INTEGER NOT NULL DEFAULT 0`},
		{"summary", `ALTER TABLE ext_watch_hits ADD COLUMN summary TEXT NOT NULL DEFAULT ''`},
		{"source_label", `ALTER TABLE ext_watch_hits ADD COLUMN source_label TEXT NOT NULL DEFAULT ''`},
		{"msg_preview", `ALTER TABLE ext_watch_hits ADD COLUMN msg_preview TEXT NOT NULL DEFAULT ''`},
		{"created_at", `ALTER TABLE ext_watch_hits ADD COLUMN created_at INTEGER NOT NULL DEFAULT 0`},
	}
	for _, a := range alters {
		if !cols[a.col] {
			if _, err := db.Exec(a.sql); err != nil {
				return fmt.Errorf("migrate ext_watch_hits.%s: %w", a.col, err)
			}
		}
	}
	_, err = db.Exec(`CREATE INDEX IF NOT EXISTS idx_ext_watch_hits_rule_time ON ext_watch_hits(rule_id, created_at)`)
	return err
}

// WatchFilter defines deterministic, zero-token matching criteria for an
// incoming external message.
type WatchFilter struct {
	Channel  string   `json:"channel,omitempty"`
	Scope    string   `json:"scope,omitempty"`  // "" / all | dm | group | doc
	Scopes   []string `json:"scopes,omitempty"` // multi-select: dm | group | doc
	Thread   string   `json:"thread,omitempty"`
	Chats    []string `json:"chats,omitempty"` // chat IDs, conv IDs (<ext>:<chat>), or exact chat names
	Topic    string   `json:"topic,omitempty"`
	Senders  []string `json:"senders,omitempty"`
	AtMe     bool     `json:"at_me,omitempty"`
	Keywords []string `json:"keywords,omitempty"`
	Regex    string   `json:"regex,omitempty"`
}

// WatchSemanticConfig is the minimal 4-field rule semantic payload stored
// inside ExtWatchRule.Semantic.
type WatchSemanticConfig struct {
	ProviderID      string `json:"provider_id"`
	Model           string `json:"model"`
	FilterPrompt    string `json:"filter_prompt"`
	LLMPrompt       string `json:"llm_prompt"`
	ReplyMode       string `json:"reply_mode"`                  // "approval" | "auto"
	IncludeAIFooter *bool  `json:"include_ai_footer,omitempty"` // default true
}

func (c WatchSemanticConfig) includeAIFooter() bool {
	return c.IncludeAIFooter == nil || *c.IncludeAIFooter
}

// ExtWatchRule is one persisted zero-token watch or semantic trigger rule.
type ExtWatchRule struct {
	ID            string         `json:"id"`
	Kind          string         `json:"kind"` // watch | rule
	Name          string         `json:"name,omitempty"`
	Filter        WatchFilter    `json:"filter"`
	Action        string         `json:"action"` // notify | wake | semantic | ignore
	Target        string         `json:"target,omitempty"`
	TargetThread  string         `json:"target_thread,omitempty"`
	Note          string         `json:"note,omitempty"`
	Once          bool           `json:"once,omitempty"`
	IncludeSelf   bool           `json:"include_self,omitempty"`
	Enabled       bool           `json:"enabled"`
	Owner         string         `json:"owner,omitempty"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
	ExpiresAt     time.Time      `json:"expires_at,omitzero"`
	LastHitAt     time.Time      `json:"last_hit_at,omitzero"`
	HitCount      int            `json:"hit_count,omitempty"`
	LinkedTimerID string         `json:"linked_timer_id,omitempty"`
	Semantic      map[string]any `json:"semantic,omitempty"`

	compiledRe *regexp.Regexp
}

// WatchStats holds the 4 core metrics for a rule or global aggregate.
type WatchStats struct {
	Consumed      int     `json:"consumed"`
	Matched       int     `json:"matched"`
	AutoReplied   int     `json:"auto_replied"`
	ManualReplied int     `json:"manual_replied"`
	SavedPct      float64 `json:"saved_pct"`
}

func (s *WatchStats) computeSavedPct() {
	if s.Consumed <= 0 {
		s.SavedPct = 0
		return
	}
	pct := (1 - float64(s.Matched)/float64(s.Consumed)) * 100
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	s.SavedPct = math.Round(pct*10) / 10
}

// WatchHitDetail is one recent hit/skip/error ledger row for UI inspection.
type WatchHitDetail struct {
	RuleID      string `json:"rule_id"`
	MsgKey      string `json:"msg_key"`
	Verdict     string `json:"verdict"` // skip | hit | error
	ReplyKind   string `json:"reply_kind,omitempty"`
	LatencyMs   int64  `json:"latency_ms"`
	Summary     string `json:"summary,omitempty"`
	SourceLabel string `json:"source_label,omitempty"`
	MsgPreview  string `json:"msg_preview,omitempty"`
	TriggerID   string `json:"trigger_id,omitempty"`
	CreatedAt   int64  `json:"created_at"` // unix milliseconds
}

// IngressEvent is the normalized view of an incoming extension message or
// document comment evaluated by the unified ingress pipeline.
type IngressEvent struct {
	Channel        string
	ConvID         string
	Chat           string
	ChatName       string
	ChatKind       string
	Topic          string
	Thread         string
	MsgID          string
	MsgKey         string
	Sender         string
	SenderName     string
	Text           string
	Quote          string
	Preview        string
	AtMe           bool
	FromYou        bool
	Ours           bool
	Live           bool
	At             time.Time
	InboxHref      string
	BotAllowed     bool
	BotDedicated   bool
	LarkReq        *larkRequest
	LarkAuthorized bool
}

// IngressSemanticResult is the outcome returned by a Layer-1 semantic hook.
type IngressSemanticResult struct {
	Verdict   string // "ignore" | "notify" | "wake"
	Summary   string
	Note      string
	LatencyMs int64
}

// IngressSemanticHook is the extension seam for Layer-1 small-model semantic
// classification on rules with Action == watchActionSemantic.
type IngressSemanticHook func(ctx context.Context, rule ExtWatchRule, event IngressEvent) (IngressSemanticResult, error)

type watchSemanticDispatch struct {
	rule      ExtWatchRule
	event     IngressEvent
	claimedAt time.Time
}

type ingressEvalResult struct {
	suppressLegacy bool
	ruleUpdates    map[string]*ExtWatchRule
	triggers       []*Trigger
	threads        map[string]*Thread
	entries        []*Entry
	notices        []notice
	semantic       []watchSemanticDispatch
}

func (f WatchFilter) clone() WatchFilter {
	cp := f
	cp.Scopes = slices.Clone(f.Scopes)
	cp.Chats = slices.Clone(f.Chats)
	cp.Senders = slices.Clone(f.Senders)
	cp.Keywords = slices.Clone(f.Keywords)
	return cp
}

func (r *ExtWatchRule) clone() *ExtWatchRule {
	if r == nil {
		return nil
	}
	cp := *r
	cp.Filter = r.Filter.clone()
	if r.Semantic != nil {
		if b, err := json.Marshal(r.Semantic); err == nil {
			var m map[string]any
			if json.Unmarshal(b, &m) == nil {
				cp.Semantic = m
			}
		}
	}
	return &cp
}

func cleanStringList(items []string) []string {
	var out []string
	for _, s := range items {
		s = strings.TrimSpace(s)
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func normalizeWatchScopes(scopes []string) []string {
	var out []string
	for _, raw := range scopes {
		s := strings.ToLower(strings.TrimSpace(raw))
		switch s {
		case watchScopeDM, watchScopeGroup, watchScopeDoc:
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		case "groups":
			if !slices.Contains(out, watchScopeGroup) {
				out = append(out, watchScopeGroup)
			}
		}
	}
	return out
}

func parseWatchSemanticConfig(m map[string]any) WatchSemanticConfig {
	var cfg WatchSemanticConfig
	if m == nil {
		cfg.ReplyMode = watchReplyModeApproval
		return cfg
	}
	if v, ok := m["provider_id"].(string); ok {
		cfg.ProviderID = strings.TrimSpace(v)
	}
	if v, ok := m["model"].(string); ok {
		cfg.Model = strings.TrimSpace(v)
	}
	if v, ok := m["filter_prompt"].(string); ok {
		cfg.FilterPrompt = strings.TrimSpace(v)
	}
	if v, ok := m["llm_prompt"].(string); ok {
		cfg.LLMPrompt = strings.TrimSpace(v)
	}
	if v, ok := m["reply_mode"].(string); ok {
		v = strings.TrimSpace(v)
		if v == watchReplyModeAuto || v == watchReplyModeApproval {
			cfg.ReplyMode = v
		}
	}
	if cfg.ReplyMode == "" {
		cfg.ReplyMode = watchReplyModeApproval
	}
	if v, ok := m["include_ai_footer"].(bool); ok {
		b := v
		cfg.IncludeAIFooter = &b
	}
	return cfg
}

func sanitizeWatchSemanticMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	cfg := parseWatchSemanticConfig(m)
	return map[string]any{
		"provider_id":       cfg.ProviderID,
		"model":             cfg.Model,
		"filter_prompt":     cfg.FilterPrompt,
		"llm_prompt":        cfg.LLMPrompt,
		"reply_mode":        cfg.ReplyMode,
		"include_ai_footer": cfg.includeAIFooter(),
	}
}

func watchChatMatches(chats []string, ev IngressEvent) bool {
	for _, c := range chats {
		if c == ev.Chat || c == ev.ConvID || (ev.ChatName != "" && c == ev.ChatName) {
			return true
		}
	}
	return false
}

func (f WatchFilter) matches(ev IngressEvent, re *regexp.Regexp) bool {
	if f.Channel != "" && ev.Channel != f.Channel {
		return false
	}
	if f.Thread != "" && ev.Thread != f.Thread {
		return false
	}
	if f.Topic != "" && ev.Topic != f.Topic {
		return false
	}
	if ev.ChatKind == chatSelf {
		return false
	}
	if f.AtMe && !ev.AtMe {
		return false
	}
	if len(f.Scopes) > 0 {
		scopeMatched := false
		for _, sc := range f.Scopes {
			switch sc {
			case watchScopeDM:
				if ev.ChatKind == "dm" {
					scopeMatched = true
				}
			case watchScopeGroup:
				if ev.ChatKind == chatGroup && (f.Thread != "" || (len(f.Chats) > 0 && watchChatMatches(f.Chats, ev))) {
					scopeMatched = true
				}
			case watchScopeDoc:
				if ev.ChatKind == "doc" {
					scopeMatched = true
				}
			}
			if scopeMatched {
				break
			}
		}
		if !scopeMatched {
			return false
		}
	} else {
		switch f.Scope {
		case "", watchScopeAll:
			if len(f.Chats) > 0 && !watchChatMatches(f.Chats, ev) {
				return false
			}
		case watchScopeDM:
			if ev.ChatKind != "dm" {
				return false
			}
			if len(f.Chats) > 0 && !watchChatMatches(f.Chats, ev) {
				return false
			}
		case watchScopeGroup:
			if ev.ChatKind != chatGroup {
				return false
			}
			if f.Thread == "" && (len(f.Chats) == 0 || !watchChatMatches(f.Chats, ev)) {
				return false
			}
		case watchScopeDoc:
			if ev.ChatKind != "doc" {
				return false
			}
			if len(f.Chats) > 0 && !watchChatMatches(f.Chats, ev) {
				return false
			}
		default:
			return false
		}
	}
	if len(f.Senders) > 0 {
		senderOK := false
		for _, s := range f.Senders {
			if (ev.Sender != "" && s == ev.Sender) || (ev.SenderName != "" && s == ev.SenderName) {
				senderOK = true
				break
			}
		}
		if !senderOK {
			return false
		}
	}
	if len(f.Keywords) > 0 || re != nil {
		haystack := strings.TrimSpace(ev.Text + "\n" + ev.Quote + "\n" + ev.Preview)
		if len(f.Keywords) > 0 {
			low := strings.ToLower(haystack)
			kwOK := false
			for _, kw := range f.Keywords {
				if strings.Contains(low, strings.ToLower(kw)) {
					kwOK = true
					break
				}
			}
			if !kwOK {
				return false
			}
		}
		if re != nil && !re.MatchString(haystack) {
			return false
		}
	}
	return true
}
