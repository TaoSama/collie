package collie

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

const (
	featureUsage          = "usage"
	usageFocusKVKey       = "ext_usage_focus"
	subUsageInventoryWait = 4 * time.Second
	subUsageProbeWait     = 25 * time.Second
	subUsageDefaultTTL    = 300 // 5 minutes default to avoid upstream 429s
	subUsageMinTTL        = 60
	subUsageMaxTTL        = 600
	subUsageManualCool    = 30 * time.Second
	subUsageHubStaleMax   = 30 * time.Minute
)

type subUsageConfig struct {
	PercentMode    string // remaining | used
	ShowTokens     bool
	DedupeAccounts bool
	RefreshEvery   time.Duration
	ProxyURL       string // optional proxy URL or machine=url list
	FocusOverride  string // "" | auto | all | claude | codex | antigravity
}

func parseSubUsageConfig(raw map[string]any) subUsageConfig {
	cfg := subUsageConfig{
		PercentMode:    "remaining",
		ShowTokens:     true,
		DedupeAccounts: true,
		RefreshEvery:   subUsageDefaultTTL * time.Second,
	}
	if s, _ := raw["percent_mode"].(string); strings.EqualFold(s, "used") {
		cfg.PercentMode = "used"
	}
	if b, ok := raw["show_tokens"].(bool); ok {
		cfg.ShowTokens = b
	}
	if b, ok := raw["dedupe_accounts"].(bool); ok {
		cfg.DedupeAccounts = b
	}
	if n, ok := subUsageInt(raw["refresh_s"]); ok {
		if n < subUsageMinTTL {
			n = subUsageMinTTL
		}
		if n > subUsageMaxTTL {
			n = subUsageMaxTTL
		}
		cfg.RefreshEvery = time.Duration(n) * time.Second
	}
	if s, _ := raw["proxy_url"].(string); strings.TrimSpace(s) != "" {
		cfg.ProxyURL = strings.TrimSpace(s)
	}
	return cfg
}

func normalizeSubUsageProxyURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.EqualFold(s, "direct") || strings.EqualFold(s, "none") {
		return "direct"
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
		return u.String()
	default:
		return ""
	}
}

// resolveSubUsageProxy resolves either a global proxy URL or a comma/newline
// list of machine=url entries (with optional *=url or bare url fallback).
func resolveSubUsageProxy(spec, machineID, machineName string, local bool) string {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return ""
	}
	var fallback string
	for _, part := range strings.FieldsFunc(spec, func(r rune) bool {
		return r == ',' || r == '，' || r == ';' || r == '\n'
	}) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if k, v, ok := strings.Cut(part, "="); ok && !strings.Contains(k, "://") {
			k = strings.TrimSpace(k)
			norm := normalizeSubUsageProxyURL(v)
			if k == "" || norm == "" {
				continue
			}
			if k == "*" || strings.EqualFold(k, "default") {
				fallback = norm
				continue
			}
			if (machineName != "" && strings.EqualFold(k, machineName)) ||
				(machineID != "" && strings.EqualFold(k, machineID)) ||
				(local && (strings.EqualFold(k, "hub") || strings.EqualFold(k, "local"))) {
				return norm
			}
			continue
		}
		if norm := normalizeSubUsageProxyURL(part); norm != "" {
			fallback = norm
		}
	}
	return fallback
}

func subUsageInt(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		return int(x), true
	case int:
		return x, true
	case int64:
		return int(x), true
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		return n, err == nil
	default:
		return 0, false
	}
}

type subUsageMachineNode struct {
	ID          string
	Name        string
	Local       bool
	Online      bool
	Unsupported bool // older node without /api/sub-usage/inventory
	Error       string
	Today       tokenDayStats
	Report      subUsageMachineReport
}

type subUsageSnapshot struct {
	CollectedAt    time.Time
	Machines       []subUsageMachineNode
	CachedAccounts []subUsageAccount
}

type acctCacheEntry struct {
	acct            subUsageAccount
	fetchedAt       time.Time
	lastGood        *subUsageAccount
	lastGoodAt      time.Time
	lastMachine     string
	lastMachineName string
	machines        []string
	lastErr         string
	backoffUntil    time.Time
	rateLimitCount  int
	failCount       int
}

