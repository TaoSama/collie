package collie

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	metricsHistoryPath   = "/api/metrics/history"
	metricsSummaryPath   = "/api/metrics/summary"
	metricsRetentionPath = "/api/metrics/retention"
	metricsDBFilename    = "metrics.db"
	metricsFetchTimeout  = 4 * time.Second
	metricsFetchParallel = 8
	metricsFreshWindow   = 30 * time.Second
	metricsMaintainEvery = time.Minute
	metricsCollectOffset = time.Second // wait 1s past whole 10s ticks so nodes finish sampling first
	metricsMaxBodyBytes  = 4 << 20
)

// metricsWatermarks holds read-only curve reference levels aligned with the
// node resource guard's thresholds. Alerting and spawn circuit-breaking are
// owned by the resource guard; metricsHub never sends notifications.
type metricsWatermarks struct {
	MemWarnPct  float64 `json:"mem_warn_pct"`
	MemCritPct  float64 `json:"mem_crit_pct"`
	LoadWarnPer float64 `json:"load_warn_per_core"`
	LoadCritPer float64 `json:"load_crit_per_core"`
}

func defaultMetricsWatermarks() metricsWatermarks {
	return metricsWatermarks{
		MemWarnPct:  blackboxMemPct,
		MemCritPct:  blackboxCritPct,
		LoadWarnPer: 1.5,
		LoadCritPer: 3.0,
	}
}

type metricsLatest struct {
	Sample metricsPoint
	System sysInfo
	LastAt time.Time
	Fresh  bool
}

type metricsHub struct {
	srv *Server
	db  *metricsDB
	now func() time.Time // injectable in tests

	cancel context.CancelFunc
	done   chan struct{}

	writeMu sync.Mutex // serializes DB writes with DeleteMachine

	mu        sync.RWMutex
	retention metricsRetention
	systems   map[string]metricsStoredSystem
	latest    map[string]metricsPoint
	lastT     map[string]int64
	tokens    map[string]tokenReport
	lastMain  time.Time
}

func startMetricsHub(parent context.Context, srv *Server, dataDir string) (*metricsHub, error) {
	db, err := openMetricsDB(filepath.Join(dataDir, metricsDBFilename))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	h := newMetricsHub(srv, db, cancel)
	h.hydrate(ctx)
	go h.run(ctx)
	return h, nil
}

func newMetricsHub(srv *Server, db *metricsDB, cancel context.CancelFunc) *metricsHub {
	return &metricsHub{
		srv:       srv,
		db:        db,
		now:       time.Now,
		cancel:    cancel,
		done:      make(chan struct{}),
		retention: defaultMetricsRetention(),
		systems:   map[string]metricsStoredSystem{},
		latest:    map[string]metricsPoint{},
		lastT:     map[string]int64{},
		tokens:    map[string]tokenReport{},
	}
}

func (h *metricsHub) Close() error {
	if h == nil {
		return nil
	}
	if h.cancel != nil {
		h.cancel()
		<-h.done
	}
	return h.db.Close()
}

