package collie

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRetryBaselineCaptureTimeoutUsesEmptyBaseline(t *testing.T) {
	sp := &Super{deliveryBaselineTimeout: 20 * time.Millisecond}
	list := []*Trigger{{ID: "t1"}}
	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})
	capture := func(context.Context, string, []*Trigger) []*deliveryBaseline {
		close(started)
		<-release
		close(finished)
		return []*deliveryBaseline{{ScreenOK: true, LogOK: true}}
	}
	out := sp.captureRetryBaselinesWith(context.Background(), "pane-timeout", list, capture)
	if len(out) != 1 || out[0].ScreenOK || out[0].LogOK || out[0].Nonce == "" {
		t.Fatalf("timeout baseline = %+v, want empty baseline with nonce", out)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("baseline capture did not start")
	}
	close(release)
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("blocked baseline capture did not finish")
	}
	deadline := time.Now().Add(time.Second)
	for {
		if sp.tryStartBaselineRead("retry:pane-timeout") {
			sp.finishBaselineRead("retry:pane-timeout")
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("late baseline capture left its in-flight marker behind")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestRetryBaselineCaptureDeduplicatesInFlightRead(t *testing.T) {
	sp := &Super{}
	const key = "retry:pane-duplicate"
	if !sp.tryStartBaselineRead(key) {
		t.Fatal("failed to mark baseline read in flight")
	}
	defer sp.finishBaselineRead(key)
	called := false
	out := sp.captureRetryBaselinesWith(context.Background(), "pane-duplicate", []*Trigger{{ID: "t1"}}, func(context.Context, string, []*Trigger) []*deliveryBaseline {
		called = true
		return nil
	})
	if called {
		t.Fatal("duplicate baseline read invoked disk capture")
	}
	if len(out) != 1 || out[0].ScreenOK || out[0].LogOK {
		t.Fatalf("duplicate baseline = %+v, want empty fallback", out)
	}
}

func TestDeliveryPromptContextSurvivesParentDeadline(t *testing.T) {
	sp := &Super{deliveryPromptTimeout: 2 * time.Second}
	parent, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	pctx, pcancel := sp.deliveryPromptContext(parent)
	defer pcancel()
	if pctx.Err() != nil {
		t.Fatalf("prompt context inherited expired deadline: %v", pctx.Err())
	}
	deadline, ok := pctx.Deadline()
	if !ok || time.Until(deadline) < time.Second {
		t.Fatalf("prompt deadline = %v (ok=%v), want independent budget", deadline, ok)
	}
}

func TestDeliveryPromptContextHonorsExplicitCancellation(t *testing.T) {
	sp := &Super{}
	parent, cancel := context.WithCancel(context.Background())
	cancel()
	pctx, pcancel := sp.deliveryPromptContext(parent)
	defer pcancel()
	if !errors.Is(pctx.Err(), context.Canceled) {
		t.Fatalf("prompt context error = %v, want canceled", pctx.Err())
	}
}

func TestBaselineWarningPrunesExpiredPanes(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	sp := &Super{
		nowFn: func() time.Time { return now },
		baselineWarnAt: map[string]time.Time{
			"old":    now.Add(-defaultDeliveryBaselineWarnInterval),
			"future": now.Add(time.Second),
			"fresh":  now.Add(-time.Second),
		},
	}
	sp.warnDeliveryBaselineTimeout("fresh", "pane", time.Second, "test")
	if len(sp.baselineWarnAt) != 1 || !sp.baselineWarnAt["fresh"].Equal(now.Add(-time.Second)) {
		t.Fatalf("baseline warning cache = %+v, want only fresh pane", sp.baselineWarnAt)
	}
}
