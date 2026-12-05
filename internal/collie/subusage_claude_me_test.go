package collie

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSubUsageClaudeMeUsage(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	oauthSecret := "sk-ant-oat01-official-secret-token"
	creds := fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"expiresAt":%d,"subscriptionType":"max","rateLimitTier":"default_claude_max_20x"}}`,
		oauthSecret, now.Add(2*time.Hour).UnixMilli())
	if err := os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), []byte(creds), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"alice@example.com","accountUuid":"uuid-claude-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))

	authToken := "sk-endpoint-auth-token-value"
	var meHits, officialHits atomic.Int32
	var meMissing atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/me/usage":
			meHits.Add(1)
			if meMissing.Load() {
				http.NotFound(w, r)
				return
			}
			if r.Header.Get("Authorization") != "Bearer "+authToken {
				http.Error(w, "unauthorized", 401)
				return
			}
			current := r.Header.Get("X-Claude-Code-Session-Id") == "sess-live"
			fmt.Fprintf(w, `{"accounts":[
				{"account_id":"other","provider":"claude","plan":"pro","current":false,"windows":[{"kind":"five_hour","used_ratio":0.9}]},
				{"account_id":"acct-1","provider":"claude","plan":"max","plan_raw":"default_claude_max_5x","current":%t,"windows":[
					{"kind":"five_hour","scope":"account","used_ratio":0.23,"resets_at":%q,"checked_at":%q},
					{"kind":"weekly","scope":"account","used_ratio":0.91,"resets_at":%q,"checked_at":%q},
					{"kind":"weekly_fable","scope":"model","scoped_model":"Fable","used_ratio":0,"resets_at":%q,"checked_at":%q}]}]}`,
				current,
				now.Add(2*time.Hour).Format(time.RFC3339), now.Format(time.RFC3339),
				now.Add(18*time.Hour).Format(time.RFC3339), now.Format(time.RFC3339),
				now.Add(18*time.Hour).Format(time.RFC3339), now.Add(-time.Hour).Format(time.RFC3339))
		case "/api/oauth/usage":
			officialHits.Add(1)
			fmt.Fprintf(w, `{"five_hour":{"utilization":10,"resets_at":%q}}`, now.Add(time.Hour).Format(time.RFC3339))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	session := "sess-live"
	c := newSubUsageCollector(home, nil)
	c.client = srv.Client()
	c.now = func() time.Time { return now }
	c.claudeURL = srv.URL + "/api/oauth/usage"
	c.claudeEnvFn = func(context.Context) (map[string]string, bool) {
		return map[string]string{"ANTHROPIC_BASE_URL": srv.URL + "/", "ANTHROPIC_AUTH_TOKEN": authToken}, true
	}
	c.claudeSessionFn = func() string { return session }
	ctx := context.Background()
	waitClaudeEndpoint(t, c)

	// No live session: nothing to ask about, the official account as before.
	session = ""
	if it := c.inventoryClaude(ctx, now); it == nil || it.AccountHash == "" {
		t.Fatalf("no session: inventory = %+v, want the official account", it)
	}
	session = "sess-live"

	// The endpoint's current account stands in for the official reading.
	if it := c.inventoryClaude(ctx, now); it == nil || it.AccountHash != "" || !it.TokenValid {
		t.Fatalf("inventory = %+v, want a per-machine claude item", it)
	}
	res := c.probeOne(ctx, "claude", "", "")
	a := res.Account
	if a == nil || a.Status != "ok" || a.PlanDisplay != "Max 5x ($100)" || a.AccountHash != hashAccountKey("claude", "acct-1") || len(a.Windows) != 3 {
		t.Fatalf("probe = %+v", a)
	}
	want := []subUsageWindow{
		{Kind: "five_hour", Label: "5H", UsedPercent: 23},
		{Kind: "seven_day", Label: "7D", UsedPercent: 91},
		{Kind: "seven_day_fable", Label: "Fable 7D", Scope: "model", ScopedModel: "fable", UsedPercent: 0},
	}
	for i, w := range want {
		got := a.Windows[i]
		if got.Kind != w.Kind || got.Label != w.Label || got.Scope != w.Scope || got.ScopedModel != w.ScopedModel || got.UsedPercent != w.UsedPercent || got.ResetsAt == "" {
			t.Fatalf("window %d = %+v, want %+v", i, got, w)
		}
	}
	if officialHits.Load() != 0 {
		t.Fatalf("official usage queried %d times with a current account", officialHits.Load())
	}
	if b, _ := json.Marshal(res); strings.Contains(string(b), authToken) || strings.Contains(string(b), srv.URL) {
		t.Fatalf("probe leaked endpoint details: %s", b)
	}

	// No current account for the session: the official reading answers.
	session = "sess-other"
	if a := c.probeOne(ctx, "claude", "", "").Account; a == nil || a.PlanDisplay != "Max 20x ($200)" || officialHits.Load() != 1 {
		t.Fatalf("no current account: probe = %+v, official hits %d", a, officialHits.Load())
	}

	// The path doesn't exist: official from then on, inventory included.
	session = "sess-live"
	meMissing.Store(true)
	if a := c.probeOne(ctx, "claude", "", "").Account; a == nil || a.PlanDisplay != "Max 20x ($200)" {
		t.Fatalf("404: probe = %+v", a)
	}
	hits := meHits.Load()
	if it := c.inventoryClaude(ctx, now); it == nil || it.AccountHash == "" || it.Email != "alice@example.com" {
		t.Fatalf("404: inventory = %+v, want the official account", it)
	}
	c.probeOne(ctx, "claude", "", "")
	if meHits.Load() != hits {
		t.Fatalf("/me/usage asked again after 404")
	}

	// Only one of the pair set: official as before.
	c2 := newSubUsageCollector(home, nil)
	c2.claudeEnvFn = func(context.Context) (map[string]string, bool) {
		return map[string]string{"ANTHROPIC_BASE_URL": srv.URL}, true
	}
	c2.claudeSessionFn = func() string { return "sess-live" }
	waitClaudeEndpoint(t, c2)
	if it := c2.inventoryClaude(ctx, now); it == nil || it.AccountHash == "" {
		t.Fatalf("base URL only: inventory = %+v, want the official account", it)
	}
}

func TestReadClaudeEnvShellAndSettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, rc := range []string{".bashrc", ".zshrc"} {
		if err := os.WriteFile(filepath.Join(home, rc), []byte("export ANTHROPIC_BASE_URL=https://shell.test ANTHROPIC_AUTH_TOKEN=shell-tok\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(`{"env":{"ANTHROPIC_BASE_URL":"https://settings.test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	env, ok := readClaudeEnv(context.Background(), home)
	if !ok || env["ANTHROPIC_BASE_URL"] != "https://settings.test" || env["ANTHROPIC_AUTH_TOKEN"] != "shell-tok" {
		t.Fatalf("env = %v", env)
	}
}

// waitClaudeEndpoint starts the background read and waits for it to land.
func waitClaudeEndpoint(t *testing.T, c *subUsageCollector) {
	t.Helper()
	c.claudeEndpoint()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		c.mu.Lock()
		done := !c.claudeEPRead
		c.mu.Unlock()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("endpoint read didn't finish")
		}
	}
}

