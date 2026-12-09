package groupsync

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestMatch(t *testing.T) {
	cases := []struct {
		pattern, name string
		want          bool
	}{
		{"devs", "devs", true},
		{"devs", "Devs", false},
		{"devs", "devs2", false},
		{"*", "", true},
		{"*", "anything/at/all", true},
		{"con10er-*", "con10er-admins", true},
		{"con10er-*", "con10er-", true},
		{"con10er-*", "xcon10er-a", false},
		{"/team/*", "/team/a/b", true},
		{"*-admins", "env-prod-admins", true},
		{"a*b*c", "aXXbYYc", true},
		{"a*b*c", "aXXbYY", false},
		{"g?", "g1", true},
		{"g?", "g12", false},
		{`literal\*`, "literal*", true},
		{`literal\*`, "literalX", false},
		{`a\\b`, `a\b`, true},
		{"ümlaut-?", "ümlaut-ß", true},
		{strings.Repeat("*a", 30) + "b", strings.Repeat("a", 60), false},
	}
	for _, c := range cases {
		if got := Match(c.pattern, c.name); got != c.want {
			t.Errorf("Match(%q, %q) = %v, want %v", c.pattern, c.name, got, c.want)
		}
	}
	m := Mapping{ExternalGroup: "CN=Docker-*", IgnoreCase: true, Role: "operator"}
	if !m.Matches("cn=docker-ops") {
		t.Error("IgnoreCase")
	}
}

func TestValidate(t *testing.T) {
	good := []Mapping{
		{ExternalGroup: "a", Role: "viewer"},
		{ExternalGroup: "a", LocalGroup: "team"},
		{ExternalGroup: "a*", Role: "deployer", EnvironmentID: "env1", LocalGroup: "team"},
		{ExternalGroup: `a\\`, Role: "viewer"},
	}
	for _, m := range good {
		if err := m.Validate(); err != nil {
			t.Errorf("%+v: %v", m, err)
		}
	}
	bad := []Mapping{
		{ExternalGroup: " ", Role: "viewer"},
		{ExternalGroup: "a"},
		{ExternalGroup: "a", EnvironmentID: "env1", LocalGroup: "x"},
		{ExternalGroup: `a\`, Role: "viewer"},
		{ExternalGroup: `a\\\`, Role: "viewer"},
	}
	for _, m := range bad {
		if err := m.Validate(); !errors.Is(err, ErrInvalidMapping) {
			t.Errorf("%+v accepted", m)
		}
	}
}

func TestResolve(t *testing.T) {
	mappings := []Mapping{
		{ExternalGroup: "admins", Role: "administrator"},
		{ExternalGroup: "dev-*", Role: "deployer", EnvironmentID: "env-dev", LocalGroup: "developers"},
		{ExternalGroup: "dev-backend", Role: "deployer", EnvironmentID: "env-dev"},
		{ExternalGroup: "dev-backend", LocalGroup: "backend"},
		{ExternalGroup: "ops", Role: "operator", EnvironmentID: "env-prod"},
		{ExternalGroup: "nobody", Role: "viewer"},
	}
	b, g := Resolve([]string{"dev-backend", "admins", "dev-frontend", "unmapped"}, mappings)
	wantB := []Binding{{Role: "administrator"}, {Role: "deployer", EnvironmentID: "env-dev"}}
	if !reflect.DeepEqual(b, wantB) {
		t.Fatalf("bindings %v", b)
	}
	if !slices.Equal(g, []string{"backend", "developers"}) {
		t.Fatalf("groups %v", g)
	}
	b, g = Resolve(nil, mappings)
	if b != nil || g != nil {
		t.Fatalf("no groups: %v %v", b, g)
	}
}

func TestDiff(t *testing.T) {
	src := ExternalSource("kc")
	current := Current{
		Bindings: []SourcedBinding{
			{Binding{Role: "viewer"}, SourceLocal},                              // manual, keep
			{Binding{Role: "deployer", EnvironmentID: "env-dev"}, src},          // still desired
			{Binding{Role: "operator", EnvironmentID: "env-prod"}, src},         // no longer desired
			{Binding{Role: "auditor"}, ExternalSource("ldap")},                  // other provider, keep
			{Binding{Role: "operator", EnvironmentID: "env-prod"}, SourceLocal}, // same binding also manual
		},
		Groups: []SourcedGroup{
			{"backend", src},
			{"old-team", src},
			{"manual", SourceLocal},
			{"ldap-team", ExternalSource("ldap")},
		},
	}
	desired := Desired{
		Bindings: []Binding{{Role: "deployer", EnvironmentID: "env-dev"}, {Role: "administrator"}, {Role: "viewer"}, {Role: "administrator"}},
		Groups:   []string{"backend", "developers", "manual"},
	}
	ch := Diff(current, desired, src)
	want := Changes{
		AddBindings:    []Binding{{Role: "administrator"}},
		RemoveBindings: []Binding{{Role: "operator", EnvironmentID: "env-prod"}},
		AddGroups:      []string{"developers"},
		RemoveGroups:   []string{"old-team"},
	}
	if !reflect.DeepEqual(ch, want) {
		t.Fatalf("got %+v\nwant %+v", ch, want)
	}
	if ch.Empty() {
		t.Fatal("Empty")
	}

	// Removing all mappings removes only this source's items.
	ch = Diff(current, Desired{}, src)
	if len(ch.AddBindings)+len(ch.AddGroups) != 0 || len(ch.RemoveBindings) != 2 || !slices.Equal(ch.RemoveGroups, []string{"backend", "old-team"}) {
		t.Fatalf("clear: %+v", ch)
	}
	// Idempotent once applied.
	applied := Current{Groups: []SourcedGroup{{"g", src}}, Bindings: []SourcedBinding{{Binding{Role: "r"}, src}}}
	if ch := Diff(applied, Desired{Bindings: []Binding{{Role: "r"}}, Groups: []string{"g"}}, src); !ch.Empty() {
		t.Fatalf("not idempotent: %+v", ch)
	}
}

func TestSources(t *testing.T) {
	if ExternalSource("") != SourceExternal || ExternalSource("x") != "external:x" {
		t.Fatal("ExternalSource")
	}
	if !IsExternal("external") || !IsExternal("external:x") || IsExternal("local") || IsExternal("externalx") {
		t.Fatal("IsExternal")
	}
}
