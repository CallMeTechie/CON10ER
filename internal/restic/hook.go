package restic

import (
	"errors"
	"fmt"
	"regexp"
	"time"
)

// HookWhen says whether a hook runs before or after the backup.
type HookWhen string

// Hook times.
const (
	HookBefore HookWhen = "before"
	HookAfter  HookWhen = "after"
)

// HookKind is what a hook does.
type HookKind string

// Hook kinds.
const (
	// HookExec runs Command inside Container (e.g. a database dump).
	HookExec HookKind = "exec"
	// HookStop stops Container.
	HookStop HookKind = "stop"
	// HookStart starts Container.
	HookStart HookKind = "start"
)

// MaxHookTimeout is the longest timeout a hook may have.
const MaxHookTimeout = 6 * time.Hour

// Hook is an action around a backup. This package only validates hooks;
// they are executed by the component that runs the backup job.
type Hook struct {
	When      HookWhen      `json:"when"`
	Kind      HookKind      `json:"kind"`
	Container string        `json:"container"`
	Command   []string      `json:"command,omitempty"`
	Timeout   time.Duration `json:"timeout,omitempty"`
}

var containerRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$`)

// Validate checks the hook.
func (h Hook) Validate() error {
	switch h.When {
	case HookBefore, HookAfter:
	default:
		return fmt.Errorf("invalid hook time %q", h.When)
	}
	if !containerRe.MatchString(h.Container) {
		return fmt.Errorf("invalid container name %q", h.Container)
	}
	switch h.Kind {
	case HookExec:
		if len(h.Command) == 0 || h.Command[0] == "" {
			return errors.New("exec hook needs a command")
		}
	case HookStop, HookStart:
		if len(h.Command) > 0 {
			return fmt.Errorf("%s hook takes no command", h.Kind)
		}
	default:
		return fmt.Errorf("invalid hook kind %q", h.Kind)
	}
	if h.Timeout < 0 || h.Timeout > MaxHookTimeout {
		return fmt.Errorf("hook timeout must be between 0 and %s", MaxHookTimeout)
	}
	return nil
}
