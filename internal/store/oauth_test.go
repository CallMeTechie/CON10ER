package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestOAuthStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := db.CreateUser(ctx, User{ID: "sa", Username: "claude", Role: "assistant", Kind: UserKindService, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := db.UpsertOAuthClient(ctx, OAuthClient{ClientID: "https://c.example/c", Name: "C", RedirectURIs: []string{"https://c.example/cb"}, FetchedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := db.UpsertOAuthClient(ctx, OAuthClient{ClientID: "https://c.example/c", Name: "C2", Logo: "data:image/png;base64,AA", FetchedAt: now}); err != nil {
			t.Fatal(err)
		}
		// Requests are single use.
		r := OAuthRequest{ID: "r1", BrowserHash: "b", ClientID: "https://c.example/c", RedirectURI: "https://c.example/cb", CodeChallenge: "x",
			Resource: "https://s.example/mcp", CreatedAt: now, ExpiresAt: now.Add(time.Minute)}
		if err := db.CreateOAuthRequest(ctx, r); err != nil {
			t.Fatal(err)
		}
		if got, err := db.TakeOAuthRequest(ctx, "r1"); err != nil || got.ClientID != r.ClientID || !got.ExpiresAt.Equal(r.ExpiresAt) {
			t.Fatalf("take: %+v %v", got, err)
		}
		if _, err := db.TakeOAuthRequest(ctx, "r1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("take twice: %v", err)
		}
		// Code, grant, tokens.
		code := OAuthCode{CodeHash: "c1", ClientID: r.ClientID, RedirectURI: r.RedirectURI, CodeChallenge: "x", Resource: r.Resource,
			UserID: "sa", TenantID: DefaultTenantID, ApprovedBy: "admin", CreatedAt: now, ExpiresAt: now.Add(time.Minute)}
		if err := db.CreateOAuthCode(ctx, code); err != nil {
			t.Fatal(err)
		}
		if got, err := db.RedeemOAuthCode(ctx, "c1", now); err != nil || got.UserID != "sa" || got.UsedAt != nil {
			t.Fatalf("redeem: %+v %v", got, err)
		}
		exp := now.Add(30 * 24 * time.Hour)
		tok := APIToken{ID: "t1", UserID: "sa", Name: "OAuth: C", Prefix: "c10o_oauth", TokenHash: "unused", ExpiresAt: &exp, CreatedAt: now,
			TenantID: DefaultTenantID}
		g := OAuthGrant{ID: "g1", TenantID: DefaultTenantID, APITokenID: "t1", UserID: "sa", ClientID: r.ClientID, ClientName: "C",
			RedirectURI: r.RedirectURI, Scope: "mcp", Resource: r.Resource, ApprovedBy: "admin", CreatedAt: now, ExpiresAt: exp}
		toks := []OAuthToken{{TokenHash: "a1", GrantID: "g1", Kind: OAuthAccess, CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
			{TokenHash: "f1", GrantID: "g1", Kind: OAuthRefresh, CreatedAt: now, ExpiresAt: exp}}
		if err := db.CreateOAuthGrant(ctx, tok, g, "c1", toks); err != nil {
			t.Fatal(err)
		}
		at, gg, err := db.LookupOAuthToken(ctx, "a1")
		if err != nil || at.Kind != OAuthAccess || gg.UserName != "claude" || gg.ClientLogo == "" || gg.APITokenID != "t1" {
			t.Fatalf("lookup: %+v %+v %v", at, gg, err)
		}
		// Rotation; the old refresh token again revokes the grant.
		exp2 := exp.Add(time.Hour)
		if err := db.RotateOAuthRefresh(ctx, "f1", now, exp2, []OAuthToken{{TokenHash: "a2", Kind: OAuthAccess, CreatedAt: now,
			ExpiresAt: now.Add(time.Hour)}, {TokenHash: "f2", Kind: OAuthRefresh, CreatedAt: now, ExpiresAt: exp2}}); err != nil {
			t.Fatal(err)
		}
		if _, g2, err := db.LookupOAuthToken(ctx, "f2"); err != nil || !g2.ExpiresAt.Equal(exp2) {
			t.Fatalf("rotated: %+v %v", g2, err)
		}
		if at, _ := db.GetAPIToken(ctx, "t1"); at.ExpiresAt == nil || !at.ExpiresAt.Equal(exp2) {
			t.Fatalf("api token expiry: %+v", at)
		}
		if err := db.RotateOAuthRefresh(ctx, "f1", now, exp2, nil); !errors.Is(err, ErrOAuthReuse) {
			t.Fatalf("reuse: %v", err)
		}
		if _, _, err := db.LookupOAuthToken(ctx, "a2"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("token after reuse: %v", err)
		}
		if _, err := db.GetAPIToken(ctx, "t1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("api token after reuse: %v", err)
		}
		// Code replay revokes the grant it produced.
		if err := db.CreateOAuthCode(ctx, OAuthCode{CodeHash: "c2", ClientID: r.ClientID, RedirectURI: r.RedirectURI, CodeChallenge: "x",
			Resource: r.Resource, UserID: "sa", TenantID: DefaultTenantID, CreatedAt: now, ExpiresAt: now.Add(time.Minute)}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.RedeemOAuthCode(ctx, "c2", now); err != nil {
			t.Fatal(err)
		}
		tok.ID, tok.TokenHash, g.ID, g.APITokenID = "t2", "unused2", "g2", "t2"
		if err := db.CreateOAuthGrant(ctx, tok, g, "c2", []OAuthToken{{TokenHash: "a3", GrantID: "g2", Kind: OAuthAccess, CreatedAt: now,
			ExpiresAt: now.Add(time.Hour)}}); err != nil {
			t.Fatal(err)
		}
		if c, err := db.RedeemOAuthCode(ctx, "c2", now); !errors.Is(err, ErrOAuthReuse) || c.GrantID != "g2" {
			t.Fatalf("code replay: %+v %v", c, err)
		}
		if list, err := db.ListOAuthGrants(ctx); err != nil || len(list) != 0 {
			t.Fatalf("grants after replay: %+v %v", list, err)
		}
		// Deleting the API token (or the account) ends the grant.
		tok.ID, tok.TokenHash, g.ID, g.APITokenID = "t3", "unused3", "g3", "t3"
		if err := db.CreateOAuthGrant(ctx, tok, g, "", []OAuthToken{{TokenHash: "a4", GrantID: "g3", Kind: OAuthAccess, CreatedAt: now,
			ExpiresAt: now.Add(time.Hour)}}); err != nil {
			t.Fatal(err)
		}
		if err := db.TouchOAuthGrant(ctx, "g3", now, "10.0.0.9"); err != nil {
			t.Fatal(err)
		}
		if list, err := db.ListOAuthGrants(WithTenant(ctx, DefaultTenantID)); err != nil || len(list) != 1 || list[0].LastUsedIP != "10.0.0.9" {
			t.Fatalf("list: %+v %v", list, err)
		}
		if list, _ := db.ListOAuthGrants(WithTenant(ctx, "other")); len(list) != 0 {
			t.Fatalf("other tenant: %+v", list)
		}
		if err := db.DeleteOAuthGrant(WithTenant(ctx, "other"), "g3"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("delete from other tenant: %v", err)
		}
		if err := db.DeleteAPIToken(ctx, "t3"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := db.LookupOAuthToken(ctx, "a4"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("token after api token delete: %v", err)
		}
		// Cleanup removes expired rows.
		if err := db.CleanupOAuth(ctx, now.Add(40*24*time.Hour)); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM oauth_codes`).Scan(&n); err != nil || n != 0 {
			t.Fatalf("codes left: %d %v", n, err)
		}
	})
}

func TestAssistantAccounts(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		for _, id := range []string{"a1", "a2"} {
			if err := db.CreateUser(ctx, User{ID: id, Username: "u" + id, Role: "assistant", Kind: UserKindService, CreatedAt: now, UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
			if err := db.CreateAssistantAccount(ctx, AssistantAccount{UserID: id, TenantID: DefaultTenantID, Kind: AssistantAccountProgram,
				ClientKey: "k" + id, CreatedAt: now.Add(-40 * 24 * time.Hour)}); err != nil {
				t.Fatal(err)
			}
		}
		exp := now.Add(time.Hour)
		if err := db.CreateAPIToken(ctx, APIToken{ID: "t", UserID: "a2", Name: "x", Prefix: "p", TokenHash: "h", ExpiresAt: &exp, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if a, err := db.FindAssistantAccount(ctx, DefaultTenantID, AssistantAccountProgram, "ka1"); err != nil || a.UserName != "ua1" {
			t.Fatalf("find: %+v %v", a, err)
		}
		if err := db.SetAssistantReminded(ctx, "a1", now); err != nil {
			t.Fatal(err)
		}
		stale, err := db.StaleAssistantAccounts(ctx, now.Add(-30*24*time.Hour))
		if err != nil || len(stale) != 1 || stale[0].UserID != "a1" || stale[0].RemindedAt == nil {
			t.Fatalf("stale: %+v %v", stale, err)
		}
		if list, err := db.ListAssistantAccounts(WithTenant(ctx, "other")); err != nil || len(list) != 0 {
			t.Fatalf("other tenant: %+v %v", list, err)
		}
	})
}
