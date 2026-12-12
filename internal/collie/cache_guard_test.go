package collie

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCacheGuardBrokenSequenceAlertsRouter(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.Local)
	sp := newActivityTestSuper(t, now)
	sp.cacheGuard.owner = func(_ context.Context, _, session string) (cacheOwner, bool) {
		if session == "sess-unmanaged" {
			return cacheOwner{}, false
		}
		return cacheOwner{Role: cacheRoleRouter, Name: routerName}, true
	}

	seq := int64(0)
	observe := func(session string, input, read int64) {
		seq++
		sp.observeCacheCalls(t.Context(), "", "inst-1", []cacheCallEvent{{
			Seq: seq, Session: session, Input: input, CacheRead: read,
		}})
	}

	for i := 0; i < cacheGuardWindow-1; i++ {
		observe("sess-broken", 90, 10)
	}
	if views := sp.resourceAlertViews(now); len(views) != 0 {
		t.Fatalf("alert after %d calls = %+v, want none", cacheGuardWindow-1, views)
	}

	observe("sess-broken", 90, 10) // 20th consecutive low call
	views := sp.resourceAlertViews(now)
	if len(views) != 1 || views[0].Kind != "cache_low" || views[0].MachineID != "hub" {
		t.Fatalf("resource alerts = %+v, want one hub cache_low", views)
	}
	tag := cacheAlertTag(cacheSessionKey{Session: "sess-broken"})
	if !sp.alertTagStillLive(tag, now) {
		t.Fatal("cache alert tag should be live before recovery")
	}
	if !sp.muteCacheAlerts("", now) || sp.alertTagStillLive(tag, now) {
		t.Fatal("muted cache alert tag must stop a queued notification")
	}
	sp.cacheGuard.mu.Lock()
	sp.cacheGuard.sessions[cacheSessionKey{Session: "sess-broken"}].mutedUntil = time.Time{}
	sp.cacheGuard.mu.Unlock()

	observe("sess-broken", 2, 198)
	if sp.alertTagStillLive(tag, now) {
		t.Fatal("recovered cache alert tag must stop a queued notification")
	}
	if views := sp.resourceAlertViews(now); len(views) != 0 {
		t.Fatalf("alerts after recovery = %+v, want none", views)
	}

	for i := 0; i < cacheGuardWindow+5; i++ {
		observe("sess-healthy", 2, 198)
	}
	if views := sp.resourceAlertViews(now); len(views) != 0 {
		t.Fatalf("healthy sequence created an alert: %+v", views)
	}

	for i := 0; i < cacheGuardWindow; i++ {
		observe("sess-unmanaged", 90, 10)
	}
	if views := sp.resourceAlertViews(now); len(views) != 0 {
		t.Fatalf("unmanaged session created an alert: %+v", views)
	}
}

func TestCacheGuardWorkerAlertNamesSessionAndAdvice(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.Local)
	sp := newActivityTestSuper(t, now)
	sp.st.Workers["worker-1"] = &Worker{
		Name: "worker-1", Kind: "claude", Machine: "", Session: "sess-worker",
	}

	for i := 0; i < cacheGuardWindow; i++ {
		sp.observeCacheCalls(t.Context(), "", "inst-1", []cacheCallEvent{{
			Seq: int64(i + 1), Session: "sess-worker", Input: 90, CacheRead: 10,
		}})
	}

	views := sp.resourceAlertViews(now)
	if len(views) != 1 {
		t.Fatalf("resource alerts = %+v, want one worker alert", views)
	}
	if !strings.Contains(views[0].Summary, "worker-1") ||
		!strings.Contains(views[0].Summary, "sess-wor") ||
		!strings.Contains(views[0].Summary, "10%") ||
		views[0].Reason != cacheGuardAdvice {
		t.Fatalf("worker alert does not identify session and advice: %+v", views[0])
	}
}

