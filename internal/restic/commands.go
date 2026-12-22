package restic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	snapshotIDRe = regexp.MustCompile(`^(latest|[0-9a-f]{8,64})$`)
	subsetRe     = regexp.MustCompile(`^(\d+/\d+|\d+(\.\d+)?%|\d+[kKmMgGtT]?)$`)
)

// BackupOptions tune a backup.
type BackupOptions struct {
	// Tags are added to the snapshot.
	Tags []string
	// Host overrides the host name stored in the snapshot.
	Host string
	// Excludes are restic exclude patterns.
	Excludes []string
	// ExcludeCaches skips directories containing a CACHEDIR.TAG file.
	ExcludeCaches bool
	// Progress receives status updates; may be nil.
	Progress func(BackupStatus)
	// OnError receives non-fatal errors (redacted); may be nil. Progress and
	// OnError are never called concurrently.
	OnError func(BackupError)
}

// SnapshotFilter selects snapshots. Empty fields match everything.
type SnapshotFilter struct {
	// Tags must all be present on a snapshot.
	Tags []string
	// Host is the host name a snapshot was made on.
	Host string
	// Paths must all be contained in a snapshot's paths.
	Paths []string
}

// StatsMode selects what Stats counts.
type StatsMode string

// Modes of restic stats.
const (
	StatsRestoreSize StatsMode = "restore-size"
	StatsRawData     StatsMode = "raw-data"
)

// Version returns the version of the restic binary, e.g. "0.18.1".
func (r *Runner) Version(ctx context.Context) (string, error) {
	var out []byte
	err := r.run(ctx, call{op: "version", args: []string{"--json"}, stdout: readAll(&out)})
	if err != nil {
		return "", err
	}
	var v struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(out, &v) == nil && v.Version != "" {
		return v.Version, nil
	}
	// Versions before 0.17 print "restic 0.16.4 compiled with ...".
	if f := strings.Fields(string(out)); len(f) >= 2 && f[0] == "restic" {
		return f[1], nil
	}
	return "", fmt.Errorf("restic version: unexpected output %q", truncate(string(out), 200))
}

// Init creates a new repository and returns its ID. It fails with
// ErrRepoExists if there already is one.
func (r *Runner) Init(ctx context.Context, repo Repository) (string, error) {
	var out []byte
	if err := r.run(ctx, call{op: "init", args: []string{"--json"}, repo: &repo, stdout: readAll(&out)}); err != nil {
		return "", err
	}
	var res struct {
		ID string `json:"id"`
	}
	if err := decodeFirst(out, &res); err != nil {
		return "", fmt.Errorf("restic init: parse output: %w", err)
	}
	return res.ID, nil
}

// Backup backs up paths (absolute) into a new snapshot. If some files could
// not be read, the summary is returned together with an error matching
// ErrIncomplete.
func (r *Runner) Backup(ctx context.Context, repo Repository, paths []string, opts BackupOptions) (BackupSummary, error) {
	if len(paths) == 0 {
		return BackupSummary{}, errors.New("restic backup: no paths")
	}
	for _, p := range paths {
		if err := checkAbs(p); err != nil {
			return BackupSummary{}, fmt.Errorf("restic backup: %w", err)
		}
	}
	return r.backup(ctx, repo, append([]string{"--"}, paths...), nil, opts)
}

// BackupStdin stores what in delivers as one file (absolute name) in a new
// snapshot. When in fails there is no snapshot: restic would take the end of
// a broken stream for the end of the file, so it is stopped before.
func (r *Runner) BackupStdin(ctx context.Context, repo Repository, name string, in io.Reader, opts BackupOptions) (BackupSummary, error) {
	if err := checkAbs(name); err != nil {
		return BackupSummary{}, fmt.Errorf("restic backup: %w", err)
	}
	bctx, cancel := context.WithCancel(ctx)
	defer cancel()
	src := &stdin{in: in, stop: cancel, ended: make(chan struct{})}
	defer close(src.ended)
	sum, err := r.backup(bctx, repo, []string{"--stdin", "--stdin-filename=" + name}, src, opts)
	if ierr := src.failure(); ierr != nil {
		return BackupSummary{}, fmt.Errorf("restic backup: input: %w", ierr)
	}
	if err == nil && !src.complete() {
		return sum, errors.New("restic backup: the input was not read to its end")
	}
	return sum, err
}

