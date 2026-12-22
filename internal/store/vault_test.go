package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"
)

// The 0.5.0 migration turns Git and registry credentials into vault
// entries: ids stay, sealed values and their binding stay, references of
// stacks and app catalogs follow, registry credentials reach every tenant
// with hosts, and whoever had git:* or registry:manage gets vault:*.
func TestVaultMigrationTakesOverCredentials(t *testing.T) {
	eachEmptyDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		p, err := db.migrationProvider()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.UpTo(ctx, 54); err != nil {
			t.Fatal(err)
		}
		now := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)
		// Raw rows: CreateTenant knows columns of later migrations.
		for _, tn := range []Tenant{{ID: "t2", Name: "Zwei", Slug: "zwei"}, {ID: "t3", Name: "Drei", Slug: "drei"}} {
			if _, err := db.ExecContext(ctx, db.q(`INSERT INTO tenants (id, name, slug, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`),
				tn.ID, tn.Name, tn.Slug, micros(now), micros(now)); err != nil {
				t.Fatal(err)
			}
		}
		for _, e := range []struct{ id, tenant string }{{"e1", "default"}, {"e2", "t2"}} {
			if err := db.CreateEnvironment(ctx, Environment{ID: e.id, Name: e.id, Kind: EnvironmentLocal, CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, db.q(`UPDATE environments SET tenant_id = ? WHERE id = ?`), e.tenant, e.id); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.InTx(ctx, func(tx *sql.Tx) error { // without the checks of later migrations
			return db.insertStack(ctx, tx, Stack{ID: "s1", EnvironmentID: "e1", Name: "shop", CreatedAt: now, CreatedBy: "admin", DraftCompose: "x"})
		}); err != nil {
			t.Fatal(err)
		}
		exec := func(q string, args ...any) {
			t.Helper()
			if _, err := db.ExecContext(ctx, db.q(q), args...); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		exec(`INSERT INTO git_credentials (id, name, kind, username, secret, public_key, known_hosts, created_by, created_at, updated_at, tenant_id)
			VALUES ('g1', 'ghcr.io/acme', 'https', 'bot', ?, '', '', 'admin', ?, ?, 'default')`, []byte("sealed-git"), micros(now), micros(now))
		exec(`INSERT INTO git_credentials (id, name, kind, username, secret, public_key, known_hosts, created_by, created_at, updated_at, tenant_id)
			VALUES ('g2', 'deploy', 'ssh', '', ?, 'ssh-ed25519 AAA', 'git.example.com ssh-ed25519 BBB', 'admin', ?, ?, 't2')`,
			[]byte("sealed-ssh"), micros(now), micros(now))
		exec(`INSERT INTO registry_credentials (id, host, username, secret, description, use_pulls, use_scans, label, ca_cert, ca_name,
			last_test_ok, last_test_message, created_by, created_at, updated_by, updated_at)
			VALUES ('r1', 'ghcr.io/acme', 'puller', ?, 'Pull-Token', ?, ?, '["env=prod"]', '', '', ?, 'ok', 'admin', ?, 'admin', ?)`,
			[]byte("sealed-reg"), true, false, true, micros(now), micros(now))
		if err := db.PutStackGit(ctx, StackGit{StackID: "s1", RepoURL: "https://github.com/a/b.git", CredentialID: "g1", UpdatedAt: now,
			UpdatedBy: "admin"}, false); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO app_catalog_sources (id, tenant_id, name, url, credential_id, created_at, updated_at)
			VALUES ('c1', 'default', 'Katalog', 'https://github.com/a/c.git', 'g1', ?, ?)`, micros(now), micros(now))
		exec(`INSERT INTO stack_secrets (stack_id, name, value, updated_at, updated_by) VALUES ('s1', 'DB_PASSWORD', ?, ?, 'admin')`,
			[]byte("sealed-stack"), micros(now))
		for _, r := range []struct {
			name  string
			perms []string
		}{{"custom-git", []string{"git:read"}}, {"custom-ops", []string{"git:manage", "git:read"}}, {"reg", []string{"registry:manage"}},
			{"assistant", []string{"git:read", "git:manage", "registry:manage"}}, {"other", []string{"stack:read"}}} {
			if err := db.CreateRole(ctx, RoleDef{Name: r.name, Permissions: r.perms, CreatedAt: now, UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
		}

		if _, err := db.Migrate(ctx, quiet); err != nil {
			t.Fatal(err)
		}

		all := Unscoped(ctx)
		g1, err := db.GetVaultEntry(all, "g1")
		if err != nil || g1.Kind != VaultGit || g1.AuthMode != "https" || g1.Username != "bot" || string(g1.Secret) != "sealed-git" ||
			g1.AAD() != "git-credential/g1" || g1.Origin != "git" || g1.TenantID != "default" || g1.AIAccess != VaultAIOff ||
			!g1.ValueChangedAt.Equal(now) || len(g1.Targets) != 0 {
			t.Fatalf("g1 = %+v, %v", g1, err)
		}
		g2, err := db.GetVaultEntry(all, "g2")
		if err != nil || g2.AuthMode != "ssh" || g2.KnownHosts == "" || g2.PublicKey == "" || g2.TenantID != "t2" {
			t.Fatalf("g2 = %+v, %v", g2, err)
		}
		r1, err := db.GetVaultEntry(all, "r1")
		if err != nil || r1.Kind != VaultRegistry || r1.TenantID != "default" || r1.Name != "ghcr.io/acme (Registry)" || r1.Host != "ghcr.io/acme" ||
			r1.AAD() != "registry-credential/r1" || !r1.UsePulls || r1.UseScans || !slices.Equal(r1.HostLabel, []string{"env=prod"}) ||
			!slices.Equal(r1.Targets, []string{"ghcr.io"}) || !r1.LastTestOK || r1.Description != "Pull-Token" || string(r1.Secret) != "sealed-reg" {
			t.Fatalf("r1 = %+v, %v", r1, err)
		}
		// Tenant t2 has a host and gets its own copy (same sealed value and binding); t3 has none.
		copies, err := db.ListRegistryCredentialsForEnvironment(ctx, "e2")
		if err != nil || len(copies) != 1 || copies[0].ID != "r1-t2" || copies[0].Name != "ghcr.io/acme" || copies[0].AAD != "registry-credential/r1" {
			t.Fatalf("t2 registries = %+v, %v", copies, err)
		}
		if l, _ := db.ListVaultEntries(WithTenant(ctx, "t3")); len(l) != 0 {
			t.Fatalf("t3 = %+v", l)
		}
		// Facades keep working.
		if c, err := db.GetGitCredential(WithTenant(ctx, "default"), "g1"); err != nil || c.Kind != "https" || c.AAD != "git-credential/g1" {
			t.Fatalf("git facade = %+v, %v", c, err)
		}
		if _, err := db.GetGitCredential(WithTenant(ctx, "default"), "r1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("registry as git: %v", err)
		}
		if l, err := db.ListRegistryCredentials(WithTenant(ctx, "default")); err != nil || len(l) != 1 || l[0].ID != "r1" {
			t.Fatalf("registry facade = %+v, %v", l, err)
		}
		// References follow; the stack secret is unchanged.
		if g, err := db.GetStackGit(ctx, "s1"); err != nil || g.CredentialID != "g1" {
			t.Fatalf("stack git = %+v, %v", g, err)
		}
		refs, err := db.VaultGitRefs(WithTenant(ctx, "default"), "g1")
		if err != nil || len(refs) != 2 {
			t.Fatalf("git refs = %+v, %v", refs, err)
		}
		sec, err := db.ListStackSecrets(ctx, "s1")
		if err != nil || len(sec) != 1 || string(sec[0].Value) != "sealed-stack" || sec[0].VaultEntryID != "" {
			t.Fatalf("stack secrets = %+v, %v", sec, err)
		}
		// Deleting the entry clears the references (foreign keys point to the vault now).
		if err := db.DeleteVaultEntry(all, "g1"); err != nil {
			t.Fatal(err)
		}
		if g, _ := db.GetStackGit(ctx, "s1"); g.CredentialID != "" {
			t.Fatalf("after delete: %+v", g)
		}
		if s, _ := db.GetAppCatalogSource(all, "c1"); s.CredentialID != "" {
			t.Fatalf("catalog after delete: %+v", s)
		}
		perms := func(role string) []string {
			r, err := db.GetRole(ctx, role)
			if err != nil {
				t.Fatal(err)
			}
			return r.Permissions
		}
		for role, want := range map[string][]string{
			"custom-git": {"git:read", "vault:read"},
			"custom-ops": {"git:manage", "git:read", "vault:manage", "vault:read"},
			"reg":        {"registry:manage", "vault:manage", "vault:read"},
			"assistant":  {"git:manage", "git:read", "registry:manage", "vault:read"},
			"other":      {"stack:read"},
		} {
			got := perms(role)
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("%s = %v, want %v", role, got, want)
			}
		}
	})
}

func TestVaultStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := WithTenant(context.Background(), "default")
		now := time.Now().UTC().Truncate(time.Microsecond)
		exp := now.Add(48 * time.Hour)
		e := VaultEntry{ID: "v1", Name: "Stripe Live-Key", Kind: VaultToken, Secret: []byte("sealed"), Targets: []string{"api.stripe.com"},
			AIAccess: VaultAIRead, AIForBuiltin: true, ExpiresAt: &exp, RemindDays: 14, ValueChangedAt: now, CreatedBy: "admin",
			CreatedAt: now, UpdatedAt: now}
		if err := db.CreateVaultEntry(ctx, e); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateVaultEntry(ctx, VaultEntry{ID: "v2", Name: "Stripe Live-Key", Kind: VaultSecret, Secret: []byte("x"),
			ValueChangedAt: now, CreatedAt: now, UpdatedAt: now}); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate name: %v", err)
		}
		// Another tenant may use the same name and does not see the first entry.
		other := WithTenant(context.Background(), "t9")
		if _, err := db.ExecContext(ctx, db.q(`INSERT INTO tenants (id, name, slug, created_by, created_at, updated_at) VALUES ('t9', 'N', 'n', '', 0, 0)`)); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateVaultEntry(other, VaultEntry{ID: "v3", Name: "Stripe Live-Key", Kind: VaultSecret, Secret: []byte("x"),
			ValueChangedAt: now, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetVaultEntry(other, "v1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("cross-tenant get: %v", err)
		}
		got, err := db.GetVaultEntry(ctx, "v1")
		if err != nil || got.ExpiresAt == nil || !got.ExpiresAt.Equal(exp) || got.RemindDays != 14 || got.AAD() != "vault/v1" ||
			!slices.Equal(got.Targets, []string{"api.stripe.com"}) {
			t.Fatalf("get = %+v, %v", got, err)
		}
		got.Description, got.Secret, got.ValueChangedBy = "Zahlungen", []byte("new"), "marc"
		if err := db.UpdateVaultEntry(ctx, got); err != nil {
			t.Fatal(err)
		}
		if err := db.UpdateVaultEntry(other, got); !errors.Is(err, ErrNotFound) {
			t.Fatalf("cross-tenant update: %v", err)
		}
		// Usage log with dedupe for polling.
		u := VaultUsage{EntryID: "v1", ActorKind: "stack", ActorName: "shop", Action: "Git-Abruf", Outcome: VaultOutcomeOK, At: now}
		for range 3 {
			if err := db.AddVaultUsage(ctx, u, time.Hour); err != nil {
				t.Fatal(err)
			}
		}
		u.Outcome, u.Reason = VaultOutcomeBlocked, "kein erlaubtes Ziel"
		if err := db.AddVaultUsage(ctx, u, time.Hour); err != nil {
			t.Fatal(err)
		}
		lines, err := db.ListVaultUsage(ctx, "v1", 10)
		if err != nil || len(lines) != 2 || lines[0].TenantID != "default" {
			t.Fatalf("usage = %+v, %v", lines, err)
		}
		if n, err := db.CountVaultUsageSince(ctx, now.Add(-time.Minute)); err != nil || n != 2 {
			t.Fatalf("count = %d, %v", n, err)
		}
		if got, _ := db.GetVaultEntry(ctx, "v1"); got.LastUsedAt == nil {
			t.Fatal("last used not set")
		}
		// Stack secrets referring to the entry block its deletion.
		if err := db.CreateEnvironment(ctx, Environment{ID: "e1", Name: "h", Kind: EnvironmentLocal, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateStack(ctx, Stack{ID: "s1", EnvironmentID: "e1", Name: "shop", CreatedAt: now, CreatedBy: "a", DraftCompose: "x"}); err != nil {
			t.Fatal(err)
		}
		if err := db.SetStackSecret(ctx, StackSecret{StackID: "s1", Name: "STRIPE", VaultEntryID: "v1", VaultField: "value", UpdatedAt: now,
			UpdatedBy: "a"}); err != nil {
			t.Fatal(err)
		}
		if err := db.SetStackSecret(ctx, StackSecret{StackID: "s1", Name: "OWN", Value: []byte("s"), ValueHash: "h1", UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		refs, err := db.VaultSecretRefs(ctx, "v1")
		if err != nil || len(refs) != 1 || refs[0].StackName != "shop" || refs[0].SecretName != "STRIPE" || refs[0].Field != "value" {
			t.Fatalf("refs = %+v, %v", refs, err)
		}
		if same, err := db.StackSecretsWithHash(ctx, "h1"); err != nil || len(same) != 1 || same[0].SecretName != "OWN" {
			t.Fatalf("same hash = %+v, %v", same, err)
		}
		if err := db.DeleteVaultEntry(ctx, "v1"); !errors.Is(err, ErrConflict) {
			t.Fatalf("delete referenced: %v", err)
		}
		if err := db.DeleteStackSecret(ctx, "s1", "STRIPE"); err != nil {
			t.Fatal(err)
		}
		if err := db.DeleteVaultEntry(ctx, "v1"); err != nil {
			t.Fatal(err)
		}
		if lines, _ := db.ListVaultUsage(ctx, "v1", 10); len(lines) != 0 {
			t.Fatalf("usage after delete: %+v", lines)
		}
	})
}

func TestVaultUsageLines(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := WithTenant(context.Background(), "default")
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := db.CreateVaultEntry(ctx, VaultEntry{ID: "g1", Name: "GitHub", Kind: VaultToken, Secret: []byte("s"), ValueChangedAt: now,
			CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		id, err := db.InsertVaultUsage(ctx, VaultUsage{EntryID: "g1", ActorKind: "assistant", ActorName: "KI-Assistent", Action: "PR anlegen",
			Mode: "write", Outcome: VaultOutcomeOK, Reason: "im Chat freigegeben von Marc", At: now, ResourceType: "conversation", ResourceID: "c1"})
		if err != nil || id == 0 {
			t.Fatalf("insert: %d %v", id, err)
		}
		if err := db.FinishVaultUsage(ctx, id, "Pull Request #12 angelegt", VaultOutcomeOK, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := db.InsertVaultUsage(ctx, VaultUsage{EntryID: "g1", ActorKind: "assistant", Action: "Repo gelesen", Mode: "read",
			Outcome: VaultOutcomeOK, At: now, ResourceType: "conversation", ResourceID: "c1"}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.InsertVaultUsage(ctx, VaultUsage{EntryID: "g1", ActorKind: "assistant", Action: "main", Mode: "write",
			Outcome: VaultOutcomeBlocked, At: now, ResourceType: "conversation", ResourceID: "c1"}); err != nil {
			t.Fatal(err)
		}
		lines, _ := db.ListVaultUsage(ctx, "g1", 10)
		var done VaultUsage
		for _, l := range lines {
			if l.ID == id {
				done = l
			}
		}
		if done.Action != "Pull Request #12 angelegt" || done.Reason != "im Chat freigegeben von Marc" {
			t.Fatalf("finished line: %+v", done)
		}
		total, writes, err := db.VaultUseCount(ctx, "g1", now.Add(-time.Hour))
		if err != nil || total != 2 || writes != 1 {
			t.Fatalf("count: %d %d %v", total, writes, err)
		}
		uses, err := db.VaultUsesOfResource(ctx, "conversation", "c1")
		if err != nil || len(uses) != 1 || uses[0].Uses != 2 || uses[0].Writes != 1 || uses[0].Blocked != 1 {
			t.Fatalf("resource uses: %+v %v", uses, err)
		}
		if uses, _ := db.VaultUsesOfResource(WithTenant(context.Background(), "t9"), "conversation", "c1"); len(uses) != 0 {
			t.Fatalf("other tenant: %+v", uses)
		}
	})
}
