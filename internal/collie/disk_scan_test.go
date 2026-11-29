package collie

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDiskScanScopesAndAllocatedBytes(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{"Workspaces/project", ".npm", "Library/Caches", "Library/Application Support"} {
		if err := os.MkdirAll(filepath.Join(home, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(home, "Workspaces/project/data")
	if err := os.WriteFile(file, bytes.Repeat([]byte{1}, 32<<10), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(file, filepath.Join(home, "Workspaces/project/link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(home, "Workspaces/project/outside")); err != nil {
		t.Fatal(err)
	}
	sparse := filepath.Join(home, ".npm/sparse")
	if err := os.WriteFile(sparse, []byte("cache"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(sparse, 100<<20); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "Library/Application Support/settings"), []byte("app data"), 0o600); err != nil {
		t.Fatal(err)
	}

	roots := diskRoots(home)
	roots = slices.DeleteFunc(roots, func(root diskRoot) bool { return root.path == "/Library/Caches" || root.path == "/var/cache" })
	report, err := scanDisk(t.Context(), home, roots, func(diskReport) {})
	if err != nil {
		t.Fatal(err)
	}
	if report.TimedOut || report.Skipped != 0 || report.At.IsZero() || report.Total == 0 || report.Files != 4 {
		t.Fatalf("unexpected sample: %+v", report)
	}

	byCategory := make(map[string]map[string]diskEntry)
	for _, group := range report.Groups {
		byCategory[group.Category] = make(map[string]diskEntry)
		var visit func(diskEntry)
		visit = func(entry diskEntry) {
			if entry.Path != "" {
				byCategory[group.Category][entry.Path] = entry
			}
			for _, child := range entry.Children {
				visit(child)
			}
		}
		visit(group.diskEntry)
	}
	personal := byCategory["personal"]
	if personal[file].Bytes+personal[filepath.Join(home, "Workspaces/project/link")].Bytes != 32<<10 {
		t.Fatalf("hard links must be counted once: %+v", personal)
	}
	if _, found := personal[filepath.Join(home, "Workspaces/project/outside")]; found {
		t.Fatal("followed a symlink")
	}
	if _, found := personal[sparse]; found {
		t.Fatal("counted cache under personal files as well")
	}
	if entry := byCategory["cache"][sparse]; entry.Name != "sparse" || entry.Bytes >= 100<<20 {
		t.Fatalf("sparse file must use allocated size: %+v", entry)
	}
	if entry := byCategory["appdata"][filepath.Join(home, "Library/Application Support")]; !entry.Dir || entry.Bytes == 0 {
		t.Fatalf("missing application data directory: %+v", entry)
	}
}

func TestDiskScanDeadline(t *testing.T) {
	home := t.TempDir()
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	report, err := scanDisk(ctx, home, diskRoots(home), func(diskReport) {})
	if err != nil {
		t.Fatal(err)
	}
	if !report.TimedOut || report.At.IsZero() || len(report.Groups) != 0 || report.Total == 0 {
		t.Fatalf("expected a timestamped partial report: %+v", report)
	}
}

func TestDiskScanNodeStreamsAndKeepsLatest(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".credentials")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sensitive-file"), []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := (&Server{home: home, node: true}).NodeRoutes()
	assertRedacted := func(body []byte) {
		t.Helper()
		if bytes.Contains(body, []byte(".credentials")) || bytes.Contains(body, []byte("sensitive-file")) {
			t.Fatal("disk response includes a credential path")
		}
	}
	response := httptest.NewRecorder()
	srv.ServeHTTP(response, httptest.NewRequest(http.MethodPost, diskScanPath, nil))
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "application/x-ndjson" {
		t.Fatalf("unexpected response: %d %s", response.Code, response.Body.String())
	}
	assertRedacted(response.Body.Bytes())
	var final diskReport
	lines := bufio.NewScanner(response.Body)
	lines.Buffer(make([]byte, 4096), 1<<20)
	for lines.Scan() {
		if err := json.Unmarshal(lines.Bytes(), &final); err != nil {
			t.Fatal(err)
		}
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	if final.At.IsZero() || final.Total == 0 {
		t.Fatalf("missing final sample: %+v", final)
	}
	cached := httptest.NewRecorder()
	srv.ServeHTTP(cached, httptest.NewRequest(http.MethodGet, diskScanPath, nil))
	assertRedacted(cached.Body.Bytes())
	var result struct{ Report diskReport }
	if err := json.Unmarshal(cached.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.Report.At.Equal(final.At) || result.Report.Total != final.Total {
		t.Fatalf("last result %+v differs from final sample %+v", result.Report, final)
	}
}

func TestDiskScanHubCachesFinalFrame(t *testing.T) {
	srv := &Server{}
	input := "{\"progress\":{\"at\":\"2026-11-29T00:00:00Z\",\"total\":200}}\n" +
		"{\"at\":\"2026-11-29T00:00:00Z\",\"total\":200,\"timed_out\":true}\n"
	body := srv.captureDiskReport(io.NopCloser(strings.NewReader(input)), "node")
	var read bytes.Buffer
	buf := make([]byte, 9)
	for {
		n, err := body.Read(buf)
		read.Write(buf[:n])
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := body.Close(); err != nil {
		t.Fatal(err)
	}
	if read.String() != input {
		t.Fatal("forwarded stream changed")
	}
	response := httptest.NewRecorder()
	if !srv.writeCachedDiskReport(response, httptest.NewRequest(http.MethodGet, diskScanPath, nil), "node", diskScanPath) {
		t.Fatal("scan result not kept by hub")
	}
	var result struct{ Report diskReport }
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Report.Total != 200 || !result.Report.TimedOut {
		t.Fatalf("hub did not retain the final frame: %+v", result.Report)
	}
}

func TestDiskScanMapKeepsDirectoriesAlongsideLargeFiles(t *testing.T) {
	var folder diskFolder
	for i := 1; i <= 30; i++ {
		folder.add(diskEntry{Name: "directory", Dir: true, Bytes: uint64(i)})
		folder.add(diskEntry{Name: "file", Bytes: uint64(i + 100)})
	}
	view := folder.entry()
	var dirs int
	for _, entry := range view.Children {
		if entry.Dir {
			dirs++
			if entry.Bytes < 23 {
				t.Fatalf("kept a directory below the largest eight: %+v", entry)
			}
		}
	}
	if dirs != 8 || view.Bytes != diskChildrenBytes(view.Children) {
		t.Fatalf("missing directory candidates or measured bytes: %+v", view)
	}
}
