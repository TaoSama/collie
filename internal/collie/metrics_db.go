package collie

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// metrics.db is a separate SQLite WAL database (~/.collie/metrics.db) owned by
// the hub so 10s metric writes and multi-day history queries never contend with
// herd.db's single-writer lock.

const (
	metricsRawStep     = 10
	metricsOneMinStep  = 60
	metricsTenMinStep  = 600
	metricsPruneMargin = 10 * time.Minute

	defaultMetricsRawSeconds    int64 = 3600           // 1h raw 10s
	defaultMetricsOneMinSeconds int64 = 7 * 24 * 3600  // 7d 1m aggregate
	defaultMetricsTenMinSeconds int64 = 30 * 24 * 3600 // 30d 10m aggregate
	minMetricsBlackboxSeconds   int64 = 7 * 24 * 3600
	maxMetricsRetentionSeconds  int64 = 365 * 24 * 3600
)

// metricsRetention configures the three tiered retention horizons in seconds.
// Defaults are 1h (10s raw) / 7d (1m aggregate) / 30d (10m aggregate).
type metricsRetention struct {
	RawSeconds    int64 `json:"raw_seconds"`
	OneMinSeconds int64 `json:"one_min_seconds"`
	TenMinSeconds int64 `json:"ten_min_seconds"`
}

func defaultMetricsRetention() metricsRetention {
	return metricsRetention{
		RawSeconds:    defaultMetricsRawSeconds,
		OneMinSeconds: defaultMetricsOneMinSeconds,
		TenMinSeconds: defaultMetricsTenMinSeconds,
	}
}

func (r metricsRetention) validate() error {
	if r.RawSeconds < metricsOneMinStep {
		return fmt.Errorf("raw_seconds must be at least %d", metricsOneMinStep)
	}
	if r.OneMinSeconds < r.RawSeconds {
		return errors.New("one_min_seconds must be >= raw_seconds")
	}
	if r.TenMinSeconds < r.OneMinSeconds {
		return errors.New("ten_min_seconds must be >= one_min_seconds")
	}
	if r.TenMinSeconds > maxMetricsRetentionSeconds {
		return fmt.Errorf("ten_min_seconds must be <= %d", maxMetricsRetentionSeconds)
	}
	return nil
}

// parseMetricsDuration parses a Go duration string (e.g. "1h", "30m") or day
// shorthand (e.g. "7d", "30d") into whole seconds.
func parseMetricsDuration(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errors.New("empty duration")
	}
	if strings.HasSuffix(s, "d") {
		n, err := strconv.ParseInt(strings.TrimSuffix(s, "d"), 10, 64)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("invalid day duration %q", s)
		}
		return n * 86400, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid duration %q", s)
	}
	return int64(d / time.Second), nil
}

const metricsSchema = `
PRAGMA journal_mode=WAL;
PRAGMA synchronous=NORMAL;
CREATE TABLE IF NOT EXISTS metrics_config (
	k TEXT PRIMARY KEY,
	v TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS machine_systems (
	machine_id     TEXT PRIMARY KEY,
	system         TEXT NOT NULL,
	disks          TEXT NOT NULL DEFAULT '[]',
	versions       TEXT NOT NULL DEFAULT '{}',
	updated_at     INTEGER NOT NULL,
	last_sample_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS machine_metrics (
	machine_id TEXT NOT NULL,
	ts         INTEGER NOT NULL,
	step       INTEGER NOT NULL,
	cpu        REAL,
	load       REAL,
	mem_used   INTEGER NOT NULL DEFAULT 0,
	mem_total  INTEGER NOT NULL DEFAULT 0,
	net_rx     REAL,
	net_tx     REAL,
	disk_used  INTEGER NOT NULL DEFAULT 0,
	disk_total INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (machine_id, ts, step)
);
CREATE INDEX IF NOT EXISTS machine_metrics_raw ON machine_metrics(ts) WHERE step = 10;
CREATE INDEX IF NOT EXISTS machine_metrics_1m  ON machine_metrics(ts) WHERE step = 60;
CREATE TABLE IF NOT EXISTS machine_blackbox (
	machine_id TEXT NOT NULL,
	ts         INTEGER NOT NULL,
	mem_used   INTEGER NOT NULL,
	mem_total  INTEGER NOT NULL,
	cpu        REAL,
	load       REAL,
	procs      TEXT NOT NULL,
	PRIMARY KEY (machine_id, ts)
);
CREATE INDEX IF NOT EXISTS machine_blackbox_ts ON machine_blackbox(ts);
`

