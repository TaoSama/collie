package collie

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTopicViewsWaitingOneShotTimers(t *testing.T) {
	sp := topicsTestSuper(t)
	base := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	earlier := base.Add(time.Hour)
	later := base.Add(2 * time.Hour)
	sp.mu.Lock()
	sp.st.Entries = []*Entry{
		{ID: "e-release", Role: "collie", Thread: mainThread, Topic: "发布", Text: "等待发布结果", At: base},
		{ID: "e-recurring", Role: "collie", Thread: mainThread, Topic: "周期", Text: "周期提醒", At: base},
		{ID: "e-pending", Role: "collie", Thread: mainThread, Topic: "待确认", Text: "先选人", At: base},
	}
	sp.st.Workers = map[string]*Worker{
		"release": {Name: "release", Topic: "发布", Status: "done", Ended: true, EndedAt: base, CreatedAt: base.Add(-time.Hour)},
	}
	sp.st.Timers = []*Timer{
		{ID: "m1", Spec: "in 2h", Thread: mainThread, Topic: "发布", NextRun: later, Enabled: true},
		{ID: "m2", Spec: "at 2026-12-09 11:00", Thread: "", Topic: "发布", NextRun: earlier, Enabled: true},
		{ID: "m3", Spec: "every 5m", Thread: mainThread, Topic: "发布", NextRun: base.Add(time.Minute), Enabled: true},
		{ID: "m4", Spec: "in 1m", Thread: mainThread, Topic: "发布", NextRun: base.Add(time.Minute), Enabled: false},
		{ID: "m5", Spec: "in 1m", Thread: "ext:lark:room", Topic: "发布", NextRun: base.Add(time.Minute), Enabled: true},
		{ID: "m6", Spec: "in 1h", Thread: mainThread, Topic: "纯等待", NextRun: later, Enabled: true},
		{ID: "m7", Spec: "in 1h", Thread: mainThread, Topic: "零值", NextRun: time.Time{}, Enabled: true},
		{ID: "m8", Spec: "every 1h", Thread: mainThread, Topic: "周期", NextRun: later, Enabled: true},
		{ID: "m9", Spec: "in 1h", Thread: mainThread, Topic: "待确认", NextRun: later, Enabled: true},
	}
	views := sp.topicViewsLocked([]PendingItem{{ID: "e-pending", At: base}})
	sp.mu.Unlock()

	byName := make(map[string]topicView, len(views))
	for _, view := range views {
		byName[view.Name] = view
	}
	release := byName["发布"]
	if release.State != topicDoing || !release.HasWaitingTimer || release.WaitingTimerNextRun == nil || !release.WaitingTimerNextRun.Equal(earlier) {
		t.Fatalf("release waiting view = %+v, want doing at %v", release, earlier)
	}
	if !release.DoneAt.IsZero() || !release.BusySince.IsZero() {
		t.Fatalf("waiting timer left stale worker timing: %+v", release)
	}
	if pure := byName["纯等待"]; pure.State != topicDoing || pure.WaitingTimerNextRun == nil || !pure.WaitingTimerNextRun.Equal(later) {
		t.Fatalf("timer-only topic = %+v", pure)
	}
	if _, ok := byName["零值"]; ok {
		t.Fatal("zero-time timer created a waiting topic")
	}
	if recurring := byName["周期"]; recurring.State != topicDone || recurring.HasWaitingTimer || recurring.WaitingTimerNextRun != nil {
		t.Fatalf("recurring timer kept topic active: %+v", recurring)
	}
	if pending := byName["待确认"]; pending.State != topicPending || !pending.HasWaitingTimer {
		t.Fatalf("waiting timer overrode pending state: %+v", pending)
	}

	sp.mu.Lock()
	for _, timer := range sp.st.Timers {
		if isOneShotTimerSpec(timer.Spec) {
			timer.advance(later)
		}
	}
	views = sp.topicViewsLocked(nil)
	sp.mu.Unlock()
	for _, view := range views {
		if view.Name == "纯等待" {
			t.Fatal("disabled timer kept timer-only topic alive")
		}
		if view.Name == "发布" && (view.State != topicDone || view.HasWaitingTimer || view.WaitingTimerNextRun != nil) {
			t.Fatalf("disabled timers did not restore done topic: %+v", view)
		}
	}
}

func TestTopicViewOmitsZeroWaitingTimerTime(t *testing.T) {
	raw, err := json.Marshal(topicView{Name: "零值", State: topicDoing, HasWaitingTimer: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "waiting_timer_next_run") {
		t.Fatalf("zero waiting time serialized: %s", raw)
	}
}

func TestTimerAddTopicCLIAndPersistence(t *testing.T) {
	sp := newRouterTestSuper(t, newFakeHerdr(t))
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/super/timers", sp.s.superAddTimer)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	home := t.TempDir()
	t.Setenv("COLLIE_HOME", home)
	for name, value := range map[string]string{"addr": srv.URL, "token": "test-token"} {
		if err := os.WriteFile(filepath.Join(home, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := cliTimer([]string{"add", "--topic", "发布跟进", "in 30m", "check release"}); err != nil {
		t.Fatalf("timer add --topic: %v", err)
	}
	sp.mu.Lock()
	timerCount := len(sp.st.Timers)
	if timerCount != 1 {
		sp.mu.Unlock()
		t.Fatalf("timers = %d, want 1", timerCount)
	}
	created := *sp.st.Timers[0]
	sp.mu.Unlock()
	if created.Topic != "发布跟进" || created.Thread != mainThread || !isOneShotTimerSpec(created.Spec) {
		t.Fatalf("created timer = %+v", created)
	}
	var raw string
	if err := sp.db.QueryRow(`SELECT data FROM timers WHERE id = ?`, created.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var persisted Timer
	if err := json.Unmarshal([]byte(raw), &persisted); err != nil {
		t.Fatal(err)
	}
	if persisted.Topic != "发布跟进" {
		t.Fatalf("persisted timer topic = %q", persisted.Topic)
	}
}
