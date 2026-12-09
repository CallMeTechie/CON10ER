package store

import (
	"context"
	"strings"
	"time"
)

// HostLoadSample is the CPU and memory usage of one host at one moment.
type HostLoadSample struct {
	EnvironmentID string
	At            time.Time
	CPUPercent    float64
	MemoryUsed    uint64
	MemoryTotal   uint64
}

// HostLoadPoint is the usage of several hosts aggregated over one time
// bucket: CPU is the mean of all samples, memory the share of the summed
// memory of all samples.
type HostLoadPoint struct {
	At            time.Time // start of the bucket
	CPUPercent    float64
	MemoryPercent float64
	Hosts         int // hosts with at least one sample in the bucket
}

// AddHostLoadSamples stores samples; a second sample of the same host at
// the same moment is ignored.
func (d *DB) AddHostLoadSamples(ctx context.Context, list []HostLoadSample) error {
	for _, s := range list {
		_, err := d.ExecContext(ctx, d.q(`INSERT INTO host_load_samples (environment_id, sampled_at, cpu_percent, memory_used, memory_total)
			VALUES (?, ?, ?, ?, ?) ON CONFLICT (environment_id, sampled_at) DO NOTHING`),
			s.EnvironmentID, micros(s.At), s.CPUPercent, int64(s.MemoryUsed), int64(s.MemoryTotal)) //nolint:gosec // byte counts fit
		if err != nil {
			return err
		}
	}
	return nil
}

// HostLoadHistory aggregates the samples of the given hosts in [from, to)
// into buckets of the given width, aligned to the Unix epoch. Buckets
// without samples are left out. No hosts means no points.
func (d *DB) HostLoadHistory(ctx context.Context, envIDs []string, from, to time.Time, bucket time.Duration) ([]HostLoadPoint, error) {
	width := bucket.Microseconds()
	if len(envIDs) == 0 || width <= 0 {
		return nil, nil
	}
	args := []any{width, width, micros(from), micros(to)}
	for _, id := range envIDs {
		args = append(args, id)
	}
	rows, err := d.QueryContext(ctx, d.q(`SELECT (sampled_at / ?) * ? AS bucket, AVG(cpu_percent),
		CAST(SUM(memory_used) AS DOUBLE PRECISION), CAST(SUM(memory_total) AS DOUBLE PRECISION), COUNT(DISTINCT environment_id)
		FROM host_load_samples WHERE sampled_at >= ? AND sampled_at < ?
		AND environment_id IN (?`+strings.Repeat(", ?", len(envIDs)-1)+`)
		GROUP BY bucket ORDER BY bucket`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []HostLoadPoint
	for rows.Next() {
		var (
			at          int64
			cpu         float64
			used, total float64
			hosts       int
		)
		if err := rows.Scan(&at, &cpu, &used, &total, &hosts); err != nil {
			return nil, err
		}
		p := HostLoadPoint{At: fromMicros(at), CPUPercent: cpu, Hosts: hosts}
		if total > 0 {
			p.MemoryPercent = 100 * used / total
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeleteHostLoadBefore removes samples older than before.
func (d *DB) DeleteHostLoadBefore(ctx context.Context, before time.Time) (int64, error) {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM host_load_samples WHERE sampled_at < ?`), micros(before))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ListStackGitSources returns the Git sources of all stacks.
func (d *DB) ListStackGitSources(ctx context.Context) ([]StackGit, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+stackGitColumns+` FROM stack_git ORDER BY stack_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []StackGit
	for rows.Next() {
		g, err := scanStackGit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}