type metricsDB struct {
	db *sql.DB
}

func openMetricsDB(path string) (*metricsDB, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(metricsSchema); err != nil {
		db.Close()
		return nil, err
	}
	return &metricsDB{db: db}, nil
}

func (m *metricsDB) Close() error {
	if m == nil || m.db == nil {
		return nil
	}
	return m.db.Close()
}

func (m *metricsDB) LoadRetention(ctx context.Context) (metricsRetention, bool, error) {
	var raw string
	err := m.db.QueryRowContext(ctx, `SELECT v FROM metrics_config WHERE k = 'retention'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultMetricsRetention(), false, nil
	}
	if err != nil {
		return defaultMetricsRetention(), false, err
	}
	var ret metricsRetention
	if err := json.Unmarshal([]byte(raw), &ret); err != nil {
		return defaultMetricsRetention(), false, err
	}
	if err := ret.validate(); err != nil {
		return defaultMetricsRetention(), false, err
	}
	return ret, true, nil
}

func (m *metricsDB) SaveRetention(ctx context.Context, ret metricsRetention) error {
	if err := ret.validate(); err != nil {
		return err
	}
	b, err := json.Marshal(ret)
	if err != nil {
		return err
	}
	_, err = m.db.ExecContext(ctx, `
		INSERT INTO metrics_config (k, v) VALUES ('retention', ?)
		ON CONFLICT(k) DO UPDATE SET v = excluded.v`, string(b))
	return err
}

type metricsMachineBatch struct {
	MachineID string
	System    *sysInfo
	Disks     []sysDisk
	Versions  map[string]string
	UpdatedAt int64
	Samples   []sysSample
}

type metricsStoredSystem struct {
	System       sysInfo
	Disks        []sysDisk
	Versions     map[string]string
	UpdatedAt    int64
	LastSampleAt int64
}

type metricsPoint struct {
	T         int64    `json:"t"`
	Gap       bool     `json:"gap,omitempty"`
	CPU       *float64 `json:"cpu,omitempty"`
	CPUMax    *float64 `json:"cpu_max,omitempty"`
	Load      *float64 `json:"load,omitempty"`
	LoadMax   *float64 `json:"load_max,omitempty"`
	MemUsed   uint64   `json:"mem_used,omitempty"`
	MemMax    uint64   `json:"mem_max,omitempty"`
	MemTotal  uint64   `json:"mem_total,omitempty"`
	RX        *float64 `json:"rx,omitempty"`
	TX        *float64 `json:"tx,omitempty"`
	DiskUsed  uint64   `json:"disk_used,omitempty"`
	DiskTotal uint64   `json:"disk_total,omitempty"`
}

type metricsBlackbox struct {
	T        int64     `json:"t"`
	MemUsed  uint64    `json:"mem_used"`
	MemTotal uint64    `json:"mem_total"`
	CPU      *float64  `json:"cpu,omitempty"`
	Load     *float64  `json:"load,omitempty"`
	Procs    []sysProc `json:"procs"`
}

// WriteBatch persists a collection round's systems, raw 10s samples, and any
// >=85% blackbox Top-5 snapshots in a single SQLite transaction.
func (m *metricsDB) WriteBatch(ctx context.Context, batches []metricsMachineBatch) error {
	if len(batches) == 0 {
		return nil
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	sysStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO machine_systems (machine_id, system, disks, versions, updated_at, last_sample_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(machine_id) DO UPDATE SET
			system = excluded.system,
			disks = excluded.disks,
			versions = excluded.versions,
			updated_at = excluded.updated_at,
			last_sample_at = MAX(machine_systems.last_sample_at, excluded.last_sample_at)`)
	if err != nil {
		return err
	}
	defer sysStmt.Close()

	sampleStmt, err := tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO machine_metrics
			(machine_id, ts, step, cpu, load, mem_used, mem_total, net_rx, net_tx, disk_used, disk_total)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer sampleStmt.Close()

	bbStmt, err := tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO machine_blackbox
			(machine_id, ts, mem_used, mem_total, cpu, load, procs)
		VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer bbStmt.Close()

	for _, b := range batches {
		var maxTS int64
		for _, s := range b.Samples {
			if s.T > maxTS {
				maxTS = s.T
			}
		}
		if b.System != nil {
			sysJSON, _ := json.Marshal(b.System)
			disks := b.Disks
			if disks == nil {
				disks = []sysDisk{}
			}
			disksJSON, _ := json.Marshal(disks)
			vers := b.Versions
			if vers == nil {
				vers = map[string]string{}
			}
			versJSON, _ := json.Marshal(vers)
			if _, err := sysStmt.ExecContext(ctx, b.MachineID, string(sysJSON), string(disksJSON), string(versJSON), b.UpdatedAt, maxTS); err != nil {
				return err
			}
		}
		for _, s := range b.Samples {
			if s.T <= 0 {
				continue
			}
			if _, err := sampleStmt.ExecContext(ctx,
				b.MachineID, s.T, metricsRawStep,
				nullableFloat(s.CPU), nullableFloat(s.Load),
				int64(s.MemUsed), int64(s.MemTotal),
				nullableFloat(s.RX), nullableFloat(s.TX),
				int64(s.DiskUsed), int64(s.DiskTotal),
			); err != nil {
				return err
			}
			if len(s.TopMem) > 0 {
				procsJSON, _ := json.Marshal(s.TopMem)
				if _, err := bbStmt.ExecContext(ctx,
					b.MachineID, s.T, int64(s.MemUsed), int64(s.MemTotal),
					nullableFloat(s.CPU), nullableFloat(s.Load), string(procsJSON),
				); err != nil {
					return err
				}
			}
		}
	}
	return tx.Commit()
}

