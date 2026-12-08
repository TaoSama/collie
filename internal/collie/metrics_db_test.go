package collie

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"
)

type fakeBlackboxProbe struct {
	memUsed  uint64
	memTotal uint64
	cpu      float64
	load     float64
	procs    []sysProc
	topCalls int
}

func (f *fakeBlackboxProbe) info() sysInfo {
	return sysInfo{OS: "Linux test", Cores: 16}
}

func (f *fakeBlackboxProbe) sample(dst *sysSample) []sysDisk {
	c := f.cpu
	l := f.load
	rx, tx := 100.0, 200.0
	dst.CPU = &c
	dst.Load = &l
	dst.MemUsed = f.memUsed
	dst.MemTotal = f.memTotal
	dst.RX = &rx
	dst.TX = &tx
	dst.DiskUsed = 50 << 30
	dst.DiskTotal = 100 << 30
	return []sysDisk{{Mount: "/", Used: 50 << 30, Total: 100 << 30}}
}

func (f *fakeBlackboxProbe) topMem(limit int) []sysProc {
	f.topCalls++
	if limit > len(f.procs) {
		limit = len(f.procs)
	}
	out := make([]sysProc, limit)
	copy(out, f.procs[:limit])
	return out
}

func TestSysmonBlackboxThresholdAndThrottle(t *testing.T) {
	p := &fakeBlackboxProbe{
		memUsed:  50 << 30,
		memTotal: 100 << 30,
		cpu:      20,
		load:     2,
		procs:    []sysProc{{PID: 101, Name: "go", RSS: 12 << 30}, {PID: 102, Name: "chromium", RSS: 8 << 30}},
	}
	m := &sysMonitor{probe: p}
	base := time.Unix(1_700_000_000, 0)

	m.tick(base)
	if p.topCalls != 0 || len(m.ring[0].TopMem) != 0 {
		t.Fatalf("expected no blackbox capture below 85%%, calls=%d top=%v", p.topCalls, m.ring[0].TopMem)
	}

	p.memUsed = 86 << 30
	m.tick(base.Add(10 * time.Second))
	if p.topCalls != 1 || len(m.ring[1].TopMem) != 2 || m.ring[1].TopMem[0].PID != 101 {
		t.Fatalf("expected blackbox capture at 86%%, calls=%d top=%v", p.topCalls, m.ring[1].TopMem)
	}

	p.memUsed = 87 << 30
	m.tick(base.Add(20 * time.Second))
	if p.topCalls != 1 || len(m.ring[2].TopMem) != 0 {
		t.Fatalf("expected warn throttle within 60s, calls=%d top=%v", p.topCalls, m.ring[2].TopMem)
	}

	p.memUsed = 93 << 30
	m.tick(base.Add(30 * time.Second))
	if p.topCalls != 2 || len(m.ring[3].TopMem) != 2 {
		t.Fatalf("expected immediate capture on >=92%% crit, calls=%d top=%v", p.topCalls, m.ring[3].TopMem)
	}

	p.memUsed = 94 << 30
	m.tick(base.Add(40 * time.Second))
	if p.topCalls != 2 || len(m.ring[4].TopMem) != 0 {
		t.Fatalf("expected crit throttle within 60s, calls=%d top=%v", p.topCalls, m.ring[4].TopMem)
	}
	m.tick(base.Add(100 * time.Second))
	if p.topCalls != 3 || len(m.ring[5].TopMem) != 2 {
		t.Fatalf("expected capture after 60s, calls=%d top=%v", p.topCalls, m.ring[5].TopMem)
	}
}

