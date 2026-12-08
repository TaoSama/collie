package collie

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

var watchRandRead = rand.Read

func newWatchRuleID() (string, error) {
	var b [6]byte
	if _, err := watchRandRead(b[:]); err != nil {
		return "", fmt.Errorf("生成规则 ID 失败: %w", err)
	}
	return "w_" + hex.EncodeToString(b[:]), nil
}

func (sp *Super) loadWatches() error {
	var list []*ExtWatchRule
	err := loadRows(sp.db, `SELECT data FROM ext_watch_rules ORDER BY updated_at DESC, id ASC`, func(r *ExtWatchRule) {
		if r.Filter.Regex != "" {
			if compiled, cerr := regexp.Compile(r.Filter.Regex); cerr == nil {
				r.compiledRe = compiled
			}
		}
		r.Filter.Scopes = normalizeWatchScopes(r.Filter.Scopes)
		list = append(list, r)
	})
	if err != nil {
		return err
	}
	sp.mu.Lock()
	sp.watches = list
	if sp.semanticSem == nil {
		sp.semanticSem = make(chan struct{}, watchSemanticMaxConc)
	}
	sp.mu.Unlock()
	return nil
}

func writeWatchRule(w interface {
	Exec(string, ...any) (sql.Result, error)
}, r *ExtWatchRule) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	en := 0
	if r.Enabled {
		en = 1
	}
	once := 0
	if r.Once {
		once = 1
	}
	exp := int64(0)
	if !r.ExpiresAt.IsZero() {
		exp = r.ExpiresAt.Unix()
	}
	_, err = w.Exec(`INSERT INTO ext_watch_rules(id,kind,channel,enabled,once,expires_at,updated_at,data) VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET kind=excluded.kind, channel=excluded.channel, enabled=excluded.enabled,
		once=excluded.once, expires_at=excluded.expires_at, updated_at=excluded.updated_at, data=excluded.data`,
		r.ID, r.Kind, r.Filter.Channel, en, once, exp, r.UpdatedAt.Unix(), string(b))
	return err
}

