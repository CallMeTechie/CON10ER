package server

import (
	"context"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/store"
)

func TestCanDecideOwnChatPlan(t *testing.T) {
	p := &principal{User: store.User{ID: "u1"}}
	base := store.ApprovalRequest{Status: store.ApprovalPending, ExpiresAt: time.Now().Add(time.Hour), RequestedByID: "u1"}
	for _, tc := range []struct {
		conn     string
		selfChat bool
		want     string
	}{
		{"chat", true, ""},
		{"chat", false, "own_request"},
		{"mcp", true, "own_request"},
		{"api", true, "own_request"},
	} {
		r := base
		r.Connection = tc.conn
		ok, why := canDecide(context.Background(), p, r, nil, nil, tc.selfChat)
		if tc.want == "" && !ok && why == "own_request" {
			t.Errorf("%s/%v: own chat plan refused", tc.conn, tc.selfChat)
		}
		if tc.want != "" && why != tc.want {
			t.Errorf("%s/%v: got %q, want %q", tc.conn, tc.selfChat, why, tc.want)
		}
	}
}

func TestAssistantRESTAllowed(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		want         bool
	}{
		{"GET", "/api/v1/stacks/x", true},
		{"POST", "/api/v1/approvals", true},
		{"POST", "/api/v1/approvals/abc/cancel", true},
		{"POST", "/api/v1/approvals/abc/approve", false},
		{"POST", "/api/v1/stacks/x/deploy", false},
		{"DELETE", "/api/v1/environments/e", false},
		{"PUT", "/api/v1/system/tls", false},
		{"POST", "/mcp", true},
	} {
		if got := assistantRESTAllowed(tc.method, tc.path); got != tc.want {
			t.Errorf("%s %s: got %v, want %v", tc.method, tc.path, got, tc.want)
		}
	}
}
