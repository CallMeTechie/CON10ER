package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestAppsStore covers catalog sources (tenant scope) and installation
// records (scoped through their stack) on both drivers.
func TestAppsStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		for _, x := range []Tenant{{ID: "ta", Name: "A", Slug: "a", CreatedAt: now, UpdatedAt: now},
			{ID: "tb", Name: "B", Slug: "b", CreatedAt: now, UpdatedAt: now}} {
			if err := db.CreateTenant(ctx, x); err != nil {
				t.Fatal(err)
			}
		}
		ctxA, ctxB := WithTenant(ctx, "ta"), WithTenant(ctx, "tb")
		if err := db.CreateGitCredential(ctxA, GitCredential{ID: "ca", Name: "a", Kind: GitCredentialHTTPS, Secret: []byte("x"), CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		src := AppCatalogSource{ID: "sa", Name: "Kanzlei", URL: "https://git.example.de/apps.git", CredentialID: "ca", Enabled: true,
			CreatedAt: now, UpdatedAt: now}
		if err := db.CreateAppCatalogSource(ctxA, src); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateAppCatalogSource(ctxA, AppCatalogSource{ID: "sx", Name: "Kanzlei", URL: "x", CreatedAt: now, UpdatedAt: now}); !errors.Is(err, ErrConflict) {
			t.Fatalf("name twice: %v", err)
		}
		// Same name in another tenant is fine.
		if err := db.CreateAppCatalogSource(ctxB, AppCatalogSource{ID: "sb", Name: "Kanzlei", URL: "x", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if l, _ := db.ListAppCatalogSources(ctxA); len(l) != 1 || l[0].ID != "sa" || l[0].TenantID != "ta" || l[0].CredentialID != "ca" {
			t.Fatalf("A: %+v", l)
		}
		if _, err := db.GetAppCatalogSource(ctxB, "sa"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("B reads A: %v", err)
		}
		if err := db.DeleteAppCatalogSource(ctxB, "sa"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("B deletes A: %v", err)
		}
		src.Name, src.UpdatedAt = "Kanzlei-Katalog", now
		if err := db.UpdateAppCatalogSource(ctxB, src); !errors.Is(err, ErrNotFound) {
			t.Fatalf("B updates A: %v", err)
		}
		if err := db.UpdateAppCatalogSource(ctxA, src); err != nil {
			t.Fatal(err)
		}
		if err := db.RecordAppCatalogFetch(ctx, "sa", AppCatalogSource{Files: `{"catalog.yaml":"name: x"}`, CommitID: "abc", FetchedAt: &now,
			Signature: "signed", KeyID: "k1"}); err != nil {
			t.Fatal(err)
		}
		// A failed refresh keeps the files and records the error.
		if err := db.RecordAppCatalogFetch(ctx, "sa", AppCatalogSource{FetchedAt: &now, LastError: "kaputt", Signature: "invalid"}); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetAppCatalogSource(ctxA, "sa")
		if err != nil || got.Files == "" || got.CommitID != "abc" || got.LastError != "kaputt" || got.Signature != "invalid" || got.Name != "Kanzlei-Katalog" ||
			got.FetchedAt == nil || !got.FetchedAt.Equal(now) {
			t.Fatalf("after refresh: %+v %v", got, err)
		}
		// Deleting the credential keeps the source.
		if err := db.DeleteGitCredential(ctxA, "ca"); err != nil {
			t.Fatal(err)
		}
		if got, _ := db.GetAppCatalogSource(ctxA, "sa"); got.CredentialID != "" {
			t.Fatalf("credential: %+v", got)
		}

		// Installations follow the tenant of their stack.
		for _, e := range []struct {
			ctx context.Context
			id  string
		}{{ctxA, "ea"}, {ctxB, "eb"}} {
			if err := db.CreateEnvironment(e.ctx, Environment{ID: e.id, Name: e.id, Kind: EnvironmentAgent, CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
			if err := db.CreateStack(ctx, Stack{ID: "st-" + e.id, EnvironmentID: e.id, Name: "cloud", CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
			if err := db.PutAppInstall(ctx, AppInstall{StackID: "st-" + e.id, SourceID: "official", AppID: "nextcloud", TemplateVersion: 1,
				AppVersion: "35.0.4", Params: `{"A":"b"}`, InstalledAt: now, UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
		}
		if l, _ := db.ListAppInstalls(ctxA); len(l) != 1 || l[0].StackID != "st-ea" || l[0].Params != `{"A":"b"}` {
			t.Fatalf("A installs: %+v", l)
		}
		if _, err := db.GetAppInstall(ctxB, "st-ea"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("B reads A's install: %v", err)
		}
		if err := db.PutAppInstall(ctx, AppInstall{StackID: "st-ea", SourceID: "official", AppID: "nextcloud", TemplateVersion: 2,
			AppVersion: "35.0.5", InstalledAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if a, _ := db.GetAppInstall(ctxA, "st-ea"); a.TemplateVersion != 2 || a.AppVersion != "35.0.5" {
			t.Fatalf("replace: %+v", a)
		}
		// The host moves to tenant B: the installation moves with its stack.
		if _, err := db.AssignEnvironment(ctx, "ea", "tb", now); err != nil {
			t.Fatal(err)
		}
		if l, _ := db.ListAppInstalls(ctxB); len(l) != 2 {
			t.Fatalf("after the move: %+v", l)
		}
		if err := db.DeleteStack(ctx, "st-ea"); err != nil {
			t.Fatal(err)
		}
		if l, _ := db.ListAppInstalls(ctx); len(l) != 1 {
			t.Fatalf("after deleting the stack: %+v", l)
		}
		// Deleting a tenant removes its sources.
		if err := db.DeleteTenant(ctx, "ta"); err != nil {
			t.Fatal(err)
		}
		if l, _ := db.ListAppCatalogSources(ctx); len(l) != 1 || l[0].ID != "sb" {
			t.Fatalf("after deleting tenant A: %+v", l)
		}
	})
}