// subUsageHub orchestrates two-phase dedupe-before-probe collection across
// hub + every online node:
//  1. Pure local inventory (GET /api/sub-usage/inventory, zero upstream calls)
//  2. Deduplicate by (provider, account_hash) and pick 1 valid machine per account
//  3. Targeted probe (GET /api/sub-usage/probe) on the 1 selected machine, with
//     failover to another machine of the same account on 401/network failure,
//     exponential backoff on 429/5xx, and zero OAuth refresh side effects.
type subUsageHub struct {
	s   *Server
	now func() time.Time

	storeMu     sync.Mutex
	mu          sync.Mutex
	acctState   map[string]*acctCacheEntry // account key → cached probe state
	authBlocked map[string]string          // key+"@"+machineID → blocked token_expires_at marker
	inFlight    chan struct{}
	lastSnap    *subUsageSnapshot
	cacheLoaded bool
	cacheDirty  bool
}

func (s *Server) usageHub() *subUsageHub {
	s.subUsageMu.Lock()
	defer s.subUsageMu.Unlock()
	if s.subUsageAgg == nil {
		s.subUsageAgg = &subUsageHub{
			s:           s,
			now:         time.Now,
			acctState:   map[string]*acctCacheEntry{},
			authBlocked: map[string]string{},
		}
	}
	return s.subUsageAgg
}

func (u *subUsageHub) resetCache() {
	u.mu.Lock()
	clear(u.acctState)
	clear(u.authBlocked)
	u.lastSnap = nil
	u.cacheLoaded = true
	u.cacheDirty = false
	u.mu.Unlock()
	u.clearPersistedCache()
}

func (u *subUsageHub) collect(ctx context.Context, cfg subUsageConfig, fresh bool) subUsageSnapshot {
	u.ensureCacheLoaded(u.now())
	for {
		u.mu.Lock()
		if u.inFlight != nil {
			wait := u.inFlight
			u.mu.Unlock()
			select {
			case <-wait:
				fresh = false
				continue
			case <-ctx.Done():
				u.mu.Lock()
				if u.lastSnap != nil {
					out := cloneUsageSnapshot(*u.lastSnap)
					u.mu.Unlock()
					return out
				}
				out := u.fallbackSnapshotLocked(u.now())
				u.mu.Unlock()
				return out
			}
		}
		done := make(chan struct{})
		u.inFlight = done
		u.mu.Unlock()

		snap := u.runTwoPhase(ctx, cfg, fresh)

		u.mu.Lock()
		u.lastSnap = &snap
		dirty := u.cacheDirty
		u.cacheDirty = false
		u.inFlight = nil
		close(done)
		out := cloneUsageSnapshot(snap)
		u.mu.Unlock()
		if dirty {
			u.persistCache(snap.CollectedAt)
		}
		return out
	}
}

type invTarget struct {
	machine Machine
	node    subUsageMachineNode
	inv     subUsageInventory
	legacy  bool // node only supports legacy /api/sub-usage
}

type probeCandidate struct {
	machineID      string
	machineName    string
	local          bool
	claudeEndpoint bool
	item           subUsageInventoryItem
	expiresAt      time.Time
}

func accountGroupKey(prov, accountHash, machineID string, dedupe bool) string {
	prov = strings.ToLower(strings.TrimSpace(prov))
	h := strings.ToLower(strings.TrimSpace(accountHash))
	if dedupe && h != "" {
		return prov + ":" + h
	}
	return prov + "@m:" + machineID + ":" + h
}

