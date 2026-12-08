package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

type fakeBlackboxProbe struct {
	mu       sync.Mutex
	memUsed  uint64
	memTotal uint64
	cpu      float64
	load     float64
	procs    []sysProc
	topCalls int
}

func (f *fakeBlackboxProbe) info() sysInfo {
	return sysInfo{OS: "Linux Test", Cores: 8}
}

func (f *fakeBlackboxProbe) sample(s *sysSample) []sysDisk {
	f.mu.Lock()
	defer f.mu.Unlock()
	s.CPU = ptr(f.cpu)
	s.Load = ptr(f.load)
	s.MemUsed = f.memUsed
	s.MemTotal = f.memTotal
	return []sysDisk{{Mount: "/", Used: 20 << 30, Total: 100 << 30}}
}

func (f *fakeBlackboxProbe) topMem(limit int) []sysProc {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.topCalls++
	if len(f.procs) > limit {
		return append([]sysProc(nil), f.procs[:limit]...)
	}
	return append([]sysProc(nil), f.procs...)
}

func TestSysmonBlackboxThresholdAndThrottle(t *testing.T) {
	probe := &fakeBlackboxProbe{
		memTotal: 100 << 30,
		memUsed:  80 << 30,
		cpu:      25,
		load:     4,
		procs: []sysProc{
			{PID: 100, Name: "worker", RSS: 40 << 30},
			{PID: 101, Name: "browser", RSS: 20 << 30},
		},
	}
	m := &sysMonitor{probe: probe}
	base := time.Unix(1_700_000_000, 0)

	// 80% -> no blackbox
	m.tick(base)
	if len(m.ring[len(m.ring)-1].TopMem) != 0 || probe.topCalls != 0 {
		t.Fatalf("80%% should not capture blackbox: %+v", m.ring[len(m.ring)-1])
	}

	// Cross 85% (86%) -> immediate capture
	probe.memUsed = 86 << 30
	m.tick(base.Add(10 * time.Second))
	if len(m.ring[len(m.ring)-1].TopMem) != 2 || probe.topCalls != 1 {
		t.Fatalf("86%% should capture immediately: calls=%d sample=%+v", probe.topCalls, m.ring[len(m.ring)-1])
	}

	// Still 87% after 20s -> throttled
	probe.memUsed = 87 << 30
	m.tick(base.Add(30 * time.Second))
	if len(m.ring[len(m.ring)-1].TopMem) != 0 || probe.topCalls != 1 {
		t.Fatalf("steady 87%% within 60s should be throttled: calls=%d", probe.topCalls)
	}

	// Jump to 93% (crosses critical 92% & +7%) -> bypasses throttle immediately
	probe.memUsed = 93 << 30
	m.tick(base.Add(40 * time.Second))
	if len(m.ring[len(m.ring)-1].TopMem) != 2 || probe.topCalls != 2 {
		t.Fatalf("93%% critical jump should capture immediately: calls=%d", probe.topCalls)
	}

	// After 60s at 93% -> periodic capture allowed
	m.tick(base.Add(100 * time.Second))
	if len(m.ring[len(m.ring)-1].TopMem) != 2 || probe.topCalls != 3 {
		t.Fatalf("after 60s should capture again: calls=%d", probe.topCalls)
	}

	// Drop below 83% (hysteresis reset), then cross 85% again 20s later -> immediate capture
	probe.memUsed = 70 << 30
	m.tick(base.Add(110 * time.Second))
	probe.memUsed = 86 << 30
	m.tick(base.Add(120 * time.Second))
	if len(m.ring[len(m.ring)-1].TopMem) != 2 || probe.topCalls != 4 {
		t.Fatalf("re-crossing 85%% after drop should capture immediately: calls=%d", probe.topCalls)
	}
}

