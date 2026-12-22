package restic

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// maxLine is the longest JSON line accepted from restic.
const maxLine = 16 << 20

// Snapshot is one snapshot as listed by restic.
type Snapshot struct {
	ID             string           `json:"id"`
	ShortID        string           `json:"short_id"`
	Time           time.Time        `json:"time"`
	Parent         string           `json:"parent,omitempty"`
	Tree           string           `json:"tree"`
	Paths          []string         `json:"paths"`
	Hostname       string           `json:"hostname"`
	Username       string           `json:"username,omitempty"`
	Tags           []string         `json:"tags,omitempty"`
	ProgramVersion string           `json:"program_version,omitempty"`
	Summary        *SnapshotSummary `json:"summary,omitempty"`
}

// SnapshotSummary is the backup statistic stored in snapshots made by
// restic 0.17 or newer.
type SnapshotSummary struct {
	BackupStart         time.Time `json:"backup_start"`
	BackupEnd           time.Time `json:"backup_end"`
	FilesNew            int64     `json:"files_new"`
	FilesChanged        int64     `json:"files_changed"`
	FilesUnmodified     int64     `json:"files_unmodified"`
	DirsNew             int64     `json:"dirs_new"`
	DirsChanged         int64     `json:"dirs_changed"`
	DirsUnmodified      int64     `json:"dirs_unmodified"`
	DataBlobs           int64     `json:"data_blobs"`
	TreeBlobs           int64     `json:"tree_blobs"`
	DataAdded           int64     `json:"data_added"`
	DataAddedPacked     int64     `json:"data_added_packed"`
	TotalFilesProcessed int64     `json:"total_files_processed"`
	TotalBytesProcessed int64     `json:"total_bytes_processed"`
}

// BackupStatus is a progress update during a backup.
type BackupStatus struct {
	SecondsElapsed   int64    `json:"seconds_elapsed"`
	SecondsRemaining int64    `json:"seconds_remaining"`
	PercentDone      float64  `json:"percent_done"`
	TotalFiles       int64    `json:"total_files"`
	FilesDone        int64    `json:"files_done"`
	TotalBytes       int64    `json:"total_bytes"`
	BytesDone        int64    `json:"bytes_done"`
	ErrorCount       int64    `json:"error_count"`
	CurrentFiles     []string `json:"current_files,omitempty"`
}

// BackupError is a non-fatal error reported during a backup, for example a
// file that could not be read.
type BackupError struct {
	Message string `json:"message"`
	During  string `json:"during"`
	Item    string `json:"item"`
}

// BackupSummary is the result of a backup.
type BackupSummary struct {
	SnapshotID          string    `json:"snapshot_id"`
	FilesNew            int64     `json:"files_new"`
	FilesChanged        int64     `json:"files_changed"`
	FilesUnmodified     int64     `json:"files_unmodified"`
	DirsNew             int64     `json:"dirs_new"`
	DirsChanged         int64     `json:"dirs_changed"`
	DirsUnmodified      int64     `json:"dirs_unmodified"`
	DataBlobs           int64     `json:"data_blobs"`
	TreeBlobs           int64     `json:"tree_blobs"`
	DataAdded           int64     `json:"data_added"`
	DataAddedPacked     int64     `json:"data_added_packed"`
	TotalFilesProcessed int64     `json:"total_files_processed"`
	TotalBytesProcessed int64     `json:"total_bytes_processed"`
	TotalDuration       float64   `json:"total_duration"`
	BackupStart         time.Time `json:"backup_start"`
	BackupEnd           time.Time `json:"backup_end"`
	// Errors holds the non-fatal errors reported during the backup.
	Errors []BackupError `json:"errors,omitempty"`
}

// Node is a file system entry inside a snapshot.
type Node struct {
	Name        string    `json:"name"`
	Type        string    `json:"type"` // file, dir, symlink, dev, chardev, fifo, socket
	Path        string    `json:"path"`
	UID         uint32    `json:"uid"`
	GID         uint32    `json:"gid"`
	Size        uint64    `json:"size,omitempty"`
	Mode        uint32    `json:"mode,omitempty"`
	Permissions string    `json:"permissions,omitempty"`
	MTime       time.Time `json:"mtime"`
	ATime       time.Time `json:"atime"`
	CTime       time.Time `json:"ctime"`
}