func (u *subUsageHub) runTwoPhase(ctx context.Context, cfg subUsageConfig, fresh bool) subUsageSnapshot {
	now := u.now()
	var targets []Machine
	if u.s != nil && u.s.herdr != nil {
		for _, m := range u.s.herdr.Machines() {
			if m.Local || m.Online {
				targets = append(targets, m)
			}
		}
	}

	// Phase 1: Pure local inventory across all online machines (zero upstream calls).
	invResults := make([]invTarget, len(targets))
	var wg sync.WaitGroup
	for i, m := range targets {
		wg.Add(1)
		go func(idx int, mc Machine) {
			defer wg.Done()
			name := mc.Name
			if mc.Local && name == "" {
				name = "hub"
			}
			t := invTarget{
				machine: mc,
				node: subUsageMachineNode{
					ID:     mc.ID,
					Name:   name,
					Local:  mc.Local,
					Online: true,
				},
			}
			if mc.Local {
				t.inv = u.s.localSubUsageCollector().inventory(ctx)
				t.node.Today = t.inv.Today
				invResults[idx] = t
				return
			}
			inv, statusCode, err := u.fetchNodeInventory(ctx, mc.ID)
			if err != nil {
				t.node.Error = "节点读取超时或隧道断开"
				invResults[idx] = t
				return
			}
			if statusCode == http.StatusNotFound {
				t.node.Unsupported = true
				t.node.Error = "节点版本较旧，升级后支持订阅用量"
				invResults[idx] = t
				return
			}
			if statusCode < 200 || statusCode >= 300 {
				t.node.Error = fmt.Sprintf("节点返回 HTTP %d", statusCode)
				invResults[idx] = t
				return
			}
			t.inv = inv
			t.node.Today = inv.Today
			invResults[idx] = t
		}(i, m)
	}
	wg.Wait()

	// Phase 2: Run non-Claude probes (Codex, Antigravity) in parallel with Claude
	// endpoint probes so slow endpoints never starve other providers' deadline.
	// Only official Claude accounts wait on endpoint results for fallback.
	addGroup := func(groups map[string][]probeCandidate, keys *[]string, r invTarget, it subUsageInventoryItem) {
		k := accountGroupKey(it.Provider, it.AccountHash, r.node.ID, cfg.DedupeAccounts)
		if _, exists := groups[k]; !exists {
			*keys = append(*keys, k)
		}
		exp, _ := parseSubTime(it.TokenExpiresAt)
		groups[k] = append(groups[k], probeCandidate{
			machineID:   r.node.ID,
			machineName: r.node.Name,
			local:       r.node.Local,
			item:        it,
			expiresAt:   exp,
		})
	}

	otherGroups := map[string][]probeCandidate{}
	var otherKeys []string
	for _, r := range invResults {
		if r.node.Error != "" || r.node.Unsupported {
			continue
		}
		for _, it := range r.inv.Accounts {
			prov := strings.ToLower(strings.TrimSpace(it.Provider))
			if prov == "" || prov == "claude" {
				continue
			}
			it.Provider = prov
			addGroup(otherGroups, &otherKeys, r, it)
		}
	}
	sort.Strings(otherKeys)

	resolved := make(map[string]subUsageAccount, len(otherKeys))
	var resMu sync.Mutex
	var endpointAccounts []subUsageAccount
	var pwg sync.WaitGroup

	for _, key := range otherKeys {
		cands := otherGroups[key]
		pwg.Add(1)
		go func(k string, cs []probeCandidate) {
			defer pwg.Done()
			acct := u.resolveUniqueAccount(ctx, k, cs, cfg, fresh, now)
			resMu.Lock()
			resolved[k] = acct
			resMu.Unlock()
		}(key, cands)
	}

	pwg.Add(1)
	go func() {
		defer pwg.Done()
		endpointAccounts = u.resolveClaudeEndpoints(ctx, invResults, cfg, fresh, now)

		claudeGroups := map[string][]probeCandidate{}
		var claudeKeys []string
		for i, r := range invResults {
			if r.node.Error != "" || r.node.Unsupported || endpointAccounts[i].Provider != "" {
				continue
			}
			for _, it := range r.inv.Accounts {
				if strings.ToLower(strings.TrimSpace(it.Provider)) != "claude" {
					continue
				}
				it.Provider = "claude"
				addGroup(claudeGroups, &claudeKeys, r, it)
			}
		}
		sort.Strings(claudeKeys)

		var cwg sync.WaitGroup
		for _, key := range claudeKeys {
			cands := claudeGroups[key]
			cwg.Add(1)
			go func(k string, cs []probeCandidate) {
				defer cwg.Done()
				acct := u.resolveUniqueAccount(ctx, k, cs, cfg, fresh, now)
				resMu.Lock()
				resolved[k] = acct
				resMu.Unlock()
			}(key, cands)
		}
		cwg.Wait()
	}()
	pwg.Wait()

	// Map the single deduplicated probe result back to every machine that hosts it.
	healthyMachines := make(map[string]bool, len(invResults))
	failedMachineErr := make(map[string]string)
	resolvedKeys := make(map[string]bool, len(resolved))
	for k := range resolved {
		resolvedKeys[k] = true
	}
	nodes := make([]subUsageMachineNode, len(invResults))
	for i, r := range invResults {
		n := r.node
		n.Report.CollectedAt = now.UTC().Format(time.RFC3339)
		n.Report.Today = n.Today
		n.Report.TodayTokens = n.Today.Tokens
		if n.Error == "" && !n.Unsupported {
			healthyMachines[n.ID] = true
			if r.inv.ClaudeEndpoint {
				resolvedKeys[accountGroupKey(claudeEndpointProvider, "", n.ID, false)] = true
			}
			if acct := endpointAccounts[i]; acct.Provider != "" && !isHiddenSubAccount(acct) {
				n.Report.Accounts = append(n.Report.Accounts, acct)
			}
			for _, it := range r.inv.Accounts {
				prov := strings.ToLower(strings.TrimSpace(it.Provider))
				if prov == "" || (prov == "claude" && endpointAccounts[i].Provider != "") {
					continue
				}
				k := accountGroupKey(prov, it.AccountHash, n.ID, cfg.DedupeAccounts)
				resolvedKeys[k] = true
				if acct, ok := resolved[k]; ok && acct.Provider != "" {
					if isHiddenSubAccount(acct) {
						continue
					}
					cp := cloneSubAccount(acct)
					if cp.Email == "" && it.Email != "" {
						cp.Email = it.Email
					}
					if cp.PlanDisplay == "" && it.PlanDisplay != "" {
						cp.PlanDisplay = it.PlanDisplay
					}
					n.Report.Accounts = append(n.Report.Accounts, cp)
				}
			}
		} else if n.Error != "" {
			failedMachineErr[n.ID] = n.Error
		}
		nodes[i] = n
	}

	u.mu.Lock()
	cachedAccounts, pruned := u.collectOfflineCachedAccountsLocked(now, resolvedKeys, healthyMachines, failedMachineErr)
	if pruned {
		u.cacheDirty = true
	}
	u.mu.Unlock()

	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Local != nodes[j].Local {
			return !nodes[i].Local // show agent machines before hub
		}
		return strings.ToLower(nodes[i].Name) < strings.ToLower(nodes[j].Name)
	})

	return subUsageSnapshot{
		CollectedAt:    now,
		Machines:       nodes,
		CachedAccounts: cachedAccounts,
	}
}

