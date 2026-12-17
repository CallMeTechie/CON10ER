package auth

import (
	"testing"

	"github.com/callmetechie/con10er/internal/store"
)

func TestPolicyRequiresMFA(t *testing.T) {
	local := store.User{Kind: store.UserKindUser, AuthSource: store.AuthSourceLocal}
	ext := store.User{Kind: store.UserKindUser, AuthSource: store.AuthSourceExternal}
	svc := store.User{Kind: store.UserKindService}
	for _, tc := range []struct {
		policy          string
		local, ext, svc bool
	}{
		{MFAPolicyOff, false, false, false},
		{MFAPolicyLocal, true, false, false},
		{MFAPolicyAll, true, true, false},
		{"bogus", false, false, false},
	} {
		if PolicyRequiresMFA(tc.policy, local) != tc.local || PolicyRequiresMFA(tc.policy, ext) != tc.ext || PolicyRequiresMFA(tc.policy, svc) != tc.svc {
			t.Errorf("policy %s", tc.policy)
		}
	}
	if !ValidMFAPolicy(MFAPolicyAll) || ValidMFAPolicy("") {
		t.Fatal("ValidMFAPolicy")
	}
}

func TestLimitEnvironments(t *testing.T) {
	roles := RoleSet{"r": {Permissions: []string{PermContainerRead, PermContainerRestart}}}
	g := ComputeGrants(roles, "r", []Binding{{Role: "r", EnvironmentID: "e3"}})
	g.LimitEnvironments([]string{"e1", "e3"})
	if !g.HasEnv(PermContainerRead, "e1") || g.HasEnv(PermContainerRead, "e2") || !g.AllowsEnv("e3") || g.AllowsEnv("e2") {
		t.Fatal("limit")
	}
	g.LimitEnvironments([]string{"e1", "e2"}) // e2 was already excluded
	if g.AllowsEnv("e2") || g.AllowsEnv("e3") || !g.AllowsEnv("e1") {
		t.Fatal("intersection")
	}
	g.Restrict(ReadOnlyPermissions())
	if g.HasEnv(PermContainerRestart, "e1") || !g.HasEnv(PermContainerRead, "e1") {
		t.Fatal("read only")
	}
}
