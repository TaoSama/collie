package collie

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestWorkerRetentionAfterReload(t *testing.T) {
	sp := newRouterTestSuper(t, newFakeHerdr(t))
	now := time.Now()
	cases := []struct {
		name        string
		age, endAge time.Duration
		ended       bool
		inSnapshot  bool
		inList      bool
	}{
		{"recent-end", 13 * time.Hour, time.Hour, true, true, true},
		{"snapshot-expired", 30 * time.Hour, 13 * time.Hour, true, false, true},
		{"list-expired", 30 * time.Hour, 25 * time.Hour, true, false, false},
		{"still-running", 30 * time.Hour, 0, false, true, true},
		{"legacy-recent", time.Hour, 0, true, true, true},
		{"legacy-snapshot-expired", 13 * time.Hour, 0, true, false, true},
		{"legacy-list-expired", 25 * time.Hour, 0, true, false, false},
	}
	for _, tc := range cases {
		w := &Worker{Name: tc.name, CreatedAt: now.Add(-tc.age)}
		if tc.endAge != 0 {
			w.markEnded(now.Add(-tc.endAge))
		} else {
			w.Ended = tc.ended
		}
		sp.st.Workers[w.Name] = w
	}
	sp.changed()
	if err := sp.flushLocked(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := loadState(sp.db)
	if err != nil {
		t.Fatal(err)
	}
	sp.st = reloaded

	for _, query := range []string{"", "?workers=summary&startup=1"} {
		req := httptest.NewRequest(http.MethodGet, "/api/super"+query, nil)
		rec := httptest.NewRecorder()
		sp.s.superSnapshot(rec, req)
		var body struct {
			Workers []*Worker
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		for _, tc := range cases {
			inSnapshot := slices.ContainsFunc(body.Workers, func(w *Worker) bool { return w.Name == tc.name })
			if inSnapshot != tc.inSnapshot {
				t.Errorf("snapshot %q contains %s = %v, want %v", query, tc.name, inSnapshot, tc.inSnapshot)
			}
		}
	}
	rec := httptest.NewRecorder()
	sp.s.superList(rec, httptest.NewRequest(http.MethodGet, "/api/super/list", nil))
	for _, tc := range cases {
		if inList := strings.Contains(rec.Body.String(), "  "+tc.name+" "); inList != tc.inList {
			t.Errorf("list contains %s = %v, want %v", tc.name, inList, tc.inList)
		}
		if tc.endAge != 0 {
			if got, want := sp.st.Workers[tc.name].EndedAt, now.Add(-tc.endAge); !got.Equal(want) {
				t.Errorf("%s reloaded end time = %v, want %v", tc.name, got, want)
			}
		}
	}
}

func TestWorkerEndTimeAfterPaneRecovery(t *testing.T) {
	sp := newRouterTestSuper(t, newFakeHerdr(t))
	now := time.Now()
	w := &Worker{Name: "job", Status: "working", CreatedAt: now.Add(-13 * time.Hour), PaneID: "pane", Thread: mainThread}
	sp.st.Workers[w.Name] = w
	settled := map[string]*Worker{w.Name: w}
	live := map[string]liveAgent{w.Name: {Pane: w.PaneID, Status: "done", Kind: "claude"}}

	sp.tickWorkersLocked(now, true, settled, live, nil, nil, nil)
	if w.Ended || !w.EndedAt.IsZero() || w.Status != "done" {
		t.Fatalf("a completed turn ended its still-live worker: %+v", w)
	}

	firstExit := now.Add(time.Minute)
	sp.tickWorkersLocked(firstExit, true, settled, nil, nil, nil, nil)
	if !w.Ended || !w.EndedAt.Equal(firstExit) || w.Status != "gone" {
		t.Fatalf("first pane exit did not record its end time: %+v", w)
	}

	sp.tickWorkersLocked(now.Add(2*time.Minute), true, settled, live, nil, nil, nil)
	if w.Ended || !w.EndedAt.IsZero() {
		t.Fatalf("restored pane kept its former end time: %+v", w)
	}

	secondExit := now.Add(3 * time.Minute)
	sp.tickWorkersLocked(secondExit, true, settled, nil, nil, nil, nil)
	if !w.Ended || !w.EndedAt.Equal(secondExit) {
		t.Fatalf("second pane exit did not record its new end time: %+v", w)
	}

	if err := sp.s.stopWorker(t.Context(), w.Name); err != nil {
		t.Fatal(err)
	}
	if !w.Stopped || !w.EndedAt.Equal(secondExit) {
		t.Fatalf("stopping an ended worker changed its end time: %+v", w)
	}
}