func (u *subUsageHub) resolveUniqueAccount(ctx context.Context, key string, cands []probeCandidate, cfg subUsageConfig, fresh bool, now time.Time) subUsageAccount {
	// Clear 401 blocks on machines whose local token_expires_at has advanced
	// (meaning the native agent refreshed its own access token).
	u.mu.Lock()
	st := u.acctState[key]
	if st == nil {
		st = &acctCacheEntry{}
		u.acctState[key] = st
	}
	if ids := candidateMachineIDs(cands); len(ids) > 0 {
		st.machines = ids
	}
	for _, c := range cands {
		bkey := key + "@" + c.machineID
		if blockedExp, blocked := u.authBlocked[bkey]; blocked {
			if c.item.TokenValid && c.item.TokenExpiresAt != "" && c.item.TokenExpiresAt != blockedExp {
				delete(u.authBlocked, bkey)
			}
		}
	}

	// For Claude/Antigravity, honor backoff first and retry as soon as backoff
	// expires (instead of staying hidden for the full RefreshEvery TTL).
	// When an account has no cached reading and would be hidden, an explicit
	// manual refresh (fresh=true) past subUsageManualCool is allowed to retry
	// through backoff so a cold-start 429 or transient burst cannot keep the
	// subscription vanished for up to 30 minutes after upstream recovers.
	// Other providers (e.g. Codex) keep the original TTL-before-backoff order.
	earlyBackoffRetry := len(cands) > 0 && isClaudeOrAgyProvider(cands[0].item.Provider)
	if earlyBackoffRetry {
		if !st.backoffUntil.IsZero() && now.Before(st.backoffUntil) {
			out := u.cachedOrErrorLocked(st, cands, now, st.lastErr, subUsageErrorStaleMax)
			canManualRetry := fresh && isHiddenSubAccount(out) && (st.fetchedAt.IsZero() || now.Sub(st.fetchedAt) >= subUsageManualCool)
			if !canManualRetry {
				u.mu.Unlock()
				return out
			}
		}
		if !st.fetchedAt.IsZero() && st.backoffUntil.IsZero() {
			age := now.Sub(st.fetchedAt)
			if (!fresh && age < cfg.RefreshEvery) || (fresh && age < subUsageManualCool) {
				out := cloneSubAccount(st.acct)
				if out.Stale && st.lastGood != nil {
					out.Error = formatSubUsageStaleError(st.lastGoodAt, now, st.lastErr)
				}
				u.mu.Unlock()
				return out
			}
		}
	} else {
		if !st.fetchedAt.IsZero() {
			age := now.Sub(st.fetchedAt)
			if (!fresh && age < cfg.RefreshEvery) || (fresh && age < subUsageManualCool) {
				out := cloneSubAccount(st.acct)
				if out.Stale && st.lastGood != nil {
					out.Error = formatSubUsageStaleError(st.lastGoodAt, now, st.lastErr)
				}
				u.mu.Unlock()
				return out
			}
		}
		if !st.backoffUntil.IsZero() && now.Before(st.backoffUntil) {
			out := u.cachedOrErrorLocked(st, cands, now, st.lastErr, subUsageErrorStaleMax)
			u.mu.Unlock()
			return out
		}
	}

	// 3. Pick eligible machines (locally valid token & not 401-blocked), ordered by:
	//    non-hub > non-keychain (file-backed) > sticky lastMachine > latest token_expires_at > stable machine name.
	lastMachine := st.lastMachine
	var eligible []probeCandidate
	for _, c := range cands {
		if !c.item.TokenValid {
			continue
		}
		if _, blocked := u.authBlocked[key+"@"+c.machineID]; blocked {
			continue
		}
		eligible = append(eligible, c)
	}
	u.mu.Unlock()

	sort.SliceStable(eligible, func(i, j int) bool {
		a, b := eligible[i], eligible[j]
		if a.local != b.local {
			return !a.local
		}
		if a.item.FromKeychain != b.item.FromKeychain {
			return !a.item.FromKeychain
		}
		aSticky, bSticky := a.machineID == lastMachine && lastMachine != "", b.machineID == lastMachine && lastMachine != ""
		if aSticky != bSticky {
			return aSticky
		}
		if !a.expiresAt.Equal(b.expiresAt) {
			return a.expiresAt.After(b.expiresAt)
		}
		return strings.ToLower(a.machineName) < strings.ToLower(b.machineName)
	})

	// If no machine has a valid token, never attempt refresh — try offline snapshot if any,
	// otherwise report "等待本机 Agent 刷新" (keeping recent good cache if within stale limit).
	if len(eligible) == 0 {
		for _, c := range cands {
			if c.item.HasSnapshot {
				proxyURL := resolveSubUsageProxy(cfg.ProxyURL, c.machineID, c.machineName, c.local)
				res, err := u.probeMachine(ctx, c, proxyURL)
				if err == nil && res.Account != nil && len(res.Account.Windows) > 0 {
					u.mu.Lock()
					st.acct = cloneSubAccount(*res.Account)
					st.fetchedAt = now
					st.backoffUntil = time.Time{}
					u.mu.Unlock()
					return *res.Account
				}
			}
		}
		u.mu.Lock()
		expiredAcct := buildInventoryFallbackAccount(cands, "expired", "等待本机 Agent 刷新")
		if st.lastGood != nil && now.Sub(st.lastGoodAt) <= subUsageHubStaleMax {
			cp := buildCachedSubAccount(*st.lastGood, st.lastGoodAt, now, "等待本机 Agent 刷新")
			st.acct = cp
			st.lastErr = "等待本机 Agent 刷新"
			st.fetchedAt = now
			st.backoffUntil = time.Time{}
			u.mu.Unlock()
			return cp
		}
		prevHidden := isHiddenSubAccount(st.acct) && st.acct.Status == expiredAcct.Status
		st.acct = expiredAcct
		st.fetchedAt = now
		st.backoffUntil = time.Time{}
		u.mu.Unlock()
		if isHiddenSubAccount(expiredAcct) && !prevHidden {
			log.Printf("subusage: hide %s (%s): %s", key, expiredAcct.Status, sanitizeSubUsageText(expiredAcct.Error))
		}
		return expiredAcct
	}

	// 4. Probe 1 selected machine; fail over to next candidate ONLY on 401/network failure.
	var lastErr string
	for _, cand := range eligible {
		proxyURL := resolveSubUsageProxy(cfg.ProxyURL, cand.machineID, cand.machineName, cand.local)
		res, err := u.probeMachine(ctx, cand, proxyURL)
		if err != nil {
			lastErr = "节点采集超时"
			continue
		}
		if res.Skip {
			u.mu.Lock()
			if !cand.claudeEndpoint && st.lastGood != nil && now.Sub(st.lastGoodAt) <= subUsageErrorStaleMax && subAccountHasQuota(*st.lastGood) {
				st.lastErr = "上游暂未返回额度窗口"
				out := buildCachedSubAccount(*st.lastGood, st.lastGoodAt, now, st.lastErr)
				st.acct = out
				st.fetchedAt = now
				u.mu.Unlock()
				return out
			}
			// Nothing to show for this account this round, as on a machine without it.
			hadGood := st.lastGood != nil
			*st = acctCacheEntry{fetchedAt: now, machines: st.machines}
			if hadGood {
				u.cacheDirty = true
			}
			u.mu.Unlock()
			return subUsageAccount{}
		}
		if res.AuthFailed {
			u.mu.Lock()
			u.authBlocked[key+"@"+cand.machineID] = cand.item.TokenExpiresAt
			u.mu.Unlock()
			lastErr = "等待本机 Agent 刷新"
			continue
		}
		if res.RateLimit {
			// 429 is account-wide: do NOT fail over to another machine!
			u.mu.Lock()
			st.rateLimitCount++
			backoff := rateLimitBackoff(st.rateLimitCount, res.RetryAfter)
			st.backoffUntil = now.Add(backoff)
			errMsg := "用量接口限流，已自动退避"
			st.lastErr = errMsg
			out := u.cachedOrErrorLocked(st, cands, now, errMsg, subUsageErrorStaleMax)
			st.acct = out
			st.fetchedAt = now
			u.mu.Unlock()
			if isHiddenSubAccount(out) {
				log.Printf("subusage: hide %s (%s): %s", key, out.Status, sanitizeSubUsageText(out.Error))
			}
			return out
		}
		if res.Account != nil && (res.Account.Status == "ok" || res.Account.Status == "limited") {
			u.mu.Lock()
			if !subAccountHasQuota(*res.Account) {
				if st.lastGood != nil && now.Sub(st.lastGoodAt) <= subUsageErrorStaleMax && subAccountHasQuota(*st.lastGood) {
					st.lastErr = "上游暂未返回额度窗口"
					out := buildCachedSubAccount(*st.lastGood, st.lastGoodAt, now, st.lastErr)
					st.acct = out
					st.fetchedAt = now
					u.mu.Unlock()
					return out
				}
				acct := cloneSubAccount(*res.Account)
				st.acct = acct
				st.fetchedAt = now
				u.mu.Unlock()
				return acct
			}
			acct := mergeSubUsageAccountWindows(*res.Account, st.lastGood, st.lastGoodAt, now)
			st.acct = acct
			st.fetchedAt = now
			cp := cleanGoodSubAccount(acct)
			st.lastGood = &cp
			st.lastGoodAt = now
			st.lastMachine = cand.machineID
			st.lastMachineName = cand.machineName
			st.machines = normalizeMachineIDs(st.machines, cand.machineID)
			st.lastErr = ""
			st.backoffUntil = time.Time{}
			st.rateLimitCount = 0
			st.failCount = 0
			u.cacheDirty = true
			u.mu.Unlock()
			return acct
		}
		if res.Account != nil && res.Account.Error != "" {
			lastErr = res.Account.Error
		}
	}

	// All eligible machines failed (either all 401 or all network/5xx).
	u.mu.Lock()
	allAuthBlocked := true
	for _, cand := range eligible {
		if _, blocked := u.authBlocked[key+"@"+cand.machineID]; !blocked {
			allAuthBlocked = false
			break
		}
	}
	if allAuthBlocked {
		out := buildInventoryFallbackAccount(cands, "expired", "等待本机 Agent 刷新")
		if st.lastGood != nil && now.Sub(st.lastGoodAt) <= subUsageHubStaleMax {
			out = buildCachedSubAccount(*st.lastGood, st.lastGoodAt, now, "等待本机 Agent 刷新")
		}
		st.acct = out
		st.lastErr = "等待本机 Agent 刷新"
		st.fetchedAt = now
		st.backoffUntil = time.Time{}
		u.mu.Unlock()
		if isHiddenSubAccount(out) {
			log.Printf("subusage: hide %s (%s): %s", key, out.Status, sanitizeSubUsageText(out.Error))
		}
		return out
	}
	st.failCount++
	st.backoffUntil = now.Add(transientBackoff(st.failCount))
	if lastErr == "" {
		lastErr = "暂不可达，稍后自动重试"
	}
	st.lastErr = stripSubUsageCachePrefix(lastErr)
	out := u.cachedOrErrorLocked(st, cands, now, st.lastErr, subUsageErrorStaleMax)
	st.acct = out
	st.fetchedAt = now
	u.mu.Unlock()
	if isHiddenSubAccount(out) {
		log.Printf("subusage: hide %s (%s): %s", key, out.Status, sanitizeSubUsageText(out.Error))
	}
	return out
}

