package collie

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

const (
	usageTodayPath      = "/api/usage/today"
	usageSummaryPath    = "/api/usage/summary"
	usageCollectEvery   = time.Minute
	usageMaintainEvery  = time.Hour
	usageNodeTimeout    = 12 * time.Second
	usageBackfillWait   = 45 * time.Second
	usageBackfillDays   = 7
	usageMaxRespBytes   = 16 << 20
	usageBackfillPrefix = "backfilled_v1:"
)

// usageHub persists and aggregates cross-machine token usage in metrics.db.
type usageHub struct {
	s   *Server
	db  *usageDB
	now func() time.Time

	mu             sync.Mutex
	lastSeq        map[string]int64
	backfilling    map[string]bool
	lastMaintainAt time.Time
}

func startUsageHub(ctx context.Context, s *Server, dir string) (*usageHub, error) {
	db, err := openUsageDB(filepath.Join(dir, usageDBFilename))
	if err != nil {
		return nil, err
	}
	h := &usageHub{
		s:           s,
		db:          db,
		now:         time.Now,
		lastSeq:     map[string]int64{},
		backfilling: map[string]bool{},
	}
	go h.run(ctx)
	return h, nil
}

func (h *usageHub) Close() error {
	if h == nil || h.db == nil {
		return nil
	}
	return h.db.Close()
}

func (h *usageHub) run(ctx context.Context) {
	// Wait briefly for sysmon's initial scan before the first collection pass.
	select {
	case <-ctx.Done():
		return
	case <-time.After(3 * time.Second):
	}
	h.collectOnce(ctx)

	ticker := time.NewTicker(usageCollectEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.collectOnce(ctx)
		}
	}
}

func (h *usageHub) collectOnce(ctx context.Context) {
	now := h.now()
	h.syncLocal(ctx, now)
	h.maybeBackfill(ctx, "")

	if h.s != nil && h.s.herdr != nil {
		var wg sync.WaitGroup
		for _, m := range h.s.herdr.Machines() {
			if m.Local || !m.Online {
				continue
			}
			id := m.ID
			wg.Add(1)
			go func() {
				defer wg.Done()
				h.syncRemote(ctx, id, now)
				h.maybeBackfill(ctx, id)
			}()
		}
		wg.Wait()
	}

	h.mu.Lock()
	needMaintain := h.lastMaintainAt.IsZero() || now.Sub(h.lastMaintainAt) >= usageMaintainEvery
	if needMaintain {
		h.lastMaintainAt = now
	}
	h.mu.Unlock()
	if needMaintain {
		if err := h.db.Maintain(ctx, now); err != nil && ctx.Err() == nil {
			log.Printf("usage: maintain: %v", err)
		}
	}
}

func (h *usageHub) syncLocal(ctx context.Context, now time.Time) {
	if h.s == nil || h.s.sysmon == nil || h.s.sysmon.meter == nil {
		return
	}
	h.mu.Lock()
	since := h.lastSeq[""]
	h.mu.Unlock()

	resp := h.s.sysmon.meter.bucketsSince(since, now)
	if len(resp.Buckets) > 0 || len(resp.Dirs) > 0 {
		if err := h.db.UpsertLive(ctx, "", resp.Buckets, resp.Dirs, now); err != nil {
			log.Printf("usage: upsert local: %v", err)
			return
		}
	}
	h.mu.Lock()
	if resp.Seq > h.lastSeq[""] {
		h.lastSeq[""] = resp.Seq
	}
	h.mu.Unlock()
}

func (h *usageHub) syncRemote(ctx context.Context, machineID string, now time.Time) {
	h.mu.Lock()
	since := h.lastSeq[machineID]
	h.mu.Unlock()

	resp, ok := h.fetchNodeBuckets(ctx, machineID, since, 0)
	if !ok {
		return
	}
	// If the node restarted, its sequence counter resets below our cursor; pull a
	// full in-memory snapshot once so no minutes are missed.
	if since > 0 && resp.Seq < since {
		resp, ok = h.fetchNodeBuckets(ctx, machineID, 0, 0)
		if !ok {
			return
		}
	}
	if len(resp.Buckets) > 0 || len(resp.Dirs) > 0 {
		if err := h.db.UpsertLive(ctx, machineID, resp.Buckets, resp.Dirs, now); err != nil {
			log.Printf("usage: upsert %s: %v", machineID, err)
			return
		}
	}
	h.mu.Lock()
	h.lastSeq[machineID] = resp.Seq
	h.mu.Unlock()
}

