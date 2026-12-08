package collie

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// recordBatchGaps captures real >30s outage intervals before downsampling so
// 40-minute disconnects survive 7d/30d bucketing, and trims/splits any recorded
// gap if late-arriving samples backfill into it.
func recordBatchGaps(ctx context.Context, tx *sql.Tx, machineID string, sorted []sysSample) error {
	var prevTS sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT MAX(ts) FROM machine_metrics WHERE machine_id = ? AND step = 10 AND ts < ?`, machineID, sorted[0].T).Scan(&prevTS); err != nil {
		return err
	}
	prev := int64(0)
	if prevTS.Valid {
		prev = prevTS.Int64
	}
	if prev == 0 {
		var sysLast sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT last_sample_at FROM machine_systems WHERE machine_id = ? AND last_sample_at < ?`, machineID, sorted[0].T).Scan(&sysLast); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if sysLast.Valid {
			prev = sysLast.Int64
		}
	}
	for _, s := range sorted {
		if err := splitCoveredGaps(ctx, tx, machineID, s.T); err != nil {
			return err
		}
		if prev > 0 && s.T-prev > metricsGapMinSecs {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO machine_gaps (machine_id, start_ts, end_ts) VALUES (?, ?, ?)
				ON CONFLICT(machine_id, start_ts) DO UPDATE SET end_ts = MIN(machine_gaps.end_ts, excluded.end_ts)`,
				machineID, prev, s.T); err != nil {
				return err
			}
		}
		prev = s.T
	}
	return nil
}

func splitCoveredGaps(ctx context.Context, tx *sql.Tx, machineID string, ts int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT start_ts, end_ts FROM machine_gaps WHERE machine_id = ? AND start_ts < ? AND end_ts > ?`, machineID, ts, ts)
	if err != nil {
		return err
	}
	var hits [][2]int64
	for rows.Next() {
		var a, b int64
		if err := rows.Scan(&a, &b); err != nil {
			rows.Close()
			return err
		}
		hits = append(hits, [2]int64{a, b})
	}
	rows.Close()
	for _, h := range hits {
		if _, err := tx.ExecContext(ctx, `DELETE FROM machine_gaps WHERE machine_id = ? AND start_ts = ?`, machineID, h[0]); err != nil {
			return err
		}
		if ts-h[0] > metricsGapMinSecs {
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO machine_gaps (machine_id, start_ts, end_ts) VALUES (?, ?, ?)`, machineID, h[0], ts); err != nil {
				return err
			}
		}
		if h[1]-ts > metricsGapMinSecs {
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO machine_gaps (machine_id, start_ts, end_ts) VALUES (?, ?, ?)`, machineID, ts, h[1]); err != nil {
				return err
			}
		}
	}
	return nil
}