func TestMetricsDBRetentionWeightedQueryAndGaps(t *testing.T) {
	ctx := context.Background()
	db, err := openMetricsDB(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	now := time.Unix(1_700_100_000, 0).Truncate(10 * time.Minute)
	ret := defaultMetricsRetention() // 1h / 7d / 30d

	// 1) Expired sample (> 30d + 10m ago) -> deleted
	expiredTS := now.Add(-31 * 24 * time.Hour).Unix()
	// 2) Ten-minute tier sample (10d ago, two whole minutes in same 10m bucket) -> rolled 10s->60s->600s
	tenMinStart := now.Add(-10 * 24 * time.Hour).Unix()
	// 3) One-minute tier sample (2h ago, 6 × 10s points) -> rolled 10s->60s
	oldMinStart := now.Add(-2 * time.Hour).Unix()
	// 4) Recent raw samples (10m ago, 3 points with a 120s gap) -> kept as step=10
	recentStart := now.Add(-10 * time.Minute).Unix()
	// 5) Expired blackbox (> 30d ago) vs kept blackbox (10m ago)
	oldBBTS := now.Add(-35 * 24 * time.Hour).Unix()

	var samples []sysSample
	samples = append(samples, sysSample{
		T: expiredTS, CPU: ptr(10), Load: ptr(1), MemUsed: 10 << 30, MemTotal: 100 << 30,
	})
	// Two minutes inside the 10-day-old 10m bucket: avg CPU = (30 + 50) / 2 = 40
	samples = append(samples,
		sysSample{T: tenMinStart, CPU: ptr(30), Load: ptr(2), MemUsed: 30 << 30, MemTotal: 100 << 30},
		sysSample{T: tenMinStart + 60, CPU: ptr(50), Load: ptr(4), MemUsed: 50 << 30, MemTotal: 100 << 30},
	)
	for i := 0; i < 6; i++ {
		samples = append(samples, sysSample{
			T:        oldMinStart + int64(i*10),
			CPU:      ptr(float64(20 + i*2)), // avg = 25
			Load:     ptr(4.0),
			MemUsed:  uint64(40+i) << 30,
			MemTotal: 100 << 30,
			RX:       ptr(1000),
			TX:       ptr(2000),
			DiskUsed: 50 << 30, DiskTotal: 200 << 30,
		})
	}
	// Recent points with an intentional 120s gap (> 3*10s) and trailing gap (> 4*10s from now)
	samples = append(samples,
		sysSample{T: recentStart, CPU: ptr(50), Load: ptr(8), MemUsed: 86 << 30, MemTotal: 100 << 30,
			TopMem: []sysProc{{PID: 42, Name: "leak", RSS: 60 << 30}}},
		sysSample{T: recentStart + 10, CPU: ptr(52), Load: ptr(8.2), MemUsed: 87 << 30, MemTotal: 100 << 30},
		sysSample{T: recentStart + 130, CPU: ptr(60), Load: ptr(9), MemUsed: 88 << 30, MemTotal: 100 << 30},
	)
	// Expired 35-day-old blackbox sample
	samples = append(samples, sysSample{
		T: oldBBTS, MemUsed: 90 << 30, MemTotal: 100 << 30,
		TopMem: []sysProc{{PID: 7, Name: "ancient", RSS: 50 << 30}},
	})

	sys := sysInfo{OS: "Linux", Cores: 16}
	if err := db.WriteBatch(ctx, []metricsMachineBatch{{
		MachineID: "node-a",
		System:    &sys,
		Disks:     []sysDisk{{Mount: "/", Used: 50 << 30, Total: 200 << 30}},
		Versions:  map[string]string{"herdr": "0.9.5"},
		UpdatedAt: now.Unix(),
		Samples:   samples,
	}}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	if err := db.Maintain(ctx, now, ret); err != nil {
		t.Fatalf("Maintain: %v", err)
	}

	// Verify 3-tier layout:
	// - expired (>30d) deleted
	// - 10d-old samples rolled all the way to step=600
	// - 2h-old minute rolled to step=60
	// - 10m-old samples kept as step=10
	var rawOld, rolled1m, rolled10m, totalExpired int
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM machine_metrics WHERE machine_id='node-a' AND ts < ? AND step=10`, now.Add(-time.Hour).Unix()).Scan(&rawOld); err != nil {
		t.Fatal(err)
	}
	if rawOld != 0 {
		t.Fatalf("expected 0 old raw rows after Maintain, got %d", rawOld)
	}
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM machine_metrics WHERE machine_id='node-a' AND ts = ? AND step=60`, oldMinStart).Scan(&rolled1m); err != nil {
		t.Fatal(err)
	}
	if rolled1m != 1 {
		t.Fatalf("expected 1 rolled 60s row at %d, got %d", oldMinStart, rolled1m)
	}
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM machine_metrics WHERE machine_id='node-a' AND ts = ? AND step=600`, tenMinStart).Scan(&rolled10m); err != nil {
		t.Fatal(err)
	}
	if rolled10m != 1 {
		t.Fatalf("expected 1 rolled 600s row at %d, got %d", tenMinStart, rolled10m)
	}
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM machine_metrics WHERE machine_id='node-a' AND ts = ?`, expiredTS).Scan(&totalExpired); err != nil {
		t.Fatal(err)
	}
	if totalExpired != 0 {
		t.Fatalf("expected expired row to be pruned, got %d", totalExpired)
	}

	// Verify 30d query includes the 10d-old 10m-tier bucket with avg CPU=40
	pts30d, err := db.QuerySeries(ctx, "node-a", now.Add(-30*24*time.Hour).Unix(), now.Unix(), 7200)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts30d) == 0 || pts30d[0].CPU == nil || *pts30d[0].CPU != 40 {
		t.Fatalf("30d 10m-tier point mismatch: %+v", pts30d)
	}

	// Verify 1h query inserts internal gap (>30s) and trailing gap (>40s before now)
	pts1h, err := db.QuerySeries(ctx, "node-a", now.Add(-time.Hour).Unix(), now.Unix(), 10)
	if err != nil {
		t.Fatal(err)
	}
	// Expected: [recentStart, recentStart+10, GAP, recentStart+130, GAP(trailing)]
	if len(pts1h) != 5 || !pts1h[2].Gap || !pts1h[4].Gap {
		t.Fatalf("unexpected 1h points with gaps: %+v", pts1h)
	}

	// Verify 24h query includes the rolled 2h-old bucket with averaged CPU=25
	pts24h, err := db.QuerySeries(ctx, "node-a", now.Add(-24*time.Hour).Unix(), now.Unix(), 240)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts24h) < 2 || pts24h[0].CPU == nil || *pts24h[0].CPU != 25 {
		t.Fatalf("24h rolled point mismatch: %+v", pts24h)
	}

	// Verify blackbox pruned 35-day-old row and kept recent row
	bbs, err := db.QueryBlackbox(ctx, "node-a", 0, now.Unix(), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(bbs) != 1 || bbs[0].T != recentStart || len(bbs[0].Procs) != 1 || bbs[0].Procs[0].Name != "leak" {
		t.Fatalf("unexpected blackbox rows: %+v", bbs)
	}

	// Verify exact last_sample_at preserved on machine_systems
	lastAt, err := db.LastSampleAt(ctx, "node-a")
	if err != nil || lastAt != recentStart+130 {
		t.Fatalf("LastSampleAt=%d want %d err=%v", lastAt, recentStart+130, err)
	}

	// Verify DeleteMachine wipes all tables
	if err := db.DeleteMachine(ctx, "node-a"); err != nil {
		t.Fatal(err)
	}
	lastAt, err = db.LastSampleAt(ctx, "node-a")
	if err != nil || lastAt != 0 {
		t.Fatalf("after DeleteMachine lastAt=%d err=%v", lastAt, err)
	}
	systems, err := db.LoadSystems(ctx)
	if err != nil || len(systems) != 0 {
		t.Fatalf("after DeleteMachine systems=%+v err=%v", systems, err)
	}
}

