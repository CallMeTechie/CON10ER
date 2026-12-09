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
