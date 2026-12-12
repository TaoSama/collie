package collie

import (
	"context"
	"fmt"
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
		!strings.Contains(views[0].Summary, "10%") {
		t.Fatalf("worker alert does not identify session and advice: %+v", views[0])
	}
	for _, want := range []string{"hub", "worker-1", "sess-wor", "10%", cacheGuardAdvice} {
		if !strings.Contains(views[0].Reason, want) {
			t.Errorf("resource reason %q does not include %q", views[0].Reason, want)
		}
	}
}

func TestCacheGuardIdleDoesNotExpireStreakOrAlert(t *testing.T) {
	start := time.Date(2026, 12, 12, 12, 0, 0, 0, time.Local)
	sp := newActivityTestSuper(t, start)
	current := start
	sp.nowFn = func() time.Time { return current }
	sp.cacheGuard.owner = func(_ context.Context, _, session string) (cacheOwner, bool) {
		return cacheOwner{Role: cacheRoleRouter, Name: routerName}, true
	}
	seq := int64(0)
	observe := func(session string) {
		seq++
		sp.observeCacheCalls(t.Context(), "", "inst-1", []cacheCallEvent{{
			Seq: seq, Session: session, Input: 90, CacheRead: 10,
		}})
	}

	for i := 0; i < cacheGuardWindow-1; i++ {
		observe("sess-streak")
	}
	for i := 0; i < cacheGuardWindow; i++ {
		observe("sess-alert")
	}
	if got := len(sp.cacheAlertViews(current)); got != 1 {
		t.Fatalf("alerts before idle = %d, want 1", got)
	}

	current = current.Add(31 * time.Minute)
	sp.finishCacheGuardPass()
	if !sp.alertTagStillLive(cacheAlertTag(cacheSessionKey{Session: "sess-alert"}), current) {
		t.Fatal("idle period must not invalidate an active alert without a healthy call or session removal")
	}
	observe("sess-streak")

	views := sp.cacheAlertViews(current)
	if len(views) != 2 {
		t.Fatalf("alerts after idle and next low call = %+v, want preserved streak alert plus existing alert", views)
	}
}

func TestCacheGuardFinishedWorkerIsRemovedOnPass(t *testing.T) {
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
	if views := sp.cacheAlertViews(now); len(views) != 1 {
		t.Fatalf("alerts before worker end = %+v, want one", views)
	}

	sp.st.Workers["worker-1"].Ended = true
	sp.finishCacheGuardPass()
	if views := sp.cacheAlertViews(now); len(views) != 0 {
		t.Fatalf("alerts after worker end = %+v, want none", views)
	}
}

func TestCacheGuardCacheWriteCountsAgainstHitRate(t *testing.T) {
	m := newTokenMeter(t.TempDir())
	m.cacheStart = time.Time{}
	sp := newActivityTestSuper(t, time.Now())
	sp.cacheGuard.owner = func(_ context.Context, _, _ string) (cacheOwner, bool) {
		return cacheOwner{Role: cacheRoleRouter, Name: routerName}, true
	}
	at := time.Now()
	add := func(key string, input, read, write int64) {
		m.addEvent(key, "claude", "claude", "claude-opus-5", "/work", "sess-write",
			at, input, 1, read, write, input+read+write, at.Add(-time.Minute))
	}
	for i := 0; i < cacheGuardWindow; i++ {
		add(fmt.Sprintf("c:write-%d", i), 10, 90, 100)
	}
	resp := m.bucketsSinceCursor(0, 0, "", at)
	sp.observeCacheCalls(t.Context(), "", resp.InstanceID, resp.CacheCalls)
	if views := sp.cacheAlertViews(at); len(views) != 1 {
		t.Errorf("20 calls at 45%% read/write hit rate produced %+v, want one alert", views)
	}

	add("c:write-healthy", 2, 198, 0)
	resp = m.bucketsSinceCursor(0, 0, resp.InstanceID, at)
	sp.observeCacheCalls(t.Context(), "", resp.InstanceID, resp.CacheCalls)
	if views := sp.cacheAlertViews(at); len(views) != 0 {
		t.Fatalf("healthy call without cache writes did not clear alert: %+v", views)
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
	m.recordCacheCallLocked("sess-a", time.Now(), 90, 10, 0)
	m.recordCacheCallLocked("sess-a", time.Now(), 2, 198, 0)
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

func TestCacheCallHitRateMatchesUsageAndHandlesEmptyInput(t *testing.T) {
	if got := cacheCallHitRate(2, 198, 0); got < 0.99 {
		t.Fatalf("healthy hit rate = %v", got)
	}
	if got := cacheCallHitRate(90, 10, 0); got != 0.1 {
		t.Fatalf("broken hit rate = %v", got)
	}
	if got := cacheCallHitRate(10, 90, 100); got != 0.45 {
		t.Fatalf("hit rate including cache writes = %v, want 0.45", got)
	}
	if got := cacheCallHitRate(0, 0, 0); got != 0 {
		t.Fatalf("empty usage hit rate = %v, want 0", got)
	}
	if got := cacheCallHitRate(0, 0, 100); got != 0 {
		t.Fatalf("write-only reply hit rate = %v, want 0", got)
	}
}
