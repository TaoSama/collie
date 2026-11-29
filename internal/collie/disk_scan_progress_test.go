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

	"golang.org/x/sys/unix"
)

func TestDiskScanProgressPreviewBudget(t *testing.T) {
	path := "/home/person/projects"
	report := diskReport{Home: "/home/person", Unreadable: []string{"undisclosed"}, Groups: []diskGroup{{Category: "personal"}}}
	for i := 0; i < 100; i++ {
		child := diskEntry{Name: "large", Path: path + strings.Repeat("\\", i*9), Bytes: 12, Dir: true, Children: []diskEntry{{Path: "/too-deep"}}}
		node := diskEntry{Name: "project", Path: path, Bytes: 100, Dir: true}
		for range 10 {
			node.Children = append(node.Children, child)
		}
		report.Groups[0].Children = append(report.Groups[0].Children, node)
	}
	preview := diskProgressPreview(report, true)
	raw, err := json.Marshal(diskScanFrame{Progress: &preview})
	if err != nil {
		t.Fatal(err)
	}
	if len(raw)+1 > diskPreviewBytes || strings.Contains(string(raw), "too-deep") || strings.Contains(string(raw), "undisclosed") {
		t.Fatalf("invalid preview with %d bytes", len(raw)+1)
	}
	entries := preview.Groups[0].Children
	if len(entries) == 0 || len(entries) > diskPreviewRows || len(entries[0].Children) != diskPreviewChildren {
		t.Fatalf("unexpected entry limits: %d rows, %d children in first", len(entries), len(entries[0].Children))
	}
	if len(report.Groups[0].Children[0].Children[0].Children) != 1 || len(report.Groups[0].Children) != 100 {
		t.Fatal("preview mutated the full report")
	}
	if len(diskProgressPreview(preview, true).Groups[0].Children) != len(entries) {
		t.Fatal("relay dropped some already bounded roots")
	}
}

func TestDiskScanRelayPreviewCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		request, nodeSupports bool
	}{
		{"new hub and node", true, true},
		{"new hub and old node", true, false},
		{"legacy request", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := diskReport{Total: 1000, Used: 900, Groups: []diskGroup{{
				Category: "personal", diskEntry: diskEntry{Bytes: 500, Children: []diskEntry{{Name: "src", Path: "/home/person/src", Dir: true, Bytes: 500}}},
			}}}
			machine := &Machine{client: &http.Client{Transport: diagnosticTestTransport(func(req *http.Request) (*http.Response, error) {
				response := httptest.NewRecorder()
				send, err := machineReportFrames(response)
				if err != nil {
					return nil, err
				}
				wanted := req.URL.Query().Get("preview") == "1"
				if wanted != tc.request {
					t.Errorf("preview negotiation forwarded = %v, want %v", wanted, tc.request)
				}
				sample := diskProgressPreview(report, wanted && tc.nodeSupports)
				if err := send(diskScanFrame{Progress: &sample}); err != nil {
					return nil, err
				}
				if err := send(diskScanFrame{Report: &report}); err != nil {
					return nil, err
				}
				return response.Result(), nil
			})}}
			path := diskScanPath
			if tc.request {
				path += "?preview=1"
			}
			response := httptest.NewRecorder()
			(&Server{}).relayDiskScan(response, httptest.NewRequest(http.MethodPost, path, nil), machine, nil)
			decoder := json.NewDecoder(response.Body)
			var progress, final diskScanFrame
			if err := decoder.Decode(&progress); err != nil || progress.Progress == nil {
				t.Fatalf("progress: %+v, %v", progress, err)
			}
			if err := decoder.Decode(&final); err != nil || final.Report == nil {
				t.Fatalf("final: %+v, %v", final, err)
			}
			if got := hasReportedDiskDir(progress.Progress); got != (tc.request && tc.nodeSupports) || !hasReportedDiskDir(final.Report) {
				t.Fatalf("unexpected directory availability, progress=%v", got)
			}
		})
	}
}