func TestClaudeEndpointReadInBackgroundAndRetried(t *testing.T) {
	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	release := make(chan struct{})
	var reads atomic.Int32
	c := newSubUsageCollector(t.TempDir(), nil)
	c.now = func() time.Time { return now }
	c.claudeEnvFn = func(context.Context) (map[string]string, bool) {
		<-release
		if reads.Add(1) == 1 {
			return nil, false // the shell timed out
		}
		return map[string]string{"ANTHROPIC_BASE_URL": "https://example.test", "ANTHROPIC_AUTH_TOKEN": "tok"}, true
	}

	// The read doesn't hold up the caller, and one runs at a time.
	if _, ok := c.claudeEndpoint(); ok {
		t.Fatal("endpoint before the first read landed")
	}
	c.claudeEndpoint()
	close(release)
	waitClaudeEndpoint(t, c)
	if _, ok := c.claudeEndpoint(); ok || reads.Load() != 1 {
		t.Fatalf("after a failed read: reads %d", reads.Load())
	}
	// A failed read isn't kept: the next call reads again.
	waitClaudeEndpoint(t, c)
	if ep, ok := c.claudeEndpoint(); !ok || ep.baseURL != "https://example.test" || reads.Load() != 2 {
		t.Fatalf("after retry: %+v %v, reads %d", ep, ok, reads.Load())
	}
	// Kept for the TTL, then read again.
	c.claudeEndpoint()
	if reads.Load() != 2 {
		t.Fatalf("read again within the TTL: %d", reads.Load())
	}
	now = now.Add(claudeEndpointTTL)
	waitClaudeEndpoint(t, c)
	if reads.Load() != 3 {
		t.Fatalf("not read again after the TTL: %d", reads.Load())
	}
}

