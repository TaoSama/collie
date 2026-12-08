package collie

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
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

type usageCursor struct {
	instanceID string
	seq        int64
}

// usageHub persists and aggregates cross-machine token usage in metrics.db.
type usageHub struct {
	s   *Server
	db  *usageDB
	now func() time.Time

	mu             sync.Mutex
	lastCursor     map[string]usageCursor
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
		lastCursor:  map[string]usageCursor{},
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

func (h *usageHub) cursor(machineID string) usageCursor {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lastCursor == nil {
		return usageCursor{}
	}
	return h.lastCursor[machineID]
}

func (h *usageHub) setCursor(machineID string, c usageCursor) {
	h.mu.Lock()
	if h.lastCursor == nil {
		h.lastCursor = map[string]usageCursor{}
	}
	h.lastCursor[machineID] = c
	h.mu.Unlock()
}

func (h *usageHub) syncLocal(ctx context.Context, now time.Time) {
	if h.s == nil || h.s.sysmon == nil || h.s.sysmon.meter == nil {
		return
	}
	cur := h.cursor("")
	resp := h.s.sysmon.meter.bucketsSinceCursor(cur.seq, cur.instanceID, now)
	full := cur.seq <= 0 || resp.Full
	if len(resp.Buckets) > 0 || len(resp.Dirs) > 0 {
		if err := h.db.upsertLive(ctx, "", resp.Buckets, resp.Dirs, now, full); err != nil {
			log.Printf("usage: upsert local: %v", err)
			return
		}
	}
	next := cur
	if resp.InstanceID != "" && resp.InstanceID != cur.instanceID {
		next = usageCursor{instanceID: resp.InstanceID, seq: resp.Seq}
	} else if resp.Seq > cur.seq || (cur.instanceID == "" && resp.InstanceID != "") {
		next = usageCursor{instanceID: resp.InstanceID, seq: resp.Seq}
	}
	h.setCursor("", next)
}

func (h *usageHub) syncRemote(ctx context.Context, machineID string, now time.Time) {
	cur := h.cursor(machineID)

	resp, ok := h.fetchNodeBuckets(ctx, machineID, cur, 0)
	if !ok {
		return
	}
	// Detect node restart either by changed collector process instance_id (even
	// when the new process's sequence has already reached or passed cur.seq) or
	// by sequence regression on older nodes without instance_id.
	instChanged := cur.instanceID != "" && resp.InstanceID != "" && resp.InstanceID != cur.instanceID
	full := cur.seq <= 0 || resp.Full
	if !full && cur.seq > 0 && (instChanged || resp.Seq < cur.seq) {
		resp, ok = h.fetchNodeBuckets(ctx, machineID, usageCursor{}, 0)
		if !ok {
			return
		}
		full = true
	}
	if len(resp.Buckets) > 0 || len(resp.Dirs) > 0 {
		if err := h.db.upsertLive(ctx, machineID, resp.Buckets, resp.Dirs, now, full); err != nil {
			log.Printf("usage: upsert %s: %v", machineID, err)
			return
		}
	}
	h.setCursor(machineID, usageCursor{instanceID: resp.InstanceID, seq: resp.Seq})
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
			resp, ok = h.fetchNodeBuckets(ctx, machineID, usageCursor{}, usageBackfillDays)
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

func (h *usageHub) fetchNodeBuckets(ctx context.Context, machineID string, cur usageCursor, backfillDays int) (tokenBucketsResponse, bool) {
	var out tokenBucketsResponse
	if h.s == nil || h.s.herdr == nil {
		return out, false
	}
	client, err := h.s.herdr.Client(machineID)
	if err != nil {
		return out, false
	}
	timeout := usageNodeTimeout
	q := url.Values{}
	if backfillDays > 0 {
		timeout = usageBackfillWait
		q.Set("backfill_days", strconv.Itoa(backfillDays))
	} else {
		q.Set("since", strconv.FormatInt(cur.seq, 10))
		if cur.seq > 0 && cur.instanceID != "" {
			q.Set("instance", cur.instanceID)
		}
	}
	urlStr := fmt.Sprintf("http://node%s?%s", tokenBucketsPath, q.Encode())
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
// buckets persisted from online remote machines over the last 2..3 minutes.
func (h *usageHub) queryRecentPerMinute(ctx context.Context, now time.Time, onlineIDs map[string]bool) int64 {
	var total int64
	if h.s != nil && h.s.sysmon != nil && h.s.sysmon.meter != nil {
		total += h.s.sysmon.meter.report(now).PerMinute
	}
	cur := now.Unix() / 60 * 60
	rows, err := h.db.db.QueryContext(ctx, `
		SELECT machine_id, SUM(in_tok + out_tok + cache_read + cache_write)
		FROM usage_buckets
		WHERE machine_id <> '' AND step = 60 AND ts >= ? AND ts <= ?
		GROUP BY machine_id`,
		cur-120, cur)
	if err != nil {
		return total
	}
	defer rows.Close()
	var remoteSum int64
	for rows.Next() {
		var mID string
		var sum sql.NullInt64
		if rows.Scan(&mID, &sum) == nil && sum.Valid && sum.Int64 > 0 {
			if onlineIDs != nil && !onlineIDs[mID] {
				continue
			}
			remoteSum += sum.Int64
		}
	}
	if remoteSum > 0 {
		part := float64(now.Unix()-cur) / 60.0
		total += int64(float64(remoteSum) / (2.0 + part))
	}
	return total
}

type usageFleetCoverage struct {
	online       int
	total        int
	partial      bool
	onlineIDs    map[string]bool // non-nil only when partial == true
	offlineNames []string
}

// fleetCoverage inspects paired machines so today's metrics, chart, summary,
// and header drawer all use one consistent online coverage scope whenever one
// or more paired nodes are currently offline.
func (h *usageHub) fleetCoverage() usageFleetCoverage {
	if h == nil || h.s == nil || h.s.herdr == nil {
		return usageFleetCoverage{online: 1, total: 1}
	}
	machines := h.s.herdr.Machines()
	if len(machines) == 0 {
		return usageFleetCoverage{online: 1, total: 1}
	}
	var online, total int
	var offlineNames []string
	onlineSet := map[string]bool{"": true}
	for _, m := range machines {
		total++
		if m.Local || m.Online {
			online++
			if m.Local {
				onlineSet[""] = true
			}
			if m.ID != "" {
				onlineSet[m.ID] = true
			}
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
		return usageFleetCoverage{online: 1, total: 1}
	}
	partial := online < total
	cov := usageFleetCoverage{
		online:       online,
		total:        total,
		partial:      partial,
		offlineNames: offlineNames,
	}
	if partial {
		cov.onlineIDs = onlineSet
	}
	return cov
}

func applyFleetCoverage(p *usagePace, cov usageFleetCoverage) {
	if p == nil {
		return
	}
	p.OnlineMachines = cov.online
	p.TotalMachines = cov.total
	p.OfflineMachines = cov.offlineNames
	p.PartialCoverage = cov.partial
	p.CanCompare = p.HasBaseline && !cov.partial
}

// TodayPace returns the hub's baseline pace and fleet coverage for the header status drawer.
func (h *usageHub) TodayPace(ctx context.Context, now time.Time) *usagePace {
	if h == nil || h.db == nil {
		return nil
	}
	h.syncLocal(ctx, now)
	cov := h.fleetCoverage()
	resp, err := h.db.queryToday(ctx, now, cov.onlineIDs)
	if err != nil {
		return nil
	}
	p := resp.Pace
	applyFleetCoverage(&p, cov)
	return &p
}

func (s *Server) getUsageToday(w http.ResponseWriter, r *http.Request) {
	if s.usage == nil {
		writeJSON(w, 503, map[string]any{"error": "Token 统计未启用"})
		return
	}
	now := s.usage.now()
	s.usage.syncLocal(r.Context(), now)
	cov := s.usage.fleetCoverage()
	resp, err := s.usage.db.queryToday(r.Context(), now, cov.onlineIDs)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	applyFleetCoverage(&resp.Pace, cov)
	resp.PerMinute = s.usage.queryRecentPerMinute(r.Context(), now, cov.onlineIDs)
	writeJSON(w, 200, resp)
}

func (s *Server) getUsageSummary(w http.ResponseWriter, r *http.Request) {
	if s.usage == nil {
		writeJSON(w, 503, map[string]any{"error": "Token 统计未启用"})
		return
	}
	now := s.usage.now()
	s.usage.syncLocal(r.Context(), now)
	cov := s.usage.fleetCoverage()
	resp, err := s.usage.db.querySummary(r.Context(), now, cov.onlineIDs)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, resp)
}
