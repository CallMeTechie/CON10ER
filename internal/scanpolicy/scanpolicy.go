// Package scanpolicy decides whether the findings of the images of a stack
// allow a deploy.
//
// A policy assigns an action (show, warn, block) to three finding classes:
// critical findings with an available fix, critical findings without a fix
// and high findings with a fix (the latter only from a threshold on). The
// most specific enabled policy applies: one for the stack, then the most
// specific label policy that matches the host, then the default policy.
// Active exceptions take single findings out of the evaluation.
package scanpolicy

import (
	"slices"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/labels"
	"github.com/callmetechie/con10er/internal/store"
)

// Finding classes.
const (
	ClassCriticalFixed   = "critical_fixed"
	ClassCriticalUnfixed = "critical_unfixed"
	ClassHighFixed       = "high_fixed"
)

// Decisions.
const (
	Allow = "allow"
	Warn  = "warn"
	Block = "block"
)

// ValidAction reports whether a is a policy action.
func ValidAction(a string) bool {
	return a == store.ScanActionShow || a == store.ScanActionWarn || a == store.ScanActionBlock
}

func rank(a string) int {
	switch a {
	case store.ScanActionWarn:
		return 1
	case store.ScanActionBlock:
		return 2
	}
	return 0
}

// Select returns the policy that applies to a stack on a host with the
// given labels. ok is false if no enabled policy applies.
func Select(policies []store.ScanPolicy, stackID string, hostLabels []string) (store.ScanPolicy, bool) {
	var (
		best      store.ScanPolicy
		bestScore = -1
	)
	for _, p := range policies {
		if !p.Enabled {
			continue
		}
		score := -1
		switch p.Scope {
		case store.ScanScopeStack:
			if p.StackID == stackID && stackID != "" {
				score = 1 << 20
			}
		case store.ScanScopeLabel:
			sel, err := labels.ParseSelector(p.Label)
			if err == nil && !sel.Empty() && sel.Matches(hostLabels) {
				score = 1 + sel.Specificity()
			}
		case store.ScanScopeDefault:
			score = 0
		}
		if score > bestScore || (score == bestScore && score >= 0 && p.ID < best.ID) {
			best, bestScore = p, score
		}
	}
	return best, bestScore >= 0
}

// Finding is one finding of an image.
type Finding struct {
	VulnID           string
	Severity         string // "Critical", "High", ...
	PkgName          string
	InstalledVersion string
	FixedVersion     string
}

// Image is the scan state of one image of a stack.
type Image struct {
	Service  string
	Image    string
	Findings []Finding
}

// Item is a finding that counts for the decision.
type Item struct {
	Finding
	Image   string
	Service string
	Class   string
	Action  string // warn or block
}

// Result is the outcome of an evaluation.
type Result struct {
	Decision string
	// Items are the findings whose class is set to warn or block, most
	// severe action first.
	Items []Item
	// Excepted counts findings skipped because of an active exception.
	Excepted int
	// ClassCounts counts findings per class (after exceptions).
	ClassCounts map[string]int
}

// Class returns the class of a finding, or "" if no class covers it.
func Class(f Finding) string {
	fixed := strings.TrimSpace(f.FixedVersion) != ""
	switch strings.ToLower(f.Severity) {
	case "critical":
		if fixed {
			return ClassCriticalFixed
		}
		return ClassCriticalUnfixed
	case "high":
		if fixed {
			return ClassHighFixed
		}
	}
	return ""
}

// ActionFor returns the action of a policy for a class.
func ActionFor(p store.ScanPolicy, class string) string {
	switch class {
	case ClassCriticalFixed:
		return p.CriticalFixed
	case ClassCriticalUnfixed:
		return p.CriticalUnfixed
	case ClassHighFixed:
		return p.HighFixed
	}
	return store.ScanActionShow
}

// ImageMatches reports whether an exception image covers ref. An exception
// without tag or digest covers every tag of the repository.
func ImageMatches(exceptionImage, ref string) bool {
	if strings.EqualFold(exceptionImage, ref) {
		return true
	}
	repo := repository(ref)
	return !hasTag(exceptionImage) && strings.EqualFold(normalizeRepo(exceptionImage), normalizeRepo(repo))
}

func hasTag(ref string) bool {
	if strings.Contains(ref, "@") {
		return true
	}
	slash := strings.LastIndex(ref, "/")
	return strings.Contains(ref[slash+1:], ":")
}

func repository(ref string) string {
	if i := strings.Index(ref, "@"); i >= 0 {
		ref = ref[:i]
	}
	slash := strings.LastIndex(ref, "/")
	if i := strings.LastIndex(ref, ":"); i > slash {
		ref = ref[:i]
	}
	return ref
}

func normalizeRepo(r string) string {
	r = strings.TrimPrefix(r, "docker.io/")
	return strings.TrimPrefix(r, "library/")
}

// Active reports whether an exception is in force at now.
func Active(x store.ScanException, now time.Time) bool { return now.Before(x.ExpiresAt) }

// Covers reports whether an active exception covers a finding of an image.
func Covers(x store.ScanException, f Finding, image string, now time.Time) bool {
	if x.Module != "" && x.Module != store.ExceptionImages {
		return false
	}
	if !Active(x, now) || !strings.EqualFold(x.VulnID, f.VulnID) || !ImageMatches(x.Image, image) {
		return false
	}
	return x.Package == "" || strings.EqualFold(x.Package, f.PkgName)
}

// Excepted reports whether an active exception covers a finding of an image,
// and until when: the last one that covers it counts.
func Excepted(exceptions []store.ScanException, f Finding, image string, now time.Time) (until time.Time, ok bool) {
	for _, x := range exceptions {
		if Covers(x, f, image, now) {
			ok = true
			if x.ExpiresAt.After(until) {
				until = x.ExpiresAt
			}
		}
	}
	return until, ok
}

// Evaluate applies a policy to the images of a stack.
func Evaluate(p store.ScanPolicy, images []Image, exceptions []store.ScanException, now time.Time) Result {
	res := Result{Decision: Allow, ClassCounts: map[string]int{}}
	var candidates []Item
	for _, im := range images {
		seen := map[string]bool{}
		for _, f := range im.Findings {
			class := Class(f)
			if class == "" {
				continue
			}
			key := f.VulnID + "\x00" + f.PkgName + "\x00" + f.InstalledVersion
			if seen[key] {
				continue
			}
			seen[key] = true
			if _, ok := Excepted(exceptions, f, im.Image, now); ok {
				res.Excepted++
				continue
			}
			res.ClassCounts[class]++
			act := ActionFor(p, class)
			if rank(act) == 0 {
				continue
			}
			candidates = append(candidates, Item{Finding: f, Image: im.Image, Service: im.Service, Class: class, Action: act})
		}
	}
	threshold := max(p.HighThreshold, 1)
	for _, it := range candidates {
		if it.Class == ClassHighFixed && res.ClassCounts[ClassHighFixed] < threshold {
			continue
		}
		res.Items = append(res.Items, it)
		if rank(it.Action) > rank(res.Decision) {
			if it.Action == store.ScanActionBlock {
				res.Decision = Block
			} else {
				res.Decision = Warn
			}
		}
	}
	slices.SortStableFunc(res.Items, func(a, b Item) int {
		if d := rank(b.Action) - rank(a.Action); d != 0 {
			return d
		}
		return strings.Compare(a.Class, b.Class)
	})
	return res
}