// RestoreStatus is a progress update during a restore.
type RestoreStatus struct {
	SecondsElapsed int64   `json:"seconds_elapsed"`
	PercentDone    float64 `json:"percent_done"`
	TotalFiles     int64   `json:"total_files"`
	FilesRestored  int64   `json:"files_restored"`
	FilesSkipped   int64   `json:"files_skipped"`
	TotalBytes     int64   `json:"total_bytes"`
	BytesRestored  int64   `json:"bytes_restored"`
	BytesSkipped   int64   `json:"bytes_skipped"`
}

// RestoreSummary is the result of a restore.
type RestoreSummary = RestoreStatus

// ForgetGroup is one snapshot group evaluated by forget.
type ForgetGroup struct {
	Tags    []string       `json:"tags"`
	Host    string         `json:"host"`
	Paths   []string       `json:"paths"`
	Keep    []Snapshot     `json:"keep"`
	Remove  []Snapshot     `json:"remove"`
	Reasons []ForgetReason `json:"reasons"`
}

// ForgetReason explains why a snapshot was kept.
type ForgetReason struct {
	Snapshot Snapshot `json:"snapshot"`
	Matches  []string `json:"matches"`
}

// CheckResult is the summary of a repository check.
type CheckResult struct {
	NumErrors          int64    `json:"num_errors"`
	BrokenPacks        []string `json:"broken_packs"`
	SuggestRepairIndex bool     `json:"suggest_repair_index"`
	SuggestPrune       bool     `json:"suggest_prune"`
	// Errors holds the error messages reported during the check.
	Errors []string `json:"errors,omitempty"`
}

// Stats describes the size of a repository.
type Stats struct {
	TotalSize             uint64  `json:"total_size"`
	TotalUncompressedSize uint64  `json:"total_uncompressed_size,omitempty"`
	CompressionRatio      float64 `json:"compression_ratio,omitempty"`
	TotalFileCount        uint64  `json:"total_file_count,omitempty"`
	TotalBlobCount        uint64  `json:"total_blob_count,omitempty"`
	SnapshotsCount        uint64  `json:"snapshots_count"`
}

// messageType reads only the message_type of a JSON line.
type messageType struct {
	Type string `json:"message_type"`
}

// rawBackupError matches restic's error line, where "error" is an object
// with a message in current versions and was a plain string before.
type rawBackupError struct {
	Error  json.RawMessage `json:"error"`
	During string          `json:"during"`
	Item   string          `json:"item"`
}

func (e rawBackupError) message() string {
	var obj struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(e.Error, &obj) == nil && obj.Message != "" {
		return obj.Message
	}
	var s string
	if json.Unmarshal(e.Error, &s) == nil {
		return s
	}
	return string(e.Error)
}

// eachLine calls fn for every non-empty line of r.
func eachLine(r io.Reader, fn func([]byte) error) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		if err := fn(line); err != nil {
			return err
		}
	}
	return sc.Err()
}

// parseBackupLine handles one line of backup output. Lines that are not JSON
// (restic prints a few warnings as plain text) are ignored.
func parseBackupLine(line []byte, sum *BackupSummary, gotSummary *bool, onStatus func(BackupStatus), onError func(BackupError)) error {
	var mt messageType
	if line[0] != '{' || json.Unmarshal(line, &mt) != nil {
		return nil
	}
	switch mt.Type {
	case "status":
		if onStatus != nil {
			var st BackupStatus
			if err := json.Unmarshal(line, &st); err != nil {
				return fmt.Errorf("parse backup status: %w", err)
			}
			onStatus(st)
		}
	case "error":
		var raw rawBackupError
		if err := json.Unmarshal(line, &raw); err != nil {
			return fmt.Errorf("parse backup error: %w", err)
		}
		be := BackupError{Message: raw.message(), During: raw.During, Item: raw.Item}
		if len(sum.Errors) < 1000 {
			sum.Errors = append(sum.Errors, be)
		}
		if onError != nil {
			onError(be)
		}
	case "summary":
		errs := sum.Errors
		if err := json.Unmarshal(line, sum); err != nil {
			return fmt.Errorf("parse backup summary: %w", err)
		}
		sum.Errors = errs
		*gotSummary = true
	}
	return nil
}