func (h *metricsHub) Retention() metricsRetention {
	if h == nil {
		return defaultMetricsRetention()
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.retention
}

func (h *metricsHub) SetRetention(ctx context.Context, ret metricsRetention) error {
	if err := ret.validate(); err != nil {
		return err
	}
	h.writeMu.Lock()
	err := h.db.SaveRetention(ctx, ret)
	h.writeMu.Unlock()
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.retention = ret
	h.mu.Unlock()
	return nil
}

func applyRetentionEnv(base metricsRetention) metricsRetention {
	ret := base
	for _, item := range []struct {
		env string
		dst *int64
	}{
		{"COLLIE_METRICS_RETENTION_RAW", &ret.RawSeconds},
		{"COLLIE_METRICS_RETENTION_1M", &ret.OneMinSeconds},
		{"COLLIE_METRICS_RETENTION_10M", &ret.TenMinSeconds},
	} {
		if raw := os.Getenv(item.env); raw != "" {
			if sec, err := parseMetricsDuration(raw); err == nil {
				*item.dst = sec
			} else {
				log.Printf("metrics: ignoring %s=%q: %v", item.env, raw, err)
			}
		}
	}
	if err := ret.validate(); err != nil {
		log.Printf("metrics: invalid env retention (%v), keeping %+v", err, base)
		return base
	}
	return ret
}

func (h *metricsHub) hydrate(ctx context.Context) {
	ret := defaultMetricsRetention()
	if saved, ok, err := h.db.LoadRetention(ctx); err != nil {
		log.Printf("metrics: load retention: %v", err)
	} else if ok {
		ret = saved
	}
	ret = applyRetentionEnv(ret)

	systems, err := h.db.LoadSystems(ctx)
	if err != nil {
		log.Printf("metrics: load systems: %v", err)
	}
	latest, err := h.db.LoadLatestSamples(ctx)
	if err != nil {
		log.Printf("metrics: load latest: %v", err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.retention = ret
	for id, st := range systems {
		h.systems[id] = st
		if st.LastSampleAt > h.lastT[id] {
			h.lastT[id] = st.LastSampleAt
		}
	}
	for id, pt := range latest {
		h.latest[id] = pt
		if pt.T > h.lastT[id] {
			h.lastT[id] = pt.T
		}
	}
}

func (h *metricsHub) run(ctx context.Context) {
	defer close(h.done)
	// Initial quick pull after startup so hub populates promptly.
	select {
	case <-ctx.Done():
		return
	case <-time.After(time.Second):
	}
	h.collectOnce(ctx, h.now())
	for {
		now := h.now()
		next := now.Truncate(sysEvery).Add(sysEvery + metricsCollectOffset)
		if !next.After(now) {
			next = next.Add(sysEvery)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(next.Sub(now)):
		}
		tickNow := h.now()
		h.collectOnce(ctx, tickNow)
		if h.lastMain.IsZero() || tickNow.Sub(h.lastMain) >= metricsMaintainEvery {
			h.lastMain = tickNow
			if err := h.maintainOnce(ctx, tickNow); err != nil && ctx.Err() == nil {
				log.Printf("metrics: maintain: %v", err)
			}
		}
	}
}

func (h *metricsHub) maintainOnce(ctx context.Context, now time.Time) error {
	ret := h.Retention()
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	return h.db.Maintain(ctx, now, ret)
}

func (h *metricsHub) collectOnce(ctx context.Context, now time.Time) {
	if h.srv == nil || h.srv.herdr == nil {
		return
	}
	machines := h.srv.herdr.Machines()
	type fetched struct {
		id  string
		rep sysReport
		ok  bool
	}
	results := make([]fetched, len(machines))
	sem := make(chan struct{}, metricsFetchParallel)
	var wg sync.WaitGroup
	for i, m := range machines {
		if !m.Local && !m.Online {
			continue
		}
		wg.Add(1)
		go func(idx int, machine Machine) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			since := h.lastTimestamp(machine.ID)
			rep, ok := h.fetchReport(ctx, machine, since)
			if ok {
				results[idx] = fetched{id: machine.ID, rep: rep, ok: true}
			}
		}(i, m)
	}
	wg.Wait()
	if ctx.Err() != nil {
		return
	}

	nowUnix := now.Unix()
	var batches []metricsMachineBatch
	for _, r := range results {
		if !r.ok {
			continue
		}
		// Guard against races with device deletion for remote machines.
		if r.id != "" && !h.isPairedMachine(r.id) {
			continue
		}
		prevT := h.lastTimestamp(r.id)
		var freshSamples []sysSample
		for _, s := range r.rep.Samples {
			if s.T <= prevT || s.T <= 0 {
				continue
			}
			// Ignore wildly skewed future timestamps (>60s ahead of hub clock).
			if s.T > nowUnix+60 {
				continue
			}
			freshSamples = append(freshSamples, s)
		}
		sysCopy := r.rep.System
		b := metricsMachineBatch{
			MachineID: r.id,
			System:    &sysCopy,
			Disks:     r.rep.Disks,
			Versions:  r.rep.Versions,
			UpdatedAt: nowUnix,
			Samples:   freshSamples,
		}
		batches = append(batches, b)
	}
	if len(batches) == 0 {
		return
	}

	h.writeMu.Lock()
	// Re-check paired status under writeMu so a concurrent DeleteMachine cannot be resurrected.
	filtered := batches[:0]
	for _, b := range batches {
		if b.MachineID == "" || h.isPairedMachine(b.MachineID) {
			filtered = append(filtered, b)
		}
	}
	err := h.db.WriteBatch(ctx, filtered)
	h.writeMu.Unlock()
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("metrics: write batch: %v", err)
		}
		return
	}

	// Update in-memory cache after successful commit.
	tokensByID := map[string]tokenReport{}
	for _, r := range results {
		if r.ok {
			tokensByID[r.id] = r.rep.Tokens
		}
	}
	h.mu.Lock()
	for _, b := range filtered {
		maxT := h.lastT[b.MachineID]
		for _, s := range b.Samples {
			if s.T > maxT {
				maxT = s.T
				h.latest[b.MachineID] = metricsPoint{
					T:         s.T,
					CPU:       s.CPU,
					Load:      s.Load,
					MemUsed:   s.MemUsed,
					MemTotal:  s.MemTotal,
					RX:        s.RX,
					TX:        s.TX,
					DiskUsed:  s.DiskUsed,
					DiskTotal: s.DiskTotal,
				}
			}
		}
		h.lastT[b.MachineID] = maxT
		if b.System != nil {
			h.systems[b.MachineID] = metricsStoredSystem{
				System:       *b.System,
				Disks:        b.Disks,
				Versions:     b.Versions,
				UpdatedAt:    b.UpdatedAt,
				LastSampleAt: maxT,
			}
		}
		if tk, ok := tokensByID[b.MachineID]; ok {
			h.tokens[b.MachineID] = tk
		}
	}
	h.mu.Unlock()
}