// stdin keeps an error of a stream from looking like its end.
type stdin struct {
	in    io.Reader
	stop  func()
	ended chan struct{}

	mu  sync.Mutex
	err error
}

func (s *stdin) Read(p []byte) (int, error) {
	n, err := s.in.Read(p)
	if err == nil {
		return n, nil
	}
	s.mu.Lock()
	s.err = err
	s.mu.Unlock()
	if !errors.Is(err, io.EOF) {
		s.stop()
		select {
		case <-s.ended:
		case <-time.After(CancelGrace):
		}
	}
	return n, err
}

func (s *stdin) failure() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if errors.Is(s.err, io.EOF) {
		return nil
	}
	return s.err
}

func (s *stdin) complete() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return errors.Is(s.err, io.EOF)
}

func (r *Runner) backup(ctx context.Context, repo Repository, source []string, in io.Reader, opts BackupOptions) (BackupSummary, error) {
	if err := validateTags(opts.Tags); err != nil {
		return BackupSummary{}, fmt.Errorf("restic backup: %w", err)
	}
	args := []string{"--json"}
	for _, t := range opts.Tags {
		args = append(args, "--tag="+t)
	}
	if opts.Host != "" {
		if hasControl(opts.Host) {
			return BackupSummary{}, errors.New("restic backup: invalid host")
		}
		args = append(args, "--host="+opts.Host)
	}
	for _, e := range opts.Excludes {
		if e == "" || hasControl(e) {
			return BackupSummary{}, fmt.Errorf("restic backup: invalid exclude pattern %q", e)
		}
		args = append(args, "--exclude="+e)
	}
	if opts.ExcludeCaches {
		args = append(args, "--exclude-caches")
	}
	args = append(args, source...)

	red := repo.Redactor()
	onError := func(e BackupError) {
		if opts.OnError != nil {
			e.Message = red.Redact(e.Message)
			opts.OnError(e)
		}
	}
	var (
		mu  sync.Mutex
		sum BackupSummary
		got bool
	)
	handle := func(line []byte) error {
		mu.Lock()
		defer mu.Unlock()
		return parseBackupLine(line, &sum, &got, opts.Progress, onError)
	}
	err := r.run(ctx, call{
		op: "backup", args: args, repo: &repo, stdin: in,
		stdout:     func(rd io.Reader) error { return eachLine(rd, handle) },
		stderrLine: func(line []byte) { _ = handle(line) },
	})
	mu.Lock()
	defer mu.Unlock()
	for i := range sum.Errors {
		sum.Errors[i].Message = red.Redact(sum.Errors[i].Message)
	}
	if err != nil {
		return sum, err
	}
	if !got {
		return sum, errors.New("restic backup: no summary in output")
	}
	return sum, nil
}

// Snapshots lists the snapshots matching filter, oldest first.
func (r *Runner) Snapshots(ctx context.Context, repo Repository, filter SnapshotFilter) ([]Snapshot, error) {
	if err := validateTags(filter.Tags); err != nil {
		return nil, fmt.Errorf("restic snapshots: %w", err)
	}
	args := []string{"--json", "--no-lock"}
	if len(filter.Tags) > 0 {
		args = append(args, "--tag="+strings.Join(filter.Tags, ","))
	}
	if filter.Host != "" {
		if hasControl(filter.Host) {
			return nil, errors.New("restic snapshots: invalid host")
		}
		args = append(args, "--host="+filter.Host)
	}
	for _, p := range filter.Paths {
		if err := checkAbs(p); err != nil {
			return nil, fmt.Errorf("restic snapshots: %w", err)
		}
		args = append(args, "--path="+p)
	}
	var out []byte
	if err := r.run(ctx, call{op: "snapshots", args: args, repo: &repo, stdout: readAll(&out)}); err != nil {
		return nil, err
	}
	snaps := []Snapshot{}
	if err := decodeFirst(out, &snaps); err != nil {
		return nil, fmt.Errorf("restic snapshots: parse output: %w", err)
	}
	if snaps == nil {
		snaps = []Snapshot{}
	}
	return snaps, nil
}

