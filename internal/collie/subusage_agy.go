package collie

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	agyKeychainService   = "gemini"
	agyKeychainAccount   = "antigravity"
	agyKeychainCacheFile = "subusage-agy-keychain.json"
)

type agyKeychainDiskCache struct {
	CDat        string `json:"cdat"`
	MDat        string `json:"mdat"`
	Email       string `json:"email"`
	AccountHash string `json:"account_hash"`
	ExpiresAt   string `json:"expires_at,omitempty"`
}

var defaultAgyBaseURLs = []string{
	"https://daily-cloudcode-pa.googleapis.com",
	"https://cloudcode-pa.googleapis.com",
}

type agyCLIOAuthFile struct {
	Token *struct {
		AccessToken string `json:"access_token"`
		Expiry      string `json:"expiry"`
	} `json:"token"`
	AuthMethod   string `json:"auth_method"`
	IDTokenEmail string `json:"id_token_email"`
}

type geminiOAuthCredsFile struct {
	AccessToken  string `json:"access_token"`
	IDToken      string `json:"id_token"`
	IDTokenEmail string `json:"id_token_email"`
	Expiry       string `json:"expiry"`
	ExpiryDate   int64  `json:"expiry_date"` // unix milliseconds
}

type agyLoadCodeAssistResp struct {
	CurrentTier *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"currentTier"`
	PaidTier *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"paidTier"`
	CloudAICompanionProject json.RawMessage `json:"cloudaicompanionProject"`
}

type agyQuotaSummaryResp struct {
	Groups []struct {
		DisplayName string `json:"displayName"`
		Description string `json:"description"`
		Buckets     []struct {
			BucketID          string   `json:"bucketId"`
			DisplayName       string   `json:"displayName"`
			Window            string   `json:"window"` // "5h" | "weekly"
			RemainingFraction *float64 `json:"remainingFraction"`
			ResetTime         string   `json:"resetTime"`
			Disabled          bool     `json:"disabled"`
		} `json:"buckets"`
	} `json:"groups"`
}

type agyFetchModelsResp struct {
	Models map[string]struct {
		DisplayName string `json:"displayName"`
		QuotaInfo   *struct {
			RemainingFraction *float64 `json:"remainingFraction"`
			ResetTime         string   `json:"resetTime"`
		} `json:"quotaInfo"`
	} `json:"models"`
}

type agyResolvedLocal struct {
	accessToken string
	email       string
	accountHash string
	expiresAt   time.Time
	tokenValid  bool
}

func (c *subUsageCollector) resolveAgyFile(now time.Time) (agyResolvedLocal, bool) {
	token, email, expiry, ok := readAgyLocalToken(c.home)
	if !ok || token == "" {
		return agyResolvedLocal{}, false
	}
	valid := true
	if !expiry.IsZero() {
		valid = expiry.After(now.Add(subUsageExpiryLeeway))
	}
	return agyResolvedLocal{
		accessToken: token,
		email:       email,
		accountHash: hashAccountKey("antigravity", email),
		expiresAt:   expiry,
		tokenValid:  valid,
	}, true
}

func (c *subUsageCollector) inventoryAntigravity(ctx context.Context, now time.Time) *subUsageInventoryItem {
	if loc, ok := c.resolveAgyFile(now); ok {
		var expStr string
		if !loc.expiresAt.IsZero() {
			expStr = loc.expiresAt.UTC().Format(time.RFC3339)
		}
		return &subUsageInventoryItem{
			Provider:       "antigravity",
			AccountHash:    loc.accountHash,
			Email:          loc.email,
			TokenValid:     loc.tokenValid,
			TokenExpiresAt: expStr,
		}
	}
	return c.inventoryAgyKeychain(ctx, now)
}

func (c *subUsageCollector) loadAgyKeychainCacheLocked() agyKeychainCacheEntry {
	if c.agyKeychain.set || c.cacheDir == "" {
		return c.agyKeychain
	}
	b, err := os.ReadFile(filepath.Join(c.cacheDir, agyKeychainCacheFile))
	if err != nil {
		return c.agyKeychain
	}
	var dc agyKeychainDiskCache
	if json.Unmarshal(b, &dc) != nil || dc.CDat == "" || dc.AccountHash == "" {
		return c.agyKeychain
	}
	exp, _ := parseSubTime(dc.ExpiresAt)
	c.agyKeychain = agyKeychainCacheEntry{
		set:         true,
		cdat:        dc.CDat,
		mdat:        dc.MDat,
		email:       dc.Email,
		accountHash: dc.AccountHash,
		expiresAt:   exp,
	}
	return c.agyKeychain
}

