package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestApprovalStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		for _, u := range []string{"u1", "u2"} {
			if err := db.CreateUser(ctx, User{ID: u, Username: u, Role: "viewer", CreatedAt: now, UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
		}
		a := ApprovalRequest{ID: "a1", RequestedByID: "u1", RequestedBy: "u1", ActorKind: "assistant", Connection: "mcp", Title: "t",
			Plan: `[{"tool":"x"}]`, Environments: `["e"]`, Level: "critical", Required: 2, Status: ApprovalPending, CreatedAt: now,
			ExpiresAt: now.Add(time.Minute)}
		if err := db.CreateApproval(ctx, a); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetApproval(ctx, "a1")
		if err != nil || got.Required != 2 || got.Plan != a.Plan || !got.ExpiresAt.Equal(a.ExpiresAt) || got.DecidedAt != nil {
			t.Fatalf("get: %+v %v", got, err)
		}
		dec := ApprovalDecision{RequestID: "a1", UserID: "u2", Username: "u2", Decision: "approve", Comment: "ok", At: now}
		if err := db.AddApprovalDecision(ctx, dec); err != nil {
			t.Fatal(err)
		}
		if err := db.AddApprovalDecision(ctx, dec); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate decision: %v", err)
		}
		if list, err := db.ListApprovalDecisions(ctx, "a1"); err != nil || len(list) != 1 || list[0].Comment != "ok" {
			t.Fatalf("decisions: %+v %v", list, err)
		}
		if list, _ := db.ListApprovals(ctx, ApprovalFilter{Statuses: []string{ApprovalPending}, RequestedByID: "u1"}); len(list) != 1 {
			t.Fatalf("list: %+v", list)
		}
		if list, _ := db.ListExpiredApprovals(ctx, now.Add(2*time.Minute)); len(list) != 1 {
			t.Fatalf("expired: %+v", list)
		}
		// Transitions are compare-and-set.
		if ok, err := db.TransitionApproval(ctx, "a1", ApprovalPending, ApprovalApproved, now, ""); !ok || err != nil {
			t.Fatalf("approve: %v %v", ok, err)
		}
		if ok, _ := db.TransitionApproval(ctx, "a1", ApprovalPending, ApprovalRejected, now, ""); ok {
			t.Fatal("second transition from pending")
		}
		if err := db.FailApprovingApprovals(ctx, now); err != nil {
			t.Fatal(err)
		}
		got, _ = db.GetApproval(ctx, "a1")
		if got.Status != ApprovalFailed || got.Error == "" || got.ExecutedAt == nil {
			t.Fatalf("after restart: %+v", got)
		}
	})
}

func TestConversationStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := db.CreateUser(ctx, User{ID: "u1", Username: "u1", Role: "viewer", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		c := Conversation{ID: "c1", UserID: "u1", Title: "Hallo", CreatedAt: now.Add(-48 * time.Hour), UpdatedAt: now.Add(-48 * time.Hour)}
		if err := db.CreateConversation(ctx, c); err != nil {
			t.Fatal(err)
		}
		if list, err := db.ListConversations(ctx, "u1", 10); err != nil || len(list) != 0 {
			t.Fatalf("a conversation without messages is not history: %+v %v", list, err)
		}
		for i, role := range []string{"user", "assistant"} {
			seq, err := db.AppendChatMessage(ctx, ChatMessage{ConversationID: "c1", Role: role, Content: `[]`, CreatedAt: now})
			if err != nil || seq != int64(i+1) {
				t.Fatalf("append: %d %v", seq, err)
			}
		}
		msgs, err := db.ListChatMessages(ctx, "c1")
		if err != nil || len(msgs) != 2 || msgs[1].Role != "assistant" {
			t.Fatalf("messages: %+v %v", msgs, err)
		}
		got, _ := db.GetConversation(ctx, "c1")
		if !got.UpdatedAt.Equal(now) {
			t.Fatalf("updated_at: %v", got.UpdatedAt)
		}
		if list, _ := db.ListConversations(ctx, "u1", 10); len(list) != 1 {
			t.Fatalf("list: %+v", list)
		}
		if n, err := db.DeleteConversationsBefore(ctx, now.Add(-time.Hour)); err != nil || n != 0 {
			t.Fatalf("retention keeps active: %d %v", n, err)
		}
		if n, _ := db.DeleteConversationsBefore(ctx, now.Add(time.Hour)); n != 1 {
			t.Fatalf("retention: %d", n)
		}
		if _, err := db.GetConversation(ctx, "c1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("deleted: %v", err)
		}
		if v, ok, err := db.LookupSetting(ctx, "x.y"); ok || err != nil || v != "" {
			t.Fatal("missing setting")
		}
		_ = db.SetSetting(ctx, "x.y", "1")
		_ = db.SetSetting(ctx, "x.y", "2")
		if v, ok, _ := db.LookupSetting(ctx, "x.y"); !ok || v != "2" {
			t.Fatalf("setting: %q", v)
		}
	})
}
