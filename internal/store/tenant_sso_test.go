package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Migration 78 gives providers a tenant and rebuilds the table on SQLite:
// providers, links and mappings survive it and the way back.
func TestMigrateTenantSSO(t *testing.T) {
	eachEmptyDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		p, err := db.migrationProvider()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.UpTo(ctx, 77); err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{
			`INSERT INTO users (id, username, display_name, password_hash, role, created_at, updated_at) VALUES ('u1', 'nils', 'N', 'h', 'viewer', 1, 1)`,
			`INSERT INTO identity_providers (id, name, kind, enabled, config, created_by, created_at, updated_by, updated_at)
				VALUES ('p1', 'Keycloak', 'oidc', TRUE, '{}', 'a', 1, 'a', 1)`,
			`INSERT INTO user_identities (id, user_id, provider_id, external_id, username, email, created_at) VALUES ('i1', 'u1', 'p1', 'x|1', 'nils', '', 1)`,
			`INSERT INTO group_mappings (id, provider_id, external_group, ignore_case, role, environment_id, local_group, created_at)
				VALUES ('m1', 'p1', 'ops', FALSE, 'operator', '', '', 1)`,
		} {
			if _, err := db.ExecContext(ctx, q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		check := func(step string) {
			t.Helper()
			var idps, links, maps int
			if err := db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM identity_providers WHERE id = 'p1' AND name = 'Keycloak'),
				(SELECT COUNT(*) FROM user_identities WHERE id = 'i1' AND provider_id = 'p1' AND external_id = 'x|1'),
				(SELECT COUNT(*) FROM group_mappings WHERE id = 'm1' AND role = 'operator')`).Scan(&idps, &links, &maps); err != nil {
				t.Fatalf("%s: %v", step, err)
			}
			if idps != 1 || links != 1 || maps != 1 {
				t.Fatalf("%s: %d providers, %d links, %d mappings", step, idps, links, maps)
			}
		}
		if _, err := p.UpTo(ctx, 78); err != nil {
			t.Fatal(err)
		}
		check("up")
		if x, err := db.GetIdentityProvider(ctx, "p1"); err != nil || x.TenantID != "" || !x.Enabled {
			t.Fatalf("provider of the server: %+v %v", x, err)
		}
		now := time.Now()
		if err := db.CreateIdentityProvider(ctx, IdentityProvider{ID: "p2", TenantID: "t1", Name: "keycloak", Kind: "oidc", Config: "{}", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatalf("same name in a tenant: %v", err)
		}
		if _, err := p.DownTo(ctx, 77); err != nil {
			t.Fatal(err)
		}
		check("down")
		if _, err := p.UpTo(ctx, 78); err != nil {
			t.Fatal(err)
		}
		check("up again")
		// The foreign keys still work.
		if err := db.DeleteIdentityProvider(ctx, "p1", "external:p1"); err != nil {
			t.Fatal(err)
		}
		var left int
		if err := db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM user_identities) + (SELECT COUNT(*) FROM group_mappings)`).Scan(&left); err != nil || left != 0 {
			t.Fatalf("%d rows left behind, %v", left, err)
		}
	})
}

func TestTenantProvidersScoped(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now()
		add := func(id, tenant, name string) error {
			return db.CreateIdentityProvider(ctx, IdentityProvider{ID: id, TenantID: tenant, Name: name, Kind: "oidc", Config: "{}", CreatedAt: now, UpdatedAt: now})
		}
		for _, x := range [][3]string{{"s", "", "Firma"}, {"a", "t1", "Firma"}, {"b", "t2", "Firma"}} {
			if err := add(x[0], x[1], x[2]); err != nil {
				t.Fatalf("%v: %v", x, err)
			}
		}
		for _, tenant := range []string{"", "t1"} {
			if err := add("dup"+tenant, tenant, "fIRMA"); !errors.Is(err, ErrConflict) {
				t.Errorf("same name in %q: %v", tenant, err)
			}
		}
		if _, err := db.GetIdentityProvider(ctx, "a"); !errors.Is(err, ErrNotFound) {
			t.Errorf("provider of a tenant as one of the server: %v", err)
		}
		if _, err := db.GetTenantIdentityProvider(ctx, "t2", "a"); !errors.Is(err, ErrNotFound) {
			t.Errorf("provider of another tenant: %v", err)
		}
		if list, err := db.ListIdentityProviders(ctx); err != nil || len(list) != 1 || list[0].ID != "s" {
			t.Errorf("providers of the server: %+v %v", list, err)
		}
		if list, err := db.ListTenantIdentityProviders(ctx, "t1"); err != nil || len(list) != 1 || list[0].ID != "a" {
			t.Errorf("providers of t1: %+v %v", list, err)
		}
		// The tenant of a provider never changes.
		a, err := db.GetTenantIdentityProvider(ctx, "t1", "a")
		if err != nil {
			t.Fatal(err)
		}
		// A newer provider does not take over the sign-in link by its name.
		newer := a
		newer.ID, newer.Name, newer.CreatedAt = "newer", "AAA", now.Add(time.Hour)
		if err := db.CreateIdentityProvider(ctx, newer); err != nil {
			t.Fatal(err)
		}
		if list, err := db.ListTenantIdentityProviders(ctx, "t1"); err != nil || len(list) != 2 || list[0].ID != "a" {
			t.Errorf("order of the providers of t1: %+v %v", list, err)
		}
		a.TenantID = "t2"
		if err := db.UpdateIdentityProvider(ctx, a); !errors.Is(err, ErrNotFound) {
			t.Errorf("moving a provider: %v", err)
		}

		// A person who leaves the tenant loses the link to its provider, not the one to the server's.
		if err := db.CreateTenant(ctx, Tenant{ID: "t1", Name: "T1", Slug: "t1", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateUser(ctx, User{ID: "u", Username: "nils", Role: "viewer", TenantID: "t1", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{"s", "a"} {
			if err := db.CreateIdentity(ctx, UserIdentity{ID: "i" + p, UserID: "u", ProviderID: p, ExternalID: "x", CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.SetUserTenant(ctx, "u", DefaultTenantID, now); err != nil {
			t.Fatal(err)
		}
		if ids, err := db.ListIdentities(ctx, "u"); err != nil || len(ids) != 1 || ids[0].ProviderID != "s" {
			t.Errorf("links after the move: %+v %v", ids, err)
		}
	})
}
