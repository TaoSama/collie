package collie

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTimerMultiClockSpecs(t *testing.T) {
	sh := time.FixedZone("CST", 8*3600)
	at := func(y int, m time.Month, d, hh, mm int, loc *time.Location) time.Time {
		return time.Date(y, m, d, hh, mm, 0, 0, loc)
	}

	t.Run("same day multi clock parse and advance", func(t *testing.T) {
		// Unordered and duplicate clocks must be deduplicated and sorted.
		spec := "daily 16:30,10:35,13:30,10:35"
		now := at(2026, 12, 7, 10, 0, sh)
		next, err := parseSpec(spec, now)
		if err != nil {
			t.Fatalf("parseSpec(%q) error: %v", spec, err)
		}
		want := []time.Time{
			at(2026, 12, 7, 10, 35, sh),
			at(2026, 12, 7, 13, 30, sh),
			at(2026, 12, 7, 16, 30, sh),
			at(2026, 12, 8, 10, 35, sh),
		}
		if !next.Equal(want[0]) {
			t.Fatalf("first run = %v, want %v", next, want[0])
		}
		tm := &Timer{Spec: spec, NextRun: next, Enabled: true}
		for i := 1; i < len(want); i++ {
			tm.advance(tm.NextRun)
			if !tm.NextRun.Equal(want[i]) {
				t.Fatalf("step %d: got %v, want %v", i, tm.NextRun, want[i])
			}
		}
	})

	t.Run("missed middle slot skips to remaining slot today", func(t *testing.T) {
		tm := &Timer{Spec: "daily 10:35,13:30,16:30", NextRun: at(2026, 12, 7, 10, 35, sh), Enabled: true}
		tm.advance(at(2026, 12, 7, 14, 0, sh))
		want := at(2026, 12, 7, 16, 30, sh)
		if !tm.NextRun.Equal(want) {
			t.Fatalf("got %v, want %v", tm.NextRun, want)
		}
	})

	t.Run("weekly multi clock across day and week boundaries", func(t *testing.T) {
		// 2026-12-07 is Monday; Tue=8, Fri=11, next Tue=15.
		spec := "weekly tue,fri 10:10,16:10"
		now := at(2026, 12, 7, 20, 0, sh)
		first, err := parseSpec(spec, now)
		if err != nil {
			t.Fatalf("parseSpec(%q) error: %v", spec, err)
		}
		want := []time.Time{
			at(2026, 12, 8, 10, 10, sh),
			at(2026, 12, 8, 16, 10, sh),
			at(2026, 12, 11, 10, 10, sh),
			at(2026, 12, 11, 16, 10, sh),
			at(2026, 12, 15, 10, 10, sh),
		}
		if !first.Equal(want[0]) {
			t.Fatalf("first = %v, want %v", first, want[0])
		}
		tm := &Timer{Spec: spec, NextRun: first, Enabled: true}
		for i := 1; i < len(want); i++ {
			tm.advance(tm.NextRun.Add(2 * time.Second))
			if !tm.NextRun.Equal(want[i]) {
				t.Fatalf("step %d: got %v, want %v", i, tm.NextRun, want[i])
			}
		}
	})

	t.Run("weekdays multi clock skips weekend", func(t *testing.T) {
		// 2026-12-11 is Friday; next weekday is Monday 2026-12-14.
		tm := &Timer{Spec: "weekdays 10:10,16:10", NextRun: at(2026, 12, 11, 16, 10, sh), Enabled: true}
		tm.advance(at(2026, 12, 11, 16, 10, sh))
		want := at(2026, 12, 14, 10, 10, sh)
		if !tm.NextRun.Equal(want) {
			t.Fatalf("got %v, want %v", tm.NextRun, want)
		}
	})

	t.Run("preserves timer timezone when now is UTC", func(t *testing.T) {
		est := time.FixedZone("EST", -5*3600)
		// 2026-12-07 23:00 EST == 2026-12-08 04:00 UTC (already next calendar day in UTC!)
		first, err := parseSpec("daily 09:00,23:00", at(2026, 12, 7, 22, 30, est))
		if err != nil {
			t.Fatalf("parseSpec error: %v", err)
		}
		if !first.Equal(at(2026, 12, 7, 23, 0, est)) {
			t.Fatalf("first = %v, want 2026-12-07 23:00 EST", first)
		}
		tm := &Timer{Spec: "daily 09:00,23:00", NextRun: first, Enabled: true}
		// Advance using UTC clock right after 23:00 EST (2026-12-08 04:01 UTC).
		tm.advance(first.UTC().Add(time.Minute))
		want := at(2026, 12, 8, 9, 0, est)
		if !tm.NextRun.Equal(want) || tm.NextRun.Location() != est {
			t.Fatalf("got %v (loc=%v), want %v (loc=%v)", tm.NextRun, tm.NextRun.Location(), want, est)
		}
	})

	t.Run("legacy persisted extra token still advances without disabling", func(t *testing.T) {
		// New input with trailing token is rejected by parseSpec, but an already
		// persisted legacy timer must not be silently disabled by advance.
		now := at(2026, 12, 7, 9, 0, sh)
		if _, err := parseSpec("daily 09:00 extra", now); err == nil {
			t.Fatal("parseSpec should still reject trailing extra token")
		}
		tm := &Timer{Spec: "daily 09:00 extra", NextRun: now, Enabled: true}
		tm.advance(now)
		want := at(2026, 12, 8, 9, 0, sh)
		if !tm.Enabled || !tm.NextRun.Equal(want) {
			t.Fatalf("legacy advance: enabled=%v next=%v, want enabled=true next=%v", tm.Enabled, tm.NextRun, want)
		}
	})

	t.Run("rejects malformed multi clock specs", func(t *testing.T) {
		now := at(2026, 12, 7, 10, 0, sh)
		for _, bad := range []string{
			"daily 10:35,",
			"daily ,10:35",
			"daily 10:35,bad",
			"daily 10:35 13:30",
			"weekdays 99:00,16:00",
			"weekly tue,fri 10:10,25:00",
			"weekly tue,fri",
		} {
			if _, err := parseSpec(bad, now); err == nil {
				t.Errorf("parseSpec(%q) succeeded, want error", bad)
			}
		}
	})
}