// Maintain performs 3-tier downsampling and retention cleanup in one transaction:
//  1. step=10 older than ret.RawSeconds (aligned to 60s) -> step=60
//  2. step=60 older than ret.OneMinSeconds (aligned to 600s) -> step=600
//  3. Any metric older than ret.TenMinSeconds + 10m margin -> deleted
//  4. Blackbox snapshots older than max(7d, ret.TenMinSeconds) -> deleted
func (m *metricsDB) Maintain(ctx context.Context, now time.Time, ret metricsRetention) error {
	if err := ret.validate(); err != nil {
		ret = defaultMetricsRetention()
	}
	nowUnix := now.Unix()
	rawCutoff := ((nowUnix - ret.RawSeconds) / metricsOneMinStep) * metricsOneMinStep
	oneMinCutoff := ((nowUnix - ret.OneMinSeconds) / metricsTenMinStep) * metricsTenMinStep
	expireCutoff := nowUnix - ret.TenMinSeconds - int64(metricsPruneMargin/time.Second)
	bbKeep := max(minMetricsBlackboxSeconds, ret.TenMinSeconds)
	bbCutoff := nowUnix - bbKeep

	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Tier 1 -> Tier 2: 10s raw -> 1m aggregate
	if ret.OneMinSeconds > ret.RawSeconds {
		if _, err := tx.ExecContext(ctx, `
			INSERT OR REPLACE INTO machine_metrics
				(machine_id, ts, step, cpu, load, mem_used, mem_total, net_rx, net_tx, disk_used, disk_total)
			SELECT
				machine_id,
				(ts / 60) * 60 AS bucket,
				60,
				AVG(cpu),
				AVG(load),
				CAST(ROUND(AVG(CAST(mem_used AS REAL))) AS INTEGER),
				MAX(mem_total),
				AVG(net_rx),
				AVG(net_tx),
				CAST(ROUND(AVG(CAST(disk_used AS REAL))) AS INTEGER),
				MAX(disk_total)
			FROM machine_metrics
			WHERE step = 10 AND ts < ?
			GROUP BY machine_id, (ts / 60) * 60`, rawCutoff); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM machine_metrics WHERE step = 10 AND ts < ?`, rawCutoff); err != nil {
		return err
	}

	// Tier 2 -> Tier 3: 1m aggregate -> 10m aggregate
	if ret.TenMinSeconds > ret.OneMinSeconds {
		if _, err := tx.ExecContext(ctx, `
			INSERT OR REPLACE INTO machine_metrics
				(machine_id, ts, step, cpu, load, mem_used, mem_total, net_rx, net_tx, disk_used, disk_total)
			SELECT
				machine_id,
				(ts / 600) * 600 AS bucket,
				600,
				AVG(cpu),
				AVG(load),
				CAST(ROUND(AVG(CAST(mem_used AS REAL))) AS INTEGER),
				MAX(mem_total),
				AVG(net_rx),
				AVG(net_tx),
				CAST(ROUND(AVG(CAST(disk_used AS REAL))) AS INTEGER),
				MAX(disk_total)
			FROM machine_metrics
			WHERE step = 60 AND ts < ?
			GROUP BY machine_id, (ts / 600) * 600`, oneMinCutoff); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM machine_metrics WHERE step = 60 AND ts < ?`, oneMinCutoff); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM machine_metrics WHERE ts < ?`, expireCutoff); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM machine_blackbox WHERE ts < ?`, bbCutoff); err != nil {
		return err
	}
	return tx.Commit()
}

