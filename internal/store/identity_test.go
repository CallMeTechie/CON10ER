package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestIdentityProviders(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		for _, r := range []string{"viewer", "operator"} {
			if err := db.CreateRole(ctx, RoleDef{Name: r, CreatedAt: now, UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
		}
		p := IdentityProvider{ID: "p1", Name: "Keycloak", Kind: IDPKindOIDC, Enabled: true, Config: `{"issuer":"https://kc"}`,
			Secrets: []byte{1, 2, 3}, SecretFields: []string{"clientSecret"}, JITProvisioning: true, DefaultRole: "viewer",
			SortOrder: 2, CreatedBy: "admin", CreatedAt: now, UpdatedBy: "admin", UpdatedAt: now}
		if err := db.CreateIdentityProvider(ctx, p); err != nil {
			t.Fatal(err)
		}
		dup := p
		dup.ID, dup.Name = "p2", "keycloak"
		if err := db.CreateIdentityProvider(ctx, dup); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate name: %v", err)
		}
		l := IdentityProvider{ID: "p3", Name: "AD", Kind: IDPKindLDAP, Config: `{}`, SortOrder: 1, CreatedAt: now, UpdatedAt: now}
		if err := db.CreateIdentityProvider(ctx, l); err != nil {
			t.Fatal(err)
		}
		list, err := db.ListIdentityProviders(ctx)
		if err != nil || len(list) != 2 || list[0].ID != "p3" || list[1].ID != "p1" {
			t.Fatalf("list: %+v %v", list, err)
		}
		got, err := db.GetIdentityProvider(ctx, "p1")
		if err != nil || got.DefaultRole != "viewer" || !slices.Equal(got.SecretFields, []string{"clientSecret"}) ||
			!slices.Equal(got.Secrets, []byte{1, 2, 3}) || !got.JITProvisioning || !got.CreatedAt.Equal(now) {
			t.Fatalf("get: %+v %v", got, err)
		}
		if l, _ := db.GetIdentityProvider(ctx, "p3"); l.DefaultRole != "" || l.Secrets != nil {
			t.Fatalf("ldap: %+v", l)
		}
		got.DefaultRole, got.Enabled, got.Name = "", false, "KC"
		if err := db.UpdateIdentityProvider(ctx, got); err != nil {
			t.Fatal(err)
		}
		if got, _ = db.GetIdentityProvider(ctx, "p1"); got.DefaultRole != "" || got.Enabled || got.Name != "KC" {
			t.Fatalf("updated: %+v", got)
		}

		// Users and identities.
		u := User{ID: "u1", Username: "alice", Role: "viewer", AuthSource: AuthSourceExternal, CreatedAt: now, UpdatedAt: now}
		id := UserIdentity{ID: "i1", UserID: "u1", ProviderID: "p1", ExternalID: "https://kc|sub-1", Username: "alice", CreatedAt: now}
		if err := db.CreateExternalUser(ctx, u, id); err != nil {
			t.Fatal(err)
		}
		if gu, _ := db.GetUser(ctx, "u1"); gu.AuthSource != AuthSourceExternal || gu.PasswordHash != "" {
			t.Fatalf("external user: %+v", gu)
		}
		clash := User{ID: "u2", Username: "ALICE", Role: "viewer", CreatedAt: now, UpdatedAt: now}
		if err := db.CreateExternalUser(ctx, clash, UserIdentity{ID: "i2", UserID: "u2", ProviderID: "p1", ExternalID: "x", CreatedAt: now}); !errors.Is(err, ErrConflict) {
			t.Fatalf("username clash: %v", err)
		}
		if _, err := db.GetUser(ctx, "u2"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("clash rolled back: %v", err)
		}
		bob := User{ID: "u3", Username: "bob", Role: "viewer", CreatedAt: now, UpdatedAt: now}
		if err := db.CreateUser(ctx, bob); err != nil {
			t.Fatal(err)
		}
		if gu, _ := db.GetUser(ctx, "u3"); gu.AuthSource != AuthSourceLocal {
			t.Fatalf("default auth source: %+v", gu)
		}
		if err := db.CreateIdentity(ctx, UserIdentity{ID: "i3", UserID: "u3", ProviderID: "p1", ExternalID: "https://kc|sub-1", CreatedAt: now}); !errors.Is(err, ErrConflict) {
			t.Fatalf("external id linked twice: %v", err)
		}
		if err := db.CreateIdentity(ctx, UserIdentity{ID: "i3", UserID: "u3", ProviderID: "p3", ExternalID: "uid=bob,dc=x", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateIdentity(ctx, UserIdentity{ID: "i4", UserID: "u3", ProviderID: "nope", ExternalID: "y", CreatedAt: now}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("unknown provider: %v", err)
		}
		gi, err := db.GetIdentityByExternal(ctx, "p1", "https://kc|sub-1")
		if err != nil || gi.UserID != "u1" || gi.LastLoginAt != nil {
			t.Fatalf("by external: %+v %v", gi, err)
		}
		if err := db.TouchIdentity(ctx, "i1", "alice2", "a@x", now); err != nil {
			t.Fatal(err)
		}
		if gi, _ = db.GetIdentityByExternal(ctx, "p1", "https://kc|sub-1"); gi.Username != "alice2" || gi.Email != "a@x" || gi.LastLoginAt == nil {
			t.Fatalf("touched: %+v", gi)
		}
		if all, _ := db.ListIdentities(ctx, ""); len(all) != 2 {
			t.Fatalf("all identities: %+v", all)
		}
		if mine, _ := db.ListIdentities(ctx, "u3"); len(mine) != 1 || mine[0].ProviderID != "p3" {
			t.Fatalf("identities of bob: %+v", mine)
		}
		if err := db.DeleteIdentity(ctx, "u1", "i3"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("delete foreign identity: %v", err)
		}

		// Mappings.
		if err := db.CreateGroup(ctx, Group{ID: "g1", Name: "devs", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		maps := []GroupMapping{
			{ID: "m1", ExternalGroup: "ops*", Role: "operator", CreatedAt: now},
			{ID: "m2", ExternalGroup: "devs", IgnoreCase: true, LocalGroup: "g1", CreatedAt: now.Add(time.Microsecond)},
		}
		if err := db.ReplaceGroupMappings(ctx, "p1", maps); err != nil {
			t.Fatal(err)
		}
		if err := db.ReplaceGroupMappings(ctx, "missing", maps[:1]); !errors.Is(err, ErrNotFound) && err == nil {
			t.Fatalf("mappings of unknown provider: %v", err)
		}
		ms, err := db.ListGroupMappings(ctx, "p1")
		if err != nil || len(ms) != 2 || ms[0].ID != "m1" || !ms[1].IgnoreCase || ms[1].LocalGroup != "g1" {
			t.Fatalf("mappings: %+v %v", ms, err)
		}
		if err := db.DeleteRole(ctx, "operator"); !errors.Is(err, ErrInUse) {
			t.Fatalf("role used by mapping: %v", err)
		}

		// Sync: only items of the source are removed.
		src := "external:p1"
		if err := db.CreateBinding(ctx, RoleBinding{ID: "b-local", SubjectType: SubjectUser, SubjectID: "u1", Role: "viewer",
			EnvironmentID: "e1", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		err = db.ApplySync(ctx, "u1", SyncChanges{Source: src, At: now,
			AddBindings: []RoleBinding{{ID: "b-ext", Role: "operator", CreatedAt: now}, {ID: "b-dup", Role: "viewer", EnvironmentID: "e1", CreatedAt: now}},
			AddGroups:   []string{"g1"}})
		if err != nil {
			t.Fatal(err)
		}
		bs, _ := db.ListBindings(ctx, BindingFilter{SubjectType: SubjectUser, SubjectID: "u1"})
		if len(bs) != 2 || bs[0].Source != SourceLocal && bs[1].Source != SourceLocal {
			t.Fatalf("bindings after add: %+v", bs)
		}
		mem, _ := db.UserMemberships(ctx, "u1")
		if len(mem) != 1 || mem[0].Source != src {
			t.Fatalf("memberships: %+v", mem)
		}
		if gm, _ := db.ListGroupMembers(ctx, "g1"); len(gm) != 1 || gm[0].Source != src {
			t.Fatalf("group members: %+v", gm)
		}
		err = db.ApplySync(ctx, "u1", SyncChanges{Source: src, At: now,
			RemoveBindings: []RoleBinding{{Role: "operator"}, {Role: "viewer", EnvironmentID: "e1"}}, RemoveGroups: []string{"g1"}})
		if err != nil {
			t.Fatal(err)
		}
		bs, _ = db.ListBindings(ctx, BindingFilter{SubjectType: SubjectUser, SubjectID: "u1"})
		if len(bs) != 1 || bs[0].ID != "b-local" {
			t.Fatalf("local binding must survive: %+v", bs)
		}
		if mem, _ = db.UserMemberships(ctx, "u1"); len(mem) != 0 {
			t.Fatalf("memberships after remove: %+v", mem)
		}
		if err := db.ApplySync(ctx, "u1", SyncChanges{Source: SourceLocal}); err == nil {
			t.Fatal("sync with local source accepted")
		}

		// Deleting the provider removes links, mappings and synced items.
		if err := db.ApplySync(ctx, "u1", SyncChanges{Source: src, At: now, AddBindings: []RoleBinding{{ID: "b-ext2", Role: "operator", CreatedAt: now}},
			AddGroups: []string{"g1"}}); err != nil {
			t.Fatal(err)
		}
		if err := db.DeleteGroup(ctx, "g1"); err != nil {
			t.Fatal(err)
		}
		if ms, _ = db.ListGroupMappings(ctx, "p1"); len(ms) != 1 || ms[0].ID != "m1" {
			t.Fatalf("mapping without group must go: %+v", ms)
		}
		if err := db.DeleteIdentityProvider(ctx, "p1", src); err != nil {
			t.Fatal(err)
		}
		bs, _ = db.ListBindings(ctx, BindingFilter{SubjectType: SubjectUser, SubjectID: "u1"})
		if len(bs) != 1 || bs[0].ID != "b-local" {
			t.Fatalf("synced binding must go with provider: %+v", bs)
		}
		if ids, _ := db.ListIdentities(ctx, "u1"); len(ids) != 0 {
			t.Fatalf("identities must go with provider: %+v", ids)
		}
		if ms, _ = db.ListGroupMappings(ctx, ""); len(ms) != 0 {
			t.Fatalf("mappings must go with provider: %+v", ms)
		}
		if _, err := db.GetUser(ctx, "u1"); err != nil {
			t.Fatalf("user must stay: %v", err)
		}
		if err := db.DeleteIdentityProvider(ctx, "p1", src); !errors.Is(err, ErrNotFound) {
			t.Fatalf("delete twice: %v", err)
		}
	})
}

func TestSettings(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		if _, err := db.GetSetting(ctx, "k"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing: %v", err)
		}
		for _, v := range []string{"a", "b"} {
			if err := db.SetSetting(ctx, "k", v); err != nil {
				t.Fatal(err)
			}
		}
		if v, err := db.GetSetting(ctx, "k"); err != nil || v != "b" {
			t.Fatalf("get: %q %v", v, err)
		}
	})
}