func (h *usageHub) maybeBackfill(ctx context.Context, machineID string) {
	key := usageBackfillPrefix + machineID
	if _, done, err := h.db.GetMeta(ctx, key); err != nil || done {
		return
	}
	h.mu.Lock()
	if h.backfilling[machineID] {
		h.mu.Unlock()
		return
	}
	h.backfilling[machineID] = true
	h.mu.Unlock()

	go func() {
		defer func() {
			h.mu.Lock()
			delete(h.backfilling, machineID)
			h.mu.Unlock()
		}()
		now := h.now()
		var resp tokenBucketsResponse
		if machineID == "" {
			if h.s == nil || h.s.sysmon == nil || h.s.sysmon.meter == nil {
				return
			}
			resp = h.s.sysmon.meter.backfill(usageBackfillDays, now)
		} else {
			var ok bool
			resp, ok = h.fetchNodeBuckets(ctx, machineID, 0, usageBackfillDays)
			if !ok {
				return
			}
		}
		if err := h.db.UpsertBackfill(ctx, machineID, resp.Buckets, resp.Dirs); err != nil {
			if ctx.Err() == nil {
				log.Printf("usage: backfill %q: %v", machineID, err)
			}
			return
		}
		if err := h.db.SetMeta(ctx, key, strconv.FormatInt(now.Unix(), 10)); err != nil && ctx.Err() == nil {
			log.Printf("usage: mark backfill %q: %v", machineID, err)
		}
	}()
}

func (h *usageHub) fetchNodeBuckets(ctx context.Context, machineID string, sinceSeq int64, backfillDays int) (tokenBucketsResponse, bool) {
	var out tokenBucketsResponse
	if h.s == nil || h.s.herdr == nil {
		return out, false
	}
	client, err := h.s.herdr.Client(machineID)
	if err != nil {
		return out, false
	}
	timeout := usageNodeTimeout
	urlStr := fmt.Sprintf("http://node%s?since=%d", tokenBucketsPath, sinceSeq)
	if backfillDays > 0 {
		timeout = usageBackfillWait
		urlStr = fmt.Sprintf("http://node%s?backfill_days=%d", tokenBucketsPath, backfillDays)
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return out, false
	}
	resp, err := client.Do(req)
	if err != nil {
		return out, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return out, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, usageMaxRespBytes))
	if err != nil {
		return out, false
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return out, false
	}
	return out, true
}

// queryRecentPerMinute sums the hub's real-time local rate with recent 1m
// buckets persisted from remote machines over the last 2..3 minutes.
func (h *usageHub) queryRecentPerMinute(ctx context.Context, now time.Time) int64 {
	var total int64
	if h.s != nil && h.s.sysmon != nil && h.s.sysmon.meter != nil {
		total += h.s.sysmon.meter.report(now).PerMinute
	}
	cur := now.Unix() / 60 * 60
	var remoteSum sql.NullInt64
	err := h.db.db.QueryRowContext(ctx, `
		SELECT SUM(in_tok + out_tok + cache_read + cache_write)
		FROM usage_buckets
		WHERE machine_id <> '' AND step = 60 AND ts >= ? AND ts <= ?`,
		cur-120, cur).Scan(&remoteSum)
	if err == nil && remoteSum.Valid && remoteSum.Int64 > 0 {
		part := float64(now.Unix()-cur) / 60.0
		total += int64(float64(remoteSum.Int64) / (2.0 + part))
	}
	return total
}

// fleetCoverage inspects paired machines so today's metrics can flag partial
// coverage whenever one or more paired nodes are currently offline.
func (h *usageHub) fleetCoverage() (online, total int, offlineNames []string) {
	if h == nil || h.s == nil || h.s.herdr == nil {
		return 1, 1, nil
	}
	machines := h.s.herdr.Machines()
	if len(machines) == 0 {
		return 1, 1, nil
	}
	for _, m := range machines {
		total++
		if m.Local || m.Online {
			online++
			continue
		}
		name := m.Name
		if name == "" {
			name = m.ID
		}
		if name != "" {
			offlineNames = append(offlineNames, name)
		}
	}
	if total == 0 {
		return 1, 1, nil
	}
	return online, total, offlineNames
}

func (h *usageHub) applyCoverage(p *usagePace) {
	if p == nil {
		return
	}
	online, total, offlineNames := h.fleetCoverage()
	p.OnlineMachines = online
	p.TotalMachines = total
	p.OfflineMachines = offlineNames
	p.PartialCoverage = total > 0 && online < total
	p.CanCompare = p.HasBaseline && !p.PartialCoverage
}

// TodayPace returns the hub's baseline pace and fleet coverage for the header status drawer.
func (h *usageHub) TodayPace(ctx context.Context, now time.Time) *usagePace {
	if h == nil || h.db == nil {
		return nil
	}
	h.syncLocal(ctx, now)
	resp, err := h.db.QueryToday(ctx, now)
	if err != nil {
		return nil
	}
	p := resp.Pace
	h.applyCoverage(&p)
	return &p
}

func (s *Server) getUsageToday(w http.ResponseWriter, r *http.Request) {
	if s.usage == nil {
		writeJSON(w, 503, map[string]any{"error": "Token 统计未启用"})
		return
	}
	now := s.usage.now()
	s.usage.syncLocal(r.Context(), now)
	resp, err := s.usage.db.QueryToday(r.Context(), now)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	s.usage.applyCoverage(&resp.Pace)
	resp.PerMinute = s.usage.queryRecentPerMinute(r.Context(), now)
	writeJSON(w, 200, resp)
}

func (s *Server) getUsageSummary(w http.ResponseWriter, r *http.Request) {
	if s.usage == nil {
		writeJSON(w, 503, map[string]any{"error": "Token 统计未启用"})
		return
	}
	now := s.usage.now()
	s.usage.syncLocal(r.Context(), now)
	resp, err := s.usage.db.QuerySummary(r.Context(), now)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, resp)
}