func (m *metricsDB) DeleteMachine(ctx context.Context, machineID string) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM machine_systems WHERE machine_id = ?`,
		`DELETE FROM machine_metrics WHERE machine_id = ?`,
		`DELETE FROM machine_blackbox WHERE machine_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, machineID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (m *metricsDB) LoadSystems(ctx context.Context) (map[string]metricsStoredSystem, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT machine_id, system, disks, versions, updated_at, last_sample_at FROM machine_systems`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]metricsStoredSystem{}
	for rows.Next() {
		var id, sysJSON, disksJSON, versJSON string
		var updatedAt, lastSampleAt int64
		if err := rows.Scan(&id, &sysJSON, &disksJSON, &versJSON, &updatedAt, &lastSampleAt); err != nil {
			return nil, err
		}
		var st metricsStoredSystem
		st.UpdatedAt = updatedAt
		st.LastSampleAt = lastSampleAt
		_ = json.Unmarshal([]byte(sysJSON), &st.System)
		_ = json.Unmarshal([]byte(disksJSON), &st.Disks)
		_ = json.Unmarshal([]byte(versJSON), &st.Versions)
		out[id] = st
	}
	return out, rows.Err()
}

func (m *metricsDB) LoadLatestSamples(ctx context.Context) (map[string]metricsPoint, error) {
	rows, err := m.db.QueryContext(ctx, `
		SELECT mm.machine_id, mm.ts, mm.cpu, mm.load, mm.mem_used, mm.mem_total, mm.net_rx, mm.net_tx, mm.disk_used, mm.disk_total
		FROM machine_metrics mm
		INNER JOIN (
			SELECT machine_id, MAX(ts) AS max_ts FROM machine_metrics GROUP BY machine_id
		) latest ON mm.machine_id = latest.machine_id AND mm.ts = latest.max_ts
		ORDER BY mm.step ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]metricsPoint{}
	for rows.Next() {
		var id string
		p, err := scanMetricsPointWithID(rows, &id)
		if err != nil {
			return nil, err
		}
		if _, exists := out[id]; !exists {
			out[id] = p
		}
	}
	return out, rows.Err()
}

func (m *metricsDB) LastSampleAt(ctx context.Context, machineID string) (int64, error) {
	var sysLast sql.NullInt64
	if err := m.db.QueryRowContext(ctx, `SELECT last_sample_at FROM machine_systems WHERE machine_id = ?`, machineID).Scan(&sysLast); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if sysLast.Valid && sysLast.Int64 > 0 {
		return sysLast.Int64, nil
	}
	var ts sql.NullInt64
	if err := m.db.QueryRowContext(ctx, `SELECT MAX(ts) FROM machine_metrics WHERE machine_id = ?`, machineID).Scan(&ts); err != nil {
		return 0, err
	}
	if !ts.Valid {
		return 0, nil
	}
	return ts.Int64, nil
}

func metricsRangeSpec(rng string) (span time.Duration, step int64, err error) {
	switch rng {
	case "", "1h":
		return time.Hour, 10, nil
	case "6h":
		return 6 * time.Hour, 60, nil
	case "24h":
		return 24 * time.Hour, 240, nil
	case "7d":
		return 7 * 24 * time.Hour, 1800, nil
	case "30d":
		return 30 * 24 * time.Hour, 7200, nil
	default:
		return 0, 0, fmt.Errorf("invalid range %q (want 1h, 6h, 24h, 7d, or 30d)", rng)
	}
}