func TestSuperUpdateTimerAPI(t *testing.T) {
	sp, _, _ := newExtTestHub(t)
	s := &Server{sup: sp}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/super/timers", s.superTimers)
	mux.HandleFunc("POST /api/super/timers", s.superAddTimer)
	mux.HandleFunc("POST /api/super/timers/{id}", s.superUpdateTimer)
	mux.HandleFunc("POST /api/super/timers/{id}/delete", s.superDeleteTimer)

	call := func(method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}

	// Create a single-clock timer.
	w := call(http.MethodPost, "/api/super/timers", map[string]any{
		"spec":  "weekdays 09:00",
		"text":  "initial check",
		"owner": "you",
	})
	if w.Code != 200 {
		t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
	}
	var created Timer
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created: %v", err)
	}

	// Update it to a multi-clock weekly timer with new text, target, and thread.
	w = call(http.MethodPost, "/api/super/timers/"+created.ID, map[string]any{
		"spec":   "weekly tue,fri 10:10,16:10",
		"text":   "updated multi-time check",
		"target": "worker-a",
		"thread": "ext:chat:1",
	})
	if w.Code != 200 {
		t.Fatalf("update status=%d body=%s", w.Code, w.Body.String())
	}
	var updated Timer
	if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode updated: %v", err)
	}
	if updated.ID != created.ID || updated.Spec != "weekly tue,fri 10:10,16:10" || updated.Text != "updated multi-time check" ||
		updated.Target != "worker-a" || updated.Thread != "ext:chat:1" || updated.Owner != "you" || !updated.Enabled {
		t.Fatalf("unexpected updated timer: %+v", updated)
	}
	if updated.NextRun.IsZero() || (updated.NextRun.Weekday() != time.Tuesday && updated.NextRun.Weekday() != time.Friday) {
		t.Fatalf("unexpected NextRun after update: %v", updated.NextRun)
	}

	// Unchanged spec preserves NextRun anchor (e.g. every 2h firing in 10m);
	// non-ext topic thread is also preserved when sent back.
	anchor := time.Now().Add(10 * time.Minute).Truncate(time.Second)
	sp.mu.Lock()
	everyTimer := &Timer{
		ID:      sp.st.nextID("m"),
		Spec:    "every 2h",
		Thread:  "chat:topic-x",
		Text:    "periodic check",
		NextRun: anchor,
		Enabled: true,
		Owner:   "you",
	}
	sp.st.Timers = append(sp.st.Timers, everyTimer)
	sp.mu.Unlock()

	w = call(http.MethodPost, "/api/super/timers/"+everyTimer.ID, map[string]any{
		"spec":   "every 2h",
		"text":   "periodic check (edited text only)",
		"thread": "chat:topic-x",
	})
	if w.Code != 200 {
		t.Fatalf("unchanged-spec update status=%d body=%s", w.Code, w.Body.String())
	}
	var kept Timer
	if err := json.Unmarshal(w.Body.Bytes(), &kept); err != nil {
		t.Fatalf("decode kept: %v", err)
	}
	if !kept.NextRun.Equal(anchor) || kept.Thread != "chat:topic-x" || kept.Text != "periodic check (edited text only)" {
		t.Fatalf("expected anchor %v and thread chat:topic-x preserved, got %+v", anchor, kept)
	}

	// Changing spec recomputes NextRun.
	w = call(http.MethodPost, "/api/super/timers/"+everyTimer.ID, map[string]any{
		"spec":   "every 3h",
		"text":   "periodic check (3h)",
		"thread": "chat:topic-x",
	})
	if w.Code != 200 {
		t.Fatalf("changed-spec update status=%d body=%s", w.Code, w.Body.String())
	}
	var shifted Timer
	if err := json.Unmarshal(w.Body.Bytes(), &shifted); err != nil {
		t.Fatalf("decode shifted: %v", err)
	}
	if shifted.NextRun.Sub(anchor) < 2*time.Hour {
		t.Fatalf("expected NextRun recomputed for every 3h, got %v (anchor %v)", shifted.NextRun, anchor)
	}

	// Validation errors and 404.
	if w := call(http.MethodPost, "/api/super/timers/"+created.ID, map[string]any{"spec": "daily bad", "text": "x"}); w.Code != 400 {
		t.Fatalf("bad spec status=%d, want 400", w.Code)
	}
	if w := call(http.MethodPost, "/api/super/timers/"+created.ID, map[string]any{"spec": "daily 09:00,18:00", "text": "   "}); w.Code != 400 {
		t.Fatalf("empty text status=%d, want 400", w.Code)
	}
	if w := call(http.MethodPost, "/api/super/timers/m999999", map[string]any{"spec": "daily 09:00", "text": "x"}); w.Code != 404 {
		t.Fatalf("missing id status=%d, want 404", w.Code)
	}
}
