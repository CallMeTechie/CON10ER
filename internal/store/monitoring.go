package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// Monitoring (M32): history of hosts and containers. See migration 00042.

// MetricSeries is the history of one host (Container "") or one container.
type MetricSeries struct {
	ID            int64
	EnvironmentID string
	Container     string
	Stack         string
	CreatedAt     time.Time
	LastSeenAt    time.Time
}

// MetricPoint is one stored point. CPU values are tenths of a percent,
// memory and disk bytes, network and block I/O bytes per second.
type MetricPoint struct {
	SeriesID  int64
	Res       int
	TS        int64 // Unix seconds, start of the bucket
	Samples   int64
	CPU       int64
	CPUMax    int64
	Mem       int64
	MemMax    int64
	MemLimit  int64
	Disk      int64
	DiskTotal int64
	Rx        int64
	Tx        int64
	NetMax    int64
	IORead    int64
	IOWrite   int64
	Restarts  int64
}

// MetricAgg is the aggregate of the points of one series in one bucket of
// a query: averages weighted by the number of samples, maxima, sums.
type MetricAgg struct {
	SeriesID  int64
	TS        int64
	Samples   int64
	CPU       float64 // percent
	CPUMax    float64
	Mem       float64
	MemMax    float64
	MemLimit  float64
	Disk      float64
	DiskTotal float64
	Rx, Tx    float64
	NetMax    float64
	IORead    float64
	IOWrite   float64
	Restarts  int64
}

// EnsureMetricSeries returns the series of a host or container and marks
// it as seen at at.
func (d *DB) EnsureMetricSeries(ctx context.Context, envID, container, stack string, at time.Time) (int64, error) {
	var id int64
	err := d.QueryRowContext(ctx, d.q(`INSERT INTO metric_series (environment_id, container, stack, created_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?) ON CONFLICT (environment_id, container)
		DO UPDATE SET last_seen_at = excluded.last_seen_at, stack = excluded.stack RETURNING id`),
		envID, container, stack, at.Unix(), at.Unix()).Scan(&id)
	return id, err
}