func (h *metricsHub) isPairedMachine(id string) bool {
	if id == "" || h.srv == nil || h.srv.auths == nil {
		return true
	}
	for _, d := range h.srv.auths.list() {
		if d.ID == id && d.Kind == "machine" {
			return true
		}
	}
	return false
}

func (h *metricsHub) lastTimestamp(id string) int64 {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.lastT[id]
}

func (h *metricsHub) fetchReport(ctx context.Context, m Machine, since int64) (sysReport, bool) {
	if m.Local {
		if h.srv.sysmon == nil {
			return sysReport{}, false
		}
		return h.srv.sysmon.report(since), true
	}
	client, err := h.srv.herdr.Client(m.ID)
	if err != nil {
		return sysReport{}, false
	}
	reqCtx, cancel := context.WithTimeout(ctx, metricsFetchTimeout)
	defer cancel()
	url := fmt.Sprintf("http://node/api/sysmon?since=%d", since)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return sysReport{}, false
	}
	resp, err := client.Do(req)
	if err != nil {
		return sysReport{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return sysReport{}, false
	}
	var rep sysReport
	if err := json.NewDecoder(io.LimitReader(resp.Body, metricsMaxBodyBytes)).Decode(&rep); err != nil {
		return sysReport{}, false
	}
	return rep, true
}

func (h *metricsHub) DeleteMachine(ctx context.Context, id string) {
	if h == nil || id == "" {
		return
	}
	h.writeMu.Lock()
	if err := h.db.DeleteMachine(ctx, id); err != nil {
		log.Printf("metrics: delete machine %s: %v", id, err)
	}
	h.writeMu.Unlock()

	h.mu.Lock()
	delete(h.systems, id)
	delete(h.latest, id)
	delete(h.lastT, id)
	delete(h.tokens, id)
	h.mu.Unlock()
}