func (c *subUsageCollector) saveAgyKeychainCache(entry agyKeychainCacheEntry) {
	c.mu.Lock()
	c.agyKeychain = entry
	dir := c.cacheDir
	c.mu.Unlock()
	if dir == "" {
		return
	}
	p := filepath.Join(dir, agyKeychainCacheFile)
	if !entry.set {
		_ = os.Remove(p)
		return
	}
	if entry.failed || entry.cdat == "" || entry.accountHash == "" {
		return
	}
	dc := agyKeychainDiskCache{
		CDat:        entry.cdat,
		MDat:        entry.mdat,
		Email:       entry.email,
		AccountHash: entry.accountHash,
	}
	if !entry.expiresAt.IsZero() {
		dc.ExpiresAt = entry.expiresAt.UTC().Format(time.RFC3339)
	}
	if b, err := json.Marshal(dc); err == nil {
		_ = os.MkdirAll(dir, 0o700)
		_ = os.WriteFile(p, b, 0o600)
	}
}

func (c *subUsageCollector) inventoryAgyKeychain(ctx context.Context, now time.Time) *subUsageInventoryItem {
	if c.readKeychainMetaFn == nil || c.readKeychainSecretFn == nil {
		return nil
	}
	meta, ok := c.readKeychainMetaFn(ctx, agyKeychainService, agyKeychainAccount)
	if !ok {
		c.saveAgyKeychainCache(agyKeychainCacheEntry{})
		return nil
	}

	c.mu.Lock()
	cached := c.loadAgyKeychainCacheLocked()
	c.mu.Unlock()

	if cached.set && cached.cdat == meta.cdat {
		if cached.mdat == meta.mdat {
			if cached.failed {
				return nil
			}
			valid := true
			var expStr string
			if !cached.expiresAt.IsZero() {
				valid = cached.expiresAt.After(now.Add(subUsageExpiryLeeway))
				expStr = cached.expiresAt.UTC().Format(time.RFC3339)
			}
			return &subUsageInventoryItem{
				Provider:       "antigravity",
				AccountHash:    cached.accountHash,
				Email:          cached.email,
				TokenValid:     valid,
				TokenExpiresAt: expStr,
				FromKeychain:   true,
			}
		}
		// Same Keychain item (cdat unchanged) with a newer mdat means the local
		// agent refreshed the token in-place. Reuse cached account identity
		// without touching -w during inventory; probe will read -w only if hub
		// actually picks this machine.
		if !cached.failed && cached.accountHash != "" {
			expStr := formatKeychainTimeRFC3339(meta.mdat)
			if expStr == "" && !cached.expiresAt.IsZero() {
				expStr = cached.expiresAt.UTC().Format(time.RFC3339)
			}
			return &subUsageInventoryItem{
				Provider:       "antigravity",
				AccountHash:    cached.accountHash,
				Email:          cached.email,
				TokenValid:     true,
				TokenExpiresAt: expStr,
				FromKeychain:   true,
			}
		}
	}

	raw, ok := c.readKeychainSecretFn(ctx, agyKeychainService, agyKeychainAccount)
	var email string
	var expiry time.Time
	var parsed bool
	if ok {
		_, email, expiry, parsed = parseAgyTokenJSON(decodeKeychainSecret(raw))
	}
	entry := agyKeychainCacheEntry{
		set:         true,
		cdat:        meta.cdat,
		mdat:        meta.mdat,
		email:       email,
		accountHash: hashAccountKey("antigravity", email),
		expiresAt:   expiry,
		failed:      !parsed,
	}
	c.saveAgyKeychainCache(entry)
	if !parsed {
		return nil
	}
	valid := true
	var expStr string
	if !expiry.IsZero() {
		valid = expiry.After(now.Add(subUsageExpiryLeeway))
		expStr = expiry.UTC().Format(time.RFC3339)
	}
	return &subUsageInventoryItem{
		Provider:       "antigravity",
		AccountHash:    entry.accountHash,
		Email:          entry.email,
		TokenValid:     valid,
		TokenExpiresAt: expStr,
		FromKeychain:   true,
	}
}

