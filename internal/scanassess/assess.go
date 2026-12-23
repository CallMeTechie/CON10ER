// Package scanassess says in plain words what a scan result means: nothing to
// do, act soon or act now, why, and what to do next. Rules gives a fixed,
// traceable answer from facts of the server; prompt.go and answer.go let a
// language model word it more closely to the case. The rules are the floor:
// a model may be more careful than them, never less.
package scanassess

import (
	"slices"
	"strings"
	"time"
)

// Verdict is the outcome of an assessment.
type Verdict string

// Verdicts, mildest first.
const (
	None Verdict = "none"
	Soon Verdict = "soon"
	Now  Verdict = "now"
)

// Rank orders verdicts (-1: unknown).
func (v Verdict) Rank() int { return slices.Index([]Verdict{None, Soon, Now}, v) }

// Headline names the verdict more precisely; the interface has a text for each.
type Headline string

// Headlines.
const (
	HeadNone   Headline = "none"   // Nichts zu tun
	HeadUpdate Headline = "update" // Bald aktualisieren
	HeadCheck  Headline = "check"  // Bald prüfen
	HeadFix    Headline = "fix"    // Bald beheben
	HeadNow    Headline = "now"    // Jetzt handeln
	HeadOld    Headline = "old"    // Neuerer Scan vorhanden
)

// Scope is what was scanned.
type Scope string

// Scopes.
const (
	Image      Scope = "image"
	Host       Scope = "host"
	Kubernetes Scope = "kubernetes"
)

// Usage tells whether containers use the scanned image.
type Usage string

// Usages.
const (
	Running      Usage = "running"
	Stopped      Usage = "stopped"
	Unused       Usage = "unused"
	UsageUnknown Usage = "unknown"
)

// Exposure tells whether a container of the image can be reached from outside.
type Exposure string

// Exposures.
const (
	Public          Exposure = "public"
	Internal        Exposure = "internal"
	ExposureUnknown Exposure = "unknown"
)

// Update tells whether a newer image is known.
type Update string

// Updates. NoUpdate means: no newer image under the same tag.
const (
	UpdateAvailable Update = "available"
	NoUpdate        Update = "none"
	UpdateUnknown   Update = "unknown"
)

// Counts are findings per severity.
type Counts struct {
	Critical int `json:"critical"`
	High     int `json:"high"`
	Medium   int `json:"medium"`
	Low      int `json:"low"` // including negligible and unknown ones
}

// Minus takes o away.
func (c Counts) Minus(o Counts) Counts {
	return Counts{Critical: max(c.Critical-o.Critical, 0), High: max(c.High-o.High, 0), Medium: max(c.Medium-o.Medium, 0), Low: max(c.Low-o.Low, 0)}
}

// Add counts one finding of severity sev.
func (c *Counts) Add(sev string) {
	switch strings.ToLower(sev) {
	case "critical":
		c.Critical++
	case "high":
		c.High++
	case "medium":
		c.Medium++
	default:
		c.Low++
	}
}

// Total adds all severities.
func (c Counts) Total() int { return c.Critical + c.High + c.Medium + c.Low }

// Limits of the rules in days.
const (
	StaleScanDays = 30 // an older scan says little about today
	StaleDBDays   = 14 // the scanner knew only older vulnerabilities
)

// Facts is everything the rules look at.
type Facts struct {
	Scope   Scope
	Found   Counts
	Fixable Counts // images only: findings with a fixed version
	// Excepted findings are excluded by exceptions and not part of the counts;
	// ExceptedUntil is when the first of them counts again.
	Excepted      int
	ExceptedUntil time.Time
	Usage         Usage
	// Changed: the container of this tag runs another state of the image than
	// the scanned one.
	Changed  bool
	Exposure Exposure
	Update   Update
	// ScanAgeDays is the age of the scan now, DBAgeDays the age of the
	// scanner's database when it ran (-1: unknown).
	ScanAgeDays int
	DBAgeDays   int
	// NewerScan: this image name was scanned again later on the same host.
	NewerScan bool
}

func (f Facts) inUse() bool     { return f.Usage == Running || f.Usage == UsageUnknown }
func (f Facts) staleScan() bool { return f.ScanAgeDays > StaleScanDays }
func (f Facts) staleDB() bool   { return f.DBAgeDays > StaleDBDays }

// rule is one line of the fixed rules; the first that matches decides.
type rule struct {
	id      string
	verdict Verdict
	match   func(Facts) bool
}

// RuleOld is the rule for a scan whose image state is gone: a newer scan
// tells what counts.
const RuleOld = "superseded"