// Ls lists the direct children of dir (absolute, "/" when empty) in a
// snapshot. snapshotID is an ID or "latest".
func (r *Runner) Ls(ctx context.Context, repo Repository, snapshotID, dir string) (Snapshot, []Node, error) {
	if !snapshotIDRe.MatchString(snapshotID) {
		return Snapshot{}, nil, fmt.Errorf("restic ls: invalid snapshot id %q", snapshotID)
	}
	if dir == "" {
		dir = "/"
	}
	if err := checkAbs(dir); err != nil {
		return Snapshot{}, nil, fmt.Errorf("restic ls: %w", err)
	}
	dir = path.Clean(dir)
	var (
		snap  Snapshot
		nodes []Node
	)
	err := r.run(ctx, call{
		op: "ls", args: []string{"--json", "--no-lock", "--", snapshotID, dir}, repo: &repo,
		stdout: func(rd io.Reader) error {
			var err error
			snap, nodes, err = parseLs(io.LimitReader(rd, maxOutput), dir)
			return err
		},
	})
	if err != nil {
		return Snapshot{}, nil, err
	}
	return snap, nodes, nil
}

// Restore restores a snapshot into target (absolute). includes limits the
// restore to matching paths; empty means everything. snapshotID may use
// restic's "ID:subfolder" syntax. progress may be nil.
func (r *Runner) Restore(ctx context.Context, repo Repository, snapshotID, target string, includes []string, progress func(RestoreStatus)) (RestoreSummary, error) {
	return r.restore(ctx, repo, snapshotID, target, includes, progress)
}

// RestoreExact restores a snapshot and deletes what is in target but not in
// the snapshot (restic 0.17 or later).
func (r *Runner) RestoreExact(ctx context.Context, repo Repository, snapshotID, target string) (RestoreSummary, error) {
	return r.restore(ctx, repo, snapshotID, target, nil, nil, "--delete")
}

func (r *Runner) restore(ctx context.Context, repo Repository, snapshotID, target string, includes []string, progress func(RestoreStatus),
	more ...string,
) (RestoreSummary, error) {
	id, sub, hasSub := strings.Cut(snapshotID, ":")
	if !snapshotIDRe.MatchString(id) || (hasSub && checkAbs("/"+strings.TrimPrefix(sub, "/")) != nil) {
		return RestoreSummary{}, fmt.Errorf("restic restore: invalid snapshot id %q", snapshotID)
	}
	if err := checkAbs(target); err != nil {
		return RestoreSummary{}, fmt.Errorf("restic restore: target: %w", err)
	}
	args := append([]string{"--json", "--target=" + target}, more...)
	for _, inc := range includes {
		if inc == "" || hasControl(inc) {
			return RestoreSummary{}, fmt.Errorf("restic restore: invalid include pattern %q", inc)
		}
		args = append(args, "--include="+inc)
	}
	args = append(args, "--", snapshotID)
	var sum RestoreSummary
	err := r.run(ctx, call{
		op: "restore", args: args, repo: &repo,
		stdout: func(rd io.Reader) error {
			var err error
			sum, err = parseRestore(rd, progress)
			return err
		},
	})
	return sum, err
}

// Forget removes snapshots according to policy and, with prune, deletes the
// data no longer referenced. It returns the evaluated snapshot groups.
func (r *Runner) Forget(ctx context.Context, repo Repository, policy Policy, prune bool) ([]ForgetGroup, error) {
	if err := policy.Validate(); err != nil {
		return nil, fmt.Errorf("restic forget: %w", err)
	}
	args := append([]string{"--json"}, policy.Args()...)
	if prune {
		args = append(args, "--prune")
	}
	var out []byte
	if err := r.run(ctx, call{op: "forget", args: args, repo: &repo, stdout: readAll(&out)}); err != nil {
		return nil, err
	}
	return parseForget(out)
}

// ForgetSnapshots removes the given snapshots and, with prune, deletes the
// data no longer referenced.
func (r *Runner) ForgetSnapshots(ctx context.Context, repo Repository, ids []string, prune bool) error {
	if len(ids) == 0 {
		return nil
	}
	args := []string{}
	if prune {
		args = append(args, "--prune")
	}
	args = append(args, "--")
	for _, id := range ids {
		if !snapshotIDRe.MatchString(id) || id == "latest" {
			return fmt.Errorf("restic forget: invalid snapshot id %q", id)
		}
		args = append(args, id)
	}
	return r.run(ctx, call{op: "forget", args: args, repo: &repo})
}

