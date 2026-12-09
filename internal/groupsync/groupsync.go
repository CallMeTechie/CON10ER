// Package groupsync maps groups reported by an external identity provider
// (OIDC claims, LDAP groups) to role bindings and local group memberships,
// and computes the changes needed to bring a user's synced state up to date.
//
// The package is pure: it neither reads nor writes the database. Items that
// sync creates must be stored with their source so that later syncs only
// ever touch what an earlier sync of the same source created; manual
// assignments are never removed.
package groupsync

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Source of a binding or membership.
const (
	// SourceLocal marks items created by an administrator. Sync never
	// removes them.
	SourceLocal = "local"
	// SourceExternal marks items created by sync. Use ExternalSource to
	// scope them to one identity provider.
	SourceExternal = "external"
)

// ExternalSource returns the source tag for items synced from one identity
// provider ("external:<id>"), or SourceExternal for an empty id.
func ExternalSource(providerID string) string {
	if providerID == "" {
		return SourceExternal
	}
	return SourceExternal + ":" + providerID
}

// IsExternal reports whether source was produced by ExternalSource.
func IsExternal(source string) bool {
	return source == SourceExternal || strings.HasPrefix(source, SourceExternal+":")
}

// Mapping maps an external group to a role binding and/or a local group.
type Mapping struct {
	// ExternalGroup is an exact group name or a glob: '*' matches any run of
	// characters (including '/'), '?' one character, '\' escapes the next.
	ExternalGroup string
	// IgnoreCase compares group names case-insensitively (typical for LDAP).
	IgnoreCase bool
	// Role is granted when set; globally, or for EnvironmentID if set.
	Role          string
	EnvironmentID string
	// LocalGroup makes the user a member of this local group when set.
	LocalGroup string
}

// ErrInvalidMapping is returned by Validate.
var ErrInvalidMapping = errors.New("groupsync: invalid mapping")

