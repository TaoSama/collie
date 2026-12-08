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

	// Write CPU 100 and 0, Mem 100 GiB and 0 in minute M (second half of minute so M+1 at +60s is continuous, no gap).
	if err := mdb.WriteBatch(ctx, []metricsMachineBatch{{
		MachineID: "node-a",
		System:    &sysInfo{OS: "Linux", Cores: 8},
		UpdatedAt: base.Unix() + 40,
		Samples: []sysSample{
			{T: base.Unix() + 30, CPU: ptr(100), Load: ptr(8), MemUsed: 100 << 30, MemTotal: 128 << 30},
			{T: base.Unix() + 40, CPU: ptr(0), Load: ptr(0), MemUsed: 0, MemTotal: 128 << 30},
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
		UpdatedAt: base.Unix() + 50,
		Samples:   []sysSample{{T: base.Unix() + 50, CPU: ptr(0), Load: ptr(0), MemUsed: 0, MemTotal: 128 << 30}},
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

func TestMetricsDBShortGapPreservesSidesAndWindowRightBound(t *testing.T) {
	ctx := context.Background()
	ptr := func(v float64) *float64 { return &v }

	t.Run("90s gap inside single 10m bucket preserves both sides without 50pct smoothing", func(t *testing.T) {
		mdb, err := openMetricsDB(filepath.Join(t.TempDir(), "metrics.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer mdb.Close()

		const (
			t0 = int64(1_728_000_000)
			t1 = int64(1_728_000_010)
			t2 = int64(1_728_000_100)
			t3 = int64(1_728_000_110)
		)
		if err := mdb.WriteBatch(ctx, []metricsMachineBatch{{
			MachineID: "short-gap",
			System:    &sysInfo{OS: "Linux", Cores: 8},
			UpdatedAt: t3,
			Samples: []sysSample{
				{T: t0, CPU: ptr(10), Load: ptr(1), MemUsed: 16 << 30, MemTotal: 64 << 30},
				{T: t1, CPU: ptr(10), Load: ptr(1), MemUsed: 16 << 30, MemTotal: 64 << 30},
				{T: t2, CPU: ptr(90), Load: ptr(9), MemUsed: 48 << 30, MemTotal: 64 << 30},
				{T: t3, CPU: ptr(90), Load: ptr(9), MemUsed: 48 << 30, MemTotal: 64 << 30},
			},
		}}); err != nil {
			t.Fatal(err)
		}
		// Compact all the way into 10m tier using default retention (10 days later).
		if err := mdb.Maintain(ctx, time.Unix(t3, 0).Add(10*24*time.Hour), defaultMetricsRetention()); err != nil {
			t.Fatal(err)
		}

		gaps, err := mdb.QueryGaps(ctx, "short-gap", t0-600, t3+600, t3, true)
		if err != nil {
			t.Fatal(err)
		}
		if len(gaps) != 1 || gaps[0].From != t1 || gaps[0].To != t2 {
			t.Fatalf("expected exact 90s gap [%d,%d], got %+v", t1, t2, gaps)
		}

		for _, step := range []int64{60, 240, 1800, 7200} {
			pts, err := mdb.QuerySeries(ctx, "short-gap", t0-600, t3+600, step)
			if err != nil {
				t.Fatal(err)
			}
			var before, after []metricsPoint
			hasGap := false
			for _, p := range pts {
				if p.Gap {
					hasGap = true
					continue
				}
				if p.T > t1 && p.T < t2 {
					t.Fatalf("step=%d: valid point t=%d fell inside 90s gap (%d,%d)", step, p.T, t1, t2)
				}
				if p.T <= t1 {
					before = append(before, p)
				} else {
					after = append(after, p)
				}
			}
			if !hasGap || len(before) != 1 || len(after) != 1 {
				t.Fatalf("step=%d: want 1 before + gap + 1 after, got before=%d gap=%v after=%d pts=%+v", step, len(before), hasGap, len(after), pts)
			}
			if before[0].CPU == nil || math.Abs(*before[0].CPU-10.0) > 0.01 || before[0].CPUMax == nil || math.Abs(*before[0].CPUMax-10.0) > 0.01 {
				t.Fatalf("step=%d: pre-gap must stay 10%% (not 50%%), got cpu=%v max=%v", step, before[0].CPU, before[0].CPUMax)
			}
			if after[0].CPU == nil || math.Abs(*after[0].CPU-90.0) > 0.01 || after[0].CPUMax == nil || math.Abs(*after[0].CPUMax-90.0) > 0.01 {
				t.Fatalf("step=%d: post-gap must stay 90%%, got cpu=%v max=%v", step, after[0].CPU, after[0].CPUMax)
			}
		}
	})

	t.Run("40s gap inside single 1m bucket survives 1m and 10m compaction", func(t *testing.T) {
		mdb, err := openMetricsDB(filepath.Join(t.TempDir(), "metrics.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer mdb.Close()

		const (
			t0 = int64(1_728_000_000)
			t1 = int64(1_728_000_010)
			t2 = int64(1_728_000_050) // 40s gap inside the same 1m bucket [t0, t0+60)
		)
		if err := mdb.WriteBatch(ctx, []metricsMachineBatch{{
			MachineID: "gap-1m",
			System:    &sysInfo{OS: "Linux", Cores: 4},
			UpdatedAt: t2,
			Samples: []sysSample{
				{T: t0, CPU: ptr(15), MemUsed: 4 << 30, MemTotal: 16 << 30},
				{T: t1, CPU: ptr(15), MemUsed: 4 << 30, MemTotal: 16 << 30},
				{T: t2, CPU: ptr(85), MemUsed: 12 << 30, MemTotal: 16 << 30},
			},
		}}); err != nil {
			t.Fatal(err)
		}
		// Compact first to 1m, then to 10m.
		if err := mdb.Maintain(ctx, time.Unix(t2, 0).Add(2*time.Hour), defaultMetricsRetention()); err != nil {
			t.Fatal(err)
		}
		if err := mdb.Maintain(ctx, time.Unix(t2, 0).Add(10*24*time.Hour), defaultMetricsRetention()); err != nil {
			t.Fatal(err)
		}
		pts, err := mdb.QuerySeries(ctx, "gap-1m", t0-600, t2+600, 7200)
		if err != nil {
			t.Fatal(err)
		}
		var valid []metricsPoint
		for _, p := range pts {
			if !p.Gap {
				valid = append(valid, p)
			}
		}
		if len(valid) != 2 || math.Abs(*valid[0].CPU-15.0) > 0.01 || math.Abs(*valid[1].CPU-85.0) > 0.01 {
			t.Fatalf("expected [15%%, 85%%] split across 40s 1m-bucket gap, got %+v", pts)
		}
	})

	t.Run("query right bound inside 40m gap never leaks future recovery sample", func(t *testing.T) {
		mdb, err := openMetricsDB(filepath.Join(t.TempDir(), "metrics.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer mdb.Close()

		const (
			pre0    = int64(1_727_997_800)
			pre1    = int64(1_727_997_810)
			midTo   = int64(1_728_000_150) // 60s before recovery, inside 40m gap; 10m bucket of rec0 starts at 1728000000
			rec0    = int64(1_728_000_210)
			rec1    = int64(1_728_000_220)
		)
		if err := mdb.WriteBatch(ctx, []metricsMachineBatch{{
			MachineID: "right-bound",
			System:    &sysInfo{OS: "Linux", Cores: 8},
			UpdatedAt: rec1,
			Samples: []sysSample{
				{T: pre0, CPU: ptr(10), Load: ptr(1), MemUsed: 8 << 30, MemTotal: 64 << 30},
				{T: pre1, CPU: ptr(10), Load: ptr(1), MemUsed: 8 << 30, MemTotal: 64 << 30},
				{T: rec0, CPU: ptr(90), Load: ptr(9), MemUsed: 56 << 30, MemTotal: 64 << 30},
				{T: rec1, CPU: ptr(90), Load: ptr(9), MemUsed: 56 << 30, MemTotal: 64 << 30},
			},
		}}); err != nil {
			t.Fatal(err)
		}
		if err := mdb.Maintain(ctx, time.Unix(rec1, 0).Add(10*24*time.Hour), defaultMetricsRetention()); err != nil {
			t.Fatal(err)
		}

		for _, step := range []int64{1800, 7200} {
			pts, err := mdb.QuerySeries(ctx, "right-bound", pre0-3600, midTo, step)
			if err != nil {
				t.Fatal(err)
			}
			var valid []metricsPoint
			hasGap := false
			for _, p := range pts {
				if p.Gap {
					hasGap = true
					continue
				}
				valid = append(valid, p)
				if p.T > pre1 {
					t.Fatalf("step=%d: leaked future sample t=%d into right bound %d: %+v", step, p.T, midTo, p)
				}
				if p.CPU != nil && *p.CPU > 20 {
					t.Fatalf("step=%d: leaked recovery CPU=%v into right bound %d", step, *p.CPU, midTo)
				}
			}
			if len(valid) != 1 || !hasGap {
				t.Fatalf("step=%d: expected only pre-gap point + trailing gap before recovery, got %+v", step, pts)
			}

			// Extending `to` past recovery MUST return the recovery point intact.
			ptsAfter, err := mdb.QuerySeries(ctx, "right-bound", pre0-3600, rec1+600, step)
			if err != nil {
				t.Fatal(err)
			}
			var validAfter []metricsPoint
			for _, p := range ptsAfter {
				if !p.Gap {
					validAfter = append(validAfter, p)
				}
			}
			if len(validAfter) != 2 || math.Abs(*validAfter[1].CPU-90.0) > 0.01 || validAfter[1].T < rec0 {
				t.Fatalf("step=%d: expected intact recovery point >= %d with CPU 90%%, got %+v", step, rec0, ptsAfter)
			}
		}
	})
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
