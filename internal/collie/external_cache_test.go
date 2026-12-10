package collie

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func stubExternalProcs(t *testing.T, fn func() (map[int]*proc, error)) {
	t.Helper()
	original := listExternalProcs
	listExternalProcs = fn
	t.Cleanup(func() {
		listExternalProcs = original
		forgetExternal()
	})
}

func TestExternalSessionsCachesFreshSnapshot(t *testing.T) {
	var scans atomic.Int32
	stubExternalProcs(t, func() (map[int]*proc, error) {
		scans.Add(1)
		return map[int]*proc{}, nil
	})
	s := &Server{home: t.TempDir()}

	first := s.externalSessions()
	if scans.Load() != 1 {
		t.Fatalf("scans after first call = %d, want 1", scans.Load())
	}
	second := s.externalSessions()
	if scans.Load() != 1 {
		t.Fatalf("a fresh snapshot triggered another scan: %d", scans.Load())
	}
	if len(first) != 0 || len(second) != 0 {
		t.Fatalf("empty stub must yield empty lists, got %d/%d", len(first), len(second))
	}

	forgetExternal()
	s.externalSessions()
	if scans.Load() != 2 {
		t.Fatalf("invalidated cache must rescan, got %d", scans.Load())
	}
}

func TestExternalSessionsMergesConcurrentRefreshes(t *testing.T) {
	var scans atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	stubExternalProcs(t, func() (map[int]*proc, error) {
		scans.Add(1)
		once.Do(func() { close(entered) })
		<-release
		return map[int]*proc{}, nil
	})
	s := &Server{home: t.TempDir()}

	const callers = 8
	var started, done sync.WaitGroup
	started.Add(callers)
	done.Add(callers)
	results := make([][]*External, callers)
	for i := 0; i < callers; i++ {
		go func(idx int) {
			defer done.Done()
			started.Done()
			results[idx] = s.externalSessions()
		}(i)
	}
	started.Wait()
	<-entered
	// Followers must park on the leader's ready channel instead of scanning.
	waitUntil(t, 2*time.Second, func() bool { return scans.Load() == 1 })
	if scans.Load() != 1 {
		t.Fatalf("concurrent burst ran %d scans, want exactly 1", scans.Load())
	}
	close(release)
	done.Wait()

	for i, list := range results {
		if list == nil {
			t.Fatalf("caller %d got nil list", i)
		}
		if len(list) != 0 {
			t.Fatalf("caller %d got %d sessions, want 0", i, len(list))
		}
	}
	// The leader's snapshot now serves everyone without another scan.
	s.externalSessions()
	if scans.Load() != 1 {
		t.Fatalf("post-burst call scanned again: %d", scans.Load())
	}
}

func TestExternalSessionsRetriesAfterScanFailure(t *testing.T) {
	var scans atomic.Int32
	failing := true
	stubExternalProcs(t, func() (map[int]*proc, error) {
		scans.Add(1)
		if failing {
			return nil, errors.New("ps unavailable")
		}
		return map[int]*proc{}, nil
	})
	s := &Server{home: t.TempDir()}

	if list := s.externalSessions(); len(list) != 0 {
		t.Fatalf("failed scan = %d entries, want empty", len(list))
	}
	// A failure must not populate the cache, so the next call rescans.
	failing = false
	list := s.externalSessions()
	if len(list) != 0 || scans.Load() != 2 {
		t.Fatalf("retry after failure: list=%d scans=%d, want 0/2", len(list), scans.Load())
	}
}