func (c *subUsageCollector) resolveAgyForProbe(ctx context.Context, now time.Time, expectedHash string) (agyResolvedLocal, bool) {
	if loc, ok := c.resolveAgyFile(now); ok {
		return loc, true
	}
	if c.readKeychainMetaFn == nil || c.readKeychainSecretFn == nil {
		return agyResolvedLocal{}, false
	}
	meta, ok := c.readKeychainMetaFn(ctx, agyKeychainService, agyKeychainAccount)
	if !ok {
		c.saveAgyKeychainCache(agyKeychainCacheEntry{})
		return agyResolvedLocal{}, false
	}

	c.mu.Lock()
	cached := c.loadAgyKeychainCacheLocked()
	c.mu.Unlock()
	if cached.set && cached.cdat == meta.cdat && cached.mdat == meta.mdat {
		if cached.failed {
			return agyResolvedLocal{}, false
		}
		if expectedHash != "" && cached.accountHash != "" && !strings.EqualFold(expectedHash, cached.accountHash) {
			return agyResolvedLocal{}, false
		}
		if !cached.expiresAt.IsZero() && !cached.expiresAt.After(now.Add(subUsageExpiryLeeway)) {
			return agyResolvedLocal{
				email:       cached.email,
				accountHash: cached.accountHash,
				expiresAt:   cached.expiresAt,
				tokenValid:  false,
			}, true
		}
	}

	raw, ok := c.readKeychainSecretFn(ctx, agyKeychainService, agyKeychainAccount)
	var token, email string
	var expiry time.Time
	var parsed bool
	if ok {
		token, email, expiry, parsed = parseAgyTokenJSON(decodeKeychainSecret(raw))
	}
	entry := agyKeychainCacheEntry{
		set:         true,
		cdat:        meta.cdat,
		mdat:        meta.mdat,
		email:       email,
		accountHash: hashAccountKey("antigravity", email),
		expiresAt:   expiry,
		failed:      !parsed,
	}
	c.saveAgyKeychainCache(entry)
	if !parsed || token == "" {
		return agyResolvedLocal{}, false
	}
	valid := true
	if !expiry.IsZero() {
		valid = expiry.After(now.Add(subUsageExpiryLeeway))
	}
	return agyResolvedLocal{
		accessToken: token,
		email:       email,
		accountHash: entry.accountHash,
		expiresAt:   expiry,
		tokenValid:  valid,
	}, true
}