func (u *subUsageHub) cachedOrErrorLocked(st *acctCacheEntry, cands []probeCandidate, now time.Time, errMsg string, maxStale time.Duration) subUsageAccount {
	if st.lastGood != nil && now.Sub(st.lastGoodAt) <= maxStale && subAccountHasQuota(*st.lastGood) {
		return buildCachedSubAccount(*st.lastGood, st.lastGoodAt, now, errMsg)
	}
	return buildInventoryFallbackAccount(cands, "error", stripSubUsageCachePrefix(errMsg))
}

func buildInventoryFallbackAccount(cands []probeCandidate, status, errMsg string) subUsageAccount {
	var first subUsageInventoryItem
	if len(cands) > 0 {
		first = cands[0].item
	}
	email := first.Email
	plan, planRaw, planDisp := first.Plan, first.PlanRaw, first.PlanDisplay
	for _, c := range cands {
		if email == "" && c.item.Email != "" {
			email = c.item.Email
		}
		if planDisp == "" && c.item.PlanDisplay != "" {
			plan, planRaw, planDisp = c.item.Plan, c.item.PlanRaw, c.item.PlanDisplay
		}
	}
	return subUsageAccount{
		Provider:    first.Provider,
		AccountHash: first.AccountHash,
		Email:       email,
		Plan:        plan,
		PlanRaw:     planRaw,
		PlanDisplay: planDisp,
		Status:      status,
		Error:       errMsg,
	}
}

