package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// shopTest is a server with the stack of the shop and everything the server
// logged and answered.
type shopTest struct {
	*cloudTest
	stack store.Stack
	log   *syncBuffer
	seen  *strings.Builder // every answer of the endpoints
}

func newShopTest(t *testing.T) *shopTest {
	t.Helper()
	log := &syncBuffer{}
	c := newCloudTest(t, func(o *Options) {
		o.Logger = slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	return &shopTest{cloudTest: c, stack: c.addStack(t, "con10er-shop", c.envID), log: log, seen: &strings.Builder{}}
}

func (e *cloudTest) addStack(t *testing.T, name, envID string) store.Stack {
	t.Helper()
	s := store.Stack{ID: "stack-" + name, EnvironmentID: envID, Name: name, CreatedAt: time.Now(), CreatedBy: "admin",
		DraftCompose: "services:\n  web:\n    image: shop\n    environment:\n      CON10ER_CLOUD_TOKEN: ${CON10ER_CLOUD_TOKEN}\n"}
	if err := e.db.CreateStack(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	return s
}

func (e *shopTest) call(t *testing.T, c *cl, method, path string, body any) (int, api.CloudShopLink, string) {
	t.Helper()
	st, raw := c.keyed(method, "/cloud/shop-link"+path, body, "")
	e.seen.WriteString(raw)
	var l api.CloudShopLink
	var er api.Error
	_ = json.Unmarshal([]byte(raw), &l)
	_ = json.Unmarshal([]byte(raw), &er)
	return st, l, er.Code
}

const adminPass = "admin password 1"

func (e *shopTest) connect(t *testing.T) api.CloudShopLink {
	t.Helper()
	st, l, code := e.call(t, e.admin, "POST", "", map[string]any{"stackId": e.stack.ID, "password": adminPass})
	if st != 200 {
		t.Fatalf("connect: %d %s", st, code)
	}
	return l
}

// secret is the token in the secret of the stack, as a deployed shop gets it.
func (e *shopTest) secret(t *testing.T) string {
	t.Helper()
	vals, _, err := e.h.stackSecrets(context.Background(), e.stack.ID)
	if err != nil {
		t.Fatal(err)
	}
	return vals[shopSecretName]
}

func (e *shopTest) asShop(token string) *cl {
	c := e.client()
	c.bearer = token
	return c
}

func TestShopConnect(t *testing.T) {
	e := newShopTest(t)
	st, l, _ := e.call(t, e.admin, "GET", "", nil)
	if st != 200 || l.Connected || l.Stacks == nil || len(*l.Stacks) != 1 || !(*l.Stacks)[0].Suggested || !(*l.Stacks)[0].SecretUsed ||
		l.ShopAdminUrl != "https://con10er.com/de/admin/kunden" {
		t.Fatalf("before: %d %+v", st, l)
	}
	l = e.connect(t)
	if !l.Connected || deref(l.StackName) != "con10er-shop" || l.ConnectedAt == nil || deref(l.ConnectedBy) != "admin" || l.LastUsedAt != nil ||
		!deref(l.DeployNeeded) || deref(l.SecretChanged) || !deref(l.SecretUsed) {
		t.Fatalf("connected: %+v", l)
	}
	token := e.secret(t)
	if !strings.HasPrefix(token, auth.TokenPrefix) {
		t.Fatal("no token in the secret")
	}
	// The token works for the cloud API and for nothing else.
	shop := e.asShop(token)
	if st := shop.do("GET", "/cloud/tenants", nil, nil); st != 200 {
		t.Fatalf("cloud API: %d", st)
	}
	var me api.Me
	if shop.do("GET", "/auth/me", nil, &me); !slices.Equal(me.Permissions, []string{auth.PermCloudManage}) || me.User.Username != "shop" || me.User.Kind != api.UserKindService {
		t.Fatalf("rights of the shop: %+v %v", me.User, me.Permissions)
	}
	u, err := e.db.GetUserByUsername(context.Background(), "shop")
	if err != nil {
		t.Fatal(err)
	}
	g, err := e.auth.Grants(context.Background(), u, nil) // without the limits of the token
	if err != nil || g.PlatformAdmin() || !g.Has(auth.PermCloudManage) {
		t.Fatalf("grants: %v %v", g, err)
	}
	for _, p := range auth.Catalog {
		if p.Name != auth.PermCloudManage && g.Has(p.Name) {
			t.Errorf("the account of the shop holds %s", p.Name)
		}
	}
	for _, p := range [][2]string{{"GET", "/cloud/shop-link"}, {"GET", "/stacks/" + e.stack.ID + "/secrets"}, {"GET", "/users"}, {"POST", "/tenants"}} {
		var body any
		if p[0] == "POST" {
			body = map[string]any{"name": "x"}
		}
		if st := shop.do(p[0], p[1], body, nil); st < 400 {
			t.Errorf("shop: %v = %d", p, st)
		}
	}
	// Last use shows up.
	if _, l, _ = e.call(t, e.admin, "GET", "", nil); l.LastUsedAt == nil {
		t.Error("no last use")
	}
	// Deployed: nothing to do any more.
	if _, err := e.db.Exec(sqlFor(e.db, `UPDATE stacks SET deployed_at = ? WHERE id = ?`), time.Now().Add(time.Second).UnixMicro(), e.stack.ID); err != nil {
		t.Fatal(err)
	}
	if _, l, _ = e.call(t, e.admin, "GET", "", nil); deref(l.DeployNeeded) {
		t.Error("deploy still asked for")
	}
	// Twice is refused, it would leave tokens behind.
	if st, _, code := e.call(t, e.admin, "POST", "", map[string]any{"stackId": e.stack.ID, "password": adminPass}); st != 409 || code != "shop_connected" {
		t.Errorf("connecting twice: %d %s", st, code)
	}
	// A secret changed by hand is noticed.
	if st := e.admin.do("PUT", "/stacks/"+e.stack.ID+"/secrets/"+shopSecretName, map[string]any{"value": "something else"}, nil); st != 200 {
		t.Fatal(st)
	}
	if _, l, _ = e.call(t, e.admin, "GET", "", nil); !deref(l.SecretChanged) {
		t.Error("a changed secret is not reported")
	}
	e.noLeak(t, token)
}

// noLeak checks answers, audit log and server log for the value of a token.
func (e *shopTest) noLeak(t *testing.T, tokens ...string) {
	t.Helper()
	audit := asJSON(e.audits(t, ""))
	for _, tok := range tokens {
		if len(tok) < 20 {
			t.Fatalf("not a token: %q", tok)
		}
		for where, text := range map[string]string{"an answer": e.seen.String(), "the audit log": audit, "the server log": e.log.String()} {
			if strings.Contains(text, tok) || strings.Contains(text, tok[len(auth.TokenPrefix)+8:]) {
				t.Errorf("the token is in %s", where)
			}
		}
		// Neither in the clear anywhere in the settings or secrets.
		var n int
		text := `CAST(value AS TEXT)`
		if onPostgres(e.db) {
			text = `encode(value, 'escape')`
		}
		if err := e.db.QueryRow(sqlFor(e.db, `SELECT (SELECT COUNT(*) FROM settings WHERE value LIKE '%' || ? || '%') +
			(SELECT COUNT(*) FROM stack_secrets WHERE `+text+` LIKE '%' || ? || '%')`), tok, tok).Scan(&n); err != nil || n != 0 {
			t.Errorf("the token is stored in the clear: %d %v", n, err)
		}
	}
	if len(audit) < 100 || e.seen.Len() < 100 {
		t.Error("nothing to look at")
	}
}

func TestShopRotate(t *testing.T) {
	e := newShopTest(t)
	if st, _, code := e.call(t, e.admin, "POST", "/rotate", map[string]any{"password": adminPass}); st != 409 || code != "shop_not_connected" {
		t.Errorf("rotate without connection: %d %s", st, code)
	}
	e.connect(t)
	first := e.secret(t)
	st, l, code := e.call(t, e.admin, "POST", "/rotate", map[string]any{"password": adminPass})
	if st != 200 || !deref(l.DeployNeeded) || l.PreviousTokenUntil == nil || l.LastUsedAt != nil {
		t.Fatalf("rotate: %d %s %+v", st, code, l)
	}
	second := e.secret(t)
	if second == first || second == "" {
		t.Fatal("no new token in the secret")
	}
	// The running shop keeps working with the token before …
	for range 2 {
		if st := e.asShop(first).do("GET", "/cloud/tenants", nil, nil); st != 200 {
			t.Fatalf("running shop: %d", st)
		}
	}
	if until := time.Until(*l.PreviousTokenUntil); until > 24*time.Hour || until < 23*time.Hour {
		t.Errorf("grace: %s", until)
	}
	// … until the new one is used for the first time.
	if st := e.asShop(second).do("GET", "/cloud/tenants", nil, nil); st != 200 {
		t.Fatalf("new token: %d", st)
	}
	if st := e.asShop(first).do("GET", "/cloud/tenants", nil, nil); st != 401 {
		t.Errorf("old token after the first use of the new one: %d", st)
	}
	if _, l, _ = e.call(t, e.admin, "GET", "", nil); l.PreviousTokenUntil != nil || l.LastUsedAt == nil {
		t.Errorf("status: %+v", l)
	}
	// Never used: the old one ends by itself.
	e.call(t, e.admin, "POST", "/rotate", map[string]any{"password": adminPass})
	third := e.secret(t)
	if _, err := e.db.Exec(sqlFor(e.db, `UPDATE api_tokens SET expires_at = expires_at - ? WHERE expires_at IS NOT NULL`), (25 * time.Hour).Microseconds()); err != nil {
		t.Fatal(err)
	}
	if st := e.asShop(second).do("GET", "/cloud/tenants", nil, nil); st != 401 {
		t.Errorf("old token after its time: %d", st)
	}
	// Renewing twice leaves no more than two tokens.
	e.call(t, e.admin, "POST", "/rotate", map[string]any{"password": adminPass})
	fourth := e.secret(t)
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM api_tokens t JOIN users u ON u.id = t.user_id WHERE u.username = 'shop'`).Scan(&n); err != nil || n != 2 {
		t.Errorf("%d tokens, %v", n, err)
	}
	if n := len(e.audits(t, "cloud.shop.rotate")); n != 3 {
		t.Errorf("%d audit entries", n)
	}
	e.noLeak(t, first, second, third, fourth)

	// Without its stack there is nothing to renew.
	if _, err := e.db.Exec(sqlFor(e.db, `DELETE FROM stacks WHERE id = ?`), e.stack.ID); err != nil {
		t.Fatal(err)
	}
	if st, _, code := e.call(t, e.admin, "POST", "/rotate", map[string]any{"password": adminPass}); st != 409 || code != "shop_stack_gone" {
		t.Errorf("stack deleted: %d %s", st, code)
	}
	if _, l, _ = e.call(t, e.admin, "GET", "", nil); !l.Connected || !deref(l.StackMissing) {
		t.Errorf("status without the stack: %+v", l)
	}
	if st, _, code := e.call(t, e.admin, "POST", "/disconnect", map[string]any{"password": adminPass}); st != 204 {
		t.Errorf("disconnect without the stack: %d %s", st, code)
	}
}

func TestShopDisconnect(t *testing.T) {
	e := newShopTest(t)
	e.connect(t)
	first := e.secret(t)
	e.call(t, e.admin, "POST", "/rotate", map[string]any{"password": adminPass})
	second := e.secret(t)
	if st, _, code := e.call(t, e.admin, "POST", "/disconnect", map[string]any{"password": adminPass}); st != 204 {
		t.Fatalf("disconnect: %d %s", st, code)
	}
	for _, tok := range []string{first, second} {
		if st := e.asShop(tok).do("GET", "/cloud/tenants", nil, nil); st != 401 {
			t.Errorf("token after disconnecting: %d", st)
		}
	}
	if e.secret(t) != "" {
		t.Error("the secret is still there")
	}
	if _, err := e.db.GetUserByUsername(context.Background(), "shop"); err == nil {
		t.Error("the account is still there")
	}
	if _, l, _ := e.call(t, e.admin, "GET", "", nil); l.Connected || l.Stacks == nil {
		t.Errorf("status: %+v", l)
	}
	if len(e.audits(t, "cloud.shop.disconnect")) != 1 || len(e.audits(t, "cloud.shop.connect")) != 1 {
		t.Error("audit entries missing")
	}
	// Again from the start; a secret of the operator stays when disconnecting.
	e.connect(t)
	third := e.secret(t)
	e.admin.do("PUT", "/stacks/"+e.stack.ID+"/secrets/"+shopSecretName, map[string]any{"value": "set by hand"}, nil)
	e.call(t, e.admin, "POST", "/disconnect", map[string]any{"password": adminPass})
	if e.secret(t) != "set by hand" {
		t.Error("a secret set by hand was deleted")
	}
	e.noLeak(t, first, second, third)
}

// Only a platform administrator in person, confirmed just now.
func TestShopWhoMay(t *testing.T) {
	e := newShopTest(t)
	_, jana := e.order(t, cloudOrder("acme"))
	viewer := e.userWithRole(e.admin, "viewer1", "administrator") // administrator of the tenant only
	var tok api.ApiTokenCreated
	if st := e.admin.do("POST", "/auth/tokens", map[string]any{"name": "admin token"}, &tok); st != 201 {
		t.Fatal(st)
	}
	bot := e.asShop(tok.Secret)
	connect := map[string]any{"stackId": e.stack.ID, "password": adminPass}
	for _, p := range []string{"", "/rotate", "/disconnect"} {
		for who, c := range map[string]struct {
			c    *cl
			st   int
			code string
		}{
			"nobody":                                  {e.client(), 401, "unauthenticated"},
			"administrator of a customer":             {jana, 403, "forbidden"},
			"administrator of a tenant":               {viewer, 403, "forbidden"},
			"service account with cloud:manage":       {e.shop, 403, "session_required"},
			"API token of the platform administrator": {bot, 403, "session_required"},
		} {
			if st, _, code := e.call(t, c.c, "POST", p, connect); st != c.st || (code != c.code && c.st != 401) {
				t.Errorf("%s: %q = %d %s", who, p, st, code)
			}
		}
	}
	if st, _, _ := e.call(t, bot, "GET", "", nil); st != 403 {
		t.Errorf("status with a token: %d", st)
	}
	// Confirmation: the password …
	if st, _, code := e.call(t, e.admin, "POST", "", map[string]any{"stackId": e.stack.ID}); st != 403 || code != "password_required" {
		t.Errorf("without password: %d %s", st, code)
	}
	if st, _, code := e.call(t, e.admin, "POST", "", map[string]any{"stackId": e.stack.ID, "password": "wrong"}); st != 400 || code != "invalid_password" {
		t.Errorf("wrong password: %d %s", st, code)
	}
	// … or a second factor confirmed a moment ago; the password is not enough then.
	enableTOTP(t, e.admin)
	if _, err := e.db.Exec(sqlFor(e.db, `UPDATE sessions SET mfa_at = ?`), time.Now().Add(-StepUpWindow-time.Minute).UnixMicro()); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"", "/rotate", "/disconnect"} {
		if st, _, code := e.call(t, e.admin, "POST", p, connect); st != 403 || code != "step_up_required" {
			t.Errorf("old second factor: %q = %d %s", p, st, code)
		}
	}
	if e.secret(t) != "" {
		t.Fatal("a refused attempt wrote a secret")
	}
	if _, err := e.db.Exec(sqlFor(e.db, `UPDATE sessions SET mfa_at = ?`), time.Now().UnixMicro()); err != nil {
		t.Fatal(err)
	}
	if st, _, code := e.call(t, e.admin, "POST", "", map[string]any{"stackId": e.stack.ID}); st != 200 {
		t.Errorf("fresh second factor: %d %s", st, code)
	}
	// No tool for assistants or MCP reaches it (TestToolInventory refuses an operation with a tool in this list).
	for _, op := range []string{"getCloudShopLink", "connectCloudShop", "rotateCloudShopToken", "disconnectCloudShop"} {
		if excludedOperations[op] == "" {
			t.Errorf("%s is not excluded", op)
		}
	}
}

// Accounts, roles and stacks that are not the shop's are left alone.
func TestShopForeign(t *testing.T) {
	e := newShopTest(t)
	team := cloudOrder("acme")
	team.Plan = "team" // own hosts
	_, jana := e.order(t, team)
	envID, _, _ := e.host(t, jana, "h1")
	foreign := e.addStack(t, "customer", envID)
	_, l, _ := e.call(t, e.admin, "GET", "", nil)
	if l.Stacks == nil || slices.ContainsFunc(*l.Stacks, func(s api.CloudShopStack) bool { return s.Id == foreign.ID }) {
		t.Error("the stack of a customer is offered")
	}
	if st, _, code := e.call(t, e.admin, "POST", "", map[string]any{"stackId": foreign.ID, "password": adminPass}); st != 403 || code != "shop_stack_foreign" {
		t.Errorf("stack of a customer: %d %s", st, code)
	}
	if st, _, code := e.call(t, e.admin, "POST", "", map[string]any{"stackId": "nope", "password": adminPass}); st != 404 {
		t.Errorf("unknown stack: %d %s", st, code)
	}
	ctx := context.Background()
	refused := func(what string) {
		t.Helper()
		if st, _, code := e.call(t, e.admin, "POST", "", map[string]any{"stackId": e.stack.ID, "password": adminPass}); st != 409 || code != "shop_account_taken" {
			t.Errorf("%s: %d %s", what, st, code)
		}
		if e.secret(t) != "" {
			t.Errorf("%s: a token was written", what)
		}
	}
	if _, err := e.auth.CreateServiceAccount(ctx, "shop", "", auth.RoleAdministrator); err != nil {
		t.Fatal(err)
	}
	refused("account with other rights")
	if _, err := e.db.Exec(sqlFor(e.db, `UPDATE users SET role = ? WHERE username = 'shop'`), shopRoleName); err != nil {
		t.Fatal(err)
	}
	u, _ := e.db.GetUserByUsername(ctx, "shop")
	if err := e.db.CreateBinding(ctx, store.RoleBinding{ID: "extra", SubjectType: store.SubjectUser, SubjectID: u.ID, Role: auth.RoleViewer, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	refused("account with another binding")
	if err := e.db.DeleteUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.db.UpdateRole(ctx, store.RoleDef{Name: shopRoleName, Permissions: []string{auth.PermCloudManage, auth.PermUserManage}, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	refused("role with more rights")
	if err := e.db.UpdateRole(ctx, store.RoleDef{Name: shopRoleName, Permissions: []string{auth.PermCloudManage}, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	e.connect(t)
}