func (c *subUsageCollector) probeAntigravity(ctx context.Context, now time.Time, expectedHash string) subUsageProbeResult {
	loc, ok := c.resolveAgyForProbe(ctx, now, expectedHash)
	if !ok {
		return subUsageProbeResult{}
	}
	if expectedHash != "" && loc.accountHash != "" && !strings.EqualFold(expectedHash, loc.accountHash) {
		return subUsageProbeResult{}
	}
	acct := &subUsageAccount{
		Provider:    "antigravity",
		AccountHash: loc.accountHash,
		Email:       loc.email,
		Status:      "ok",
	}
	if !loc.tokenValid {
		acct.Status = "expired"
		acct.Error = "等待本机 Agent 刷新"
		return subUsageProbeResult{Account: acct, AuthFailed: true}
	}

	ua := fmt.Sprintf("antigravity/3.0.0 %s/%s", runtime.GOOS, runtime.GOARCH)
	var (
		baseUsed  string
		projectID string
		lastCode  int
		lastErr   error
		rl        agyRateLimitTracker
	)
	loadBody, _ := json.Marshal(map[string]any{
		"metadata": map[string]any{
			"ideType":    "ANTIGRAVITY",
			"platform":   "PLATFORM_UNSPECIFIED",
			"pluginType": "GEMINI",
		},
	})

	for _, base := range c.agyURLs {
		base = strings.TrimRight(strings.TrimSpace(base), "/")
		if base == "" {
			continue
		}
		reqCtx := ctx
		var reqCancel context.CancelFunc
		if rl.hit {
			var ok bool
			reqCtx, reqCancel, ok = agyRateLimitFallbackContext(ctx)
			if !ok {
				break
			}
		}
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, base+"/v1internal:loadCodeAssist", bytes.NewReader(loadBody))
		if err != nil {
			if reqCancel != nil {
				reqCancel()
			}
			lastErr = err
			continue
		}
		req.Header.Set("Authorization", "Bearer "+loc.accessToken)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", ua)
		code, hdr, body, err := c.doJSONWithHeaders(reqCtx, req)
		reqCtxExpired := reqCtx.Err() != nil
		if reqCancel != nil {
			reqCancel()
		}
		// Extract 429 + Retry-After before checking body read errors so a
		// stalled body on a fallback endpoint cannot discard a longer Retry-After.
		if rl.record(code, hdr, now) {
			if reqCtxExpired {
				break
			}
			continue
		}
		if err != nil {
			lastErr = err
			if rl.hit && reqCtxExpired {
				break
			}
			continue
		}
		lastCode = code
		if code == http.StatusUnauthorized || code == http.StatusForbidden {
			if rl.hit {
				continue
			}
			acct.Status = "expired"
			acct.Error = "等待本机 Agent 刷新"
			return subUsageProbeResult{Account: acct, AuthFailed: true}
		}
		if code < 200 || code >= 300 {
			continue
		}
		var lr agyLoadCodeAssistResp
		if parseSubUsageJSON(body, &lr) != nil {
			continue
		}
		tierID, tierName := "", ""
		if lr.PaidTier != nil && strings.TrimSpace(lr.PaidTier.ID) != "" {
			tierID = strings.TrimSpace(lr.PaidTier.ID)
			tierName = strings.TrimSpace(lr.PaidTier.Name)
		} else if lr.CurrentTier != nil {
			tierID = strings.TrimSpace(lr.CurrentTier.ID)
			tierName = strings.TrimSpace(lr.CurrentTier.Name)
		}
		acct.Plan = tierID
		acct.PlanRaw = tierID
		acct.PlanDisplay = formatSubPlanDisplay("antigravity", tierID, tierID, tierName)
		projectID = parseAgyProjectID(lr.CloudAICompanionProject)
		baseUsed = base
		break
	}

	if baseUsed == "" {
		if res, ok := rl.result(acct); ok {
			return res
		}
		acct.Status = "error"
		if lastCode > 0 {
			acct.Error = fmt.Sprintf("用量接口返回 HTTP %d", lastCode)
		} else if lastErr != nil {
			acct.Error = "请求用量接口超时或网络不可达"
		} else {
			acct.Error = "未能连接 Antigravity 用量接口"
		}
		return subUsageProbeResult{Account: acct}
	}

	modelsBody, _ := json.Marshal(map[string]any{"project": projectID})
	checkedAt := now.UTC().Format(time.RFC3339)

	postAgy := func(reqCtx context.Context, path string) agyCallRes {
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, baseUsed+path, bytes.NewReader(modelsBody))
		if err != nil {
			return agyCallRes{err: err}
		}
		req.Header.Set("Authorization", "Bearer "+loc.accessToken)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", ua)
		code, hdr, body, err := c.doJSONWithHeaders(reqCtx, req)
		return agyCallRes{code: code, hdr: hdr, body: body, err: err}
	}

	// Reserve return margin before ctx expires so slow quota calls cannot cause
	// hub RPC cancellation; after a prior 429, use the stricter fallback budget.
	var fetchCtx context.Context
	var fetchCancel context.CancelFunc
	if rl.hit {
		var ok bool
		fetchCtx, fetchCancel, ok = agyRateLimitFallbackContext(ctx)
		if !ok {
			res, _ := rl.result(acct)
			return res
		}
	} else {
		fetchCtx, fetchCancel = agySupplementContext(ctx)
	}
	defer fetchCancel()
	sumCtx, sumCancel := context.WithCancel(fetchCtx)
	defer sumCancel()
	modCtx, modCancel := context.WithCancel(fetchCtx)
	defer modCancel()

	// Query summary (5H + 7D for Gemini & Partner) and available models (per-model
	// 5H + reset times) in parallel, then merge so partial summary responses (e.g.
	// Partner-only groups or omitted resetTime) keep all available windows.
	sumCh := make(chan agyCallRes, 1)
	modCh := make(chan agyCallRes, 1)
	go func() { sumCh <- postAgy(sumCtx, "/v1internal:retrieveUserQuotaSummary") }()
	go func() { modCh <- postAgy(modCtx, "/v1internal:fetchAvailableModels") }()

	var sumRes, modRes agyCallRes
	var sumWins, modWins []subUsageWindow
	var anyOK, gotSum, gotMod bool
	var backfillTimer *time.Timer
	var backfillCh <-chan time.Time
	defer func() {
		if backfillTimer != nil {
			backfillTimer.Stop()
		}
	}()
	for !gotSum || !gotMod {
		var sCh <-chan agyCallRes
		if !gotSum {
			sCh = sumCh
		}
		var mCh <-chan agyCallRes
		if !gotMod {
			mCh = modCh
		}
		select {
		case sumRes = <-sCh:
			gotSum = true
			if sumRes.err == nil && sumRes.code >= 200 && sumRes.code < 300 {
				var sr agyQuotaSummaryResp
				if parseSubUsageJSON(sumRes.body, &sr) == nil {
					anyOK = true
					sumWins = parseAgyQuotaSummary(sr, checkedAt)
					if !gotMod && agySummaryHasQuota(sumWins) {
						// Check non-blockingly if models already finished so we merge
						// reset times for free when fast, without stalling on slow models.
						select {
						case modRes = <-modCh:
							gotMod = true
							if modRes.err == nil && modRes.code >= 200 && modRes.code < 300 {
								var mr agyFetchModelsResp
								if parseSubUsageJSON(modRes.body, &mr) == nil {
									modWins = parseAgyFetchModels(mr, checkedAt)
								}
							}
						default:
						}
					}
					if !gotMod && agySummaryHasQuota(sumWins) {
						wait := agyOptionalBackfillWait(fetchCtx, sumWins)
						if wait <= 0 {
							modCancel()
							gotMod = true
						} else {
							backfillTimer = time.NewTimer(wait)
							backfillCh = backfillTimer.C
						}
					}
				}
			}
		case modRes = <-mCh:
			gotMod = true
			if modRes.err == nil && modRes.code >= 200 && modRes.code < 300 {
				var mr agyFetchModelsResp
				if parseSubUsageJSON(modRes.body, &mr) == nil {
					anyOK = true
					modWins = parseAgyFetchModels(mr, checkedAt)
				}
			}
		case <-backfillCh:
			modCancel()
			gotMod = true
		case <-fetchCtx.Done():
			sumCancel()
			modCancel()
			drainAgyCalls(ctx, &sumRes, &modRes, &gotSum, &gotMod, sumCh, modCh)
		}
	}

	wins, limited, availAt := mergeAgyWindows(sumWins, modWins, now)
	if len(wins) > 0 {
		acct.Windows = wins
		if limited {
			acct.Status = "limited"
			acct.AvailableAt = availAt
		}
		return subUsageProbeResult{Account: acct}
	}

	rl.record(sumRes.code, sumRes.hdr, now)
	rl.record(modRes.code, modRes.hdr, now)
	if res, ok := rl.result(acct); ok {
		return res
	}

	if sumRes.code == http.StatusUnauthorized || sumRes.code == http.StatusForbidden ||
		modRes.code == http.StatusUnauthorized || modRes.code == http.StatusForbidden {
		acct.Status = "expired"
		acct.Error = "等待本机 Agent 刷新"
		return subUsageProbeResult{Account: acct, AuthFailed: true}
	}
	if anyOK {
		return subUsageProbeResult{Skip: true}
	}

	acct.Status = "error"
	switch {
	case modRes.code > 0 && (modRes.code < 200 || modRes.code >= 300):
		acct.Error = fmt.Sprintf("模型额度接口返回 HTTP %d", modRes.code)
	case sumRes.code > 0 && (sumRes.code < 200 || sumRes.code >= 300):
		acct.Error = fmt.Sprintf("模型额度接口返回 HTTP %d", sumRes.code)
	case modRes.err != nil || sumRes.err != nil || fetchCtx.Err() != nil:
		acct.Error = "拉取模型额度超时"
	default:
		acct.Error = "模型额度返回格式无法解析"
	}
	return subUsageProbeResult{Account: acct}
}