func rateLimitBackoff(count, retryAfterSec int) time.Duration {
	steps := []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 30 * time.Minute}
	idx := count - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(steps) {
		idx = len(steps) - 1
	}
	d := steps[idx]
	if retryAfterSec > 0 {
		ra := time.Duration(retryAfterSec) * time.Second
		if ra > d {
			d = ra
		}
		if d > 30*time.Minute {
			d = 30 * time.Minute
		}
	}
	return d
}

func transientBackoff(count int) time.Duration {
	steps := []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute}
	idx := count - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(steps) {
		idx = len(steps) - 1
	}
	return steps[idx]
}

func (u *subUsageHub) fetchNodeInventory(ctx context.Context, machineID string) (subUsageInventory, int, error) {
	client, err := u.s.herdr.Client(machineID)
	if err != nil {
		return subUsageInventory{}, 0, err
	}
	nctx, cancel := context.WithTimeout(ctx, subUsageInventoryWait)
	defer cancel()
	req, err := http.NewRequestWithContext(nctx, http.MethodGet, "http://node/api/sub-usage/inventory", nil)
	if err != nil {
		return subUsageInventory{}, 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return subUsageInventory{}, 0, err
	}
	body, rerr := io.ReadAll(io.LimitReader(resp.Body, subUsageMaxRespBytes))
	resp.Body.Close()
	if rerr != nil {
		return subUsageInventory{}, resp.StatusCode, rerr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return subUsageInventory{}, resp.StatusCode, nil
	}
	var inv subUsageInventory
	if err := json.Unmarshal(body, &inv); err != nil {
		return subUsageInventory{}, resp.StatusCode, err
	}
	return inv, resp.StatusCode, nil
}