func claimWatchHit(tx *sql.Tx, ruleID, msgKey, action, verdict, sourceLabel, msgPreview string, now time.Time) (bool, error) {
	res, err := tx.Exec(`INSERT OR IGNORE INTO ext_watch_hits(rule_id,msg_key,at,action,trigger_id,verdict,reply_kind,latency_ms,summary,source_label,msg_preview,created_at)
		VALUES(?,?,?,?,'',?,'',0,'',?,?,?)`,
		ruleID, msgKey, now.Unix(), action, verdict, clip(oneLine(sourceLabel), 120), clip(oneLine(msgPreview), 240), now.UnixMilli())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// WatchCreateSpec is the payload for creating a watch or semantic trigger rule.
type WatchCreateSpec struct {
	Kind         string         `json:"kind,omitempty"`
	Name         string         `json:"name,omitempty"`
	Filter       WatchFilter    `json:"filter"`
	Action       string         `json:"action,omitempty"`
	Target       string         `json:"target,omitempty"`
	TargetThread string         `json:"target_thread,omitempty"`
	Note         string         `json:"note,omitempty"`
	Once         bool           `json:"once,omitempty"`
	IncludeSelf  bool           `json:"include_self,omitempty"`
	Enabled      *bool          `json:"enabled,omitempty"`
	Owner        string         `json:"owner,omitempty"`
	Semantic     map[string]any `json:"semantic,omitempty"`
}

// WatchUpdateSpec is the partial update payload for an existing watch/rule.
type WatchUpdateSpec struct {
	Name         *string        `json:"name,omitempty"`
	Filter       *WatchFilter   `json:"filter,omitempty"`
	Action       *string        `json:"action,omitempty"`
	Target       *string        `json:"target,omitempty"`
	TargetThread *string        `json:"target_thread,omitempty"`
	Note         *string        `json:"note,omitempty"`
	Once         *bool          `json:"once,omitempty"`
	IncludeSelf  *bool          `json:"include_self,omitempty"`
	Enabled      *bool          `json:"enabled,omitempty"`
	Semantic     map[string]any `json:"semantic,omitempty"`
}

func validateAndNormalizeWatchRule(r *ExtWatchRule) error {
	if r.Kind == "" {
		r.Kind = watchKindWatch
	}
	if r.Kind != watchKindWatch && r.Kind != watchKindRule {
		return fmt.Errorf("invalid watch kind %q", r.Kind)
	}
	if r.Action == "" {
		if r.Kind == watchKindRule {
			r.Action = watchActionSemantic
		} else {
			r.Action = watchActionNotify
		}
	}
	switch r.Action {
	case watchActionNotify, watchActionWake, watchActionSemantic, watchActionIgnore:
	default:
		return fmt.Errorf("invalid watch action %q", r.Action)
	}
	r.Name = strings.TrimSpace(clip(r.Name, 120))
	r.Note = strings.TrimSpace(clip(r.Note, 400))
	r.Filter.Channel = strings.TrimSpace(r.Filter.Channel)
	r.Filter.Scope = strings.ToLower(strings.TrimSpace(r.Filter.Scope))
	r.Filter.Scopes = normalizeWatchScopes(r.Filter.Scopes)
	r.Filter.Chats = cleanStringList(r.Filter.Chats)
	r.Filter.Senders = cleanStringList(r.Filter.Senders)
	r.Filter.Keywords = cleanStringList(r.Filter.Keywords)
	r.Filter.Regex = strings.TrimSpace(r.Filter.Regex)
	if r.Filter.Regex != "" {
		if len(r.Filter.Regex) > watchRegexMaxLen {
			return fmt.Errorf("regex exceeds %d characters", watchRegexMaxLen)
		}
		compiled, err := regexp.Compile(r.Filter.Regex)
		if err != nil {
			return fmt.Errorf("invalid regex: %v", err)
		}
		r.compiledRe = compiled
	} else {
		r.compiledRe = nil
	}
	if r.Action == watchActionSemantic {
		r.Semantic = sanitizeWatchSemanticMap(r.Semantic)
		cfg := parseWatchSemanticConfig(r.Semantic)
		if len(r.Filter.Scopes) == 0 && r.Filter.Scope != "" {
			if r.Filter.Scope == watchScopeAll {
				return errors.New("请明确选择私聊或指定群聊范围")
			}
			r.Filter.Scopes = normalizeWatchScopes([]string{r.Filter.Scope})
			r.Filter.Scope = ""
		}
		if slices.Contains(r.Filter.Scopes, watchScopeDoc) || r.Filter.Scope == watchScopeDoc {
			return errors.New("消息触发规则暂不支持文档评论范围，请选择私聊或指定群聊")
		}
		if r.Kind == watchKindRule && r.Name == "" {
			return errors.New("规则名称不能为空")
		}
		if len(r.Filter.Scopes) == 0 {
			return errors.New("请至少选择一个作用会话范围")
		}
		if slices.Contains(r.Filter.Scopes, watchScopeGroup) && len(r.Filter.Chats) == 0 && r.Filter.Thread == "" {
			return errors.New("选择「指定群聊」时请至少勾选一个群聊")
		}
		if r.Kind == watchKindRule && cfg.FilterPrompt == "" {
			return errors.New("小模型判别提示词不能为空")
		}
	}
	return nil
}

func (sp *Super) addWatch(spec WatchCreateSpec) (*ExtWatchRule, error) {
	id, err := newWatchRuleID()
	if err != nil {
		return nil, err
	}
	now := sp.now()
	en := true
	if spec.Enabled != nil {
		en = *spec.Enabled
	}
	r := &ExtWatchRule{
		ID:           id,
		Kind:         spec.Kind,
		Name:         spec.Name,
		Filter:       spec.Filter.clone(),
		Action:       spec.Action,
		Target:       strings.TrimSpace(spec.Target),
		TargetThread: strings.TrimSpace(spec.TargetThread),
		Note:         spec.Note,
		Once:         spec.Once,
		IncludeSelf:  spec.IncludeSelf,
		Enabled:      en,
		Owner:        spec.Owner,
		CreatedAt:    now,
		UpdatedAt:    now,
		Semantic:     spec.Semantic,
	}
	if err := validateAndNormalizeWatchRule(r); err != nil {
		return nil, err
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if err := writeWatchRule(sp.db, r); err != nil {
		return nil, err
	}
	sp.watches = append([]*ExtWatchRule{r}, sp.watches...)
	return r.clone(), nil
}

func (sp *Super) updateWatch(id string, spec WatchUpdateSpec) (*ExtWatchRule, error) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	idx := -1
	for i, w := range sp.watches {
		if w.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, sql.ErrNoRows
	}
	cp := sp.watches[idx].clone()
	if spec.Name != nil {
		cp.Name = *spec.Name
	}
	if spec.Filter != nil {
		cp.Filter = spec.Filter.clone()
	}
	if spec.Action != nil {
		cp.Action = *spec.Action
	}
	if spec.Target != nil {
		cp.Target = strings.TrimSpace(*spec.Target)
	}
	if spec.TargetThread != nil {
		cp.TargetThread = strings.TrimSpace(*spec.TargetThread)
	}
	if spec.Note != nil {
		cp.Note = *spec.Note
	}
	if spec.Once != nil {
		cp.Once = *spec.Once
	}
	if spec.IncludeSelf != nil {
		cp.IncludeSelf = *spec.IncludeSelf
	}
	if spec.Enabled != nil {
		cp.Enabled = *spec.Enabled
	}
	if spec.Semantic != nil {
		cp.Semantic = spec.Semantic
	}
	cp.UpdatedAt = sp.now()
	if err := validateAndNormalizeWatchRule(cp); err != nil {
		return nil, err
	}
	if err := writeWatchRule(sp.db, cp); err != nil {
		return nil, err
	}
	sp.watches[idx] = cp
	return cp.clone(), nil
}

func (sp *Super) deleteWatch(id string) (bool, error) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	idx := -1
	for i, w := range sp.watches {
		if w.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false, nil
	}
	tx, err := sp.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM ext_watch_rules WHERE id = ?`, id); err != nil {
		return false, err
	}
	if _, err := tx.Exec(`DELETE FROM ext_watch_hits WHERE rule_id = ?`, id); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	sp.watches = slices.Delete(sp.watches, idx, idx+1)
	return true, nil
}

func (sp *Super) listWatches(includeAll bool, channel, kind string) []*ExtWatchRule {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	now := sp.now()
	out := []*ExtWatchRule{}
	for _, w := range sp.watches {
		if !includeAll {
			if !w.Enabled {
				continue
			}
			if !w.ExpiresAt.IsZero() && !now.Before(w.ExpiresAt) {
				continue
			}
		}
		if channel != "" && w.Filter.Channel != channel {
			continue
		}
		if kind != "" && w.Kind != kind {
			continue
		}
		out = append(out, w.clone())
	}
	return out
}

func (sp *Super) watchRuleIncludeAIFooter(ruleID string) (include bool, found bool) {
	if sp == nil || ruleID == "" {
		return true, false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	for _, w := range sp.watches {
		if w.ID == ruleID {
			return parseWatchSemanticConfig(w.Semantic).includeAIFooter(), true
		}
	}
	return true, false
}

func (sp *Super) smallModelProviderRefCounts() map[string]int {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	counts := map[string]int{}
	for _, w := range sp.watches {
		if w.Action != watchActionSemantic {
			continue
		}
		cfg := parseWatchSemanticConfig(w.Semantic)
		if cfg.ProviderID != "" {
			counts[cfg.ProviderID]++
		}
	}
	return counts
}
