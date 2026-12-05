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
	c.claudeEnvFn = func(context.Context) map[string]string {
		return map[string]string{"ANTHROPIC_BASE_URL": srv.URL + "/", "ANTHROPIC_AUTH_TOKEN": authToken}
	}
	c.claudeSessionFn = func() string { return session }
	ctx := context.Background()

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
	c2.claudeEnvFn = func(context.Context) map[string]string {
		return map[string]string{"ANTHROPIC_BASE_URL": srv.URL}
	}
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
	env := readClaudeEnv(context.Background(), home)
	if env["ANTHROPIC_BASE_URL"] != "https://settings.test" || env["ANTHROPIC_AUTH_TOKEN"] != "shell-tok" {
		t.Fatalf("env = %v", env)
	}
}