const (
	agySupplementReturnMargin = 200 * time.Millisecond
	agyResetBackfillWait      = 1500 * time.Millisecond
	agyResetBackfillMinRemain = 2 * time.Second
)

func agySupplementContext(ctx context.Context) (context.Context, context.CancelFunc) {
	dl, ok := ctx.Deadline()
	if !ok {
		return context.WithCancel(ctx)
	}
	rem := time.Until(dl)
	if rem <= 40*time.Millisecond {
		return context.WithCancel(ctx)
	}
	margin := agySupplementReturnMargin
	if q := rem / 4; q < margin {
		margin = q
	}
	return context.WithDeadline(ctx, dl.Add(-margin))
}

// agySummaryHasQuota reports whether retrieveUserQuotaSummary already returned
// Gemini quota (e.g. 5H/7D/Partner), making fetchAvailableModels only an
// optional reset-time backfill that should not stall the probe.
func agySummaryHasQuota(wins []subUsageWindow) bool {
	for _, w := range wins {
		if w.Kind == "gemini_five_hour" {
			return true
		}
	}
	return false
}

// agyOptionalBackfillWait returns how long to wait for fetchAvailableModels to
// backfill a missing Partner 5H window or missing Gemini 5H reset time once
// summary already provided Gemini quota. Returns 0 (cancel immediately) when
// summary already carries both Gemini 5H (with reset time) and Partner 5H, or
// when remaining budget cannot afford cross-node RTT overhead.
func agyOptionalBackfillWait(ctx context.Context, wins []subUsageWindow) time.Duration {
	var hasGemReset, hasPartner5H bool
	for _, w := range wins {
		if w.Kind == "gemini_five_hour" && w.ResetsAt != "" {
			hasGemReset = true
		}
		if w.Kind == "partner_five_hour" {
			hasPartner5H = true
		}
	}
	if hasGemReset && hasPartner5H {
		return 0
	}
	dl, ok := ctx.Deadline()
	if !ok {
		return agyResetBackfillWait
	}
	avail := time.Until(dl) - agyResetBackfillMinRemain
	if avail <= 0 {
		return 0
	}
	if avail < agyResetBackfillWait {
		return avail
	}
	return agyResetBackfillWait
}

