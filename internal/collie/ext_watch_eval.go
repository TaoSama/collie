package collie

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"
)

func (sp *Super) canRunSemanticRuleLocked(r *ExtWatchRule) bool {
	if sp.semanticHook == nil {
		return false
	}
	cfg := parseWatchSemanticConfig(r.Semantic)
	if cfg.FilterPrompt == "" {
		return false
	}
	if sp.s != nil && sp.s.ext != nil && sp.s.ext.smallModel != nil {
		if !sp.s.ext.setting(featureSmallModel).Enabled {
			return false
		}
		if cfg.ProviderID == "" || !sp.s.ext.smallModel.hasProvider(cfg.ProviderID) {
			return false
		}
	}
	return true
}

func cloneLarkRequestForWatch(ev IngressEvent) *larkRequest {
	if !isLarkExtension(ev.Channel) {
		return nil
	}
	if ev.LarkReq == nil {
		return &larkRequest{Actor: larkUnknown}
	}
	cp := *ev.LarkReq
	if ev.LarkReq.Doc != nil {
		doc := *ev.LarkReq.Doc
		cp.Doc = &doc
	}
	return &cp
}

func formatIngressSourceLabel(ev IngressEvent) string {
	where := strings.TrimSpace(ev.ChatName)
	if where == "" {
		where = ev.Chat
	}
	who := strings.TrimSpace(ev.SenderName)
	if who == "" {
		who = ev.Sender
	}
	switch ev.ChatKind {
	case "dm":
		if who != "" {
			return "私聊 · " + who
		}
		return "私聊 · " + where
	case "doc":
		if where != "" {
			return "文档评论 · " + where
		}
		return "文档评论"
	default:
		if where != "" && who != "" {
			return where + " · " + who
		}
		if where != "" {
			return where
		}
		return who
	}
}