func TestDiskScanFirstDirectoryAndHardLinksAcrossJobs(t *testing.T) {
	home := t.TempDir()
	cache, personal := filepath.Join(home, ".npm"), filepath.Join(home, "projects")
	for _, dir := range []string{personal, cache} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(personal, "shared")
	if err := os.WriteFile(file, []byte("allocated"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(file, filepath.Join(cache, "shared")); err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	if err := unix.Lstat(file, &st); err != nil {
		t.Fatal(err)
	}
	sawPreview := false
	report, err := scanDisk(t.Context(), home, []diskRoot{{home, "personal"}, {cache, "cache"}}, func(progress diskReport) {
		sawPreview = sawPreview || hasReportedDiskDir(&progress)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !sawPreview || report.Files != 2 {
		t.Fatalf("preview=%v files=%d", sawPreview, report.Files)
	}
	var represented uint64
	for _, group := range report.Groups {
		for _, dir := range group.Children {
			for _, entry := range dir.Children {
				if entry.Name == "shared" {
					represented += entry.Bytes
				}
			}
		}
	}
	if represented != uint64(st.Blocks)*512 {
		t.Fatalf("shared file accumulated %d bytes", represented)
	}
}

func TestDiskScanRevalidatesDirectoryAncestry(t *testing.T) {
	home, outside := t.TempDir(), t.TempDir()
	parent := filepath.Join(home, "original")
	path := filepath.Join(parent, "sub")
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDiskDir(root)
	dir, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDiskDir(dir)
	var info unix.Stat_t
	if err := unix.Fstat(int(dir.Fd()), &info); err != nil {
		t.Fatal(err)
	}
	walk := diskWalk{scope: &diskScanScope{dev: uint64(info.Dev)}, base: home, rootDir: root}
	folder := &diskFolder{diskEntry: diskEntry{Path: path}}
	if !walk.verifyDir(folder, info.Ino) {
		t.Fatal("original directory should be reachable")
	}
	moved := filepath.Join(outside, "moved")
	if err := os.Rename(parent, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, parent); err != nil {
		t.Fatal(err)
	}
	if !walk.matchDir(dir, folder, info.Ino) || walk.verifyDir(folder, info.Ino) {
		t.Fatal("moved descriptor bypassed the scope check")
	}
}

func TestDiskScanDeadlineKeepsPreviewDirectories(t *testing.T) {
	node := diskEntry{Name: "src", Path: "/home/person/src", Dir: true, Bytes: 55,
		Children: []diskEntry{{Name: "module", Path: "/home/person/src/module", Dir: true, Bytes: 35}}}
	aggregate := diskAggregate{report: diskReport{At: time.Now()}, groups: [len(diskCategories)]diskGroup{{Category: "personal"}}}
	update := diskUpdate{job: diskJob{homeChild: true}, entry: node, counts: diskReport{Files: 7}}
	aggregate.accept(update)
	first := aggregate.snapshot(false)
	update.counts.Files = 13
	aggregate.accept(update)
	last := aggregate.snapshot(false)
	got := diskResultAtDeadline(make(chan diskScanResult), make(chan diskReport), last).report
	if first.Files != 7 || got.Files != 13 || !got.TimedOut || !hasReportedDiskDir(&got) || got.Elapsed != diskScanLimit.Milliseconds() {
		t.Fatalf("deadline report lost the latest directory preview: %+v", got)
	}
}

func TestDiskScanSchedulesCategoriesInRotation(t *testing.T) {
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, "projects"), 0o700); err != nil {
		t.Fatal(err)
	}
	dir, err := os.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDiskDir(dir)
	roots := []diskRoot{
		{home, "personal"},
		{filepath.Join(home, ".cache"), "cache"},
		{filepath.Join(home, ".npm"), "cache"},
		{filepath.Join(home, "Library/Containers"), "appdata"},
		{filepath.Join(home, "Applications"), "apps"},
	}
	scope := diskScanScope{dir: dir, roots: map[string]bool{home: true}}
	for _, root := range roots {
		scope.roots[root.path] = true
	}
	scope.mounts.homeMount = scope.mounts.volume(home)
	jobs := make(chan diskJob)
	updates := make(chan diskUpdate, 1)
	go func() {
		defer close(jobs)
		scope.schedule(t.Context(), home, roots, jobs, updates)
	}()
	var categories []string
	for job := range jobs {
		categories = append(categories, diskCategories[job.category])
	}
	if got := strings.Join(categories, ","); got != "cache,appdata,apps,personal,cache" {
		t.Fatalf("unexpected dispatch order: %s", got)
	}
}