func TestMetricsHubCollectOfflineAndAPIs(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	auths := newAuth(db, "master-tok")
	code, _ := auths.newCode("machine")
	nodeDev, _, err := auths.redeem(code, "machine", "worker-a", "linux/amd64")
	if err != nil {
		t.Fatal(err)
	}
	// Also pair an old node that omits top_mem
	codeOld, _ := auths.newCode("machine")
	oldDev, _, err := auths.redeem(codeOld, "machine", "legacy-box", "linux/amd64")
	if err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1_700_200_000, 0).Truncate(time.Minute)

	// Fake remote node HTTP servers simulating /api/sysmon?since=
	nodeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sysmon" {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, 200, sysReport{
			System: sysInfo{OS: "Linux 5.15", Cores: 32},
			Disks:  []sysDisk{{Mount: "/", Used: 40 << 30, Total: 200 << 30}},
			Samples: []sysSample{
				{
					T: now.Add(-20 * time.Second).Unix(), CPU: ptr(88.5), Load: ptr(48.0),
					MemUsed: 112 << 30, MemTotal: 124 << 30, RX: ptr(1024), TX: ptr(2048),
					TopMem: []sysProc{
						{PID: 500, Name: "agy", RSS: 52 << 30},
						{PID: 501, Name: "chromium", RSS: 18 << 30},
					},
				},
			},
			Every: 10,
		})
	}))
	defer nodeSrv.Close()

	// Legacy node omits top_mem completely
	oldSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"system":{"os":"Old Linux","cores":4},"samples":[{"t":` +
			strconv.FormatInt(now.Add(-10*time.Second).Unix(), 10) + `,"cpu":12.5,"mem_used":1073741824,"mem_total":8589934592}],"every":10}`))
	}))
	defer oldSrv.Close()

	h := newHerdr("", "hub-host", dir)
	h.remote[nodeDev.ID] = &Machine{ID: nodeDev.ID, Name: "worker-a", Online: true, client: nodeSrv.Client()}
	h.remote[oldDev.ID] = &Machine{ID: oldDev.ID, Name: "legacy-box", Online: true, client: oldSrv.Client()}
	// Rewrite http://node/... to the test servers
	h.remote[nodeDev.ID].client = rewriteClient(nodeSrv)
	h.remote[oldDev.ID].client = rewriteClient(oldSrv)

	localProbe := &fakeBlackboxProbe{memUsed: 4 << 30, memTotal: 32 << 30, cpu: 15, load: 2}
	localMon := &sysMonitor{probe: localProbe}
	localMon.sysinfo = localProbe.info()
	localMon.tick(now.Add(-10 * time.Second))

	srv := &Server{herdr: h, auths: auths, token: "master-tok", sysmon: localMon}
	mdb, err := openMetricsDB(filepath.Join(dir, "metrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer mdb.Close()

	mh := newMetricsHub(srv, mdb, nil)
	mh.now = func() time.Time { return now }
	srv.metrics = mh

	// Collect all 3 machines (hub + new node + legacy node)
	mh.collectOnce(ctx, now)

	// Verify in-memory Latest works for worker-a
	latest, ok := mh.Latest(nodeDev.ID)
	if !ok || !latest.Fresh || latest.Sample.MemUsed != 112<<30 {
		t.Fatalf("Latest(worker-a) = %+v ok=%v", latest, ok)
	}

	// Simulate worker-a going OFFLINE 2 hours later, and verify pre-death 24h curve & blackbox survive!
	delete(h.remote, nodeDev.ID)
	later := now.Add(2 * time.Hour)
	mh.now = func() time.Time { return later }
	if err := mh.maintainOnce(ctx, later); err != nil {
		t.Fatal(err)
	}

	// Test GET /api/metrics/history for OFFLINE worker-a (range=24h)
	req := httptest.NewRequest(http.MethodGet, metricsHistoryPath+"?machine="+nodeDev.ID+"&range=24h", nil)
	req.Header.Set("Authorization", "Bearer master-tok")
	rec := httptest.NewRecorder()
	srv.getMetricsHistory(rec, req)
	if rec.Code != 200 {
		t.Fatalf("history status=%d body=%s", rec.Code, rec.Body.String())
	}
	var hist metricsHistoryResp
	if err := json.Unmarshal(rec.Body.Bytes(), &hist); err != nil {
		t.Fatal(err)
	}
	if hist.Online {
		t.Fatalf("expected offline machine, got online=true")
	}
	if hist.System.Cores != 32 || hist.LastSampleAt != now.Add(-20*time.Second).Unix() {
		t.Fatalf("offline system/last_sample_at mismatch: %+v", hist)
	}
	if len(hist.Points) < 2 || !hist.Points[len(hist.Points)-1].Gap {
		t.Fatalf("expected pre-death point + trailing gap, got %+v", hist.Points)
	}
	if hist.Points[0].CPUMax == nil || *hist.Points[0].CPUMax < 88.4 || hist.Points[0].MemMax < 112<<30 {
		t.Fatalf("expected aggregated bucket peaks (cpu_max/mem_max), got %+v", hist.Points[0])
	}
	if len(hist.Blackbox) != 1 || hist.Blackbox[0].Procs[0].Name != "agy" {
		t.Fatalf("expected persisted blackbox top5 for offline machine, got %+v", hist.Blackbox)
	}
	if hist.Watermarks.MemWarnPct != 85 || hist.Watermarks.MemCritPct != 92 {
		t.Fatalf("unexpected watermarks: %+v", hist.Watermarks)
	}

	// Offline 1h window has 0 blackbox snapshots in [later-1h, later] but returns latest_blackbox for quick jump.
	req1h := httptest.NewRequest(http.MethodGet, metricsHistoryPath+"?machine="+nodeDev.ID+"&range=1h", nil)
	rec1h := httptest.NewRecorder()
	srv.getMetricsHistory(rec1h, req1h)
	if rec1h.Code != 200 {
		t.Fatalf("offline 1h status=%d body=%s", rec1h.Code, rec1h.Body.String())
	}
	var hist1h metricsHistoryResp
	if err := json.Unmarshal(rec1h.Body.Bytes(), &hist1h); err != nil {
		t.Fatal(err)
	}
	if len(hist1h.Blackbox) != 0 || hist1h.LatestBlackbox == nil || len(hist1h.LatestBlackbox.Procs) == 0 || hist1h.LatestBlackbox.Procs[0].Name != "agy" {
		t.Fatalf("expected latest_blackbox fallback on empty offline 1h window, got bb=%+v latest=%+v", hist1h.Blackbox, hist1h.LatestBlackbox)
	}

	// Test GET /api/metrics/summary includes hub, offline worker-a (with pre-death spark), and legacy-box
	reqSum := httptest.NewRequest(http.MethodGet, metricsSummaryPath, nil)
	recSum := httptest.NewRecorder()
	srv.getMetricsSummary(recSum, reqSum)
	if recSum.Code != 200 {
		t.Fatalf("summary status=%d body=%s", recSum.Code, recSum.Body.String())
	}
	var sum metricsSummaryResp
	if err := json.Unmarshal(recSum.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if len(sum.Machines) != 3 {
		t.Fatalf("expected 3 machines in summary, got %d", len(sum.Machines))
	}
	var foundOffline bool
	for _, m := range sum.Machines {
		if m.ID == nodeDev.ID {
			foundOffline = true
			if m.Online || !m.Stale || m.BlackboxCount != 1 || m.Latest == nil || len(m.Spark) == 0 {
				t.Fatalf("offline summary item unexpected: %+v", m)
			}
		}
	}
	if !foundOffline {
		t.Fatalf("offline worker-a missing from summary")
	}

	// Test 7d and 30d ranges return 200; invalid range & unknown machine fail cleanly
	for _, rng := range []string{"1h", "6h", "24h", "7d", "30d"} {
		recRange := httptest.NewRecorder()
		srv.getMetricsHistory(recRange, httptest.NewRequest(http.MethodGet, metricsHistoryPath+"?machine="+nodeDev.ID+"&range="+rng, nil))
		if recRange.Code != 200 {
			t.Fatalf("range %s status=%d body=%s", rng, recRange.Code, recRange.Body.String())
		}
	}
	recBad := httptest.NewRecorder()
	srv.getMetricsHistory(recBad, httptest.NewRequest(http.MethodGet, metricsHistoryPath+"?range=90d", nil))
	if recBad.Code != 400 {
		t.Fatalf("invalid range status=%d want 400", recBad.Code)
	}
	recUnknown := httptest.NewRecorder()
	srv.getMetricsHistory(recUnknown, httptest.NewRequest(http.MethodGet, metricsHistoryPath+"?machine=missing-id", nil))
	if recUnknown.Code != 404 {
		t.Fatalf("unknown machine status=%d want 404", recUnknown.Code)
	}

	// Test GET/PUT /api/metrics/retention + persistence across hydrate
	putBody := `{"raw_seconds":7200,"one_min_seconds":259200,"ten_min_seconds":1209600}`
	recPut := httptest.NewRecorder()
	srv.setMetricsRetention(recPut, httptest.NewRequest(http.MethodPut, metricsRetentionPath, bytes.NewBufferString(putBody)))
	if recPut.Code != 200 {
		t.Fatalf("PUT retention status=%d body=%s", recPut.Code, recPut.Body.String())
	}
	recInvalidRet := httptest.NewRecorder()
	srv.setMetricsRetention(recInvalidRet, httptest.NewRequest(http.MethodPut, metricsRetentionPath, bytes.NewBufferString(`{"raw_seconds":3600,"one_min_seconds":600,"ten_min_seconds":3600}`)))
	if recInvalidRet.Code != 400 {
		t.Fatalf("invalid retention status=%d want 400", recInvalidRet.Code)
	}

	// Test Hub restart hydration: a fresh metricsHub opened on the same metrics.db recovers offline worker-a AND saved retention
	mh2 := newMetricsHub(srv, mdb, nil)
	mh2.now = func() time.Time { return later }
	mh2.hydrate(ctx)
	if l2, ok := mh2.Latest(nodeDev.ID); !ok || l2.Fresh || l2.System.Cores != 32 {
		t.Fatalf("hydrated Latest(worker-a) = %+v ok=%v", l2, ok)
	}
	if r2 := mh2.Retention(); r2.RawSeconds != 7200 || r2.OneMinSeconds != 259200 || r2.TenMinSeconds != 1209600 {
		t.Fatalf("hydrated Retention = %+v", r2)
	}

	// Concurrent -race stress: collect + maintain + history + summary + Latest
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			mh.collectOnce(ctx, later)
			_ = mh.maintainOnce(ctx, later)
			_, _ = mh.Latest(oldDev.ID)
			r1 := httptest.NewRecorder()
			srv.getMetricsHistory(r1, httptest.NewRequest(http.MethodGet, metricsHistoryPath+"?machine="+oldDev.ID+"&range=1h", nil))
			r2 := httptest.NewRecorder()
			srv.getMetricsSummary(r2, httptest.NewRequest(http.MethodGet, metricsSummaryPath, nil))
		}()
	}
	wg.Wait()

	// Verify deleteDevice cleans up metrics.db rows for removed machine
	delReq := httptest.NewRequest(http.MethodPost, "/api/devices/"+nodeDev.ID+"/delete", nil)
	delReq.SetPathValue("id", nodeDev.ID)
	delRec := httptest.NewRecorder()
	srv.deleteDevice(delRec, delReq)
	if delRec.Code != 200 {
		t.Fatalf("deleteDevice status=%d body=%s", delRec.Code, delRec.Body.String())
	}
	if lastAt, err := mdb.LastSampleAt(ctx, nodeDev.ID); err != nil || lastAt != 0 {
		t.Fatalf("expected metrics wiped on deleteDevice, got lastAt=%d err=%v", lastAt, err)
	}
	if _, ok := mh.Latest(nodeDev.ID); ok {
		t.Fatalf("expected in-memory Latest cleared on deleteDevice")
	}
}

func TestMetricsRetentionEnvAndParsing(t *testing.T) {
	t.Setenv("COLLIE_METRICS_RETENTION_RAW", "2h")
	t.Setenv("COLLIE_METRICS_RETENTION_1M", "3d")
	t.Setenv("COLLIE_METRICS_RETENTION_10M", "14d")
	got := applyRetentionEnv(defaultMetricsRetention())
	if got.RawSeconds != 7200 || got.OneMinSeconds != 3*86400 || got.TenMinSeconds != 14*86400 {
		t.Fatalf("applyRetentionEnv = %+v", got)
	}
	// Invalid env (one_min < raw) falls back cleanly to base
	t.Setenv("COLLIE_METRICS_RETENTION_RAW", "48h")
	t.Setenv("COLLIE_METRICS_RETENTION_1M", "1d")
	fallback := applyRetentionEnv(defaultMetricsRetention())
	if fallback != defaultMetricsRetention() {
		t.Fatalf("invalid env should fall back to default, got %+v", fallback)
	}
}

func rewriteClient(ts *httptest.Server) *http.Client {
	return &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			clone := req.Clone(req.Context())
			u := *clone.URL
			u.Scheme = "http"
			u.Host = ts.Listener.Addr().String()
			clone.URL = &u
			clone.Host = u.Host
			return http.DefaultTransport.RoundTrip(clone)
		}),
	}
}