func (u *subUsageHub) probeMachine(ctx context.Context, cand probeCandidate, proxyURL string) (subUsageProbeResult, error) {
	provider := cand.item.Provider
	if cand.claudeEndpoint {
		provider = claudeEndpointProvider
	}
	if cand.local {
		return u.s.localSubUsageCollector().probeOne(ctx, provider, cand.item.AccountHash, proxyURL), nil
	}
	client, err := u.s.herdr.Client(cand.machineID)
	if err != nil {
		return subUsageProbeResult{}, err
	}
	pctx, cancel := context.WithTimeout(ctx, subUsageProbeWait)
	defer cancel()
	qs := url.Values{}
	qs.Set("provider", provider)
	if cand.item.AccountHash != "" {
		qs.Set("account_hash", cand.item.AccountHash)
	}
	if proxyURL != "" {
		qs.Set("proxy", proxyURL)
	}
	if dl, ok := pctx.Deadline(); ok {
		if ms := time.Until(dl).Milliseconds(); ms > 0 {
			qs.Set("timeout_ms", strconv.FormatInt(ms, 10))
		}
	}
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, "http://node/api/sub-usage/probe?"+qs.Encode(), nil)
	if err != nil {
		return subUsageProbeResult{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return subUsageProbeResult{}, err
	}
	body, rerr := io.ReadAll(io.LimitReader(resp.Body, subUsageMaxRespBytes))
	resp.Body.Close()
	if rerr != nil {
		return subUsageProbeResult{}, rerr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return subUsageProbeResult{}, fmt.Errorf("probe HTTP %d", resp.StatusCode)
	}
	var out subUsageProbeResult
	if err := json.Unmarshal(body, &out); err != nil {
		return subUsageProbeResult{}, err
	}
	return out, nil
}