// Latest returns the most recently persisted sample for machineID and whether
// it is fresh (<= 30s old). Intended for callers like Router or resource guard
// so they never need to re-poll nodes.
func (h *metricsHub) Latest(machineID string) (metricsLatest, bool) {
	if h == nil {
		return metricsLatest{}, false
	}
	h.mu.RLock()
	pt, ok := h.latest[machineID]
	st := h.systems[machineID]
	lastT := h.lastT[machineID]
	h.mu.RUnlock()
	if !ok || lastT == 0 {
		return metricsLatest{}, false
	}
	lastAt := time.Unix(lastT, 0)
	return metricsLatest{
		Sample: pt,
		System: st.System,
		LastAt: lastAt,
		Fresh:  h.now().Sub(lastAt) <= metricsFreshWindow,
	}, true
}

// ---------------------------------------------------------------- HTTP APIs

type metricsHistoryResp struct {
	Machine      string            `json:"machine"`
	Online       bool              `json:"online"`
	Range        string            `json:"range"`
	Step         int64             `json:"step"`
	From         int64             `json:"from"`
	To           int64             `json:"to"`
	LastSampleAt int64             `json:"last_sample_at,omitempty"`
	System       sysInfo           `json:"system"`
	Disks        []sysDisk         `json:"disks"`
	Versions     map[string]string `json:"versions"`
	Points         []metricsPoint    `json:"points"`
	Blackbox       []metricsBlackbox `json:"blackbox"`
	LatestBlackbox *metricsBlackbox  `json:"latest_blackbox,omitempty"`
	Watermarks     metricsWatermarks `json:"watermarks"`
	Retention      metricsRetention  `json:"retention"`
}

func (s *Server) getMetricsHistory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.metrics == nil {
		writeJSON(w, 503, map[string]any{"error": "监控持久化未启用"})
		return
	}
	device, ok := s.machineReportDevice(r)
	if !ok {
		machineReportError(w, 404, "找不到这台电脑", "unknown_machine")
		return
	}
	rng := r.URL.Query().Get("range")
	if rng == "" {
		rng = "1h"
	}
	span, step, err := metricsRangeSpec(rng)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	id := device.ID
	now := s.metrics.now()
	to := now.Unix()
	from := now.Add(-span).Unix()

	pts, err := s.metrics.db.QuerySeries(r.Context(), id, from, to, step)
	if err != nil {
		log.Printf("metrics: query history %q: %v", id, err)
		writeJSON(w, 500, map[string]any{"error": "读取监控历史失败"})
		return
	}
	bb, err := s.metrics.db.QueryBlackbox(r.Context(), id, from, to, 20)
	if err != nil {
		log.Printf("metrics: query blackbox %q: %v", id, err)
		bb = []metricsBlackbox{}
	}
	var latestBB *metricsBlackbox
	if len(bb) == 0 {
		if recent, err := s.metrics.db.QueryBlackbox(r.Context(), id, 0, to, 1); err == nil && len(recent) > 0 {
			snap := recent[len(recent)-1]
			latestBB = &snap
		}
	}
	lastAt, _ := s.metrics.db.LastSampleAt(r.Context(), id)

	s.metrics.mu.RLock()
	st := s.metrics.systems[id]
	ret := s.metrics.retention
	s.metrics.mu.RUnlock()

	online := id == ""
	if id != "" && s.herdr != nil {
		if m, err := s.herdr.machine(id); err == nil && m.Online {
			online = true
		}
	}
	disks := st.Disks
	if disks == nil {
		disks = []sysDisk{}
	}
	vers := st.Versions
	if vers == nil {
		vers = map[string]string{}
	}
	writeJSON(w, 200, metricsHistoryResp{
		Machine:      id,
		Online:       online,
		Range:        rng,
		Step:         step,
		From:         from,
		To:           to,
		LastSampleAt: lastAt,
		System:       st.System,
		Disks:        disks,
		Versions:     vers,
		Points:         pts,
		Blackbox:       bb,
		LatestBlackbox: latestBB,
		Watermarks:     defaultMetricsWatermarks(),
		Retention:      ret,
	})
}