func parseAgyFetchModels(mr agyFetchModelsResp, checkedAt string) []subUsageWindow {
	type bucket struct {
		found    bool
		maxUsed  float64
		earliest time.Time
		resetRaw string
	}
	var geminiB, partnerB bucket
	updateBucket := func(b *bucket, rem float64, resetStr string) {
		used := clampPct((1 - rem) * 100)
		if !b.found || used > b.maxUsed {
			b.maxUsed = used
		}
		if t, ok := parseSubTime(resetStr); ok {
			if b.earliest.IsZero() || t.Before(b.earliest) {
				b.earliest = t
				b.resetRaw = t.UTC().Format(time.RFC3339)
			}
		}
		b.found = true
	}

	for id, m := range mr.Models {
		if m.QuotaInfo == nil || m.QuotaInfo.RemainingFraction == nil {
			continue
		}
		lid := strings.ToLower(strings.TrimSpace(id))
		if strings.HasPrefix(lid, "tab_") {
			continue
		}
		rem := *m.QuotaInfo.RemainingFraction
		switch {
		case strings.HasPrefix(lid, "gemini-"):
			updateBucket(&geminiB, rem, m.QuotaInfo.ResetTime)
		case strings.HasPrefix(lid, "claude-") || strings.HasPrefix(lid, "gpt-oss-"):
			updateBucket(&partnerB, rem, m.QuotaInfo.ResetTime)
		}
	}

	var wins []subUsageWindow
	if geminiB.found {
		wins = append(wins, subUsageWindow{
			Kind:        "gemini_five_hour",
			Label:       "5H",
			Scope:       "model",
			ScopedModel: "gemini",
			UsedPercent: geminiB.maxUsed,
			ResetsAt:    geminiB.resetRaw,
			CheckedAt:   checkedAt,
		})
	}
	if partnerB.found {
		wins = append(wins, subUsageWindow{
			Kind:        "partner_five_hour",
			Label:       "Partner 5H",
			Scope:       "model",
			ScopedModel: "partner",
			UsedPercent: partnerB.maxUsed,
			ResetsAt:    partnerB.resetRaw,
			CheckedAt:   checkedAt,
		})
	}
	return wins
}