// parseBackup reads a complete backup output stream.
func parseBackup(r io.Reader, onStatus func(BackupStatus), onError func(BackupError)) (BackupSummary, error) {
	var sum BackupSummary
	var got bool
	err := eachLine(r, func(line []byte) error {
		return parseBackupLine(line, &sum, &got, onStatus, onError)
	})
	if err == nil && !got {
		err = errors.New("restic backup: no summary in output")
	}
	return sum, err
}

// parseLs reads "ls --json" output: one snapshot line followed by nodes.
// The entry for dir itself is left out.
func parseLs(r io.Reader, dir string) (Snapshot, []Node, error) {
	var snap Snapshot
	var gotSnap bool
	nodes := []Node{}
	err := eachLine(r, func(line []byte) error {
		var head struct {
			messageType
			StructType string `json:"struct_type"`
		}
		if err := json.Unmarshal(line, &head); err != nil {
			return fmt.Errorf("parse ls line: %w", err)
		}
		// restic < 0.17 sets only struct_type, newer versions both.
		kind := head.Type
		if kind == "" {
			kind = head.StructType
		}
		switch kind {
		case "snapshot":
			if err := json.Unmarshal(line, &snap); err != nil {
				return fmt.Errorf("parse ls snapshot: %w", err)
			}
			gotSnap = true
		case "node":
			var n Node
			if err := json.Unmarshal(line, &n); err != nil {
				return fmt.Errorf("parse ls node: %w", err)
			}
			if n.Path != dir {
				nodes = append(nodes, n)
			}
		}
		return nil
	})
	if err == nil && !gotSnap {
		err = errors.New("restic ls: no snapshot in output")
	}
	return snap, nodes, err
}

// parseRestore reads restore output and returns the last summary.
func parseRestore(r io.Reader, onStatus func(RestoreStatus)) (RestoreSummary, error) {
	var sum RestoreSummary
	var got bool
	err := eachLine(r, func(line []byte) error {
		var mt messageType
		if line[0] != '{' || json.Unmarshal(line, &mt) != nil {
			return nil
		}
		switch mt.Type {
		case "status":
			if onStatus != nil {
				var st RestoreStatus
				if err := json.Unmarshal(line, &st); err != nil {
					return fmt.Errorf("parse restore status: %w", err)
				}
				onStatus(st)
			}
		case "summary":
			if err := json.Unmarshal(line, &sum); err != nil {
				return fmt.Errorf("parse restore summary: %w", err)
			}
			got = true
		}
		return nil
	})
	if err == nil && !got {
		err = errors.New("restic restore: no summary in output")
	}
	return sum, err
}

// parseCheck reads check output: error lines and a final summary.
func parseCheck(r io.Reader) (CheckResult, bool, error) {
	var res CheckResult
	var got bool
	err := eachLine(r, func(line []byte) error {
		var mt messageType
		if line[0] != '{' || json.Unmarshal(line, &mt) != nil {
			return nil
		}
		switch mt.Type {
		case "summary":
			errs := res.Errors
			if err := json.Unmarshal(line, &res); err != nil {
				return fmt.Errorf("parse check summary: %w", err)
			}
			res.Errors = errs
			got = true
		case "error":
			var m struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(line, &m) == nil && m.Message != "" {
				res.Errors = append(res.Errors, m.Message)
			} else {
				var raw rawBackupError
				if json.Unmarshal(line, &raw) == nil {
					res.Errors = append(res.Errors, raw.message())
				}
			}
		}
		return nil
	})
	return res, got, err
}

// decodeFirst decodes the first JSON value of data into v and ignores
// anything after it (forget --prune prints prune text after the JSON).
func decodeFirst(data []byte, v any) error {
	return json.NewDecoder(bytes.NewReader(data)).Decode(v)
}
