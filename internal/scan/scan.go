// Package scan runs vulnerability scanners (Grype, Trivy) as containers on a
// Docker host and normalizes their results.
//
// The scanner container gets the Docker socket mounted, so it reads the
// image straight from the local daemon (nothing is uploaded or pulled from a
// registry), and a named volume as cache for its vulnerability database.
// Its JSON report is read from stdout and converted into Findings.
package scan

import (
	"cmp"
	"slices"
	"strings"
)

// Severity of a finding, normalized across scanners.
type Severity string

// Severities in ascending order.
const (
	SeverityUnknown    Severity = "unknown"
	SeverityNegligible Severity = "negligible"
	SeverityLow        Severity = "low"
	SeverityMedium     Severity = "medium"
	SeverityHigh       Severity = "high"
	SeverityCritical   Severity = "critical"
)

// ParseSeverity maps scanner severities ("HIGH", "Negligible", …) to a
// Severity; anything unrecognised is SeverityUnknown.
func ParseSeverity(s string) Severity {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "negligible":
		return SeverityNegligible
	case "low":
		return SeverityLow
	case "medium", "moderate":
		return SeverityMedium
	case "high", "important":
		return SeverityHigh
	case "critical":
		return SeverityCritical
	}
	return SeverityUnknown
}

// Rank orders severities: unknown 0 … critical 5.
func (s Severity) Rank() int {
	switch s {
	case SeverityNegligible:
		return 1
	case SeverityLow:
		return 2
	case SeverityMedium:
		return 3
	case SeverityHigh:
		return 4
	case SeverityCritical:
		return 5
	}
	return 0
}

// Finding is one vulnerability in one package.
type Finding struct {
	VulnID           string   `json:"vulnId"`
	PkgName          string   `json:"pkgName"`
	PkgType          string   `json:"pkgType"` // deb, apk, rpm, go-module, npm, …
	InstalledVersion string   `json:"installedVersion"`
	FixedVersion     string   `json:"fixedVersion,omitempty"` // comma-separated if several
	Severity         Severity `json:"severity"`
	Title            string   `json:"title,omitempty"`
	URL              string   `json:"url,omitempty"`
	Scanner          string   `json:"scanner"`
	// Location is where the package sits in the image, e.g. the binary a Go
	// module is compiled into (comma-separated if several).
	Location string `json:"location,omitempty"`
}

// Fixable reports whether a fixed version is known.
func (f Finding) Fixable() bool { return f.FixedVersion != "" }

// Counts holds a number per severity.
type Counts struct {
	Critical   int `json:"critical"`
	High       int `json:"high"`
	Medium     int `json:"medium"`
	Low        int `json:"low"`
	Negligible int `json:"negligible"`
	Unknown    int `json:"unknown"`
}

func (c *Counts) add(s Severity) {
	switch s {
	case SeverityCritical:
		c.Critical++
	case SeverityHigh:
		c.High++
	case SeverityMedium:
		c.Medium++
	case SeverityLow:
		c.Low++
	case SeverityNegligible:
		c.Negligible++
	default:
		c.Unknown++
	}
}

// Summary aggregates findings.
type Summary struct {
	Total           int    `json:"total"`
	Fixable         int    `json:"fixable"`
	BySeverity      Counts `json:"bySeverity"`
	FixableSeverity Counts `json:"fixableBySeverity"`
}

// Summarize counts findings per severity, overall and fixable.
func Summarize(findings []Finding) Summary {
	var s Summary
	for _, f := range findings {
		s.Total++
		s.BySeverity.add(f.Severity)
		if f.Fixable() {
			s.Fixable++
			s.FixableSeverity.add(f.Severity)
		}
	}
	return s
}

// Dedupe merges findings with the same (VulnID, PkgName, InstalledVersion),
// keeping the highest severity and the union of fixed versions, and sorts
// the result by severity (highest first), then ID and package.
func Dedupe(findings []Finding) []Finding {
	type key struct{ id, pkg, ver string }
	idx := map[key]int{}
	var out []Finding
	for _, f := range findings {
		k := key{f.VulnID, f.PkgName, f.InstalledVersion}
		i, ok := idx[k]
		if !ok {
			idx[k] = len(out)
			out = append(out, f)
			continue
		}
		cur := &out[i]
		if f.Severity.Rank() > cur.Severity.Rank() {
			cur.Severity = f.Severity
		}
		cur.FixedVersion = mergeVersions(cur.FixedVersion, f.FixedVersion)
		if cur.Title == "" {
			cur.Title = f.Title
		}
		if cur.URL == "" {
			cur.URL = f.URL
		}
		if cur.PkgType == "" {
			cur.PkgType = f.PkgType
		}
		cur.Location = mergeVersions(cur.Location, f.Location)
	}
	slices.SortStableFunc(out, func(a, b Finding) int {
		return cmp.Or(
			cmp.Compare(b.Severity.Rank(), a.Severity.Rank()),
			cmp.Compare(a.VulnID, b.VulnID),
			cmp.Compare(a.PkgName, b.PkgName),
			cmp.Compare(a.InstalledVersion, b.InstalledVersion),
		)
	})
	return out
}

func mergeVersions(a, b string) string {
	var vs []string
	for _, s := range []string{a, b} {
		for v := range strings.SplitSeq(s, ",") {
			if v = strings.TrimSpace(v); v != "" && !slices.Contains(vs, v) {
				vs = append(vs, v)
			}
		}
	}
	return strings.Join(vs, ", ")
}

// firstLine returns the first line of s, shortened to n bytes.
func firstLine(s string, n int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	if len(s) > n {
		cut := n
		for cut > 0 && s[cut]&0xC0 == 0x80 {
			cut--
		}
		s = strings.TrimSpace(s[:cut]) + "…"
	}
	return s
}
