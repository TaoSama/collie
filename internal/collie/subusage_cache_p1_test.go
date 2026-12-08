package collie

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSubUsageDarwinKeychainExit44RetainsCache(t *testing.T) {
	if got := darwinKeychainExitState(nil); got != credOK {
		t.Fatalf("darwinKeychainExitState(nil) = %v, want credOK", got)
	}
	exit44Err := exec.Command("sh", "-c", "exit 44").Run()
	if exit44Err == nil {
		t.Fatal("expected non-nil error for exit 44")
	}
	if got := darwinKeychainExitState(exit44Err); got != credFailed {
		t.Fatalf("darwinKeychainExitState(exit 44) = %v, want credFailed", got)
	}
	exit36Err := exec.Command("sh", "-c", "exit 36").Run()
	if got := darwinKeychainExitState(exit36Err); got != credFailed {
		t.Fatalf("darwinKeychainExitState(exit 36) = %v, want credFailed", got)
	}

	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("COLLIE_HOME", dir)
	t.Setenv("HOME", home)

	var nowMu sync.Mutex
	curNow := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return curNow
	}
	advanceNow := func(d time.Duration) {
		nowMu.Lock()
		curNow = curNow.Add(d)
		nowMu.Unlock()
	}

	if err := os.WriteFile(filepath.Join(home, ".claude.json"),
		[]byte(`{"oauthAccount":{"emailAddress":"kc44@example.com","accountUuid":"uuid-kc-44"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := getNow()
		writeJSON(w, 200, map[string]any{
			"five_hour": map[string]any{"utilization": 22.0, "resets_at": n.Add(3 * time.Hour).Format(time.RFC3339)},
			"seven_day": map[string]any{"utilization": 34.0, "resets_at": n.Add(96 * time.Hour).Format(time.RFC3339)},
		})
	}))
	defer upstream.Close()

	var kcExit44 atomic.Bool
	h, closeDB := attachUsageHostWithDB(t, dir)
	defer closeDB()
	col := h.s.localSubUsageCollector()
	col.home = home
	col.claudeEnvFn = nil
	col.now = getNow
	col.client = rewriteHTTPClient(upstream.URL, nil)
	col.readClaudeKeychainFn = readLocalKeychainSecret
	col.readCodexKeychainFn = readLocalKeychainSecret
	col.readKeychainMetaFn = readLocalKeychainMeta
	col.readKeychainSecretFn = readLocalKeychainAccountSecret
	col.readKeychainSecretStatusFn = func(_ context.Context, service, _ string) ([]byte, subUsageCredState) {
		if kcExit44.Load() {
			return nil, darwinKeychainExitState(exit44Err)
		}
		if strings.HasPrefix(service, "Claude Code-credentials") {
			return []byte(fmt.Sprintf(`{"claudeAiOauth":{"accessToken":"sk-ant-oat01-kc44","expiresAt":%d,"subscriptionType":"max","rateLimitTier":"default_claude_max_5x"}}`,
				getNow().Add(4*time.Hour).UnixMilli())), credOK
		}
		return nil, darwinKeychainExitState(exit44Err)
	}
	col.readKeychainMetaStatusFn = func(_ context.Context, _, _ string) (keychainMeta, subUsageCredState) {
		return keychainMeta{}, darwinKeychainExitState(exit44Err)
	}
	h.s.usageHub().now = getNow

	slots1 := h.headerStatuses(context.Background(), "claude-opus-4", true)
	if row := findQuotaRow(slots1[0].Status, "Claude"); row == nil || len(row.Meters) != 2 {
		t.Fatalf("warm Claude from Keychain should have 5H+7D, got %+v", row)
	}

	col.mu.Lock()
	col.agyKeychain = agyKeychainCacheEntry{set: true, cdat: "c1", mdat: "m1", accountHash: "g-44"}
	col.mu.Unlock()

	advanceNow(10 * time.Minute)
	kcExit44.Store(true)
	inv := col.inventory(context.Background())
	for _, prov := range []string{"claude", "codex", "antigravity"} {
		if inv.ProviderErrors[prov] == "" {
			t.Fatalf("exit 44 must set ProviderErrors[%q], got %+v", prov, inv.ProviderErrors)
		}
	}
	col.mu.Lock()
	agyKept := col.agyKeychain.set && col.agyKeychain.accountHash == "g-44"
	col.mu.Unlock()
	if !agyKept {
		t.Fatal("Keychain exit 44 must not wipe Antigravity metadata cache")
	}

	slots2 := h.headerStatuses(context.Background(), "claude-opus-4", true)
	row2 := findQuotaRow(slots2[0].Status, "Claude")
	if row2 == nil || len(row2.Meters) != 2 || !hasBadge(row2, "缓存") || !strings.Contains(row2.Detail, "本地凭据读取失败") {
		t.Fatalf("Keychain exit 44 must retain cached Claude 5H+7D, got %+v", row2)
	}
	if raw := h.store.kv(usageCacheKVKey); !strings.Contains(raw, subUsageLocalMachineID) {
		t.Fatalf("Keychain exit 44 must retain persisted KV, got %q", raw)
	}
}

func TestSubUsageTimeoutReusingLastSnapPrunesExpiredWindows(t *testing.T) {
	h := setupUsageTestHost(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	uh := h.s.usageHub()
	uh.now = func() time.Time { return now }

	// Case 1: lastSnap collected 2m ago has a single 5H window now at 24h1m0s (>24h).
	// Timeout while another collect is in-flight must prune 5H and mark TransientEmpty.
	block1 := make(chan struct{})
	expiredWinAt := now.Add(-(24*time.Hour + time.Minute))
	uh.mu.Lock()
	uh.cacheLoaded = true
	uh.inFlight = block1
	uh.lastSnap = &subUsageSnapshot{
		CollectedAt: now.Add(-2 * time.Minute),
		CachedAccounts: []subUsageAccount{{
			Provider: "claude", AccountHash: "c-exp", PlanDisplay: "Pro ($20)", Status: "ok",
			Stale: true, CachedAt: now.Add(-2 * time.Hour).Format(time.RFC3339),
			Error: "使用缓存（2h 前）· 用量接口限流，已自动退避",
			Windows: []subUsageWindow{
				{Kind: "five_hour", Label: "5H", UsedPercent: 20, ResetsAt: now.Add(3 * time.Hour).Format(time.RFC3339), CheckedAt: expiredWinAt.Format(time.RFC3339)},
			},
		}},
	}
	uh.mu.Unlock()

	cctx1, cancel1 := context.WithCancel(context.Background())
	cancel1()
	slots1 := h.headerStatuses(cctx1, "claude-opus-4", false)
	close(block1)
	if len(slots1) != 1 || slots1[0].State != "error" || slots1[0].Status == nil {
		t.Fatalf("expired lastSnap on timeout must emit state=error, got %+v", slots1)
	}
	if slots1[0].Status.Compact != "用量 · 暂不可用" {
		t.Fatalf("expired lastSnap compact = %q, want 用量 · 暂不可用", slots1[0].Status.Compact)
	}
	if row := findQuotaRow(slots1[0].Status, "Claude"); row != nil {
		t.Fatalf("expired 24h1m 5H window must be dropped from drawer, got %+v", row)
	}

	// Case 2: lastSnap has 5H at exact 24h0m0s (keep) and 7D at 24h0m1s (prune).
	block2 := make(chan struct{})
	exact24h := now.Add(-24 * time.Hour)
	over24h := now.Add(-(24*time.Hour + time.Second))
	uh.mu.Lock()
	uh.inFlight = block2
	uh.lastSnap = &subUsageSnapshot{
		CollectedAt: now.Add(-2 * time.Minute),
		Machines: []subUsageMachineNode{{
			ID: "node-a", Name: "node-a", Online: true,
			Report: subUsageMachineReport{
				Accounts: []subUsageAccount{{
					Provider: "claude", AccountHash: "c-boundary", PlanDisplay: "Pro ($20)", Status: "ok",
					Windows: []subUsageWindow{
						{Kind: "five_hour", Label: "5H", UsedPercent: 20, ResetsAt: now.Add(3 * time.Hour).Format(time.RFC3339), CheckedAt: exact24h.Format(time.RFC3339)},
						{Kind: "seven_day", Label: "7D", UsedPercent: 50, ResetsAt: now.Add(72 * time.Hour).Format(time.RFC3339), CheckedAt: over24h.Format(time.RFC3339), Stale: true},
					},
				}},
			},
		}},
	}
	uh.mu.Unlock()

	cctx2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	slots2 := h.headerStatuses(cctx2, "claude-opus-4", false)
	close(block2)
	if len(slots2) != 1 || slots2[0].State != "ok" {
		t.Fatalf("boundary lastSnap on timeout should stay ok with 5H, got %+v", slots2)
	}
	row2 := findQuotaRow(slots2[0].Status, "Claude")
	if row2 == nil || len(row2.Meters) != 1 || row2.Meters[0].Label != "5H" {
		t.Fatalf("timeout lastSnap must keep exact 24h 5H and prune 24h+1s 7D, got %+v", row2)
	}
}

func TestSubUsagePersistedCacheStripsEmailWhileLiveKeepsIt(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("COLLIE_HOME", dir)
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	const secretEmail = "alice.secret@example.com"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/sub-usage/inventory":
			writeJSON(w, 200, subUsageInventory{
				CollectedAt: now.Format(time.RFC3339),
				Today: tokenDayStats{
					Tokens: 12000,
					ByProvider: map[string]tokenDayStats{
						"claude": {Tokens: 12000, Requests: 4},
					},
				},
				Accounts: []subUsageInventoryItem{{
					Provider: "claude", AccountHash: "c-email-1", Email: secretEmail,
					PlanDisplay: "Pro ($20)", TokenValid: true, TokenExpiresAt: now.Add(4 * time.Hour).Format(time.RFC3339),
				}},
			})
		case "/api/sub-usage/probe":
			writeJSON(w, 200, subUsageProbeResult{
				Account: &subUsageAccount{
					Provider: "claude", AccountHash: "c-email-1", Email: secretEmail,
					PlanDisplay: "Pro ($20)", Status: "ok",
					Windows: []subUsageWindow{
						{Kind: "five_hour", Label: "5H", UsedPercent: 15, ResetsAt: now.Add(3 * time.Hour).Format(time.RFC3339), CheckedAt: now.Format(time.RFC3339)},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	h1, close1 := attachUsageHostWithDB(t, dir)
	h1.s.localSubUsageCollector().home = t.TempDir()
	h1.s.localSubUsageCollector().claudeEnvFn = nil
	h1.s.localSubUsageCollector().readClaudeKeychainFn = nil
	h1.s.localSubUsageCollector().readCodexKeychainFn = nil
	h1.s.localSubUsageCollector().readKeychainMetaFn = nil
	h1.s.herdr.attach(&Machine{ID: "node-m", Name: "node-m", Online: true, client: rewriteHTTPClient(srv.URL, nil)})
	h1.s.usageHub().now = func() time.Time { return now }

	// 1. Live view keeps the email in the machine breakdown sublabel.
	slotsLive := h1.headerStatuses(context.Background(), "claude-opus-4", true)
	foundLiveEmail := false
	for _, sec := range slotsLive[0].Status.Sections {
		if sec.Title == "node-m" {
			for _, r := range sec.Rows {
				if r.Sublabel == secretEmail {
					foundLiveEmail = true
				}
			}
		}
	}
	if !foundLiveEmail {
		t.Fatalf("live machine section should still show email sublabel, got %+v", slotsLive[0].Status.Sections)
	}

	// 2. Persisted SQLite subusage_cache_v1 must NOT contain the email.
	rawKV := h1.store.kv(usageCacheKVKey)
	if rawKV == "" {
		t.Fatal("expected non-empty persisted subusage_cache_v1")
	}
	if strings.Contains(rawKV, secretEmail) {
		t.Fatalf("persisted subusage_cache_v1 must not store raw email, got %q", rawKV)
	}
	var parsed persistedSubUsageCache
	if err := json.Unmarshal([]byte(rawKV), &parsed); err != nil {
		t.Fatalf("unmarshal persisted cache: %v", err)
	}
	for k, item := range parsed.Entries {
		if item.Account.Email != "" {
			t.Fatalf("persisted entry %q retained Email=%q", k, item.Account.Email)
		}
	}

	// 3. Legacy persisted entry with Email is also stripped upon ensureCacheLoaded.
	legacy := parsed
	for k, item := range legacy.Entries {
		item.Account.Email = secretEmail
		legacy.Entries[k] = item
	}
	b, _ := json.Marshal(legacy)
	if err := h1.store.writeKV(usageCacheKVKey, string(b)); err != nil {
		t.Fatal(err)
	}
	close1()

	h2, close2 := attachUsageHostWithDB(t, dir)
	defer close2()
	h2.s.usageHub().ensureCacheLoaded(now.Add(5 * time.Minute))
	h2.s.usageHub().mu.Lock()
	for k, st := range h2.s.usageHub().acctState {
		if st.lastGood != nil && st.lastGood.Email != "" {
			h2.s.usageHub().mu.Unlock()
			t.Fatalf("reloaded legacy entry %q kept Email=%q", k, st.lastGood.Email)
		}
	}
	h2.s.usageHub().mu.Unlock()
}

func TestSubUsageCodexPartialStaleMonthlyWindowText(t *testing.T) {
	now := time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC)
	kind, monthLabel := codexWindowKindLabel(30 * 86400)
	if kind != "monthly" || monthLabel != "月" {
		t.Fatalf("codexWindowKindLabel(30d) = (%q, %q), want (monthly, 月)", kind, monthLabel)
	}
	snap := subUsageSnapshot{
		CollectedAt: now,
		Machines: []subUsageMachineNode{{
			ID: "node-c", Name: "node-c", Online: true,
			Report: subUsageMachineReport{
				Accounts: []subUsageAccount{{
					Provider: "codex", AccountHash: "x-month", PlanDisplay: "Pro", Status: "ok",
					Windows: []subUsageWindow{
						{Kind: "five_hour", Label: "5H", UsedPercent: 15, ResetsAt: now.Add(3 * time.Hour).Format(time.RFC3339), CheckedAt: now.Format(time.RFC3339)},
						{Kind: kind, Label: monthLabel, UsedPercent: 40, ResetsAt: now.Add(240 * time.Hour).Format(time.RFC3339), CheckedAt: now.Add(-4 * time.Hour).Format(time.RFC3339), Stale: true},
					},
				}},
			},
		}},
	}
	hs := buildSubUsageHeaderStatus(snap, subUsageConfig{PercentMode: "remaining", DedupeAccounts: true}, "gpt-5.4", now)
	row := findQuotaRow(&hs, "Codex")
	if row == nil {
		t.Fatalf("expected Codex row, got %+v", hs.Sections)
	}
	if row.Detail != "部分窗口使用缓存（月 4h 前）" {
		t.Fatalf("Codex partial monthly detail = %q, want 部分窗口使用缓存（月 4h 前）", row.Detail)
	}
}
