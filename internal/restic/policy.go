package restic

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Policy is a retention policy for forget.
//
// Each Keep* field keeps that many of the newest snapshots per period; zero
// disables the rule. KeepWithin keeps all snapshots younger than a duration
// such as "7d", "1m" or "1y2m3d4h". Tags limits forget to snapshots that
// carry all of these tags, so one policy only touches the snapshots of its
// own job.
type Policy struct {
	KeepLast    int      `json:"keepLast,omitempty"`
	KeepHourly  int      `json:"keepHourly,omitempty"`
	KeepDaily   int      `json:"keepDaily,omitempty"`
	KeepWeekly  int      `json:"keepWeekly,omitempty"`
	KeepMonthly int      `json:"keepMonthly,omitempty"`
	KeepYearly  int      `json:"keepYearly,omitempty"`
	KeepWithin  string   `json:"keepWithin,omitempty"`
	Tags        []string `json:"tags,omitempty"`
}

var withinRe = regexp.MustCompile(`^(\d+y)?(\d+m)?(\d+d)?(\d+h)?$`)

// Validate checks the policy. A policy without any rule is rejected, because
// restic would refuse to forget anything.
func (p Policy) Validate() error {
	for name, v := range p.counts() {
		if v < 0 {
			return fmt.Errorf("%s must not be negative", name)
		}
	}
	if p.KeepWithin != "" && !withinRe.MatchString(p.KeepWithin) {
		return fmt.Errorf("invalid keep-within duration %q (use e.g. 7d, 1m, 1y2m3d4h)", p.KeepWithin)
	}
	if err := validateTags(p.Tags); err != nil {
		return err
	}
	if p.empty() {
		return errors.New("retention policy needs at least one keep rule")
	}
	return nil
}

func (p Policy) counts() map[string]int {
	return map[string]int{
		"keep-last": p.KeepLast, "keep-hourly": p.KeepHourly, "keep-daily": p.KeepDaily,
		"keep-weekly": p.KeepWeekly, "keep-monthly": p.KeepMonthly, "keep-yearly": p.KeepYearly,
	}
}

func (p Policy) empty() bool {
	return p.KeepLast == 0 && p.KeepHourly == 0 && p.KeepDaily == 0 && p.KeepWeekly == 0 &&
		p.KeepMonthly == 0 && p.KeepYearly == 0 && p.KeepWithin == ""
}

// Args returns the forget flags for the policy.
func (p Policy) Args() []string {
	var args []string
	add := func(flag string, v int) {
		if v > 0 {
			args = append(args, "--"+flag+"="+strconv.Itoa(v))
		}
	}
	add("keep-last", p.KeepLast)
	add("keep-hourly", p.KeepHourly)
	add("keep-daily", p.KeepDaily)
	add("keep-weekly", p.KeepWeekly)
	add("keep-monthly", p.KeepMonthly)
	add("keep-yearly", p.KeepYearly)
	if p.KeepWithin != "" {
		args = append(args, "--keep-within="+p.KeepWithin)
	}
	if len(p.Tags) > 0 {
		args = append(args, "--tag="+strings.Join(p.Tags, ","))
	}
	return args
}

// Describe returns a short human readable summary in German ("de") or
// English (anything else).
func (p Policy) Describe(lang string) string {
	type unit struct {
		n      int
		de, en string
	}
	units := []unit{
		{p.KeepHourly, "stündlich", "hourly"},
		{p.KeepDaily, "täglich", "daily"},
		{p.KeepWeekly, "wöchentlich", "weekly"},
		{p.KeepMonthly, "monatlich", "monthly"},
		{p.KeepYearly, "jährlich", "yearly"},
	}
	de := lang == "de"
	var parts []string
	if p.KeepLast > 0 {
		if de {
			parts = append(parts, fmt.Sprintf("letzte %d", p.KeepLast))
		} else {
			parts = append(parts, fmt.Sprintf("last %d", p.KeepLast))
		}
	}
	for _, u := range units {
		if u.n <= 0 {
			continue
		}
		if de {
			parts = append(parts, fmt.Sprintf("%d %s", u.n, u.de))
		} else {
			parts = append(parts, fmt.Sprintf("%d %s", u.n, u.en))
		}
	}
	if p.KeepWithin != "" {
		if de {
			parts = append(parts, "alle innerhalb "+p.KeepWithin)
		} else {
			parts = append(parts, "all within "+p.KeepWithin)
		}
	}
	if len(parts) == 0 {
		if de {
			return "keine Regel"
		}
		return "no rule"
	}
	return strings.Join(parts, ", ")
}

var tagRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:=@+-]{0,127}$`)

// validateTags checks tags; commas would split a tag in restic's flag.
func validateTags(tags []string) error {
	for _, t := range tags {
		if !tagRe.MatchString(t) {
			return fmt.Errorf("invalid tag %q", t)
		}
	}
	return nil
}

// ValidateTags checks snapshot tags as Backup, Snapshots and Policy accept
// them (no commas, which would split a tag in restic's flags).
func ValidateTags(tags []string) error { return validateTags(tags) }
