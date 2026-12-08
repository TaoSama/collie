package collie

import (
	"context"
	"encoding/base64"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSubUsageAgyKeychainTransientFailureNotPermanent(t *testing.T) {
	var stateMu sync.Mutex
	curNow := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		stateMu.Lock()
		defer stateMu.Unlock()
		return curNow
	}
	advanceNow := func(d time.Duration) {
		stateMu.Lock()
		curNow = curNow.Add(d)
		stateMu.Unlock()
	}

	makePayload := func(tok, email string, exp time.Time) string {
		raw := fmt.Sprintf(`{"token":{"access_token":%q,"expiry":%q},"id_token_email":%q}`,
			tok, exp.Format(time.RFC3339), email)
		return "go-keyring-base64:" + base64.StdEncoding.EncodeToString([]byte(raw))
	}

	curMeta := keychainMeta{cdat: "20261208010000Z", mdat: "20261208010000Z"}
	curSecret := makePayload("ya29.kc-token-1", "user@example.com", curNow.Add(4*time.Hour))
	secretOK := false
	var secretReads atomic.Int32

	c := newSubUsageCollector(t.TempDir(), nil)
	c.cacheDir = t.TempDir()
	c.now = getNow
	c.readKeychainMetaFn = func(_ context.Context, _, _ string) (keychainMeta, bool) {
		stateMu.Lock()
		defer stateMu.Unlock()
		return curMeta, true
	}
	c.readKeychainSecretFn = func(_ context.Context, _, _ string) ([]byte, bool) {
		secretReads.Add(1)
		stateMu.Lock()
		defer stateMu.Unlock()
		if !secretOK {
			return nil, false
		}
		return []byte(curSecret), true
	}

	// 1. Cold inventory transient failure (locked keychain / timeout): must report
	// ProviderErrors and must NOT write a permanent failed:true cache entry.
	inv1 := c.inventory(context.Background())
	if len(inv1.Accounts) != 0 || inv1.ProviderErrors["antigravity"] == "" {
		t.Fatalf("cold transient failure: accounts=%+v providerErrors=%+v", inv1.Accounts, inv1.ProviderErrors)
	}
	c.mu.Lock()
	coldCached := c.agyKeychain
	c.mu.Unlock()
	if coldCached.set || coldCached.failed {
		t.Fatalf("transient keychain read failure must not persist failed cache entry, got %+v", coldCached)
	}

	// Short cooldown suppresses repeated -w prompts within agyKeychainReadFailTTL.
	advanceNow(10 * time.Second)
	inv2 := c.inventory(context.Background())
	if len(inv2.Accounts) != 0 || inv2.ProviderErrors["antigravity"] == "" || secretReads.Load() != 1 {
		t.Fatalf("within cooldown: accounts=%+v errs=%+v secretReads=%d", inv2.Accounts, inv2.ProviderErrors, secretReads.Load())
	}

	// Once unlocked and cooldown elapses, same (cdat, mdat) recovers without restart.
	stateMu.Lock()
	secretOK = true
	stateMu.Unlock()
	advanceNow(agyKeychainReadFailTTL)
	inv3 := c.inventory(context.Background())
	if len(inv3.Accounts) != 1 || inv3.Accounts[0].Email != "user@example.com" || !inv3.Accounts[0].TokenValid || inv3.ProviderErrors["antigravity"] != "" {
		t.Fatalf("expected recovery after cooldown, got accounts=%+v errs=%+v", inv3.Accounts, inv3.ProviderErrors)
	}
	if secretReads.Load() != 2 {
		t.Fatalf("expected secretReads=2 after recovery, got %d", secretReads.Load())
	}

	// 2. Warm resolveAgyForProbe transient failure must NOT overwrite valid cached
	// identity with failed:true, and must recover after cooldown.
	stateMu.Lock()
	secretOK = false
	stateMu.Unlock()
	if _, ok := c.resolveAgyForProbe(context.Background(), getNow(), ""); ok {
		t.Fatalf("expected resolveAgyForProbe to fail while keychain is locked")
	}
	c.mu.Lock()
	warmCached := c.agyKeychain
	c.mu.Unlock()
	if !warmCached.set || warmCached.failed || warmCached.email != "user@example.com" {
		t.Fatalf("probe transient failure must preserve valid cached identity, got %+v", warmCached)
	}
	invLocked := c.inventory(context.Background())
	if len(invLocked.Accounts) != 1 || invLocked.Accounts[0].Email != "user@example.com" {
		t.Fatalf("inventory must keep cached identity after probe transient failure, got %+v", invLocked.Accounts)
	}
	stateMu.Lock()
	secretOK = true
	stateMu.Unlock()
	advanceNow(agyKeychainReadFailTTL)
	loc, ok := c.resolveAgyForProbe(context.Background(), getNow(), "")
	if !ok || loc.accessToken != "ya29.kc-token-1" || loc.email != "user@example.com" {
		t.Fatalf("expected probe recovery after cooldown, got ok=%v loc=%+v", ok, loc)
	}

	// 3. In-place token refresh (new mdat) bypasses active cooldown immediately.
	stateMu.Lock()
	curMeta.mdat = "20261208020000Z"
	secretOK = false
	stateMu.Unlock()
	if _, ok := c.resolveAgyForProbe(context.Background(), getNow(), ""); ok {
		t.Fatalf("expected probe failure for locked mdat2")
	}
	stateMu.Lock()
	curMeta.mdat = "20261208020100Z"
	curSecret = makePayload("ya29.kc-token-2", "user@example.com", curNow.Add(4*time.Hour))
	secretOK = true
	stateMu.Unlock()
	locRefreshed, ok := c.resolveAgyForProbe(context.Background(), getNow(), "")
	if !ok || locRefreshed.accessToken != "ya29.kc-token-2" {
		t.Fatalf("new mdat must bypass cooldown immediately, got ok=%v loc=%+v", ok, locRefreshed)
	}

	// 4. Corrupt JSON (secSt == credOK && !parsed) IS permanently cached as failed:true
	// for the same (cdat, mdat) until metadata changes.
	stateMu.Lock()
	curMeta = keychainMeta{cdat: "20261208030000Z", mdat: "20261208030000Z"}
	curSecret = "{corrupt-json"
	secretOK = true
	stateMu.Unlock()
	readsBeforeCorrupt := secretReads.Load()
	invBad := c.inventory(context.Background())
	if len(invBad.Accounts) != 0 || invBad.ProviderErrors["antigravity"] == "" {
		t.Fatalf("corrupt JSON inventory: accounts=%+v errs=%+v", invBad.Accounts, invBad.ProviderErrors)
	}
	c.mu.Lock()
	corruptCached := c.agyKeychain
	c.mu.Unlock()
	if !corruptCached.set || !corruptCached.failed {
		t.Fatalf("corrupt JSON must set permanent failed:true cache for (cdat, mdat), got %+v", corruptCached)
	}
	advanceNow(10 * time.Hour)
	_ = c.inventory(context.Background())
	if _, ok := c.resolveAgyForProbe(context.Background(), getNow(), ""); ok {
		t.Fatalf("corrupt JSON permanent failed cache must block probe for same (cdat, mdat)")
	}
	if secretReads.Load() != readsBeforeCorrupt+1 {
		t.Fatalf("corrupt JSON must not re-read -w for same (cdat, mdat): got %d want %d", secretReads.Load(), readsBeforeCorrupt+1)
	}

	// 5. Concurrent inventory + resolveAgyForProbe under -race.
	stateMu.Lock()
	curMeta.mdat = "20261208040000Z"
	curSecret = makePayload("ya29.kc-token-3", "user@example.com", curNow.Add(16*time.Hour))
	stateMu.Unlock()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			stateMu.Lock()
			secretOK = idx%2 == 0
			stateMu.Unlock()
			_ = c.inventory(context.Background())
			_, _ = c.resolveAgyForProbe(context.Background(), getNow(), "")
		}(i)
	}
	wg.Wait()
}