// evalIngressInTxLocked evaluates all active watch/trigger rules atomically
// inside the caller's SQLite transaction. Requires sp.mu held.
func (sp *Super) evalIngressInTxLocked(tx *sql.Tx, ev IngressEvent, now time.Time, legacyCandidate bool, stagedThreads map[string]*Thread) (ingressEvalResult, error) {
	var res ingressEvalResult
	if !ev.Live || ev.MsgID == "" || (!ev.At.IsZero() && now.Sub(ev.At) > extFresh) {
		return res, nil
	}
	if len(sp.watches) == 0 {
		return res, nil
	}

	var ignoreMatches, detMatches, semMatches []*ExtWatchRule
	for _, r := range sp.watches {
		if !r.Enabled {
			continue
		}
		if !r.ExpiresAt.IsZero() && (!ev.At.Before(r.ExpiresAt) || !now.Before(r.ExpiresAt)) {
			continue
		}
		if !r.CreatedAt.IsZero() && !ev.At.IsZero() && ev.At.Before(r.CreatedAt.Add(-watchCreatedSkew)) {
			continue
		}
		if ev.Ours || (ev.FromYou && !r.IncludeSelf) {
			continue
		}
		if !r.Filter.matches(ev, r.compiledRe) {
			continue
		}
		switch r.Action {
		case watchActionIgnore:
			ignoreMatches = append(ignoreMatches, r)
		case watchActionNotify, watchActionWake:
			detMatches = append(detMatches, r)
		case watchActionSemantic:
			semMatches = append(semMatches, r)
		}
	}

	srcLabel := formatIngressSourceLabel(ev)
	preview := strings.TrimSpace(ev.Text)
	if preview == "" {
		preview = strings.TrimSpace(ev.Preview)
	}

	// Step 1: Zero-token ignore rules suppress downstream triggers and semantic rules.
	if len(ignoreMatches) > 0 {
		res.suppressLegacy = true
		for _, r := range ignoreMatches {
			fresh, err := claimWatchHit(tx, r.ID, ev.MsgKey, watchActionIgnore, watchVerdictSkip, srcLabel, preview, now)
			if err != nil {
				return ingressEvalResult{}, err
			}
			if !fresh {
				continue
			}
			cp := r.clone()
			cp.HitCount++
			cp.LastHitAt = now
			cp.UpdatedAt = now
			if cp.Once {
				cp.Enabled = false
			}
			if err := writeWatchRule(tx, cp); err != nil {
				return ingressEvalResult{}, err
			}
			if res.ruleUpdates == nil {
				res.ruleUpdates = map[string]*ExtWatchRule{}
			}
			res.ruleUpdates[cp.ID] = cp
		}
		return res, nil
	}

	deterministicHit := legacyCandidate
	larkAllowed := !isLarkExtension(ev.Channel) || ev.LarkAuthorized

	// Step 2: Deterministic Layer-0 rules (notify / wake).
	for _, r := range detMatches {
		if r.Action == watchActionWake && !larkAllowed {
			continue
		}
		fresh, err := claimWatchHit(tx, r.ID, ev.MsgKey, r.Action, watchVerdictHit, srcLabel, preview, now)
		if err != nil {
			return ingressEvalResult{}, err
		}
		if !fresh {
			continue
		}
		cp := r.clone()
		cp.HitCount++
		cp.LastHitAt = now
		cp.UpdatedAt = now
		if cp.Once {
			cp.Enabled = false
		}
		if err := writeWatchRule(tx, cp); err != nil {
			return ingressEvalResult{}, err
		}
		if res.ruleUpdates == nil {
			res.ruleUpdates = map[string]*ExtWatchRule{}
		}
		res.ruleUpdates[cp.ID] = cp
		deterministicHit = true
		if cp.Action == watchActionWake && !legacyCandidate {
			targetThread := cp.TargetThread
			if targetThread == "" {
				targetThread = mainThread
			}
			text := formatSemanticWakePrompt(*cp, ev, watchReplyModeApproval, "")
			trig, th := sp.prepareTriggerLocked(watchSource, targetThread, cp.ID, text, "watch:"+cp.ID+":"+ev.MsgKey, cp.Target, ev.MsgID)
			if trig != nil {
				trig.Immediate = true
				trig.WatchRuleID = cp.ID
				trig.WatchMsgKey = ev.MsgKey
				trig.WatchReplyMode = watchReplyModeApproval
				trig.WatchOriginSource = extThreadPrefix + ev.Channel
				trig.WatchOriginThread = ev.Thread
				trig.LarkRequest = cloneLarkRequestForWatch(ev)
				if err := sp.stageWatchTriggerInTxLocked(tx, stagedThreads, trig, th); err != nil {
					return ingressEvalResult{}, err
				}
				if _, err := tx.Exec(`UPDATE ext_watch_hits SET trigger_id = ? WHERE rule_id = ? AND msg_key = ?`, trig.ID, cp.ID, ev.MsgKey); err != nil {
					return ingressEvalResult{}, err
				}
				res.triggers = append(res.triggers, trig)
				if res.threads == nil {
					res.threads = map[string]*Thread{}
				}
				if stagedThreads != nil && stagedThreads[th.ID] != nil {
					res.threads[th.ID] = stagedThreads[th.ID]
				} else {
					res.threads[th.ID] = th
				}
			}
		}
	}

	// Step 3: Layer-1 semantic rules (bypassed if legacy, unauthorized, or deterministic Layer-0 already handled).
	if !deterministicHit && larkAllowed && len(semMatches) > 0 {
		for _, r := range semMatches {
			if !sp.canRunSemanticRuleLocked(r) {
				continue
			}
			fresh, err := claimWatchHit(tx, r.ID, ev.MsgKey, watchActionSemantic, watchVerdictPending, srcLabel, preview, now)
			if err != nil {
				return ingressEvalResult{}, err
			}
			if !fresh {
				continue
			}
			res.semantic = append(res.semantic, watchSemanticDispatch{
				rule:      *r.clone(),
				event:     ev,
				claimedAt: now,
			})
		}
	}
	return res, nil
}