func TestMetricsDBLateSampleMergeAndTruePeaks(t *testing.T) {
	ctx := context.Background()
	mdb, err := openMetricsDB(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer mdb.Close()

	base := time.Unix(1_700_050_000, 0).Truncate(10 * time.Minute)
	ptr := func(v float64) *float64 { return &v }
	ret := metricsRetention{RawSeconds: 60, OneMinSeconds: 600, TenMinSeconds: 3600}

	// Write CPU 100 and 0, Mem 100 GiB and 0 in minute M.
	if err := mdb.WriteBatch(ctx, []metricsMachineBatch{{
		MachineID: "node-a",
		System:    &sysInfo{OS: "Linux", Cores: 8},
		UpdatedAt: base.Unix(),
		Samples: []sysSample{
			{T: base.Unix(), CPU: ptr(100), Load: ptr(8), MemUsed: 100 << 30, MemTotal: 128 << 30},
			{T: base.Unix() + 10, CPU: ptr(0), Load: ptr(0), MemUsed: 0, MemTotal: 128 << 30},
		},
	}}); err != nil {
		t.Fatal(err)
	}
	// Compact minute M into 1m tier.
	if err := mdb.Maintain(ctx, base.Add(3*time.Minute), ret); err != nil {
		t.Fatal(err)
	}
	pts, err := mdb.QuerySeries(ctx, "node-a", base.Unix(), base.Add(3*time.Minute).Unix(), 60)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) == 0 || pts[0].CPU == nil || pts[0].CPUMax == nil {
		t.Fatalf("expected compacted point with peak, got %+v", pts)
	}
	if math.Abs(*pts[0].CPU-50.0) > 0.01 || math.Abs(*pts[0].CPUMax-100.0) > 0.01 || pts[0].MemMax != 100<<30 {
		t.Fatalf("expected avg=50 peak=100 memMax=100GiB, got avg=%v max=%v memMax=%d", *pts[0].CPU, *pts[0].CPUMax, pts[0].MemMax)
	}

	// Late-arriving 3rd sample (0) in the SAME archived minute M must merge to 33.33, NOT overwrite with 0!
	if err := mdb.WriteBatch(ctx, []metricsMachineBatch{{
		MachineID: "node-a",
		UpdatedAt: base.Unix() + 20,
		Samples:   []sysSample{{T: base.Unix() + 20, CPU: ptr(0), Load: ptr(0), MemUsed: 0, MemTotal: 128 << 30}},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := mdb.Maintain(ctx, base.Add(3*time.Minute), ret); err != nil {
		t.Fatal(err)
	}
	pts, err = mdb.QuerySeries(ctx, "node-a", base.Unix(), base.Add(3*time.Minute).Unix(), 60)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(*pts[0].CPU-100.0/3.0) > 0.05 || math.Abs(*pts[0].CPUMax-100.0) > 0.01 || pts[0].MemMax != 100<<30 {
		t.Fatalf("late merge wrong: avg=%v (want 33.33) max=%v (want 100) memMax=%d", *pts[0].CPU, *pts[0].CPUMax, pts[0].MemMax)
	}

	// Add 1 sample (CPU 90) in minute M+1 and compact both into 10m tier:
	// true sample-weighted average = (100 + 90) / (3 + 1) = 47.5, peak stays 100.
	if err := mdb.WriteBatch(ctx, []metricsMachineBatch{{
		MachineID: "node-a",
		UpdatedAt: base.Add(time.Minute).Unix(),
		Samples:   []sysSample{{T: base.Add(time.Minute).Unix(), CPU: ptr(90), Load: ptr(4), MemUsed: 20 << 30, MemTotal: 128 << 30}},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := mdb.Maintain(ctx, base.Add(20*time.Minute), ret); err != nil {
		t.Fatal(err)
	}
	pts10m, err := mdb.QuerySeries(ctx, "node-a", base.Unix(), base.Add(20*time.Minute).Unix(), 600)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts10m) == 0 || pts10m[0].CPU == nil || pts10m[0].CPUMax == nil {
		t.Fatalf("expected 10m point, got %+v", pts10m)
	}
	if math.Abs(*pts10m[0].CPU-47.5) > 0.05 || math.Abs(*pts10m[0].CPUMax-100.0) > 0.01 || pts10m[0].MemMax != 100<<30 {
		t.Fatalf("10m weighted merge wrong: avg=%v (want 47.5) max=%v (want 100) memMax=%d", *pts10m[0].CPU, *pts10m[0].CPUMax, pts10m[0].MemMax)
	}
}

func TestMetricsDBLongWindowPreserves40MinGap(t *testing.T) {
	ctx := context.Background()
	mdb, err := openMetricsDB(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer mdb.Close()

	// Place the 40m outage straddling a 2h (30d) and 30m (7d) bucket boundary
	// (base+1h40m .. base+2h20m straddles base+2h00m, matching [1727998800, 1728001200]).
	base := time.Unix(1_728_000_000, 0).Add(-2 * time.Hour)
	ptr := func(v float64) *float64 { return &v }
	gapStart := base.Add(1*time.Hour + 40*time.Minute) // 1727998800
	gapEnd := gapStart.Add(40 * time.Minute)           // 1728001200
	end := base.Add(6 * time.Hour)

	var samples []sysSample
	for ts := base.Unix(); ts <= end.Unix(); ts += 10 {
		if ts > gapStart.Unix() && ts < gapEnd.Unix() {
			continue
		}
		samples = append(samples, sysSample{
			T: ts, CPU: ptr(25), Load: ptr(2), MemUsed: 16 << 30, MemTotal: 64 << 30,
		})
	}
	if err := mdb.WriteBatch(ctx, []metricsMachineBatch{{
		MachineID: "gap-box",
		System:    &sysInfo{OS: "Linux", Cores: 8},
		UpdatedAt: end.Unix(),
		Samples:   samples,
	}}); err != nil {
		t.Fatal(err)
	}

	// Compact all the way through 1m and 10m tiers (e.g. 10 days later).
	later := end.Add(10 * 24 * time.Hour)
	if err := mdb.Maintain(ctx, later, defaultMetricsRetention()); err != nil {
		t.Fatal(err)
	}

	// Verify 40m gap survives in QueryGaps and QuerySeries across ALL steps including 7d (1800s) and 30d (7200s),
	// AND zero valid points ever fall strictly inside (gapStart, gapEnd).
	for _, step := range []int64{10, 60, 240, 1800, 7200} {
		gaps, err := mdb.QueryGaps(ctx, "gap-box", base.Unix(), end.Unix(), end.Unix(), true)
		if err != nil {
			t.Fatal(err)
		}
		if len(gaps) != 1 || gaps[0].From != gapStart.Unix() || gaps[0].To != gapEnd.Unix() {
			t.Fatalf("step=%d: expected exact 40m gap [%d,%d], got %+v", step, gapStart.Unix(), gapEnd.Unix(), gaps)
		}
		pts, err := mdb.QuerySeries(ctx, "gap-box", base.Unix(), end.Unix(), step)
		if err != nil {
			t.Fatal(err)
		}
		hasGap, hasBefore, hasAfter := false, false, false
		for _, p := range pts {
			if p.Gap {
				hasGap = true
				continue
			}
			if p.T > gapStart.Unix() && p.T < gapEnd.Unix() {
				t.Fatalf("step=%d: valid point t=%d fell inside 40m gap (%d,%d): %+v", step, p.T, gapStart.Unix(), gapEnd.Unix(), p)
			}
			if p.T <= gapStart.Unix() {
				hasBefore = true
			}
			if p.T >= gapEnd.Unix() {
				hasAfter = true
			}
		}
		if !hasGap || !hasBefore || !hasAfter {
			t.Fatalf("step=%d: expected before+gap+after points, got before=%v gap=%v after=%v", step, hasBefore, hasGap, hasAfter)
		}
	}

	// Offline trailing gap must still appear even when offline duration (10m) < 30d bucket step (2h).
	shortOfflineTo := end.Add(10 * time.Minute).Unix()
	offGaps, err := mdb.QueryGaps(ctx, "gap-box", base.Unix(), shortOfflineTo, end.Unix(), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(offGaps) != 2 || offGaps[1].Kind != "offline" || offGaps[1].From != end.Unix() || offGaps[1].To != shortOfflineTo {
		t.Fatalf("expected trailing offline gap even < 2h step, got %+v", offGaps)
	}
}

func TestMetricsRetentionEnvAndParsing(t *testing.T) {
	if s, err := parseMetricsDuration("7d"); err != nil || s != 7*86400 {
		t.Fatalf("parseMetricsDuration(7d) = %d, %v", s, err)
	}
	if s, err := parseMetricsDuration("90m"); err != nil || s != 5400 {
		t.Fatalf("parseMetricsDuration(90m) = %d, %v", s, err)
	}
	if _, err := parseMetricsDuration("0d"); err == nil {
		t.Fatalf("expected error for 0d")
	}

	t.Setenv("COLLIE_METRICS_RETENTION_RAW", "2h")
	t.Setenv("COLLIE_METRICS_RETENTION_1M", "14d")
	t.Setenv("COLLIE_METRICS_RETENTION_10M", "60d")
	got := applyRetentionEnv(defaultMetricsRetention())
	if got.RawSeconds != 7200 || got.OneMinSeconds != 14*86400 || got.TenMinSeconds != 60*86400 {
		t.Fatalf("applyRetentionEnv = %+v", got)
	}

	t.Setenv("COLLIE_METRICS_RETENTION_RAW", "10d")
	t.Setenv("COLLIE_METRICS_RETENTION_1M", "1d")
	base := defaultMetricsRetention()
	if gotInvalid := applyRetentionEnv(base); gotInvalid != base {
		t.Fatalf("invalid env retention should keep base, got %+v", gotInvalid)
	}
}