// QuerySeries returns step-weighted aggregated points in [from, to] with gap
// markers inserted whenever samples are separated by >3*step or trail now by >4*step.
func (m *metricsDB) QuerySeries(ctx context.Context, machineID string, from, to, bucketStep int64) ([]metricsPoint, error) {
	rows, err := m.db.QueryContext(ctx, `
		SELECT
			(ts / ?) * ? AS bucket,
			CASE WHEN SUM(CASE WHEN cpu IS NOT NULL THEN step ELSE 0 END) > 0
				THEN SUM(CASE WHEN cpu IS NOT NULL THEN cpu * step ELSE 0 END) * 1.0
					/ SUM(CASE WHEN cpu IS NOT NULL THEN step ELSE 0 END)
			END AS cpu,
			CASE WHEN SUM(CASE WHEN load IS NOT NULL THEN step ELSE 0 END) > 0
				THEN SUM(CASE WHEN load IS NOT NULL THEN load * step ELSE 0 END) * 1.0
					/ SUM(CASE WHEN load IS NOT NULL THEN step ELSE 0 END)
			END AS load,
			CAST(ROUND(SUM(CAST(mem_used AS REAL) * step) / SUM(step)) AS INTEGER) AS mem_used,
			MAX(mem_total) AS mem_total,
			CASE WHEN SUM(CASE WHEN net_rx IS NOT NULL THEN step ELSE 0 END) > 0
				THEN SUM(CASE WHEN net_rx IS NOT NULL THEN net_rx * step ELSE 0 END) * 1.0
					/ SUM(CASE WHEN net_rx IS NOT NULL THEN step ELSE 0 END)
			END AS net_rx,
			CASE WHEN SUM(CASE WHEN net_tx IS NOT NULL THEN step ELSE 0 END) > 0
				THEN SUM(CASE WHEN net_tx IS NOT NULL THEN net_tx * step ELSE 0 END) * 1.0
					/ SUM(CASE WHEN net_tx IS NOT NULL THEN step ELSE 0 END)
			END AS net_tx,
			CAST(ROUND(SUM(CAST(disk_used AS REAL) * step) / SUM(step)) AS INTEGER) AS disk_used,
			MAX(disk_total) AS disk_total,
			MAX(cpu) AS cpu_max,
			MAX(load) AS load_max,
			MAX(mem_used) AS mem_max
		FROM machine_metrics
		WHERE machine_id = ? AND ts >= ? AND ts <= ?
		GROUP BY bucket
		ORDER BY bucket ASC`, bucketStep, bucketStep, machineID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	includeMax := bucketStep > metricsRawStep
	var raw []metricsPoint
	for rows.Next() {
		p, err := scanMetricsSeriesPoint(rows, includeMax)
		if err != nil {
			return nil, err
		}
		raw = append(raw, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return insertMetricGaps(raw, bucketStep, to), nil
}

func insertMetricGaps(pts []metricsPoint, step, nowUnix int64) []metricsPoint {
	if len(pts) == 0 {
		return []metricsPoint{}
	}
	out := make([]metricsPoint, 0, len(pts)+2)
	for i, p := range pts {
		if i > 0 && p.T-pts[i-1].T > 3*step {
			out = append(out, metricsPoint{T: pts[i-1].T + step, Gap: true})
		}
		out = append(out, p)
	}
	if last := pts[len(pts)-1]; nowUnix-last.T > 4*step {
		out = append(out, metricsPoint{T: last.T + step, Gap: true})
	}
	return out
}

func (m *metricsDB) QueryBlackbox(ctx context.Context, machineID string, from, to int64, limit int) ([]metricsBlackbox, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := m.db.QueryContext(ctx, `
		SELECT ts, mem_used, mem_total, cpu, load, procs
		FROM machine_blackbox
		WHERE machine_id = ? AND ts >= ? AND ts <= ?
		ORDER BY ts DESC
		LIMIT ?`, machineID, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rev []metricsBlackbox
	for rows.Next() {
		var b metricsBlackbox
		var memUsed, memTotal int64
		var cpu, load sql.NullFloat64
		var procsJSON string
		if err := rows.Scan(&b.T, &memUsed, &memTotal, &cpu, &load, &procsJSON); err != nil {
			return nil, err
		}
		b.MemUsed = uint64(max(0, memUsed))
		b.MemTotal = uint64(max(0, memTotal))
		if cpu.Valid {
			v := cpu.Float64
			b.CPU = &v
		}
		if load.Valid {
			v := load.Float64
			b.Load = &v
		}
		_ = json.Unmarshal([]byte(procsJSON), &b.Procs)
		if b.Procs == nil {
			b.Procs = []sysProc{}
		}
		rev = append(rev, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Return chronological order (oldest -> newest) so the latest snapshot sits at the end.
	out := make([]metricsBlackbox, len(rev))
	for i := range rev {
		out[i] = rev[len(rev)-1-i]
	}
	return out, nil
}

func (m *metricsDB) BlackboxCounts(ctx context.Context, since int64) (map[string]int, error) {
	rows, err := m.db.QueryContext(ctx, `
		SELECT machine_id, COUNT(*)
		FROM machine_blackbox
		WHERE ts >= ?
		GROUP BY machine_id`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

func nullableFloat(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func scanMetricsSeriesPoint(rows *sql.Rows, includeMax bool) (metricsPoint, error) {
	var p metricsPoint
	var cpu, load, rx, tx, cpuMax, loadMax sql.NullFloat64
	var memUsed, memTotal, diskUsed, diskTotal, memMax int64
	if err := rows.Scan(&p.T, &cpu, &load, &memUsed, &memTotal, &rx, &tx, &diskUsed, &diskTotal, &cpuMax, &loadMax, &memMax); err != nil {
		return p, err
	}
	if cpu.Valid {
		v := cpu.Float64
		p.CPU = &v
	}
	if load.Valid {
		v := load.Float64
		p.Load = &v
	}
	if rx.Valid {
		v := rx.Float64
		p.RX = &v
	}
	if tx.Valid {
		v := tx.Float64
		p.TX = &v
	}
	p.MemUsed = uint64(max(0, memUsed))
	p.MemTotal = uint64(max(0, memTotal))
	p.DiskUsed = uint64(max(0, diskUsed))
	p.DiskTotal = uint64(max(0, diskTotal))
	if includeMax {
		if cpuMax.Valid {
			v := cpuMax.Float64
			p.CPUMax = &v
		}
		if loadMax.Valid {
			v := loadMax.Float64
			p.LoadMax = &v
		}
		p.MemMax = uint64(max(0, memMax))
	}
	return p, nil
}

func scanMetricsPoint(rows *sql.Rows) (metricsPoint, error) {
	var p metricsPoint
	var cpu, load, rx, tx sql.NullFloat64
	var memUsed, memTotal, diskUsed, diskTotal int64
	if err := rows.Scan(&p.T, &cpu, &load, &memUsed, &memTotal, &rx, &tx, &diskUsed, &diskTotal); err != nil {
		return p, err
	}
	if cpu.Valid {
		v := cpu.Float64
		p.CPU = &v
	}
	if load.Valid {
		v := load.Float64
		p.Load = &v
	}
	if rx.Valid {
		v := rx.Float64
		p.RX = &v
	}
	if tx.Valid {
		v := tx.Float64
		p.TX = &v
	}
	p.MemUsed = uint64(max(0, memUsed))
	p.MemTotal = uint64(max(0, memTotal))
	p.DiskUsed = uint64(max(0, diskUsed))
	p.DiskTotal = uint64(max(0, diskTotal))
	return p, nil
}

func scanMetricsPointWithID(rows *sql.Rows, id *string) (metricsPoint, error) {
	var p metricsPoint
	var cpu, load, rx, tx sql.NullFloat64
	var memUsed, memTotal, diskUsed, diskTotal int64
	if err := rows.Scan(id, &p.T, &cpu, &load, &memUsed, &memTotal, &rx, &tx, &diskUsed, &diskTotal); err != nil {
		return p, err
	}
	if cpu.Valid {
		v := cpu.Float64
		p.CPU = &v
	}
	if load.Valid {
		v := load.Float64
		p.Load = &v
	}
	if rx.Valid {
		v := rx.Float64
		p.RX = &v
	}
	if tx.Valid {
		v := tx.Float64
		p.TX = &v
	}
	p.MemUsed = uint64(max(0, memUsed))
	p.MemTotal = uint64(max(0, memTotal))
	p.DiskUsed = uint64(max(0, diskUsed))
	p.DiskTotal = uint64(max(0, diskTotal))
	return p, nil
}