func (sp *Super) stageWatchTriggerInTxLocked(tx *sql.Tx, staged map[string]*Thread, t *Trigger, th *Thread) error {
	if staged != nil && th != nil {
		if existing, ok := staged[th.ID]; ok {
			existing.LastAt = t.At
			existing.Triggers = append(existing.Triggers, t.ID)
			th = existing
		} else {
			staged[th.ID] = th
		}
	}
	if _, err := tx.Exec(`INSERT INTO kv(k,v) VALUES('seq',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, fmt.Sprintf("%d", sp.st.Seq)); err != nil {
		return err
	}
	if err := writeTrigger(tx, t); err != nil {
		return err
	}
	if staged == nil && th != nil {
		if err := writeThread(tx, th); err != nil {
			return err
		}
	}
	return nil
}

func persistStagedWatchThreads(tx *sql.Tx, staged map[string]*Thread) error {
	if len(staged) == 0 {
		return nil
	}
	ids := make([]string, 0, len(staged))
	for id := range staged {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if err := writeThread(tx, staged[id]); err != nil {
			return err
		}
	}
	return nil
}

// applyIngressEvalLocked publishes committed watch updates into memory and
// launches bounded async semantic classification workers. Requires sp.mu held.
func (sp *Super) applyIngressEvalLocked(res ingressEvalResult) {
	if len(res.ruleUpdates) > 0 {
		for i, w := range sp.watches {
			if upd, ok := res.ruleUpdates[w.ID]; ok {
				sp.watches[i] = upd
			}
		}
	}
	for _, t := range res.triggers {
		th := res.threads[t.Thread]
		if th == nil {
			th = sp.threadLocked(t.Thread)
			th.LastAt = t.At
			th.Triggers = append(th.Triggers, t.ID)
		}
		sp.publishTriggerLocked(t, th)
	}
	if len(res.triggers) > 0 {
		sp.wakeRouterLoop()
	}
	if len(res.semantic) > 0 {
		if sp.semanticSem == nil {
			sp.semanticSem = make(chan struct{}, watchSemanticMaxConc)
		}
		hook := sp.semanticHook
		for _, item := range res.semantic {
			sp.semanticWg.Add(1)
			go sp.runSemanticDispatch(hook, item)
		}
	}
}

func (sp *Super) runSemanticDispatch(hook IngressSemanticHook, item watchSemanticDispatch) {
	defer sp.semanticWg.Done()
	if hook == nil {
		return
	}
	sp.semanticSem <- struct{}{}
	defer func() { <-sp.semanticSem }()

	ctx, cancel := context.WithTimeout(context.Background(), smallModelClassifyTimeout+5*time.Second)
	defer cancel()
	res, err := hook(ctx, item.rule, item.event)
	now := sp.now()
	if err != nil {
		log.Printf("watch %s: semantic classify msg %s failed: %v", item.rule.ID, item.event.MsgKey, err)
		if _, uerr := sp.db.Exec(`UPDATE ext_watch_hits SET verdict = ?, latency_ms = ?, summary = ? WHERE rule_id = ? AND msg_key = ?`,
			watchVerdictError, res.LatencyMs, clip(oneLine(err.Error()), 200), item.rule.ID, item.event.MsgKey); uerr != nil {
			log.Printf("watch %s: record error verdict for %s: %v", item.rule.ID, item.event.MsgKey, uerr)
		}
		return
	}
	if res.Verdict != watchActionWake && res.Verdict != watchActionNotify {
		note := strings.TrimSpace(res.Summary)
		if note == "" {
			note = "小模型判定为噪音，已跳过（0 大模型消耗）"
		}
		if _, uerr := sp.db.Exec(`UPDATE ext_watch_hits SET verdict = ?, latency_ms = ?, summary = ? WHERE rule_id = ? AND msg_key = ?`,
			watchVerdictSkip, res.LatencyMs, clip(oneLine(note), 200), item.rule.ID, item.event.MsgKey); uerr != nil {
			log.Printf("watch %s: record skip verdict for %s: %v", item.rule.ID, item.event.MsgKey, uerr)
		}
		return
	}

	cfg := parseWatchSemanticConfig(item.rule.Semantic)
	effectiveMode := cfg.ReplyMode
	downgraded := false
	if effectiveMode == watchReplyModeAuto && sp.s != nil && sp.s.ext != nil {
		if sp.s.ext.setting(item.event.Channel).NoWrites {
			effectiveMode = watchReplyModeApproval
			downgraded = true
		}
	}

	targetThread := item.rule.TargetThread
	if targetThread == "" {
		targetThread = mainThread
	}
	summaryNote := strings.TrimSpace(res.Summary)
	if downgraded {
		if summaryNote != "" {
			summaryNote += "（飞书允许写入已关闭，自动降级为人工审批）"
		} else {
			summaryNote = "飞书允许写入已关闭，自动降级为人工审批"
		}
	}

	sp.mu.Lock()
	defer sp.mu.Unlock()
	prompt := formatSemanticWakePrompt(item.rule, item.event, effectiveMode, summaryNote)
	trig, th := sp.prepareTriggerLocked(watchSource, targetThread, item.rule.ID, prompt, "watch:"+item.rule.ID+":"+item.event.MsgKey, item.rule.Target, item.event.MsgID)
	if trig == nil {
		return
	}
	trig.Immediate = true
	trig.WatchRuleID = item.rule.ID
	trig.WatchMsgKey = item.event.MsgKey
	trig.WatchReplyMode = effectiveMode
	trig.WatchNoAIFooter = !cfg.includeAIFooter()
	trig.WatchOriginSource = extThreadPrefix + item.event.Channel
	trig.WatchOriginThread = item.event.Thread
	trig.LarkRequest = cloneLarkRequestForWatch(item.event)

	if _, ok := sp.larkDeliveryLocked(trig); !ok {
		log.Printf("watch %s: drop semantic wake for %s: lark access revoked", item.rule.ID, item.event.MsgKey)
		if _, uerr := sp.db.Exec(`UPDATE ext_watch_hits SET verdict = ?, latency_ms = ?, summary = ? WHERE rule_id = ? AND msg_key = ?`,
			watchVerdictSkip, res.LatencyMs, "会话外部处理授权已关闭，已拦截投递", item.rule.ID, item.event.MsgKey); uerr != nil {
			log.Printf("watch %s: record revoked verdict for %s: %v", item.rule.ID, item.event.MsgKey, uerr)
		}
		return
	}

	tx, err := sp.db.Begin()
	if err != nil {
		log.Printf("watch %s: begin tx for hit: %v", item.rule.ID, err)
		return
	}
	defer func() {
		if rerr := tx.Rollback(); rerr != nil && !errors.Is(rerr, sql.ErrTxDone) {
			log.Printf("watch %s: rollback wake trigger: %v", item.rule.ID, rerr)
		}
	}()
	if err := sp.stageWatchTriggerInTxLocked(tx, nil, trig, th); err != nil {
		log.Printf("watch %s: persist wake trigger: %v", item.rule.ID, err)
		return
	}
	if _, err := tx.Exec(`UPDATE ext_watch_hits SET verdict = ?, trigger_id = ?, latency_ms = ?, summary = ? WHERE rule_id = ? AND msg_key = ?`,
		watchVerdictHit, trig.ID, res.LatencyMs, clip(oneLine(summaryNote), 200), item.rule.ID, item.event.MsgKey); err != nil {
		log.Printf("watch %s: update hit row: %v", item.rule.ID, err)
		return
	}
	for i, w := range sp.watches {
		if w.ID == item.rule.ID {
			cp := w.clone()
			cp.HitCount++
			cp.LastHitAt = now
			cp.UpdatedAt = now
			if cp.Once {
				cp.Enabled = false
			}
			if err := writeWatchRule(tx, cp); err != nil {
				log.Printf("watch %s: update rule stats: %v", item.rule.ID, err)
				return
			}
			sp.watches[i] = cp
			break
		}
	}
	if err := tx.Commit(); err != nil {
		log.Printf("watch %s: commit wake trigger: %v", item.rule.ID, err)
		return
	}
	sp.publishTriggerLocked(trig, th)
	sp.wakeRouterLoop()
}