// imageRules, most urgent first. An unknown usage counts as running, an
// unknown exposure as reachable.
var imageRules = []rule{
	{RuleOld, None, func(f Facts) bool { return f.NewerScan && (f.Changed || f.Usage == Stopped || f.Usage == Unused) }},
	{"critical_fixable", Now, func(f Facts) bool { return f.inUse() && f.Fixable.Critical > 0 }},
	{"high_fixable", Soon, func(f Facts) bool { return f.inUse() && f.Fixable.High > 0 }},
	{"newer_image", Soon, func(f Facts) bool {
		return f.inUse() && f.Update == UpdateAvailable && f.Found.Critical+f.Found.High > 0
	}},
	{"critical_open", Soon, func(f Facts) bool { return f.inUse() && f.Found.Critical > 0 && f.Exposure != Internal }},
	{"changed", Soon, func(f Facts) bool { return f.inUse() && f.Changed && !f.NewerScan }},
	{"stale", Soon, func(f Facts) bool { return f.inUse() && (f.staleScan() || f.staleDB()) && !f.NewerScan }},
	{"stopped_critical", Soon, func(f Facts) bool { return f.Usage == Stopped && f.Fixable.Critical > 0 }},
	{"clean", None, func(f Facts) bool { return f.Found.Total() == 0 }},
	{"unused", None, func(f Facts) bool { return f.Usage == Unused }},
	{"stopped", None, func(f Facts) bool { return f.Usage == Stopped }},
	{"no_fix", None, func(f Facts) bool { return f.Found.Critical+f.Found.High > 0 }},
	{"minor", None, func(Facts) bool { return true }},
}

// moduleRules are for the host check and the Kubernetes check: every finding
// is a setting somebody can change.
var moduleRules = []rule{
	{"module_critical", Now, func(f Facts) bool { return f.Found.Critical > 0 }},
	{"module_high", Soon, func(f Facts) bool { return f.Found.High > 0 }},
	{"module_stale", Soon, func(f Facts) bool { return f.staleScan() }},
	{"module_clean", None, func(f Facts) bool { return f.Found.Total() == 0 }},
	{"module_minor", None, func(Facts) bool { return true }},
}

func pick(f Facts) rule {
	list := imageRules
	if f.Scope != Image {
		list = moduleRules
	}
	return list[slices.IndexFunc(list, func(r rule) bool { return r.match(f) })]
}

// Assessment is an answer: the verdict, why, and at most three steps.
type Assessment struct {
	Verdict Verdict  `json:"verdict"`
	Why     []string `json:"why"`
	Steps   []string `json:"steps"`
	// Uncertainty says what is not known (model answers only).
	Uncertainty string `json:"uncertainty,omitempty"`
}

// Floor is the mildest verdict allowed for f.
func Floor(f Facts) Verdict { return pick(f).verdict }

// RuleID names the rule that decided.
func RuleID(f Facts) string { return pick(f).id }

// Rules assesses f with the fixed rules, in lang (de or en).
func Rules(f Facts, lang string) Assessment {
	r := pick(f)
	why, steps := texts(r.id, f, lang)
	return Assessment{Verdict: r.verdict, Why: why, Steps: steps}
}

// HeadlineOf words v for f.
func HeadlineOf(f Facts, v Verdict) Headline {
	switch {
	case v == Now:
		return HeadNow
	case v != Soon && RuleID(f) == RuleOld:
		return HeadOld
	case v != Soon:
		return HeadNone
	case f.Scope != Image:
		return HeadFix
	case f.Fixable.Critical+f.Fixable.High > 0 || f.Update == UpdateAvailable:
		return HeadUpdate
	}
	return HeadCheck
}

// Snapshot is the part of the facts that changes after a scan. It is stored
// with a model's answer.
type Snapshot struct {
	Usage    Usage    `json:"usage"`
	Exposure Exposure `json:"exposure"`
	Update   Update   `json:"update"`
	Changed  bool     `json:"changed"`
	// Found changes with exceptions of the host and Kubernetes checks.
	Found Counts `json:"found"`
}

// SnapshotOf takes the changing facts of f.
func SnapshotOf(f Facts) Snapshot {
	return Snapshot{Usage: f.Usage, Exposure: f.Exposure, Update: f.Update, Changed: f.Changed, Found: f.Found}
}

// Holds reports whether an answer with verdict v, given when the facts were
// s, still fits f. Something unknown at one of the two times is no change.
func (s Snapshot) Holds(f Facts, v Verdict) bool {
	now := SnapshotOf(f)
	differ := func(a, b, unknown string) bool { return a != b && a != unknown && b != unknown && a != "" && b != "" }
	return v.Rank() >= Floor(f).Rank() && s.Found == f.Found &&
		!differ(string(s.Usage), string(now.Usage), string(UsageUnknown)) &&
		!differ(string(s.Exposure), string(now.Exposure), string(ExposureUnknown)) &&
		!differ(string(s.Update), string(now.Update), string(UpdateUnknown)) &&
		(f.Usage == UsageUnknown || s.Changed == now.Changed)
}