// Maintain performs 3-tier mergeable downsampling and retention cleanup in one
// transaction. Late samples arriving after a bucket was compacted are merged
// additively into sum/count/max rather than overwriting prior history.
func (m *metricsDB) Maintain(ctx context.Context, now time.Time, ret metricsRetention) error {
	if err := ret.validate(); err != nil {
		ret = defaultMetricsRetention()
	}
	nowUnix := now.Unix()
	rawCutoff := ((nowUnix - ret.RawSeconds) / metricsOneMinStep) * metricsOneMinStep
	oneMinCutoff := ((nowUnix - ret.OneMinSeconds) / metricsTenMinStep) * metricsTenMinStep
	expireCutoff := nowUnix - ret.TenMinSeconds - int64(metricsPruneMargin/time.Second)
	bbCutoff := nowUnix - max(minMetricsBlackboxSeconds, ret.TenMinSeconds)

	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if ret.OneMinSeconds > ret.RawSeconds {
		if err := compactMetricsTier(ctx, tx, metricsRawStep, metricsOneMinStep, rawCutoff); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM machine_metrics WHERE step = 10 AND ts < ?`, rawCutoff); err != nil {
		return err
	}

	if ret.TenMinSeconds > ret.OneMinSeconds {
		if err := compactMetricsTier(ctx, tx, metricsOneMinStep, metricsTenMinStep, oneMinCutoff); err != nil {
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
	if _, err := tx.ExecContext(ctx, `DELETE FROM machine_gaps WHERE end_ts < ?`, expireCutoff); err != nil {
		return err
	}
	return tx.Commit()
}

func compactMetricsTier(ctx context.Context, tx *sql.Tx, fromStep, toStep, cutoff int64) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO machine_metrics (
			machine_id, ts, step, cpu, load, mem_used, mem_total, net_rx, net_tx, disk_used, disk_total,
			samples, cpu_sum, cpu_cnt, cpu_max, load_sum, load_cnt, load_max,
			mem_used_sum, mem_used_max, rx_sum, rx_cnt, tx_sum, tx_cnt, disk_used_sum
		)
		SELECT
			machine_id, (ts / ?) * ? AS bucket, ?,
			CASE WHEN SUM(cpu_cnt) > 0 THEN SUM(cpu_sum) / SUM(cpu_cnt) END,
			CASE WHEN SUM(load_cnt) > 0 THEN SUM(load_sum) / SUM(load_cnt) END,
			CAST(ROUND(SUM(mem_used_sum) / MAX(1, SUM(samples))) AS INTEGER),
			MAX(mem_total),
			CASE WHEN SUM(rx_cnt) > 0 THEN SUM(rx_sum) / SUM(rx_cnt) END,
			CASE WHEN SUM(tx_cnt) > 0 THEN SUM(tx_sum) / SUM(tx_cnt) END,
			CAST(ROUND(SUM(disk_used_sum) / MAX(1, SUM(samples))) AS INTEGER),
			MAX(disk_total),
			SUM(samples),
			SUM(cpu_sum), SUM(cpu_cnt), MAX(cpu_max),
			SUM(load_sum), SUM(load_cnt), MAX(load_max),
			SUM(mem_used_sum), MAX(mem_used_max),
			SUM(rx_sum), SUM(rx_cnt), SUM(tx_sum), SUM(tx_cnt),
			SUM(disk_used_sum)
		FROM machine_metrics
		WHERE step = ? AND ts < ?
		GROUP BY machine_id, (ts / ?) * ?
		ON CONFLICT(machine_id, ts, step) DO UPDATE SET
			samples = machine_metrics.samples + excluded.samples,
			cpu_sum = machine_metrics.cpu_sum + excluded.cpu_sum,
			cpu_cnt = machine_metrics.cpu_cnt + excluded.cpu_cnt,
			cpu_max = CASE
				WHEN machine_metrics.cpu_max IS NULL THEN excluded.cpu_max
				WHEN excluded.cpu_max IS NULL THEN machine_metrics.cpu_max
				ELSE MAX(machine_metrics.cpu_max, excluded.cpu_max)
			END,
			cpu = CASE WHEN (machine_metrics.cpu_cnt + excluded.cpu_cnt) > 0
				THEN (machine_metrics.cpu_sum + excluded.cpu_sum) / (machine_metrics.cpu_cnt + excluded.cpu_cnt) END,
			load_sum = machine_metrics.load_sum + excluded.load_sum,
			load_cnt = machine_metrics.load_cnt + excluded.load_cnt,
			load_max = CASE
				WHEN machine_metrics.load_max IS NULL THEN excluded.load_max
				WHEN excluded.load_max IS NULL THEN machine_metrics.load_max
				ELSE MAX(machine_metrics.load_max, excluded.load_max)
			END,
			load = CASE WHEN (machine_metrics.load_cnt + excluded.load_cnt) > 0
				THEN (machine_metrics.load_sum + excluded.load_sum) / (machine_metrics.load_cnt + excluded.load_cnt) END,
			mem_used_sum = machine_metrics.mem_used_sum + excluded.mem_used_sum,
			mem_used_max = MAX(machine_metrics.mem_used_max, excluded.mem_used_max),
			mem_used = CAST(ROUND((machine_metrics.mem_used_sum + excluded.mem_used_sum) / MAX(1, machine_metrics.samples + excluded.samples)) AS INTEGER),
			mem_total = MAX(machine_metrics.mem_total, excluded.mem_total),
			rx_sum = machine_metrics.rx_sum + excluded.rx_sum,
			rx_cnt = machine_metrics.rx_cnt + excluded.rx_cnt,
			net_rx = CASE WHEN (machine_metrics.rx_cnt + excluded.rx_cnt) > 0
				THEN (machine_metrics.rx_sum + excluded.rx_sum) / (machine_metrics.rx_cnt + excluded.rx_cnt) END,
			tx_sum = machine_metrics.tx_sum + excluded.tx_sum,
			tx_cnt = machine_metrics.tx_cnt + excluded.tx_cnt,
			net_tx = CASE WHEN (machine_metrics.tx_cnt + excluded.tx_cnt) > 0
				THEN (machine_metrics.tx_sum + excluded.tx_sum) / (machine_metrics.tx_cnt + excluded.tx_cnt) END,
			disk_used_sum = machine_metrics.disk_used_sum + excluded.disk_used_sum,
			disk_used = CAST(ROUND((machine_metrics.disk_used_sum + excluded.disk_used_sum) / MAX(1, machine_metrics.samples + excluded.samples)) AS INTEGER),
			disk_total = MAX(machine_metrics.disk_total, excluded.disk_total)`,
		toStep, toStep, toStep, fromStep, cutoff, toStep, toStep)
	return err
}
