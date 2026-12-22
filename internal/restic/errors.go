package restic

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Exit codes documented by restic.
const (
	ExitOK           = 0
	ExitFatal        = 1
	ExitGoRuntime    = 2
	ExitIncomplete   = 3
	ExitRepoNotFound = 10
	ExitLockFailed   = 11
	ExitWrongPass    = 12
	ExitInterrupted  = 130
)

// Errors that callers can test for with errors.Is.
var (
	// ErrRepoNotFound means there is no repository at the location.
	ErrRepoNotFound = errors.New("restic: repository does not exist")
	// ErrRepoExists means init found an existing repository.
	ErrRepoExists = errors.New("restic: repository already exists")
	// ErrLocked means the repository is locked by another process.
	ErrLocked = errors.New("restic: repository is locked")
	// ErrWrongPassword means the password does not open any key.
	ErrWrongPassword = errors.New("restic: wrong password")
	// ErrIncomplete means a backup finished but some files could not be read.
	ErrIncomplete = errors.New("restic: backup incomplete, some files could not be read")
	// ErrInterrupted means restic was cancelled.
	ErrInterrupted = errors.New("restic: interrupted")
	// ErrCheckFailed means check found errors in the repository.
	ErrCheckFailed = errors.New("restic: repository check found errors")
	// ErrNotFound means restic is not installed or Binary is wrong.
	ErrNotFound = errors.New("restic: binary not found")
	// ErrHostKeyChanged means ssh refused an SFTP server whose host key
	// differs from the pinned one.
	ErrHostKeyChanged = errors.New("restic: SFTP host key has changed")
)

// ExitError is returned when restic exits with a non-zero code. Message has
// been redacted.
type ExitError struct {
	Op      string
	Code    int
	Message string
	// HostKeyChanged is set when ssh reported a different host key.
	HostKeyChanged bool
	// Details are the first errors about single files (redacted).
	Details []string
}

func (e *ExitError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = "no error message"
	}
	msg = fmt.Sprintf("restic %s: exit code %d: %s", e.Op, e.Code, strings.TrimSpace(msg))
	if len(e.Details) > 0 {
		msg += " (" + strings.Join(e.Details, "; ") + ")"
	}
	return msg
}

// Is maps the exit code (and, for older restic versions, the message) to the
// package's sentinel errors.
func (e *ExitError) Is(target error) bool {
	if target == ErrHostKeyChanged {
		return e.HostKeyChanged
	}
	return e.kind() == target
}

// hostKeyChanged reports whether ssh's output (passed through by restic)
// says that the host key verification failed.
func hostKeyChanged(stderr string) bool {
	return strings.Contains(stderr, "REMOTE HOST IDENTIFICATION HAS CHANGED") || strings.Contains(stderr, "Host key verification failed")
}

func (e *ExitError) kind() error {
	switch e.Code {
	case ExitIncomplete:
		return ErrIncomplete
	case ExitRepoNotFound:
		return ErrRepoNotFound
	case ExitLockFailed:
		return ErrLocked
	case ExitWrongPass:
		return ErrWrongPassword
	case ExitInterrupted:
		return ErrInterrupted
	}
	m := strings.ToLower(e.Message)
	switch {
	case strings.Contains(m, "wrong password"):
		return ErrWrongPassword
	case strings.Contains(m, "config file already exists"):
		return ErrRepoExists
	case strings.Contains(m, "repository does not exist"),
		strings.Contains(m, "is there a repository at the following location"):
		return ErrRepoNotFound
	case strings.Contains(m, "repository is already locked"):
		return ErrLocked
	}
	return nil
}

// maxDetails is how many errors about single files an ExitError names.
const maxDetails = 5

// fileErrors reads the "error" lines of restic's stderr: its last message
// often only counts them.
func fileErrors(stderr string) []string {
	var out []string
	for _, line := range strings.Split(stderr, "\n") {
		var m struct {
			Type  string          `json:"message_type"`
			Error json.RawMessage `json:"error"`
			Item  string          `json:"item"`
		}
		if json.Unmarshal([]byte(line), &m) != nil || m.Type != "error" {
			continue
		}
		var (
			text string
			obj  struct {
				Message string `json:"message"`
			}
		)
		if json.Unmarshal(m.Error, &text) != nil && json.Unmarshal(m.Error, &obj) == nil {
			text = obj.Message
		}
		if m.Item != "" && !strings.Contains(text, m.Item) {
			text = m.Item + ": " + text
		}
		if out = append(out, text); len(out) == maxDetails {
			break
		}
	}
	return out
}

// exitMessage extracts the message of an "exit_error" JSON line from
// restic's stderr. Without one, it falls back to the last non-JSON lines.
func exitMessage(stderr string) string {
	var plain []string
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "{") {
			var m struct {
				Type    string `json:"message_type"`
				Message string `json:"message"`
			}
			if json.Unmarshal([]byte(line), &m) == nil && m.Type == "exit_error" {
				return m.Message
			}
			continue
		}
		plain = append(plain, line)
	}
	if len(plain) > 5 {
		plain = plain[len(plain)-5:]
	}
	return strings.Join(plain, "\n")
}