func mergeAgyWindows(summaryWins, modelWins []subUsageWindow, now time.Time) (wins []subUsageWindow, limited bool, availableAt string) {
	byKind := make(map[string]subUsageWindow, len(summaryWins)+len(modelWins))
	for _, w := range modelWins {
		byKind[w.Kind] = w
	}
	for _, w := range summaryWins {
		if prev, ok := byKind[w.Kind]; ok && w.ResetsAt == "" && prev.ResetsAt != "" {
			w.ResetsAt = prev.ResetsAt
		}
		byKind[w.Kind] = w
	}

	order := []string{"gemini_five_hour", "gemini_weekly", "partner_five_hour", "partner_weekly"}
	var hasGemini, geminiExhausted, hasPartner, partnerExhausted bool
	var earliestReset time.Time
	for _, kind := range order {
		w, ok := byKind[kind]
		if !ok {
			continue
		}
		wins = append(wins, w)
		t, hasReset := parseSubTime(w.ResetsAt)
		activeExhausted := w.UsedPercent >= 99.9 && (!hasReset || t.After(now))
		switch w.ScopedModel {
		case "gemini":
			hasGemini = true
			if activeExhausted {
				geminiExhausted = true
				if hasReset && (earliestReset.IsZero() || t.Before(earliestReset)) {
					earliestReset = t
				}
			}
		case "partner":
			hasPartner = true
			if activeExhausted {
				partnerExhausted = true
			}
		}
	}
	if hasGemini && geminiExhausted && (!hasPartner || partnerExhausted) {
		limited = true
		if !earliestReset.IsZero() {
			availableAt = earliestReset.UTC().Format(time.RFC3339)
		}
	}
	return wins, limited, availableAt
}

func parseAgyQuotaSummary(sr agyQuotaSummaryResp, checkedAt string) []subUsageWindow {
	type winKey struct {
		scopedModel string
		window      string // "5h" | "weekly"
	}
	type agg struct {
		kind        string
		label       string
		scopedModel string
		maxUsed     float64
		earliest    time.Time
		resetRaw    string
	}
	byKey := map[winKey]*agg{}

	for _, g := range sr.Groups {
		gText := strings.ToLower(strings.TrimSpace(g.DisplayName + " " + g.Description))
		for _, b := range g.Buckets {
			if b.Disabled || b.RemainingFraction == nil {
				continue
			}
			bid := strings.ToLower(strings.TrimSpace(b.BucketID))
			wStr := strings.ToLower(strings.TrimSpace(b.Window))
			bText := bid + " " + strings.ToLower(strings.TrimSpace(b.DisplayName))

			var scopedModel string
			switch {
			case strings.Contains(bid, "gemini") || strings.Contains(gText, "gemini"):
				scopedModel = "gemini"
			case strings.Contains(bid, "3p") || strings.Contains(bid, "partner") || strings.Contains(gText, "claude") || strings.Contains(gText, "gpt") || strings.Contains(gText, "partner"):
				scopedModel = "partner"
			default:
				continue
			}

			var winNorm, kind, label string
			switch {
			case wStr == "5h" || wStr == "five_hour" || strings.Contains(bText, "5h") || strings.Contains(bText, "five hour"):
				winNorm = "5h"
				if scopedModel == "gemini" {
					kind, label = "gemini_five_hour", "5H"
				} else {
					kind, label = "partner_five_hour", "Partner 5H"
				}
			case wStr == "weekly" || wStr == "week" || wStr == "7d" || strings.Contains(bText, "weekly") || strings.Contains(bText, "7d"):
				winNorm = "weekly"
				if scopedModel == "gemini" {
					kind, label = "gemini_weekly", "7D"
				} else {
					kind, label = "partner_weekly", "Partner 7D"
				}
			default:
				continue
			}

			used := clampPct((1 - *b.RemainingFraction) * 100)
			k := winKey{scopedModel: scopedModel, window: winNorm}
			cur := byKey[k]
			if cur == nil {
				cur = &agg{kind: kind, label: label, scopedModel: scopedModel, maxUsed: used}
				byKey[k] = cur
			} else if used > cur.maxUsed {
				cur.maxUsed = used
			}
			if t, ok := parseSubTime(b.ResetTime); ok {
				if cur.earliest.IsZero() || t.Before(cur.earliest) {
					cur.earliest = t
					cur.resetRaw = t.UTC().Format(time.RFC3339)
				}
			}
		}
	}

	order := []winKey{
		{scopedModel: "gemini", window: "5h"},
		{scopedModel: "gemini", window: "weekly"},
		{scopedModel: "partner", window: "5h"},
		{scopedModel: "partner", window: "weekly"},
	}
	var wins []subUsageWindow
	for _, k := range order {
		cur := byKey[k]
		if cur == nil {
			continue
		}
		wins = append(wins, subUsageWindow{
			Kind:        cur.kind,
			Label:       cur.label,
			Scope:       "model",
			ScopedModel: cur.scopedModel,
			UsedPercent: cur.maxUsed,
			ResetsAt:    cur.resetRaw,
			CheckedAt:   checkedAt,
		})
	}
	return wins
}