// ListMetricSeries returns the series of a host (the host itself first).
func (d *DB) ListMetricSeries(ctx context.Context, envID string) ([]MetricSeries, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT id, environment_id, container, stack, created_at, last_seen_at
		FROM metric_series WHERE environment_id = ? ORDER BY container`), envID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []MetricSeries
	for rows.Next() {
		var s MetricSeries
		var created, seen int64
		if err := rows.Scan(&s.ID, &s.EnvironmentID, &s.Container, &s.Stack, &created, &seen); err != nil {
			return nil, err
		}
		s.CreatedAt, s.LastSeenAt = time.Unix(created, 0).UTC(), time.Unix(seen, 0).UTC()
		out = append(out, s)
	}
	return out, rows.Err()
}

// AllMetricSeriesIDs returns the IDs of every series.
func (d *DB) AllMetricSeriesIDs(ctx context.Context) ([]int64, error) {
	rows, err := d.QueryContext(ctx, `SELECT id FROM metric_series ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

const pointColumns = `series_id, res, ts, samples, cpu, cpu_max, mem, mem_max, mem_limit, disk, disk_total, rx, tx, net_max,
	io_read, io_write, restarts`

const pointUpdate = `samples = excluded.samples, cpu = excluded.cpu, cpu_max = excluded.cpu_max, mem = excluded.mem,
	mem_max = excluded.mem_max, mem_limit = excluded.mem_limit, disk = excluded.disk, disk_total = excluded.disk_total,
	rx = excluded.rx, tx = excluded.tx, net_max = excluded.net_max, io_read = excluded.io_read, io_write = excluded.io_write,
	restarts = excluded.restarts`

// AddMetricPoints stores points; a point of the same series, resolution
// and bucket is replaced.
func (d *DB) AddMetricPoints(ctx context.Context, pts []MetricPoint) error {
	if len(pts) == 0 {
		return nil
	}
	return d.InTx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, d.q(`INSERT INTO metric_points (`+pointColumns+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (series_id, res, ts) DO UPDATE SET `+pointUpdate))
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Close() }()
		for _, p := range pts {
			if _, err := stmt.ExecContext(ctx, p.SeriesID, p.Res, p.TS, p.Samples, p.CPU, p.CPUMax, p.Mem, p.MemMax, p.MemLimit,
				p.Disk, p.DiskTotal, p.Rx, p.Tx, p.NetMax, p.IORead, p.IOWrite, p.Restarts); err != nil {
				return err
			}
		}
		return nil
	})
}

// RollupMetrics aggregates the points of resolution src with ts in
// [from, to) into points of resolution dst (a multiple of src). It can run
// again over the same span: the coarse points are replaced.
func (d *DB) RollupMetrics(ctx context.Context, src, dst int, from, to int64) (int64, error) {
	w := func(col string) string {
		return `CAST(SUM(` + col + ` * samples) / SUM(samples) AS BIGINT)`
	}
	res, err := d.ExecContext(ctx, d.q(`INSERT INTO metric_points (`+pointColumns+`)
		SELECT series_id, ?, b, CAST(SUM(samples) AS BIGINT), `+w("cpu")+`, MAX(cpu_max), `+w("mem")+`, MAX(mem_max),
			MAX(mem_limit), `+w("disk")+`, MAX(disk_total), `+w("rx")+`, `+w("tx")+`, MAX(net_max), `+w("io_read")+`,
			`+w("io_write")+`, CAST(SUM(restarts) AS BIGINT)
		FROM (SELECT metric_points.*, (ts / ?) * ? AS b FROM metric_points WHERE res = ? AND ts >= ? AND ts < ? AND samples > 0) src
		GROUP BY series_id, b
		ON CONFLICT (series_id, res, ts) DO UPDATE SET `+pointUpdate),
		dst, dst, dst, src, from, to)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteMetricPointsBefore removes points of a resolution older than
// before (Unix seconds), series by series along the primary key.
func (d *DB) DeleteMetricPointsBefore(ctx context.Context, res int, before int64) (int64, error) {
	ids, err := d.AllMetricSeriesIDs(ctx)
	if err != nil {
		return 0, err
	}
	var n int64
	for _, id := range ids {
		r, err := d.ExecContext(ctx, d.q(`DELETE FROM metric_points WHERE series_id = ? AND res = ? AND ts < ?`), id, res, before)
		if err != nil {
			return n, err
		}
		c, _ := r.RowsAffected()
		n += c
	}
	return n, nil
}

// DeleteStaleMetricSeries removes series without points that were not
// seen since before (containers that are gone and whose history expired).
func (d *DB) DeleteStaleMetricSeries(ctx context.Context, before time.Time) (int64, error) {
	r, err := d.ExecContext(ctx, d.q(`DELETE FROM metric_series WHERE last_seen_at < ?
		AND NOT EXISTS (SELECT 1 FROM metric_points p WHERE p.series_id = metric_series.id)`), before.Unix())
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// newestPoint returns the end of the newest point of resolution res among
// the series (0 without points).
func (d *DB) newestPoint(ctx context.Context, ids []int64, res int) (int64, error) {
	args := []any{int64(res), res}
	for _, id := range ids {
		args = append(args, id)
	}
	var v sql.NullInt64
	err := d.QueryRowContext(ctx, d.q(`SELECT MAX(ts) + ? FROM metric_points WHERE res = ? AND series_id IN (?`+
		strings.Repeat(", ?", len(ids)-1)+`)`), args...).Scan(&v)
	return v.Int64, err
}

// QueryMetrics aggregates the history of the series in [from, to) into
// buckets of step seconds. res is the resolution to read; where the
// coarser points do not reach yet (the newest hours before the next
// rollup), the finer points fill in.
func (d *DB) QueryMetrics(ctx context.Context, ids []int64, res int, from, to int64, step int) ([]MetricAgg, error) {
	if len(ids) == 0 || step <= 0 {
		return nil, nil
	}
	// Resolutions finer than res, each read from the end of the next
	// coarser one on.
	conds := []string{"res = ?"}
	condArgs := []any{res}
	coarse := res
	for _, fine := range []int{900, 60} {
		if fine >= coarse {
			continue
		}
		wm, err := d.newestPoint(ctx, ids, coarse)
		if err != nil {
			return nil, err
		}
		conds = append(conds, "(res = ? AND ts >= ?)")
		condArgs = append(condArgs, fine, wm)
		coarse = fine
	}
	args := []any{step, step}
	for _, id := range ids {
		args = append(args, id)
	}
	args = append(args, from, to)
	args = append(args, condArgs...)
	f := func(col string) string { return `CAST(SUM(` + col + ` * samples) AS DOUBLE PRECISION)` }
	rows, err := d.QueryContext(ctx, d.q(`SELECT series_id, (ts / ?) * ? AS b, CAST(SUM(samples) AS BIGINT), `+f("cpu")+`, MAX(cpu_max),
		`+f("mem")+`, MAX(mem_max), MAX(mem_limit), `+f("disk")+`, MAX(disk_total), `+f("rx")+`, `+f("tx")+`, MAX(net_max),
		`+f("io_read")+`, `+f("io_write")+`, CAST(SUM(restarts) AS BIGINT)
		FROM metric_points WHERE series_id IN (?`+strings.Repeat(", ?", len(ids)-1)+`) AND ts >= ? AND ts < ? AND samples > 0
		AND (`+strings.Join(conds, " OR ")+`)
		GROUP BY series_id, b ORDER BY series_id, b`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []MetricAgg
	for rows.Next() {
		var a MetricAgg
		var cpuMax, memMax, memLimit, diskTotal, netMax int64
		if err := rows.Scan(&a.SeriesID, &a.TS, &a.Samples, &a.CPU, &cpuMax, &a.Mem, &memMax, &memLimit, &a.Disk, &diskTotal,
			&a.Rx, &a.Tx, &netMax, &a.IORead, &a.IOWrite, &a.Restarts); err != nil {
			return nil, err
		}
		n := float64(a.Samples)
		a.CPU, a.Mem, a.Disk, a.Rx, a.Tx, a.IORead, a.IOWrite = a.CPU/n/10, a.Mem/n, a.Disk/n, a.Rx/n, a.Tx/n, a.IORead/n, a.IOWrite/n
		a.CPUMax, a.MemMax, a.MemLimit, a.DiskTotal, a.NetMax = float64(cpuMax)/10, float64(memMax), float64(memLimit),
			float64(diskTotal), float64(netMax)
		out = append(out, a)
	}
	return out, rows.Err()
}

// MonitoringEvent is an event of the history (e.g. a restart).
type MonitoringEvent struct {
	ID            string
	EnvironmentID string
	Container     string
	Kind          string
	Message       string
	At            time.Time
}

// AddMonitoringEvent stores an event.
func (d *DB) AddMonitoringEvent(ctx context.Context, e MonitoringEvent) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO monitoring_events (id, environment_id, container, kind, message, at)
		VALUES (?, ?, ?, ?, ?, ?)`), e.ID, e.EnvironmentID, e.Container, e.Kind, e.Message, e.At.Unix())
	return err
}

// ListMonitoringEvents returns the events of a host (container "" means
// all containers of the host) in [from, to), newest first.
func (d *DB) ListMonitoringEvents(ctx context.Context, envID, container string, from, to time.Time, limit int) ([]MonitoringEvent, error) {
	q := `SELECT id, environment_id, container, kind, message, at FROM monitoring_events WHERE environment_id = ? AND at >= ? AND at < ?`
	args := []any{envID, from.Unix(), to.Unix()}
	if container != "" {
		q += ` AND container = ?`
		args = append(args, container)
	}
	if limit <= 0 {
		limit = 100
	}
	q += ` ORDER BY at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.QueryContext(ctx, d.q(q), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []MonitoringEvent
	for rows.Next() {
		var e MonitoringEvent
		var at int64
		if err := rows.Scan(&e.ID, &e.EnvironmentID, &e.Container, &e.Kind, &e.Message, &at); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0).UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}

// DeleteMonitoringEventsBefore removes events older than before.
func (d *DB) DeleteMonitoringEventsBefore(ctx context.Context, before time.Time) (int64, error) {
	r, err := d.ExecContext(ctx, d.q(`DELETE FROM monitoring_events WHERE at < ?`), before.Unix())
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}
