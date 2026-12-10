package collie

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func seedEndedWorkers(t *testing.T, sp *Super, ended, active int) {
	t.Helper()
	now := time.Now()
	sp.mu.Lock()
	defer sp.mu.Unlock()
	for i := 0; i < ended; i++ {
		w := &Worker{
			Name:      endedWorkerName(i),
			Kind:      "claude",
			CreatedAt: now.Add(-time.Duration(i+2) * time.Hour),
			Task:      strings.Repeat("heavy-task-payload-", 40),
			Note:      strings.Repeat("heavy-note-payload-", 40),
			Thread:    mainThread,
		}
		w.markEnded(now.Add(-time.Duration(i+1) * time.Minute))
		sp.st.Workers[w.Name] = w
	}
	for i := 0; i < active; i++ {
		name := "active-job-" + string(rune('a'+i))
		sp.st.Workers[name] = &Worker{
			Name: name, Kind: "claude", Status: "working",
			CreatedAt: now, Task: "running", Thread: mainThread,
		}
	}
	sp.changed()
}

func endedWorkerName(i int) string {
	return fmt.Sprintf("ended-job-%02d", i)
}

func snapshotJSON(t *testing.T, sp *Super, target string) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	sp.s.superSnapshot(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != 200 {
		t.Fatalf("%s status = %d body=%s", target, rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSnapshotEndedWorkerCapAndIndex(t *testing.T) {
	sp := newRouterTestSuper(t, newFakeHerdr(t))
	seedEndedWorkers(t, sp, 20, 2)

	out := snapshotJSON(t, sp, "/api/super")
	workers := out["workers"].([]any)
	if len(workers) != endedWorkerSnapshotCap+2 {
		t.Fatalf("default snapshot workers = %d, want %d (15 ended + 2 active)", len(workers), endedWorkerSnapshotCap+2)
	}
	if int(out["ended_workers_total"].(float64)) != 20 {
		t.Fatalf("ended_workers_total = %v, want 20", out["ended_workers_total"])
	}
	if int(out["ended_workers_omitted"].(float64)) != 5 {
		t.Fatalf("ended_workers_omitted = %v, want 5", out["ended_workers_omitted"])
	}
	index := out["ended_worker_index"].([]any)
	if len(index) != 5 {
		t.Fatalf("index entries = %d, want 5", len(index))
	}
	for _, raw := range index {
		entry := raw.(map[string]any)
		if entry["name"] == nil || entry["status"] == nil || entry["ended_at"] == nil {
			t.Fatalf("index entry missing identity fields: %+v", entry)
		}
		if _, hasTask := entry["task"]; hasTask {
			t.Fatalf("compact index must not carry task text: %+v", entry)
		}
		if _, hasNote := entry["note"]; hasNote {
			t.Fatalf("compact index must not carry note text: %+v", entry)
		}
	}
	// Newest ended worker stays in the full list, oldest moves to the index.
	fullNames := map[string]bool{}
	for _, raw := range workers {
		fullNames[raw.(map[string]any)["name"].(string)] = true
	}
	if !fullNames[endedWorkerName(0)] {
		t.Fatal("newest ended worker must remain in the full worker list")
	}
	if fullNames[endedWorkerName(19)] {
		t.Fatal("oldest ended worker must move to the compact index")
	}

	// workers=all restores every record.
	allOut := snapshotJSON(t, sp, "/api/super?workers=all")
	if got := len(allOut["workers"].([]any)); got != 22 {
		t.Fatalf("workers=all returned %d, want 22", got)
	}
	if allOut["ended_worker_index"] != nil {
		t.Fatalf("workers=all must omit the compact index, got %v", allOut["ended_worker_index"])
	}
	t.Logf("snapshot payload with 20 ended workers: default=%dB workers=all=%dB (default %.1f%% of full)",
		defaultRecSize(t, sp), allRecSize(t, sp),
		100*float64(defaultRecSize(t, sp))/float64(allRecSize(t, sp)))
}

func defaultRecSize(t *testing.T, sp *Super) int {
	t.Helper()
	rec := httptest.NewRecorder()
	sp.s.superSnapshot(rec, httptest.NewRequest(http.MethodGet, "/api/super", nil))
	return rec.Body.Len()
}

func allRecSize(t *testing.T, sp *Super) int {
	t.Helper()
	rec := httptest.NewRecorder()
	sp.s.superSnapshot(rec, httptest.NewRequest(http.MethodGet, "/api/super?workers=all", nil))
	return rec.Body.Len()
}

func TestCompactSnapshotAlsoCapsEndedWorkers(t *testing.T) {
	sp := newRouterTestSuper(t, newFakeHerdr(t))
	seedEndedWorkers(t, sp, 20, 1)

	out := snapshotJSON(t, sp, "/api/super?workers=summary&entries=0")
	workers := out["workers"].([]any)
	if len(workers) != endedWorkerSnapshotCap+1 {
		t.Fatalf("compact snapshot workers = %d, want %d", len(workers), endedWorkerSnapshotCap+1)
	}
	if int(out["ended_workers_omitted"].(float64)) != 5 {
		t.Fatalf("compact omitted = %v, want 5", out["ended_workers_omitted"])
	}
	if len(out["ended_worker_index"].([]any)) != 5 {
		t.Fatal("compact snapshot must carry the same index")
	}
}

func TestWorkerDetailEndpointHydratesOmittedWorker(t *testing.T) {
	sp := newRouterTestSuper(t, newFakeHerdr(t))
	seedEndedWorkers(t, sp, 20, 0)
	oldest := endedWorkerName(19)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/super/worker/"+oldest, nil)
	req.SetPathValue("name", oldest)
	sp.s.superWorkerDetail(rec, req)
	if rec.Code != 200 {
		t.Fatalf("detail status = %d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Worker Worker `json:"worker"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Worker.Name != oldest || out.Worker.Task == "" {
		t.Fatalf("detail must return the full worker record: %+v", out.Worker)
	}

	missing := httptest.NewRecorder()
	missingReq := httptest.NewRequest(http.MethodGet, "/api/super/worker/nope", nil)
	missingReq.SetPathValue("name", "nope")
	sp.s.superWorkerDetail(missing, missingReq)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("unknown worker status = %d, want 404", missing.Code)
	}

	// The real mux must populate the {name} path value end to end.
	sp.s.token = "route-token"
	ts := httptest.NewServer(sp.s.Routes())
	defer ts.Close()
	muxReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/super/worker/"+oldest, nil)
	muxReq.Header.Set("Authorization", "Bearer "+sp.s.token)
	res, err := http.DefaultClient.Do(muxReq)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("mux worker detail = %d, want 200", res.StatusCode)
	}
	var routed struct {
		Worker Worker `json:"worker"`
	}
	if err := json.NewDecoder(res.Body).Decode(&routed); err != nil {
		t.Fatal(err)
	}
	if routed.Worker.Name != oldest {
		t.Fatalf("mux returned worker %q, want %q", routed.Worker.Name, oldest)
	}
}
