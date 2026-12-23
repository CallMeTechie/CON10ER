package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

// States of a stored assessment.
const (
	AssessmentRunning = "running"
	AssessmentDone    = "done"
	AssessmentFailed  = "failed"
)

// AssessmentTarget is what is assessed: a vulnerability scan or a
// module run, without the findings excluded by exceptions.
type AssessmentTarget struct {
	ScanRunID   string
	ModuleRunID string
	// Exceptions names the findings that active exceptions exclude ("": none).
	Exceptions string
}

func (t AssessmentTarget) column() (string, string) {
	if t.ScanRunID != "" {
		return "scan_run_id", t.ScanRunID
	}
	return "module_run_id", t.ModuleRunID
}

// ScanAssessment is the answer of the language model for one target and language.
type ScanAssessment struct {
	ID         string
	Target     AssessmentTarget
	Lang       string
	Status     string
	Verdict    string
	Answer     string // JSON
	Facts      string // JSON
	Error      string
	StartedAt  time.Time
	FinishedAt *time.Time
	CreatedBy  string
}

const scanAssessmentColumns = `id, scan_run_id, module_run_id, exceptions, lang, status, verdict, answer, facts, error, started_at, finished_at, created_by`

func scanScanAssessment(row interface{ Scan(...any) error }) (ScanAssessment, error) {
	var (
		a            ScanAssessment
		scan, module sql.NullString
		started      int64
		finished     sql.NullInt64
	)
	err := row.Scan(&a.ID, &scan, &module, &a.Target.Exceptions, &a.Lang, &a.Status, &a.Verdict, &a.Answer, &a.Facts, &a.Error, &started, &finished, &a.CreatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	if err != nil {
		return a, err
	}
	a.Target.ScanRunID, a.Target.ModuleRunID = scan.String, module.String
	a.StartedAt, a.FinishedAt = fromMicros(started), fromNullMicros(finished)
	return a, nil
}

// GetScanAssessment returns the stored assessment of t in lang.
func (d *DB) GetScanAssessment(ctx context.Context, t AssessmentTarget, lang string) (ScanAssessment, error) {
	col, id := t.column()
	return scanScanAssessment(d.QueryRowContext(ctx, d.q(`SELECT `+scanAssessmentColumns+` FROM scan_assessments WHERE `+col+` = ? AND lang = ? AND exceptions = ?`),
		id, lang, t.Exceptions))
}

// ScanAssessmentsDone returns the finished assessments of vulnerability scans
// in lang, for every state of the exceptions.
func (d *DB) ScanAssessmentsDone(ctx context.Context, scanIDs []string, lang string) (map[AssessmentTarget]ScanAssessment, error) {
	out := map[AssessmentTarget]ScanAssessment{}
	if len(scanIDs) == 0 {
		return out, nil
	}
	args := []any{lang, AssessmentDone}
	for _, id := range scanIDs {
		args = append(args, id)
	}
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+scanAssessmentColumns+` FROM scan_assessments WHERE lang = ? AND status = ? AND scan_run_id IN (`+
		placeholders(len(scanIDs))+`)`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		a, err := scanScanAssessment(rows)
		if err != nil {
			return nil, err
		}
		out[a.Target] = a
	}
	return out, rows.Err()
}

// ClaimScanAssessment makes the caller the one who asks the model for t in
// lang; false: somebody else does or did. A claim started before stale was
// lost (server restart) and can be taken over. A finished assessment is only
// claimed again if refresh is set (its last start before refresh). The answer
// goes to FinishScanAssessment with the returned row.
func (d *DB) ClaimScanAssessment(ctx context.Context, t AssessmentTarget, lang, by string, now, stale time.Time, refresh *time.Time) (ScanAssessment, bool, error) {
	col, id := t.column()
	again := int64(-1)
	if refresh != nil {
		again = micros(*refresh)
	}
	var scan, module any
	if t.ScanRunID != "" {
		scan = id
	} else {
		module = id
	}
	res, err := d.ExecContext(ctx, d.q(`INSERT INTO scan_assessments (id, scan_run_id, module_run_id, exceptions, lang, status, started_at, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (`+col+`, lang, exceptions) DO UPDATE SET status = excluded.status, started_at = excluded.started_at, finished_at = NULL, error = '',
			created_by = excluded.created_by
		WHERE (scan_assessments.status = 'running' AND scan_assessments.started_at < ?)
			OR (scan_assessments.status <> 'running' AND scan_assessments.started_at < ?)`),
		uuid.NewString(), scan, module, t.Exceptions, lang, AssessmentRunning, micros(now), by, micros(stale), again)
	if err != nil {
		return ScanAssessment{}, false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return ScanAssessment{}, false, err
	}
	a, err := d.GetScanAssessment(ctx, t, lang)
	return a, err == nil, err
}

// FinishScanAssessment stores the outcome of a claim. A claim that was taken
// over, or whose scan is gone, changes nothing.
func (d *DB) FinishScanAssessment(ctx context.Context, a ScanAssessment) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE scan_assessments SET status = ?, verdict = ?, answer = ?, facts = ?, error = ?, finished_at = ?
		WHERE id = ? AND status = 'running' AND started_at = ?`),
		a.Status, a.Verdict, a.Answer, a.Facts, a.Error, nullMicros(a.FinishedAt), a.ID, micros(a.StartedAt))
	return err
}

// ReleaseScanAssessment gives a claim back without an outcome, so that the
// next one may ask.
func (d *DB) ReleaseScanAssessment(ctx context.Context, a ScanAssessment) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM scan_assessments WHERE id = ? AND status = 'running' AND started_at = ?`), a.ID, micros(a.StartedAt))
	return err
}