// Dump writes the content of one file of a snapshot to w.
func (r *Runner) Dump(ctx context.Context, repo Repository, snapshotID, file string, w io.Writer) error {
	if !snapshotIDRe.MatchString(snapshotID) {
		return fmt.Errorf("restic dump: invalid snapshot id %q", snapshotID)
	}
	if err := checkAbs(file); err != nil {
		return fmt.Errorf("restic dump: %w", err)
	}
	return r.run(ctx, call{op: "dump", args: []string{"--", snapshotID, path.Clean(file)}, repo: &repo,
		stdout: func(rd io.Reader) error {
			_, err := io.Copy(w, rd)
			return err
		}})
}

func parseForget(out []byte) ([]ForgetGroup, error) {
	groups := []ForgetGroup{}
	if len(strings.TrimSpace(string(out))) == 0 {
		return groups, nil
	}
	if err := decodeFirst(out, &groups); err != nil {
		return nil, fmt.Errorf("restic forget: parse output: %w", err)
	}
	if groups == nil {
		groups = []ForgetGroup{}
	}
	return groups, nil
}

// Prune deletes data not referenced by any snapshot.
func (r *Runner) Prune(ctx context.Context, repo Repository) error {
	return r.run(ctx, call{op: "prune", repo: &repo})
}

// Check verifies the repository structure. readDataSubset (e.g. "5%",
// "1/10" or "500M") additionally reads that part of the pack files; empty
// reads none. When errors are found, the result is returned together with
// an error matching ErrCheckFailed.
func (r *Runner) Check(ctx context.Context, repo Repository, readDataSubset string) (CheckResult, error) {
	args := []string{"--json"}
	if readDataSubset != "" {
		if !subsetRe.MatchString(readDataSubset) {
			return CheckResult{}, fmt.Errorf("restic check: invalid read-data-subset %q", readDataSubset)
		}
		args = append(args, "--read-data-subset="+readDataSubset)
	}
	var (
		res CheckResult
		got bool
	)
	err := r.run(ctx, call{
		op: "check", args: args, repo: &repo,
		stdout: func(rd io.Reader) error {
			var err error
			res, got, err = parseCheck(rd)
			return err
		},
	})
	red := repo.Redactor()
	for i := range res.Errors {
		res.Errors[i] = red.Redact(res.Errors[i])
	}
	if got && (res.NumErrors > 0 || err != nil) {
		if err == nil {
			return res, ErrCheckFailed
		}
		return res, fmt.Errorf("%w: %w", ErrCheckFailed, err)
	}
	return res, err
}

// Stats returns size statistics; mode defaults to StatsRawData.
func (r *Runner) Stats(ctx context.Context, repo Repository, mode StatsMode) (Stats, error) {
	if mode == "" {
		mode = StatsRawData
	}
	if mode != StatsRawData && mode != StatsRestoreSize {
		return Stats{}, fmt.Errorf("restic stats: unknown mode %q", mode)
	}
	var out []byte
	err := r.run(ctx, call{op: "stats", args: []string{"--json", "--no-lock", "--mode=" + string(mode)}, repo: &repo, stdout: readAll(&out)})
	if err != nil {
		return Stats{}, err
	}
	var st Stats
	if err := decodeFirst(out, &st); err != nil {
		return Stats{}, fmt.Errorf("restic stats: parse output: %w", err)
	}
	return st, nil
}

// Unlock removes stale locks; with removeAll also locks of running
// processes, which is only safe when no other restic uses the repository.
func (r *Runner) Unlock(ctx context.Context, repo Repository, removeAll bool) error {
	var args []string
	if removeAll {
		args = append(args, "--remove-all")
	}
	return r.run(ctx, call{op: "unlock", args: args, repo: &repo})
}

// maxOutput limits what one command may answer: restic runs on hosts that
// the operator of CON10ER does not control.
const maxOutput = 64 << 20

var errOutput = fmt.Errorf("the output is larger than %d MiB", maxOutput>>20)

func readAll(dst *[]byte) func(io.Reader) error {
	return func(r io.Reader) error {
		var err error
		if *dst, err = io.ReadAll(io.LimitReader(r, maxOutput+1)); err == nil && len(*dst) > maxOutput {
			return errOutput
		}
		return err
	}
}

func checkAbs(p string) error {
	if !strings.HasPrefix(p, "/") {
		return fmt.Errorf("path %q must be absolute", p)
	}
	return checkPath(p)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