func TestLatestClaudeSession(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	write := func(dir string, pid int, id string, updated int64) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		b := fmt.Sprintf(`{"pid":%d,"sessionId":%q,"updatedAt":%d}`, pid, id, updated)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.json", pid)), []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{home: home}
	if got := s.latestClaudeSession(); got != "" {
		t.Fatalf("no sessions: %q", got)
	}
	sessions := filepath.Join(home, ".claude", "sessions")
	write(sessions, os.Getpid(), "sess-old", 100)
	write(sessions, os.Getppid(), "sess-new", 200)
	write(sessions, 1<<22+12345, "sess-dead", 900) // no such process
	if got := s.latestClaudeSession(); got != "sess-new" {
		t.Fatalf("latest = %q, want sess-new", got)
	}
	// Same updatedAt: the higher pid, every time.
	write(sessions, os.Getpid(), "sess-old", 200)
	want := "sess-new"
	if os.Getpid() > os.Getppid() {
		want = "sess-old"
	}
	for range 5 {
		if got := s.latestClaudeSession(); got != want {
			t.Fatalf("tie = %q, want %q", got, want)
		}
	}
}

// The hub's two phases: an endpoint with nothing for this machine shows what
// main shows, and an expired official login doesn't keep it from recovering.
func TestSubUsageHubClaudeEndpointFallback(t *testing.T) {
	_, h, _ := newExtTestHub(t)
	curNow := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	var current atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/me/usage" {
			http.Error(w, "unauthorized", 401)
			return
		}
		fmt.Fprintf(w, `{"accounts":[{"account_id":"acct-1","plan":"max","plan_raw":"default_claude_max_5x","current":%t,"windows":[{"kind":"five_hour","used_ratio":0.5,"resets_at":%q}]}]}`,
			current.Load(), curNow.Add(time.Hour).Format(time.RFC3339))
	}))
	defer srv.Close()

	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	c := h.s.localSubUsageCollector()
	c.home = home
	c.client = srv.Client()
	c.now = func() time.Time { return curNow }
	c.claudeURL = srv.URL + "/api/oauth/usage"
	c.claudeEnvFn = func(context.Context) (map[string]string, bool) {
		return map[string]string{"ANTHROPIC_BASE_URL": srv.URL, "ANTHROPIC_AUTH_TOKEN": "tok"}, true
	}
	c.claudeSessionFn = func() string { return "sess-live" }
	c.mu.Lock()
	c.claudeEPAt = time.Time{}
	c.mu.Unlock()
	waitClaudeEndpoint(t, c)
	u := h.s.usageHub()
	u.now = func() time.Time { return curNow }
	cfg := parseSubUsageConfig(nil)
	claudeCard := func() *subUsageAccount {
		t.Helper()
		snap := u.runTwoPhase(context.Background(), cfg, true)
		for _, m := range snap.Machines {
			if !m.Local {
				continue
			}
			for _, a := range m.Report.Accounts {
				if a.Provider == "claude" {
					return &a
				}
			}
		}
		return nil
	}

	// No official login and no current account: no Claude card, as on main.
	if a := claudeCard(); a != nil {
		t.Fatalf("no current, no login: card %+v", a)
	}

	// An expired official login answers for it, without blocking the machine.
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	creds := fmt.Sprintf(`{"claudeAiOauth":{"accessToken":"sk-ant-oat01-expired-token","expiresAt":%d,"subscriptionType":"max"}}`, curNow.Add(-time.Hour).UnixMilli())
	if err := os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), []byte(creds), 0o600); err != nil {
		t.Fatal(err)
	}
	curNow = curNow.Add(time.Minute)
	if a := claudeCard(); a == nil || a.Status == "ok" {
		t.Fatalf("expired login: card %+v", a)
	}
	u.mu.Lock()
	blocked := len(u.authBlocked)
	u.mu.Unlock()
	if blocked != 0 {
		t.Fatalf("machine blocked: %d", blocked)
	}

	// The session gets a current account: it shows once the backoff passes.
	current.Store(true)
	curNow = curNow.Add(10 * time.Minute)
	if a := claudeCard(); a == nil || a.Status != "ok" || a.PlanDisplay != "Max 5x ($100)" || len(a.Windows) != 1 {
		t.Fatalf("current account: card %+v", a)
	}
}