func cloneUsageSnapshot(s subUsageSnapshot) subUsageSnapshot {
	out := subUsageSnapshot{
		CollectedAt: s.CollectedAt,
		Machines:    make([]subUsageMachineNode, len(s.Machines)),
	}
	for i, n := range s.Machines {
		out.Machines[i] = cloneMachineNode(n)
	}
	if len(s.CachedAccounts) > 0 {
		out.CachedAccounts = make([]subUsageAccount, len(s.CachedAccounts))
		for i, a := range s.CachedAccounts {
			out.CachedAccounts[i] = cloneSubAccount(a)
		}
	}
	return out
}

func cloneMachineNode(n subUsageMachineNode) subUsageMachineNode {
	out := n
	out.Today = cloneTokenDayStats(n.Today)
	out.Report = cloneMachineReport(n.Report)
	return out
}

func (h *extHost) usageConfigLocked() subUsageConfig {
	set := h.settingLocked(featureUsage)
	cfg := parseSubUsageConfig(set.Config)
	if h.store != nil {
		cfg.FocusOverride = strings.ToLower(strings.TrimSpace(h.store.kv(usageFocusKVKey)))
	}
	return cfg
}

func (h *extHost) usageHeaderStatus(ctx context.Context, model string, fresh bool) headerStatusSlot {
	m := h.manifest(featureUsage)
	slot := headerStatusSlot{
		ID:    featureUsage,
		Name:  "订阅用量",
		Label: "用量",
		State: "ok",
	}
	if m != nil {
		slot.Name = m.Name
		slot.Label = extLabel(m)
		slot.IconURL = m.IconURL
	}
	h.mu.Lock()
	cfg := h.usageConfigLocked()
	h.mu.Unlock()

	snap := h.s.usageHub().collect(ctx, cfg, fresh)
	hs := buildSubUsageHeaderStatus(snap, cfg, model, h.s.usageHub().now())
	slot.Status = &hs
	return slot
}

func (h *extHost) usageStatus(ctx context.Context) *extproto.Status {
	h.mu.Lock()
	cfg := h.usageConfigLocked()
	h.mu.Unlock()
	snap := h.s.usageHub().collect(ctx, cfg, false)
	accts := aggregateSubSnapshotAccounts(snap, cfg.DedupeAccounts, h.s.usageHub().now())
	return &extproto.Status{
		State:    extproto.StateOK,
		Account:  fmt.Sprintf("%d 台在线电脑 · %d 个订阅", len(snap.Machines), len(accts)),
		LastSync: snap.CollectedAt.UTC().Format(time.RFC3339),
	}
}

func (h *extHost) doUsageAction(ctx context.Context, name string, args map[string]any) (*actionOut, error) {
	switch name {
	case "subscription_usage":
		model, _ := args["model"].(string)
		fresh, _ := args["fresh"].(bool)
		h.mu.Lock()
		cfg := h.usageConfigLocked()
		h.mu.Unlock()
		snap := h.s.usageHub().collect(ctx, cfg, fresh)
		text := formatSubUsageText(snap, cfg, model, h.s.usageHub().now())
		return &actionOut{ActionResult: extproto.ActionResult{Text: text}}, nil
	case "set_header_focus":
		focus, _ := args["focus"].(string)
		focus = strings.ToLower(strings.TrimSpace(focus))
		switch focus {
		case "", "auto", "all", "claude", "codex", "antigravity":
		default:
			return nil, extproto.Errorf(extproto.ErrInvalidParams, "unsupported focus %q", focus)
		}
		if err := h.store.writeKV(usageFocusKVKey, focus); err != nil {
			return nil, extproto.Errorf(extproto.ErrInternal, "保存展示偏好失败：%v", err)
		}
		label := "跟随当前会话模型"
		switch focus {
		case "", "auto":
			label = "跟随当前会话模型"
		case "all":
			label = "展示全部订阅"
		default:
			label = "顶栏固定显示 " + subProviderGroupTitle(focus)
		}
		return &actionOut{ActionResult: extproto.ActionResult{Text: label}}, nil
	default:
		return nil, extproto.Errorf(errRefused, "%s has no action %q", featureUsage, name)
	}
}