func readAgyLocalToken(home string) (token, email string, expiry time.Time, ok bool) {
	for _, p := range []string{
		filepath.Join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token"),
		filepath.Join(home, ".gemini", "oauth_creds.json"),
	} {
		if b, err := os.ReadFile(p); err == nil {
			if tok, em, exp, ok := parseAgyTokenJSON(b); ok {
				return tok, em, exp, true
			}
		}
	}
	return "", "", time.Time{}, false
}

func parseAgyTokenJSON(b []byte) (token, email string, expiry time.Time, ok bool) {
	var f agyCLIOAuthFile
	if json.Unmarshal(b, &f) == nil && f.Token != nil && strings.TrimSpace(f.Token.AccessToken) != "" {
		var exp time.Time
		if t, ok := parseSubTime(f.Token.Expiry); ok {
			exp = t
		}
		return strings.TrimSpace(f.Token.AccessToken), strings.TrimSpace(f.IDTokenEmail), exp, true
	}
	var g geminiOAuthCredsFile
	if json.Unmarshal(b, &g) == nil && strings.TrimSpace(g.AccessToken) != "" {
		var exp time.Time
		if g.ExpiryDate > 0 {
			exp = time.UnixMilli(g.ExpiryDate)
		} else if t, ok := parseSubTime(g.Expiry); ok {
			exp = t
		}
		em := strings.TrimSpace(g.IDTokenEmail)
		if em == "" {
			em = parseJWTClaimEmail(g.IDToken)
		}
		return strings.TrimSpace(g.AccessToken), em, exp, true
	}
	return "", "", time.Time{}, false
}

func decodeKeychainSecret(raw []byte) []byte {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return nil
	}
	if len(s)%2 == 0 && isASCIIHex(s) {
		if dec, err := hex.DecodeString(s); err == nil {
			s = strings.TrimSpace(string(dec))
		}
	}
	const b64Prefix = "go-keyring-base64:"
	if strings.HasPrefix(s, b64Prefix) {
		enc := strings.TrimSpace(s[len(b64Prefix):])
		if dec, err := base64.StdEncoding.DecodeString(enc); err == nil {
			return dec
		}
		if dec, err := base64.RawStdEncoding.DecodeString(enc); err == nil {
			return dec
		}
	}
	return []byte(s)
}

func isASCIIHex(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func parseKeychainMetaOutput(out string) keychainMeta {
	var m keychainMeta
	for _, line := range strings.Split(out, "\n") {
		s := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(s, `"cdat"`):
			m.cdat = extractKeychainQuotedValue(s)
		case strings.HasPrefix(s, `"mdat"`):
			m.mdat = extractKeychainQuotedValue(s)
		}
	}
	return m
}

func extractKeychainQuotedValue(line string) string {
	_, rhs, ok := strings.Cut(line, "=")
	if !ok {
		return ""
	}
	end := strings.LastIndexByte(rhs, '"')
	if end <= 0 {
		return ""
	}
	start := strings.LastIndexByte(rhs[:end], '"')
	if start < 0 || start+1 >= end {
		return ""
	}
	val := rhs[start+1 : end]
	val = strings.TrimSuffix(val, `\000`)
	val = strings.TrimRight(val, "\x00")
	return strings.TrimSpace(val)
}

func formatKeychainTimeRFC3339(raw string) string {
	if t, err := time.Parse("20060102150405Z", raw); err == nil {
		return t.UTC().Format(time.RFC3339)
	}
	return ""
}

func parseJWTClaimEmail(jwt string) string {
	parts := strings.Split(strings.TrimSpace(jwt), ".")
	if len(parts) < 2 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var c struct {
		Email string `json:"email"`
	}
	if json.Unmarshal(raw, &c) != nil {
		return ""
	}
	return strings.TrimSpace(c.Email)
}

func parseAgyProjectID(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var obj struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return strings.TrimSpace(obj.ID)
	}
	return ""
}