func TestClaudeLineRecordsOneCacheCallPerMessage(t *testing.T) {
	m := newTokenMeter(t.TempDir())
	m.cacheStart = time.Time{}
	f := &meterFile{session: "sess-claude"}
	at := time.Now().Format(time.RFC3339Nano)
	line := func(output int) []byte {
		return []byte(fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"msg-1","model":"claude-opus-5-5","usage":{"input_tokens":90,"cache_creation_input_tokens":0,"cache_read_input_tokens":10,"output_tokens":%d}}}`, at, output))
	}
	from := time.Now().Add(-time.Hour)
	claudeLine(m, line(50), f, from)
	claudeLine(m, line(90), f, from) // another content-block line for the same message

	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.cacheEvents) != 1 {
		t.Fatalf("cache events = %+v, want one", m.cacheEvents)
	}
	got := m.cacheEvents[0]
	if got.Session != "sess-claude" || got.Input != 90 || got.CacheRead != 10 {
		t.Fatalf("cache event = %+v", got)
	}
}

func TestCacheEventsFollowCursorAndCollectorInstance(t *testing.T) {
	m := newTokenMeter(t.TempDir())
	m.cacheStart = time.Time{}
	m.mu.Lock()
	m.recordCacheCallLocked("sess-a", time.Now(), 90, 10)
	m.recordCacheCallLocked("sess-a", time.Now(), 2, 198)
	instance := m.instanceID
	m.mu.Unlock()
	now := time.Now()

	if got := m.bucketsSinceCursor(0, 0, "", now); len(got.CacheCalls) != 2 || got.CacheSeq != 2 {
		t.Fatalf("initial cache response = %+v", got.CacheCalls)
	}
	if got := m.bucketsSinceCursor(0, 1, instance, now); len(got.CacheCalls) != 1 || got.CacheCalls[0].Seq != 2 {
		t.Fatalf("cache response after cursor = %+v", got.CacheCalls)
	}
	if got := m.bucketsSinceCursor(0, 1, "previous-instance", now); len(got.CacheCalls) != 2 {
		t.Fatalf("instance change must resend cache events, got %+v", got.CacheCalls)
	}
}

func TestCacheCallHitRateExcludesCacheWritesAndHandlesEmptyInput(t *testing.T) {
	if got := cacheCallHitRate(2, 198); got < 0.99 {
		t.Fatalf("healthy hit rate = %v", got)
	}
	if got := cacheCallHitRate(90, 10); got != 0.1 {
		t.Fatalf("broken hit rate = %v", got)
	}
	if got := cacheCallHitRate(0, 0); got != 0 {
		t.Fatalf("write-only or input-less reply hit rate = %v, want 0", got)
	}
}

func TestCacheOnlyEventSkipsUsageBuckets(t *testing.T) {
	m := newTokenMeter(t.TempDir())
	m.cacheStart = time.Time{}
	at := time.Now()
	m.addEvent("c:cache-only", "claude", "claude", "claude-opus-4", "", "sess-alt",
		at, 90, 10, 0, 0, 100, at.Add(-time.Minute), true)
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.cacheEvents) != 1 {
		t.Fatalf("cache events = %+v, want one", m.cacheEvents)
	}
	if len(m.buckets) != 0 || m.bucketSeq != 0 {
		t.Fatalf("cache-only event changed usage: buckets=%d seq=%d", len(m.buckets), m.bucketSeq)
	}
}

func TestClaudeConfigRootsFromAliases(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	aliases := []LauncherAlias{
		{Kind: "claude", Name: "alt", rawEnv: map[string]string{"CLAUDE_CONFIG_DIR": "~/.claude-alt"}},
		{Kind: "claude", Name: "same", rawEnv: map[string]string{"CLAUDE_CONFIG_DIR": "~/.claude-alt"}},
		{Kind: "claude", Name: "default", rawEnv: map[string]string{"CLAUDE_CONFIG_DIR": "~/.claude"}},
		{Kind: "claude", Name: "dynamic", rawEnv: map[string]string{"CLAUDE_CONFIG_DIR": "$CLAUDE_ALT"}},
		{Kind: "codex", Name: "codex", rawEnv: map[string]string{"CLAUDE_CONFIG_DIR": "~/.claude-codex"}},
	}
	got := claudeConfigRoots(home, aliases)
	want := filepath.Join(home, ".claude-alt")
	if len(got) != 1 || got[0] != want {
		t.Fatalf("extra Claude roots = %v, want [%s]", got, want)
	}
}
