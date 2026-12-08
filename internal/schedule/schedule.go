// Package schedule parses cron expressions for jobs, computes their next
// run times in a time zone, adds a stable per-job jitter and renders a
// plain-language preview in German or English.
//
// Expressions use the standard five fields (minute hour day-of-month month
// day-of-week) or one of the descriptors @yearly, @annually, @monthly,
// @weekly, @daily, @midnight and @hourly. A seconds field, @every and
// TZ=/CRON_TZ= prefixes are not accepted: the finest granularity is one
// minute and the time zone is passed separately. Day-of-week 7 is accepted
// as Sunday.
//
// Run times are wall-clock times in the schedule's time zone. A run whose
// local time does not exist because clocks are put forward for daylight
// saving time is skipped for that day; a run in the repeated hour when
// clocks go back fires once.
package schedule

import (
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

var parser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// Schedule is a parsed cron expression bound to a time zone. The zero value
// is not usable; create one with Parse.
type Schedule struct {
	expr   string
	loc    *time.Location
	spec   *cron.SpecSchedule
	offset time.Duration // jitter, fixed per key
}

// ParseLocation validates a time zone name. An empty name means UTC. "Local"
// is refused because it depends on the server's configuration.
func ParseLocation(tz string) (*time.Location, error) {
	tz = strings.TrimSpace(tz)
	if tz == "" || tz == "UTC" {
		return time.UTC, nil
	}
	if tz == "Local" {
		return nil, errors.New("time zone \"Local\" is not allowed; use an IANA name such as Europe/Berlin")
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("unknown time zone %q", tz)
	}
	return loc, nil
}

// Parse validates expr and tz. It fails for malformed expressions,
// expressions that never fire, and unknown time zones.
func Parse(expr, tz string) (Schedule, error) {
	expr = normalize(expr)
	if expr == "" {
		return Schedule{}, errors.New("empty cron expression")
	}
	upper := strings.ToUpper(expr)
	if strings.HasPrefix(upper, "TZ=") || strings.HasPrefix(upper, "CRON_TZ=") {
		return Schedule{}, errors.New("time zone prefixes are not allowed in the expression; set the time zone separately")
	}
	if strings.HasPrefix(expr, "@every") {
		return Schedule{}, errors.New("@every is not supported; use a five-field expression such as */15 * * * *")
	}
	if !strings.HasPrefix(expr, "@") && len(strings.Fields(expr)) != 5 {
		return Schedule{}, fmt.Errorf("cron expression needs 5 fields (minute hour day month weekday), got %d", len(strings.Fields(expr)))
	}
	loc, err := ParseLocation(tz)
	if err != nil {
		return Schedule{}, err
	}
	s, err := parser.Parse(expr)
	if err != nil {
		return Schedule{}, fmt.Errorf("invalid cron expression: %w", err)
	}
	spec, ok := s.(*cron.SpecSchedule)
	if !ok {
		return Schedule{}, errors.New("unsupported cron expression")
	}
	spec.Location = loc
	sch := Schedule{expr: expr, loc: loc, spec: spec}
	// robfig/cron gives up after five years without a match.
	if sch.spec.Next(time.Now()).IsZero() {
		return Schedule{}, errors.New("cron expression never fires")
	}
	return sch, nil
}

// normalize collapses whitespace and lowercases descriptors.
func normalize(expr string) string {
	expr = strings.Join(strings.Fields(expr), " ")
	if strings.HasPrefix(expr, "@") {
		return strings.ToLower(expr)
	}
	f := strings.Fields(expr)
	if len(f) == 5 {
		f[4] = sundaySeven(f[4])
		expr = strings.Join(f, " ")
	}
	return expr
}

// sundaySeven rewrites the day-of-week value 7 (Sunday, as allowed by most
// cron implementations) to 0, which robfig/cron understands.
func sundaySeven(dow string) string {
	parts := strings.Split(dow, ",")
	for i, p := range parts {
		switch {
		case p == "7":
			parts[i] = "0"
		case strings.HasSuffix(p, "-7") && !strings.Contains(p, "/"):
			from := strings.TrimSuffix(p, "-7")
			if from == "7" {
				parts[i] = "0"
			} else {
				parts[i] = from + "-6,0"
			}
		}
	}
	return strings.Join(parts, ",")
}

// Expr returns the normalized expression.
func (s Schedule) Expr() string { return s.expr }

// Location returns the time zone the schedule is evaluated in.
func (s Schedule) Location() *time.Location { return s.loc }

// Jitter returns the fixed offset added to every run time.
func (s Schedule) Jitter() time.Duration { return s.offset }

// WithJitter returns a copy whose run times are shifted by a fixed offset in
// [0, max) derived from key (e.g. the job ID). The offset is the same on
// every call and every server restart, so runs do not drift, while jobs with
// the same expression are spread out. max should be well below the interval
// of the schedule; values <= 0 remove the jitter.
func (s Schedule) WithJitter(maxJitter time.Duration, key string) Schedule {
	s.offset = JitterFor(key, maxJitter)
	return s
}

// JitterFor returns the deterministic offset in [0, max) for key, rounded
// down to whole seconds.
func JitterFor(key string, maxJitter time.Duration) time.Duration {
	if maxJitter < time.Second {
		return 0
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(key))
	secs := int64(maxJitter / time.Second)
	// The top bit is dropped so the value always fits into an int64.
	off := int64((h.Sum64() >> 1) % uint64(secs)) // #nosec G115 -- secs > 0, result < secs
	return time.Duration(off) * time.Second
}

// Next returns the first run time strictly after after, in the schedule's
// time zone, including the jitter. It returns the zero time if there is
// none within five years.
func (s Schedule) Next(after time.Time) time.Time {
	if s.spec == nil {
		return time.Time{}
	}
	// The base time is the next cron match after (after - offset), so that
	// base + offset > after and no run inside the jitter window is skipped.
	base := s.spec.Next(after.Add(-s.offset))
	if base.IsZero() {
		return base
	}
	return base.Add(s.offset).In(s.loc)
}

// NextN returns up to n consecutive run times after after.
func (s Schedule) NextN(after time.Time, n int) []time.Time {
	out := make([]time.Time, 0, max(n, 0))
	t := after
	for range n {
		t = s.Next(t)
		if t.IsZero() {
			break
		}
		out = append(out, t)
	}
	return out
}
