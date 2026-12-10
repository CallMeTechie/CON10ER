package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAssistantRulesStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)

		w := MaintenanceWindow{ID: "w1", Name: "Nacht", StartMinute: 23 * 60, EndMinute: 60, Weekdays: 0x7f, Labels: []string{"env=prod"},
			Enabled: true, CreatedBy: "admin", CreatedAt: now, UpdatedAt: now}
		if err := db.CreateMaintenanceWindow(ctx, w); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateMaintenanceWindow(ctx, MaintenanceWindow{ID: "w2", Name: "Nacht", Weekdays: 1, CreatedAt: now, UpdatedAt: now}); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate name: %v", err)
		}
		w.WeekOfMonth, w.Enabled, w.Labels = 2, false, nil
		if err := db.UpdateMaintenanceWindow(ctx, w); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetMaintenanceWindow(ctx, "w1")
		if err != nil || got.WeekOfMonth != 2 || got.Enabled || len(got.Labels) != 0 || got.StartMinute != 1380 {
			t.Fatalf("window: %+v %v", got, err)
		}
		if list, err := db.ListMaintenanceWindows(ctx); err != nil || len(list) != 1 {
			t.Fatalf("list: %v %v", list, err)
		}
		if err := db.DeleteMaintenanceWindow(ctx, "w1"); err != nil || !errors.Is(db.DeleteMaintenanceWindow(ctx, "w1"), ErrNotFound) {
			t.Fatalf("delete: %v", err)
		}

		if n, err := db.AddAssistantUsage(ctx, "2026-12-10", 3); err != nil || n != 3 {
			t.Fatalf("usage: %d %v", n, err)
		}
		if n, _ := db.AddAssistantUsage(ctx, "2026-12-10", 2); n != 5 {
			t.Fatalf("usage total: %d", n)
		}
		if err := db.DeleteAssistantUsageBefore(ctx, "2026-12-11"); err != nil {
			t.Fatal(err)
		}
		if n, err := db.AssistantUsage(ctx, "2026-12-10"); err != nil || n != 0 {
			t.Fatalf("usage after cleanup: %d %v", n, err)
		}

		if err := db.CreateUser(ctx, User{ID: "u1", Username: "u1", Role: "viewer", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		a := ApprovalRequest{ID: "a1", RequestedByID: "u1", RequestedBy: "u1", ActorKind: "assistant", Connection: "mcp", Title: "Plan",
			Plan: `[{"tool":"x"},{"tool":"y"}]`, Environments: "[]", Level: "change", Required: 1, Status: ApprovalPending, CreatedAt: now,
			ExpiresAt: now.Add(time.Hour)}
		if err := db.CreateApproval(ctx, a); err != nil {
			t.Fatal(err)
		}
		at, until := now.Add(time.Hour), now.Add(-time.Minute)
		if err := db.SetApprovalSchedule(ctx, "a1", ApprovalSchedule{Mode: "window", ScheduledAt: &at, RunUntil: &until, WindowID: "w1",
			Selection: "[0]", Required: 2, Level: "change"}); err != nil {
			t.Fatal(err)
		}
		rest := a
		rest.ID, rest.ParentID, rest.Plan = "a2", "a1", `[{"tool":"y"}]`
		if err := db.SplitApproval(ctx, "a1", `[{"tool":"x"}]`, "[]", "change", &rest); err != nil {
			t.Fatal(err)
		}
		if ok, err := db.TransitionApproval(ctx, "a1", ApprovalPending, ApprovalScheduled, now, ""); err != nil || !ok {
			t.Fatalf("schedule: %v %v", ok, err)
		}
		if err := db.SetApprovalJob(ctx, "a1", "job1", &at, &until, "w1", "window"); err != nil {
			t.Fatal(err)
		}
		g, err := db.GetApproval(ctx, "a1")
		if err != nil || g.Status != ApprovalScheduled || g.JobID != "job1" || g.Required != 2 || g.Selection != "[0]" ||
			g.ScheduledAt == nil || !g.ScheduledAt.Equal(at) || g.Plan != `[{"tool":"x"}]` || g.DecidedAt == nil {
			t.Fatalf("approval: %+v %v", g, err)
		}
		children, err := db.ListApprovals(ctx, ApprovalFilter{ParentID: "a1"})
		if err != nil || len(children) != 1 || children[0].ID != "a2" {
			t.Fatalf("children: %+v %v", children, err)
		}
		overdue, err := db.ListOverdueScheduledApprovals(ctx, now)
		if err != nil || len(overdue) != 1 || overdue[0].ID != "a1" {
			t.Fatalf("overdue: %+v %v", overdue, err)
		}
		// Leaving "scheduled" keeps the time of the decision.
		if ok, _ := db.TransitionApproval(ctx, "a1", ApprovalScheduled, ApprovalApproved, now.Add(time.Hour), ""); !ok {
			t.Fatal("start")
		}
		if g2, _ := db.GetApproval(ctx, "a1"); g2.DecidedAt == nil || !g2.DecidedAt.Equal(*g.DecidedAt) {
			t.Fatalf("decided_at changed: %v %v", g2.DecidedAt, g.DecidedAt)
		}
	})
}
