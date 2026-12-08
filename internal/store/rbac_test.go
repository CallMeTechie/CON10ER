package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestRBACStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		for _, r := range []RoleDef{
			{Name: "viewer", Builtin: true, Permissions: []string{"container:read", "environment:read"}, CreatedAt: now, UpdatedAt: now},
			{Name: "custom", Description: "d", RequireMFA: true, Permissions: []string{"host:shell", "host:shell"}, CreatedAt: now, UpdatedAt: now},
		} {
			if err := db.CreateRole(ctx, r); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.CreateRole(ctx, RoleDef{Name: "custom", CreatedAt: now, UpdatedAt: now}); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate role: %v", err)
		}
		r, err := db.GetRole(ctx, "custom")
		if err != nil || !r.RequireMFA || !slices.Equal(r.Permissions, []string{"host:shell"}) {
			t.Fatalf("get role: %+v %v", r, err)
		}
		r.Permissions = []string{"audit:read", "user:manage"}
		if err := db.UpdateRole(ctx, r); err != nil {
			t.Fatal(err)
		}
		if r, _ = db.GetRole(ctx, "custom"); !slices.Equal(r.Permissions, []string{"audit:read", "user:manage"}) {
			t.Fatalf("updated role: %+v", r)
		}
		u := User{ID: "u1", Username: "a", PasswordHash: "h", Role: "viewer", CreatedAt: now, UpdatedAt: now}
		svc := User{ID: "u2", Username: "bot", Role: "viewer", Kind: UserKindService, CreatedAt: now, UpdatedAt: now}
		for _, x := range []User{u, svc} {
			if err := db.CreateUser(ctx, x); err != nil {
				t.Fatal(err)
			}
		}
		if list, _ := db.ListUsers(ctx, UserKindService); len(list) != 1 || list[0].Kind != UserKindService {
			t.Fatalf("service accounts: %+v", list)
		}
		if list, _ := db.ListUsers(ctx, ""); len(list) != 2 {
			t.Fatalf("all users: %+v", list)
		}
		g := Group{ID: "g1", Name: "Ops", CreatedAt: now, UpdatedAt: now}
		if err := db.CreateGroup(ctx, g); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateGroup(ctx, Group{ID: "g2", Name: "ops", CreatedAt: now, UpdatedAt: now}); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate group: %v", err)
		}
		if err := db.AddGroupMember(ctx, "g1", "u1", now); err != nil {
			t.Fatal(err)
		}
		if err := db.AddGroupMember(ctx, "g1", "u1", now); err != nil {
			t.Fatalf("idempotent add: %v", err)
		}
		if err := db.AddGroupMember(ctx, "g1", "nobody", now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("unknown member: %v", err)
		}
		if m, _ := db.ListGroupMembers(ctx, "g1"); len(m) != 1 || m[0].Username != "a" {
			t.Fatalf("members: %+v", m)
		}
		for _, b := range []RoleBinding{
			{ID: "b1", SubjectType: SubjectUser, SubjectID: "u1", Role: "custom", EnvironmentID: "e1", CreatedAt: now},
			{ID: "b2", SubjectType: SubjectGroup, SubjectID: "g1", Role: "viewer", CreatedAt: now.Add(time.Second)},
			{ID: "b3", SubjectType: SubjectUser, SubjectID: "u2", Role: "viewer", CreatedAt: now},
		} {
			if err := db.CreateBinding(ctx, b); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.CreateBinding(ctx, RoleBinding{ID: "b4", SubjectType: SubjectUser, SubjectID: "u1", Role: "custom", EnvironmentID: "e1", CreatedAt: now}); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate binding: %v", err)
		}
		bs, err := db.BindingsForUser(ctx, "u1")
		if err != nil || len(bs) != 2 || bs[0].ID != "b1" || bs[1].ID != "b2" {
			t.Fatalf("bindings for user: %+v %v", bs, err)
		}
		if err := db.DeleteRole(ctx, "custom"); !errors.Is(err, ErrInUse) {
			t.Fatalf("delete role in use: %v", err)
		}
		if err := db.DeleteGroup(ctx, "g1"); err != nil {
			t.Fatal(err)
		}
		if bs, _ := db.BindingsForUser(ctx, "u1"); len(bs) != 1 {
			t.Fatalf("group binding survived: %+v", bs)
		}
		if err := db.DeleteUser(ctx, "u1"); err != nil {
			t.Fatal(err)
		}
		if bs, _ := db.ListBindings(ctx, BindingFilter{Role: "custom"}); len(bs) != 0 {
			t.Fatalf("user binding survived: %+v", bs)
		}
		if err := db.DeleteRole(ctx, "custom"); err != nil {
			t.Fatal(err)
		}
	})
}
