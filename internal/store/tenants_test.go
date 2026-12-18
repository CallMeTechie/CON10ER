package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestTenantsStore covers tenants, the tenant scope of the store, host
// moves (with the triggers), addresses and four-eyes rules on both drivers.
func TestTenantsStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		if ts, err := db.ListTenants(ctx); err != nil || len(ts) != 1 || ts[0].ID != DefaultTenantID || ts[0].Name != "Standard" {
			t.Fatalf("default tenant: %+v %v", ts, err)
		}
		for _, x := range []Tenant{{ID: "ta", Name: "A", Slug: "a", QuotaHosts: 2, CreatedAt: now, UpdatedAt: now},
			{ID: "tb", Name: "B", Slug: "b", CreatedAt: now.Add(time.Second), UpdatedAt: now}} {
			if err := db.CreateTenant(ctx, x); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.CreateTenant(ctx, Tenant{ID: "tc", Name: "C", Slug: "a", CreatedAt: now, UpdatedAt: now}); !errors.Is(err, ErrConflict) {
			t.Fatalf("slug twice: %v", err)
		}
		if ts, _ := db.ListTenants(ctx); len(ts) != 3 || ts[0].ID != "ta" || ts[2].ID != DefaultTenantID {
			t.Fatalf("order: %+v", ts)
		}
		if err := db.CreateRole(ctx, RoleDef{Name: "viewer", Builtin: true, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		ctxA, ctxB := WithTenant(ctx, "ta"), WithTenant(ctx, "tb")
		if err := db.CreateEnvironment(ctxA, Environment{ID: "ea", Name: "ea", Kind: EnvironmentAgent, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateEnvironment(ctxB, Environment{ID: "eb", Name: "eb", Kind: EnvironmentAgent, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if envs, _ := db.ListEnvironments(ctxA); len(envs) != 1 || envs[0].ID != "ea" || envs[0].TenantID != "ta" {
			t.Fatalf("A's hosts: %+v", envs)
		}
		if _, err := db.GetEnvironment(ctxA, "eb"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("A reads B's host: %v", err)
		}
		if envs, _ := db.ListEnvironments(ctx); len(envs) != 2 {
			t.Fatalf("unscoped: %d", len(envs))
		}
		// Rows on a host take its tenant (trigger) and follow a move.
		if err := db.CreateStack(ctx, Stack{ID: "s1", EnvironmentID: "ea", Name: "web", CreatedAt: now, CreatedBy: "x"}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetStack(ctxB, "s1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("B reads A's stack: %v", err)
		}
		if err := db.CreateBinding(ctx, RoleBinding{ID: "b1", SubjectType: SubjectUser, SubjectID: "u", Role: "viewer", EnvironmentID: "ea",
			CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if b, err := db.GetBinding(ctxA, "b1"); err != nil || b.TenantID != "ta" {
			t.Fatalf("binding tenant: %+v %v", b, err)
		}
		removed, err := db.AssignEnvironment(ctx, "ea", "tb", now)
		if err != nil || removed != 1 {
			t.Fatalf("move: %d %v", removed, err)
		}
		if _, err := db.GetStack(ctxB, "s1"); err != nil {
			t.Fatalf("stack after the move: %v", err)
		}
		if _, err := db.GetBinding(ctx, "b1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("binding on moved host: %v", err)
		}
		if err := db.DeleteTenant(ctx, "tb"); !errors.Is(err, ErrTenantNotEmpty) {
			t.Fatalf("delete non-empty: %v", err)
		}
		// Global bindings stay out of tenant lists.
		if err := db.CreateBinding(ctxA, RoleBinding{ID: "g1", SubjectType: SubjectUser, SubjectID: "u", Role: "viewer", Global: true,
			CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if bs, _ := db.ListBindings(ctxA, BindingFilter{}); len(bs) != 0 {
			t.Fatalf("A's bindings: %+v", bs)
		}
		if b, _ := db.GetBinding(ctx, "g1"); !b.Global || b.TenantID != "" {
			t.Fatalf("global binding: %+v", b)
		}

		// Addresses.
		a := TenantAddress{ID: "ad1", TenantID: "ta", IP: "203.0.113.21", Family: "ipv4", CheckStatus: AddressUnchecked, CreatedAt: now}
		if err := db.CreateTenantAddress(ctx, a); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateTenantAddress(ctx, TenantAddress{ID: "ad2", TenantID: "tb", IP: "203.0.113.21", Family: "ipv4",
			CheckStatus: AddressUnchecked, CreatedAt: now}); !errors.Is(err, ErrConflict) {
			t.Fatalf("address twice: %v", err)
		}
		if err := db.SetTenantAddressCheck(ctx, "ad1", AddressOK, "ens3", now); err != nil {
			t.Fatal(err)
		}
		if got, _ := db.GetTenantAddress(ctx, "ad1"); got.CheckStatus != AddressOK || got.VerifiedAt == nil || got.Interface != "ens3" {
			t.Fatalf("checked address: %+v", got)
		}
		if u, _ := db.TenantUsages(ctx); u["ta"].Addresses != 1 || u["tb"].Hosts != 2 || u["tb"].Stacks != 1 {
			t.Fatalf("usage: %+v", u)
		}

		// Four-eyes rules: off unless stored, upsert works.
		rules, err := db.ListApprovalRules(ctx, "ta")
		if err != nil || len(rules) != 5 || rules[1].Rule != RuleDeploy || rules[1].Enabled {
			t.Fatalf("rules: %+v %v", rules, err)
		}
		for _, on := range []bool{true, false, true} {
			if err := db.PutApprovalRule(ctx, ApprovalRule{TenantID: "ta", Rule: RuleDeploy, Enabled: on, Tags: []string{"env=prod"},
				UpdatedBy: "admin", UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
		}
		if r, _ := db.GetApprovalRule(ctx, "ta", RuleDeploy); !r.Enabled || len(r.Tags) != 1 || r.ExpiryMinutes != DefaultApprovalExpiry {
			t.Fatalf("rule: %+v", r)
		}
		if r, _ := db.GetApprovalRule(ctx, "tb", RuleDeploy); r.Enabled {
			t.Fatal("rule leaked into another tenant")
		}
	})
}

// TestMigrateFourEyes: an installation from before 0.4.0 keeps four eyes
// for critical assistant plans and the people who could approve may grant
// them; a fresh installation starts with every rule off.
func TestMigrateFourEyes(t *testing.T) {
	eachEmptyDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		p, err := db.migrationProvider()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.UpTo(ctx, 34); err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{
			`INSERT INTO roles (name, description, builtin, require_mfa, created_at, updated_at) VALUES ('operator', '', TRUE, FALSE, 0, 0)`,
			`INSERT INTO roles (name, description, builtin, require_mfa, created_at, updated_at) VALUES ('administrator', '', TRUE, FALSE, 0, 0)`,
			`INSERT INTO role_permissions (role, permission) VALUES ('operator', 'approval:decide')`,
			`INSERT INTO users (id, username, display_name, password_hash, role, created_at, updated_at) VALUES ('u1', 'op', 'Op', 'h', 'operator', 1, 1)`,
			`INSERT INTO users (id, username, display_name, password_hash, role, created_at, updated_at) VALUES ('u2', 'ad', 'Ad', 'h', 'administrator', 1, 1)`,
		} {
			if _, err := db.ExecContext(ctx, q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		if _, err := db.Migrate(ctx, quiet); err != nil {
			t.Fatal(err)
		}
		if r, _ := db.GetApprovalRule(ctx, DefaultTenantID, RuleAssistantCritical); !r.Enabled {
			t.Fatal("assistant_critical not kept on")
		}
		if u, _ := db.GetUser(ctx, "u1"); !u.CanApprove || u.TenantID != DefaultTenantID {
			t.Fatalf("approver flag: %+v", u)
		}
		if u, _ := db.GetUser(ctx, "u2"); u.CanApprove {
			t.Fatalf("admin without approval:decide got the flag: %+v", u)
		}
		bs, err := db.BindingsForUser(ctx, "u2")
		if err != nil || len(bs) != 1 || !bs[0].Global || bs[0].Role != "administrator" {
			t.Fatalf("platform binding: %+v %v", bs, err)
		}
	})
	eachDB(t, func(t *testing.T, db *DB) {
		if r, _ := db.GetApprovalRule(context.Background(), DefaultTenantID, RuleAssistantCritical); r.Enabled {
			t.Fatal("fresh installation with four eyes on")
		}
	})
}
