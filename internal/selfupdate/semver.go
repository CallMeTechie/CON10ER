// Package selfupdate finds, verifies and installs new releases of CON10ER:
// GitHub releases of CallMeTechie/CON10ER, keyless cosign signatures
// (Sigstore bundles) and the installation as container or binary.
package selfupdate

import (
	"strconv"
	"strings"
)

// Version is a parsed semantic version (major.minor.patch[-pre][+build]).
type Version struct {
	Major, Minor, Patch int
	Pre                 []string
	raw                 string
}

// ParseVersion parses "1.2.3", "v1.2.3-rc.1" or "1.2.3+build". ok is false
// for anything else (e.g. "dev").
func ParseVersion(s string) (Version, bool) {
	v := Version{raw: strings.TrimPrefix(strings.TrimSpace(s), "v")}
	core := v.raw
	if i := strings.IndexByte(core, '+'); i >= 0 {
		core = core[:i]
	}
	if i := strings.IndexByte(core, '-'); i >= 0 {
		pre := core[i+1:]
		core = core[:i]
		if pre == "" {
			return Version{}, false
		}
		v.Pre = strings.Split(pre, ".")
		for _, p := range v.Pre {
			if p == "" {
				return Version{}, false
			}
		}
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return Version{}, false
	}
	nums := [3]int{}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || (len(p) > 1 && p[0] == '0') {
			return Version{}, false
		}
		nums[i] = n
	}
	v.Major, v.Minor, v.Patch = nums[0], nums[1], nums[2]
	return v, true
}

// String returns the version without "v" prefix.
func (v Version) String() string { return v.raw }

// Prerelease reports whether v has a pre-release part.
func (v Version) Prerelease() bool { return len(v.Pre) > 0 }

// Compare returns -1, 0 or 1 following the semver precedence rules (build
// metadata is ignored).
func (v Version) Compare(o Version) int {
	for _, d := range [3]int{v.Major - o.Major, v.Minor - o.Minor, v.Patch - o.Patch} {
		if d != 0 {
			return sign(d)
		}
	}
	switch {
	case len(v.Pre) == 0 && len(o.Pre) == 0:
		return 0
	case len(v.Pre) == 0:
		return 1
	case len(o.Pre) == 0:
		return -1
	}
	for i := 0; i < len(v.Pre) && i < len(o.Pre); i++ {
		a, b := v.Pre[i], o.Pre[i]
		an, aerr := strconv.Atoi(a)
		bn, berr := strconv.Atoi(b)
		switch {
		case aerr == nil && berr == nil:
			if an != bn {
				return sign(an - bn)
			}
		case aerr == nil:
			return -1
		case berr == nil:
			return 1
		default:
			if c := strings.Compare(a, b); c != 0 {
				return c
			}
		}
	}
	return sign(len(v.Pre) - len(o.Pre))
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}

// Newer reports whether candidate is a newer version than current. An
// unparsable current version (development build) is never updated
// automatically.
func Newer(candidate, current string) bool {
	c, ok1 := ParseVersion(candidate)
	cur, ok2 := ParseVersion(current)
	return ok1 && ok2 && c.Compare(cur) > 0
}
