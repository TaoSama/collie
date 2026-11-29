package collie

import (
	"fmt"
	"testing"
	"time"
)

const diskSlowOpen = 400 * time.Millisecond

// slowDiskOpen makes opening a directory with the given name take d, like an
// open waiting on a macOS privacy check that eventually returns.
func slowDiskOpen(t *testing.T, name string, d time.Duration) {
	t.Helper()
	hookDiskOpen()
	diskOpenMu.Lock()
	diskOpenDelays[name] = d
	diskOpenMu.Unlock()
	t.Cleanup(func() {
		diskOpenMu.Lock()
		delete(diskOpenDelays, name)
		diskOpenMu.Unlock()
	})
}

// Each slow open waits on its own, so many of them cost about one wait
// instead of queueing behind the slots or behind their parent's listing.
func TestDiskScanOverlapsSlowOpens(t *testing.T) {
	for _, tc := range []struct {
		name   string
		layout func(i int) string
		slow   func(i int) string
	}{
		{"nested", func(i int) string { return fmt.Sprintf("Containers/app%02d/Data/file", i) }, func(int) string { return "Data" }},
		{"jobs", func(i int) string { return fmt.Sprintf("private%02d/file", i) }, func(i int) string { return fmt.Sprintf("private%02d", i) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			const dirs = 24
			files := []string{"plain/file"}
			for i := range dirs {
				files = append(files, tc.layout(i))
				slowDiskOpen(t, tc.slow(i), diskSlowOpen)
			}
			writeDiskFixture(t, home, files...)
			start := time.Now()
			report, err := scanDisk(t.Context(), home, []diskRoot{{home, "personal"}}, func(diskReport) {})
			if err != nil {
				t.Fatal(err)
			}
			elapsed := time.Since(start)
			if report.Files != dirs+1 || report.Skipped != 0 {
				t.Fatalf("files=%d skipped=%d unreadable=%v", report.Files, report.Skipped, report.Unreadable)
			}
			// Waiting in turn on the slots alone would take three waits.
			if limit := 2 * diskSlowOpen; elapsed > limit {
				t.Fatalf("scan took %v for %d slow opens, want under %v", elapsed, dirs, limit)
			}
		})
	}
}