type metricsSummaryMachine struct {
	ID            string            `json:"id"`
	Online        bool              `json:"online"`
	Stale         bool              `json:"stale"`
	LastSampleAt  int64             `json:"last_sample_at,omitempty"`
	System        sysInfo           `json:"system"`
	Latest        *metricsPoint     `json:"latest,omitempty"`
	Disks         []sysDisk         `json:"disks"`
	Versions      map[string]string `json:"versions"`
	Tokens        *tokenReport      `json:"tokens,omitempty"`
	Spark         []metricsPoint    `json:"spark"`
	BlackboxCount int               `json:"blackbox_count_24h"`
}

type metricsSummaryResp struct {
	At         int64                   `json:"at"`
	Watermarks metricsWatermarks       `json:"watermarks"`
	Retention  metricsRetention        `json:"retention"`
	Machines   []metricsSummaryMachine `json:"machines"`
}

func (s *Server) getMetricsSummary(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.metrics == nil {
		writeJSON(w, 503, map[string]any{"error": "监控持久化未启用"})
		return
	}
	now := s.metrics.now()
	to := now.Unix()
	from1h := now.Add(-time.Hour).Unix()
	from24h := now.Add(-24 * time.Hour).Unix()

	onlineMap := map[string]bool{"": true}
	if s.herdr != nil {
		for _, m := range s.herdr.Machines() {
			onlineMap[m.ID] = m.Local || m.Online
		}
	}
	ids := []string{""}
	if s.auths != nil {
		for _, d := range s.auths.list() {
			if d.Kind == "machine" {
				ids = append(ids, d.ID)
			}
		}
	}

	bbCounts, _ := s.metrics.db.BlackboxCounts(r.Context(), from24h)
	out := make([]metricsSummaryMachine, 0, len(ids))
	for _, id := range ids {
		s.metrics.mu.RLock()
		st := s.metrics.systems[id]
		pt, hasPt := s.metrics.latest[id]
		lastT := s.metrics.lastT[id]
		tk, hasTk := s.metrics.tokens[id]
		s.metrics.mu.RUnlock()

		sparkFrom, sparkTo := from1h, to
		if !onlineMap[id] && lastT > 0 && lastT < from1h {
			sparkFrom, sparkTo = lastT-3600, lastT
		}
		spark, err := s.metrics.db.QuerySeries(r.Context(), id, sparkFrom, sparkTo, metricsOneMinStep)
		if err != nil {
			spark = []metricsPoint{}
		}
		disks := st.Disks
		if disks == nil {
			disks = []sysDisk{}
		}
		vers := st.Versions
		if vers == nil {
			vers = map[string]string{}
		}
		item := metricsSummaryMachine{
			ID:            id,
			Online:        onlineMap[id],
			Stale:         true,
			System:        st.System,
			Disks:         disks,
			Versions:      vers,
			Spark:         spark,
			BlackboxCount: bbCounts[id],
		}
		if hasPt && lastT > 0 {
			cp := pt
			item.Latest = &cp
			item.LastSampleAt = lastT
			item.Stale = now.Sub(time.Unix(lastT, 0)) > metricsFreshWindow
		}
		if hasTk && onlineMap[id] {
			tkCopy := tk
			item.Tokens = &tkCopy
		}
		out = append(out, item)
	}
	writeJSON(w, 200, metricsSummaryResp{
		At:         to,
		Watermarks: defaultMetricsWatermarks(),
		Retention:  s.metrics.Retention(),
		Machines:   out,
	})
}

func (s *Server) getMetricsRetention(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.metrics == nil {
		writeJSON(w, 503, map[string]any{"error": "监控持久化未启用"})
		return
	}
	writeJSON(w, 200, s.metrics.Retention())
}

func (s *Server) setMetricsRetention(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.metrics == nil {
		writeJSON(w, 503, map[string]any{"error": "监控持久化未启用"})
		return
	}
	var ret metricsRetention
	if !decode(w, r, &ret) {
		return
	}
	if err := s.metrics.SetRetention(r.Context(), ret); err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, s.metrics.Retention())
}
