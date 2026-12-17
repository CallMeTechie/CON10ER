package monitoring

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Operators of alert rules.
const (
	OpGreater = "gt"
	OpLess    = "lt"
)

// Phases of an alert.
const (
	PhaseOK      = "ok"
	PhasePending = "pending"
	PhaseFiring  = "firing"
)

// Step is one level of the escalation: after AfterMinutes of firing the
// alert goes to ChannelID as well. The first step has AfterMinutes 0.
type Step struct {
	AfterMinutes int    `json:"afterMinutes"`
	ChannelID    string `json:"channelId"`
}

// Quiet are the quiet hours of a rule: in them alerts are only collected
// and sent when the quiet hours end (if they still fire). Weekdays (1 =
// Monday … 7 = Sunday) are the days on which the window From–To starts;
// a window over midnight ends on the next day. Weekend keeps Saturday and
// Sunday quiet all day. UptimeAlways reports outages of uptime checks
// even in quiet hours.
type Quiet struct {
	Weekdays     []int  `json:"weekdays"`
	From         string `json:"from"`
	To           string `json:"to"`
	Weekend      bool   `json:"weekend"`
	UptimeAlways bool   `json:"uptimeAlways"`
}

// minutes parses "HH:MM".
func minutes(s string) (int, error) {
	h, m, ok := strings.Cut(s, ":")
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if !ok || err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, fmt.Errorf("uhrzeit %q: erwartet HH:MM", s)
	}
	return hh*60 + mm, nil
}

// Validate checks the times and days.
func (q Quiet) Validate() error {
	if q.From != "" || q.To != "" {
		if _, err := minutes(q.From); err != nil {
			return err
		}
		if _, err := minutes(q.To); err != nil {
			return err
		}
	}
	for _, d := range q.Weekdays {
		if d < 1 || d > 7 {
			return fmt.Errorf("wochentag %d: erwartet 1 (Montag) bis 7 (Sonntag)", d)
		}
	}
	return nil
}

func isoDay(t time.Time) int {
	d := int(t.Weekday())
	if d == 0 {
		return 7
	}
	return d
}

// Active reports whether t (in the location the quiet hours are meant
// in) lies in the quiet hours.
func (q Quiet) Active(t time.Time) bool {
	day := isoDay(t)
	if q.Weekend && day >= 6 {
		return true
	}
	from, err1 := minutes(q.From)
	to, err2 := minutes(q.To)
	if err1 != nil || err2 != nil || from == to {
		return false
	}
	now := t.Hour()*60 + t.Minute()
	if from < to {
		return slices.Contains(q.Weekdays, day) && now >= from && now < to
	}
	prev := day - 1
	if prev == 0 {
		prev = 7
	}
	return (slices.Contains(q.Weekdays, day) && now >= from) || (slices.Contains(q.Weekdays, prev) && now < to)
}

// Rule is what the state machine needs of an alert rule.
type Rule struct {
	Operator  string
	Threshold float64
	Duration  time.Duration
	Steps     []Step
	// Quiet hours; nil without.
	Quiet *Quiet
	// Uptime marks rules on uptime checks (Quiet.UptimeAlways applies).
	Uptime bool
}

// Breached reports whether v crosses the threshold.
func (r Rule) Breached(v float64) bool {
	if r.Operator == OpLess {
		return v < r.Threshold
	}
	return v > r.Threshold
}

// QuietAt reports whether notifications of the rule are held back at t.
func (r Rule) QuietAt(t time.Time) bool {
	if r.Quiet == nil || (r.Uptime && r.Quiet.UptimeAlways) {
		return false
	}
	return r.Quiet.Active(t)
}

// State is the state of a rule for one subject.
type State struct {
	Phase        string
	PendingSince time.Time
	FiringSince  time.Time
	// Level is the number of escalation steps reached, Notified the number
	// already sent.
	Level        int
	Notified     int
	Acknowledged bool
	Value        float64
}

// Action kinds.
const (
	ActionFire     = "fire"
	ActionEscalate = "escalate"
	ActionResolve  = "resolve"
)

// Action is a notification the caller sends: Steps are the indices of the
// rule's steps whose channels get it.
type Action struct {
	Kind  string
	Steps []int
}

// stepsReached returns how many steps are due after firing for elapsed.
func stepsReached(steps []Step, elapsed time.Duration) int {
	n := 0
	for i, s := range steps {
		if i == 0 || elapsed >= time.Duration(s.AfterMinutes)*time.Minute {
			n = i + 1
			continue
		}
		break
	}
	return n
}

// Evaluate advances the state with a new value at now. ok false means
// there is no value (host offline, no data): the state stays as it is.
func Evaluate(r Rule, s State, value float64, ok bool, now time.Time) (State, []Action) {
	if !ok {
		return s, nil
	}
	breach := r.Breached(value)
	if s.Phase == "" {
		s.Phase = PhaseOK
	}
	s.Value = value
	if !breach {
		var acts []Action
		if s.Phase == PhaseFiring && s.Notified > 0 {
			acts = append(acts, Action{Kind: ActionResolve, Steps: seq(0, s.Notified)})
		}
		return State{Phase: PhaseOK, Value: value}, acts
	}
	if s.Phase == PhaseOK {
		s = State{Phase: PhasePending, PendingSince: now, Value: value}
	}
	if s.Phase == PhasePending && now.Sub(s.PendingSince) >= r.Duration {
		s.Phase, s.FiringSince = PhaseFiring, now
	}
	if s.Phase != PhaseFiring {
		return s, nil
	}
	if !s.Acknowledged {
		if n := stepsReached(r.Steps, now.Sub(s.FiringSince)); n > s.Level {
			s.Level = n
		}
	}
	if s.Notified >= s.Level || r.QuietAt(now) {
		return s, nil
	}
	kind := ActionEscalate
	if s.Notified == 0 {
		kind = ActionFire
	}
	act := Action{Kind: kind, Steps: seq(s.Notified, s.Level)}
	s.Notified = s.Level
	return s, []Action{act}
}

func seq(from, to int) []int {
	out := make([]int, 0, to-from)
	for i := from; i < to; i++ {
		out = append(out, i)
	}
	return out
}