// Validate checks a mapping.
func (m Mapping) Validate() error {
	if strings.TrimSpace(m.ExternalGroup) == "" {
		return fmt.Errorf("%w: external group is required", ErrInvalidMapping)
	}
	trimmed := strings.TrimRight(m.ExternalGroup, `\`)
	if (len(m.ExternalGroup)-len(trimmed))%2 == 1 {
		return fmt.Errorf("%w: pattern ends with an escape character", ErrInvalidMapping)
	}
	if m.Role == "" && m.LocalGroup == "" {
		return fmt.Errorf("%w: role or local group is required", ErrInvalidMapping)
	}
	if m.EnvironmentID != "" && m.Role == "" {
		return fmt.Errorf("%w: environment requires a role", ErrInvalidMapping)
	}
	return nil
}

// Matches reports whether the mapping applies to the external group.
func (m Mapping) Matches(group string) bool {
	pattern := m.ExternalGroup
	if m.IgnoreCase {
		pattern, group = strings.ToLower(pattern), strings.ToLower(group)
	}
	return Match(pattern, group)
}

// Match reports whether name matches the glob pattern ('*', '?', '\'
// escape). Unlike path.Match, '*' also matches '/', so "/team/*" covers
// nested Keycloak groups.
func Match(pattern, name string) bool {
	p, n := []rune(pattern), []rune(name)
	// Iterative matcher with single-star backtracking (linear in practice,
	// no exponential blow-up on hostile patterns).
	pi, ni := 0, 0
	starP, starN := -1, 0
	for ni < len(n) {
		if pi < len(p) {
			switch c := p[pi]; c {
			case '*':
				starP, starN = pi, ni
				pi++
				continue
			case '?':
				pi++
				ni++
				continue
			case '\\':
				if pi+1 < len(p) && p[pi+1] == n[ni] {
					pi += 2
					ni++
					continue
				}
			default:
				if c == n[ni] {
					pi++
					ni++
					continue
				}
			}
		}
		if starP < 0 {
			return false
		}
		starN++
		pi, ni = starP+1, starN
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

// Binding is a role granted globally (EnvironmentID "") or for one
// environment. It converts directly to auth.Binding.
type Binding struct {
	Role          string
	EnvironmentID string
}

func compareBinding(a, b Binding) int {
	return cmp.Or(cmp.Compare(a.Role, b.Role), cmp.Compare(a.EnvironmentID, b.EnvironmentID))
}

// Resolve returns the role bindings and local groups that the identity's
// groups map to, deduplicated and sorted.
func Resolve(identityGroups []string, mappings []Mapping) (bindings []Binding, localGroups []string) {
	for _, m := range mappings {
		if !slices.ContainsFunc(identityGroups, m.Matches) {
			continue
		}
		if m.Role != "" {
			b := Binding{Role: m.Role, EnvironmentID: m.EnvironmentID}
			if !slices.Contains(bindings, b) {
				bindings = append(bindings, b)
			}
		}
		if m.LocalGroup != "" && !slices.Contains(localGroups, m.LocalGroup) {
			localGroups = append(localGroups, m.LocalGroup)
		}
	}
	slices.SortFunc(bindings, compareBinding)
	slices.Sort(localGroups)
	return bindings, localGroups
}

// SourcedBinding is a stored binding of the user with its source.
type SourcedBinding struct {
	Binding
	Source string
}

// SourcedGroup is a stored local group membership with its source.
type SourcedGroup struct {
	Group  string
	Source string
}

// Current is a user's stored bindings and memberships.
type Current struct {
	Bindings []SourcedBinding
	Groups   []SourcedGroup
}

// Desired is the result of Resolve.
type Desired struct {
	Bindings []Binding
	Groups   []string
}

// Changes lists what a sync has to do. Added items must be stored with the
// sync's source; removed items are exactly stored items of that source.
type Changes struct {
	AddBindings    []Binding
	RemoveBindings []Binding
	AddGroups      []string
	RemoveGroups   []string
}

// Empty reports whether nothing has to change.
func (c Changes) Empty() bool {
	return len(c.AddBindings)+len(c.RemoveBindings)+len(c.AddGroups)+len(c.RemoveGroups) == 0
}

// Diff computes the changes that bring current in line with desired for
// one sync source (SourceExternal or ExternalSource(id)). Items that already
// exist with any source are not added again; only items carrying exactly
// this source and no longer desired are removed. Local items and items of
// other providers are never removed.
func Diff(current Current, desired Desired, source string) Changes {
	var ch Changes
	for _, b := range uniq(desired.Bindings, compareBinding) {
		if !slices.ContainsFunc(current.Bindings, func(c SourcedBinding) bool { return c.Binding == b }) {
			ch.AddBindings = append(ch.AddBindings, b)
		}
	}
	for _, c := range current.Bindings {
		if c.Source == source && !slices.Contains(desired.Bindings, c.Binding) && !slices.Contains(ch.RemoveBindings, c.Binding) {
			ch.RemoveBindings = append(ch.RemoveBindings, c.Binding)
		}
	}
	for _, g := range uniq(desired.Groups, strings.Compare) {
		if !slices.ContainsFunc(current.Groups, func(c SourcedGroup) bool { return c.Group == g }) {
			ch.AddGroups = append(ch.AddGroups, g)
		}
	}
	for _, c := range current.Groups {
		if c.Source == source && !slices.Contains(desired.Groups, c.Group) && !slices.Contains(ch.RemoveGroups, c.Group) {
			ch.RemoveGroups = append(ch.RemoveGroups, c.Group)
		}
	}
	slices.SortFunc(ch.RemoveBindings, compareBinding)
	slices.Sort(ch.RemoveGroups)
	return ch
}

func uniq[T any](s []T, compare func(a, b T) int) []T {
	out := slices.Clone(s)
	slices.SortFunc(out, compare)
	return slices.CompactFunc(out, func(a, b T) bool { return compare(a, b) == 0 })
}
