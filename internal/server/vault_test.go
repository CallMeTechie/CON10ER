package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/store"
)

// raw fetches a response body as text (to check that values never leak).
func (c *cl) rawJSON(method, path string, body any) (int, string) {
	c.t.Helper()
	var out json.RawMessage
	code := c.do(method, path, body, &out)
	return code, string(out)
}

func TestVaultAPI(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	const stripe = "sk_live_vault_test_4711"
	exp := time.Now().Add(12 * 24 * time.Hour).UTC().Truncate(time.Second)
	var tok api.VaultEntry
	code, body := admin.rawJSON("POST", "/vault", api.VaultEntryInput{Name: ptr("Stripe Live-Key"), Kind: ptr(api.VaultKind("token")),
		Value: ptr(stripe), Description: ptr("Zahlungen im Shop"), Targets: &[]string{"API.Stripe.com", "api.stripe.com"},
		ExpiresAt: &exp, RemindDays: ptr(14)})
	if code != 201 || strings.Contains(body, stripe) {
		t.Fatalf("create: %d %s", code, body)
	}
	_ = json.Unmarshal([]byte(body), &tok)
	if !tok.HasValue || tok.Status != "expiring" || tok.DaysLeft == nil || *tok.DaysLeft != 12 || len(tok.Targets) != 1 ||
		tok.Targets[0] != "api.stripe.com" || tok.AiAccess != "off" || !tok.WriteNeedsApproval {
		t.Fatalf("token entry: %+v", tok)
	}
	if code := admin.do("POST", "/vault", api.VaultEntryInput{Name: ptr("Stripe Live-Key"), Kind: ptr(api.VaultKind("secret")), Value: ptr("x")}, nil); code != 409 {
		t.Fatalf("duplicate name: %d", code)
	}
	if code := admin.do("POST", "/vault", api.VaultEntryInput{Name: ptr("Ohne Wert"), Kind: ptr(api.VaultKind("secret"))}, nil); code != 400 {
		t.Fatalf("without value: %d", code)
	}
	if code := admin.do("POST", "/vault", api.VaultEntryInput{Name: ptr("Ziel"), Kind: ptr(api.VaultKind("secret")), Value: ptr("x"),
		Targets: &[]string{"https://github.com/x"}}, nil); code != 400 {
		t.Fatalf("bad target: %d", code)
	}
	var smtp, gh, deploy, reg api.VaultEntry
	if code := admin.do("POST", "/vault", api.VaultEntryInput{Name: ptr("OVH SMTP"), Kind: ptr(api.VaultKind("userpass")), Username: ptr("hello@example.com"),
		Value: ptr("smtp-pass-4711"), Targets: &[]string{"ssl0.ovh.net:465"}}, &smtp); code != 201 {
		t.Fatalf("userpass: %d", code)
	}
	if code := admin.do("POST", "/vault", api.VaultEntryInput{Name: ptr("GitHub (Token)"), Kind: ptr(api.VaultKind("git")), Value: ptr("ghp_x4711"),
		AiAccess: ptr(api.VaultAIAccess("write")), Targets: &[]string{"github.com", "api.github.com"}}, &gh); code != 201 ||
		gh.AuthMode == nil || *gh.AuthMode != "https" || gh.AiAccess != "write" {
		t.Fatalf("git: %d %+v", code, gh)
	}
	if code := admin.do("POST", "/vault", api.VaultEntryInput{Name: ptr("Gitea Deploy-Key"), Kind: ptr(api.VaultKind("git")),
		AuthMode: ptr(api.VaultEntryInputAuthMode("ssh")), GenerateKey: ptr(true)}, &deploy); code != 201 || deploy.PublicKey == nil || deploy.Fingerprint == nil {
		t.Fatalf("ssh: %d %+v", code, deploy)
	}
	if code := admin.do("POST", "/vault", api.VaultEntryInput{Name: ptr("ghcr.io Pull-Token"), Kind: ptr(api.VaultKind("registry")),
		Host: ptr("ghcr.io/acme"), Username: ptr("bot"), Value: ptr("ghcr-4711")}, &reg); code != 201 || deref(reg.Host) != "ghcr.io/acme" || !reg.UsedBy.ImagePulls {
		t.Fatalf("registry: %d %+v", code, reg)
	}
	// The old APIs see the entries of their kind.
	var creds []api.GitCredential
	if admin.do("GET", "/git-credentials", nil, &creds); len(creds) != 2 {
		t.Fatalf("git credentials facade: %+v", creds)
	}
	var regs []api.RegistryCredential
	if admin.do("GET", "/registry-credentials", nil, &regs); len(regs) != 1 || regs[0].Host != "ghcr.io/acme" {
		t.Fatalf("registries facade: %+v", regs)
	}
	code, body = admin.rawJSON("GET", "/vault", nil)
	var ov api.VaultOverview
	_ = json.Unmarshal([]byte(body), &ov)
	if code != 200 || ov.Total != 5 || ov.ExpiringCount != 1 || ov.NextExpiring == nil || ov.NextExpiring.Name != "Stripe Live-Key" ||
		ov.AiCount != 1 || ov.AiWriteCount != 1 {
		t.Fatalf("overview: %d %+v", code, ov)
	}
	for _, v := range []string{stripe, "smtp-pass-4711", "ghp_x4711", "ghcr-4711", "PRIVATE KEY"} {
		if strings.Contains(body, v) {
			t.Fatalf("value %q in list", v)
		}
	}

	// Stack secrets refer to entries.
	var st api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: uniqueName("c10vault"),
		Compose: "services:\n  web:\n    image: busybox:1.37\n    environment:\n      KEY: ${STRIPE_SECRET_KEY}\n"}, &st); code != 201 {
		t.Fatalf("stack: %d", code)
	}
	sid := *st.Id
	var sec api.StackSecret
	if code := admin.do("PUT", "/stacks/"+sid+"/secrets/STRIPE_SECRET_KEY", api.SetSecretRequest{VaultEntryId: &tok.Id}, &sec); code != 200 ||
		sec.Source != "vault" || deref(sec.VaultEntryName) != "Stripe Live-Key" || deref(sec.VaultField) != "value" {
		t.Fatalf("link: %d %+v", code, sec)
	}
	if code := admin.do("PUT", "/stacks/"+sid+"/secrets/SMTP_USER", api.SetSecretRequest{VaultEntryId: &smtp.Id,
		VaultField: ptr(api.SetSecretRequestVaultField("username"))}, nil); code != 200 {
		t.Fatalf("link username: %d", code)
	}
	if code := admin.do("PUT", "/stacks/"+sid+"/secrets/SMTP_PASSWORD", api.SetSecretRequest{VaultEntryId: &smtp.Id}, &sec); code != 200 ||
		deref(sec.VaultField) != "password" {
		t.Fatalf("link password: %d %+v", code, sec)
	}
	if code := admin.do("PUT", "/stacks/"+sid+"/secrets/BAD", api.SetSecretRequest{VaultEntryId: &tok.Id,
		VaultField: ptr(api.SetSecretRequestVaultField("username"))}, nil); code != 400 {
		t.Fatalf("username of a token: %d", code)
	}
	var apiErr struct {
		Message string `json:"message"`
	}
	if code := admin.do("PUT", "/stacks/"+sid+"/secrets/GH", api.SetSecretRequest{VaultEntryId: &gh.Id}, &apiErr); code != 409 ||
		!strings.Contains(apiErr.Message, "schreiben") {
		t.Fatalf("AI write entry in a stack: %d %+v", code, apiErr)
	}
	// An entry used by stacks cannot get the AI write level.
	if code := admin.do("PATCH", "/vault/"+tok.Id, api.VaultEntryInput{AiAccess: ptr(api.VaultAIAccess("write"))}, nil); code != 409 {
		t.Fatalf("AI write on used entry: %d", code)
	}
	vals, list, err := e.h.stackSecrets(context.Background(), sid)
	if err != nil || vals["STRIPE_SECRET_KEY"] != stripe || vals["SMTP_USER"] != "hello@example.com" || vals["SMTP_PASSWORD"] != "smtp-pass-4711" ||
		len(list) != 3 {
		t.Fatalf("resolved: %v %v", vals, err)
	}
	if code := admin.do("POST", "/stacks/"+sid+"/secrets/STRIPE_SECRET_KEY/reveal", nil, &apiErr); code != 409 {
		t.Fatalf("reveal of a vault value: %d", code)
	}
	var refs api.VaultReferences
	if admin.do("GET", "/vault/"+smtp.Id+"/references", nil, &refs); len(refs.Secrets) != 2 || refs.Secrets[0].Deployed {
		t.Fatalf("references: %+v", refs)
	}
	if code := admin.do("DELETE", "/vault/"+tok.Id, nil, &apiErr); code != 409 || !strings.Contains(apiErr.Message, "STRIPE_SECRET_KEY") {
		t.Fatalf("delete used entry: %d %+v", code, apiErr)
	}

	// Rotate: the stack resolves the new value; the value never appears.
	var rot api.VaultRotateResult
	code, body = admin.rawJSON("POST", "/vault/"+tok.Id+"/rotate", api.VaultRotateRequest{Value: "sk_live_new_0815", ClearExpiry: ptr(true)})
	_ = json.Unmarshal([]byte(body), &rot)
	if code != 200 || strings.Contains(body, "sk_live_new_0815") || rot.Entry.ExpiresAt != nil || len(rot.Restarts) != 0 {
		t.Fatalf("rotate: %d %s", code, body)
	}
	if vals, _, _ := e.h.stackSecrets(context.Background(), sid); vals["STRIPE_SECRET_KEY"] != "sk_live_new_0815" {
		t.Fatalf("after rotate: %v", vals)
	}
	if code := admin.do("POST", "/vault/"+tok.Id+"/rotate", api.VaultRotateRequest{Value: "x", RestartStacks: &[]string{"nope"}}, nil); code != 400 {
		t.Fatalf("restart of a foreign stack: %d", code)
	}
	var lines []api.VaultUsageLine
	if admin.do("GET", "/vault/"+tok.Id+"/usage", nil, &lines); len(lines) < 2 || lines[0].Action != "Wert erneuert" || lines[0].Mode != "manage" {
		t.Fatalf("usage: %+v", lines)
	}

	// Own values with the same value in two stacks can move to the vault together.
	var st2 api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: uniqueName("c10vault2"),
		Compose: "services:\n  app:\n    image: busybox:1.37\n"}, &st2); code != 201 {
		t.Fatalf("stack 2: %d", code)
	}
	admin.do("PUT", "/stacks/"+sid+"/secrets/S3_SECRET_KEY", api.SetSecretRequest{Value: ptr("s3-same-4711")}, nil)
	admin.do("PUT", "/stacks/"+*st2.Id+"/secrets/S3_KEY", api.SetSecretRequest{Value: ptr("s3-same-4711")}, nil)
	var secs []api.StackSecret
	admin.do("GET", "/stacks/"+sid+"/secrets", nil, &secs)
	var s3 *api.StackSecret
	for i := range secs {
		if secs[i].Name == "S3_SECRET_KEY" {
			s3 = &secs[i]
		}
	}
	if s3 == nil || s3.Source != "own" || s3.SameValueIn == nil || (*s3.SameValueIn)[0] != st2.Name {
		t.Fatalf("same value: %+v", s3)
	}
	var moved api.MoveToVaultResult
	if code := admin.do("POST", "/stacks/"+sid+"/secrets/S3_SECRET_KEY/move-to-vault", api.MoveToVaultRequest{EntryName: "S3 Storage",
		IncludeSameValue: ptr(true)}, &moved); code != 200 || len(moved.Converted) != 2 || moved.Entry.Kind != "secret" {
		t.Fatalf("move: %d %+v", code, moved)
	}
	if vals, _, _ := e.h.stackSecrets(context.Background(), *st2.Id); vals["S3_KEY"] != "s3-same-4711" {
		t.Fatalf("moved value: %v", vals)
	}

	// Viewers read the vault but cannot change it or link entries.
	viewer := e.userWithRole(admin, "vaultviewer", api.Role("viewer"))
	if code := viewer.do("GET", "/vault", nil, nil); code != 200 {
		t.Fatalf("viewer list: %d", code)
	}
	if code := viewer.do("POST", "/vault", api.VaultEntryInput{Name: ptr("x"), Kind: ptr(api.VaultKind("secret")), Value: ptr("x")}, nil); code != 403 {
		t.Fatalf("viewer create: %d", code)
	}
	if code := viewer.do("POST", "/vault/"+tok.Id+"/rotate", api.VaultRotateRequest{Value: "x"}, nil); code != 403 {
		t.Fatalf("viewer rotate: %d", code)
	}

	// Unlinked entries can be deleted.
	admin.do("DELETE", "/stacks/"+sid+"/secrets/STRIPE_SECRET_KEY", nil, nil)
	if code := admin.do("DELETE", "/vault/"+tok.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	var audit struct {
		Items []api.AuditEvent `json:"items"`
	}
	admin.do("GET", "/audit?limit=200", nil, &audit)
	seen := map[string]bool{}
	for _, a := range audit.Items {
		seen[a.Action] = true
		if b, _ := json.Marshal(a); strings.Contains(string(b), "sk_live") || strings.Contains(string(b), "smtp-pass") {
			t.Fatalf("value in audit: %s", b)
		}
	}
	for _, a := range []string{"vault.entry.create", "vault.entry.rotate", "vault.entry.delete", "stack.secret.move_to_vault"} {
		if !seen[a] {
			t.Errorf("audit %s missing", a)
		}
	}
}

func TestVaultExpiryReminder(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	exp := time.Now().Add(5 * 24 * time.Hour)
	var en api.VaultEntry
	if code := admin.do("POST", "/vault", api.VaultEntryInput{Name: ptr("Bald"), Kind: ptr(api.VaultKind("token")), Value: ptr("v"),
		ExpiresAt: &exp, RemindDays: ptr(14)}, &en); code != 201 {
		t.Fatalf("create: %d", code)
	}
	ctx := context.Background()
	e.h.vaultHousekeeping(ctx, time.Now().UTC())
	got, err := e.db.GetVaultEntry(store.Unscoped(ctx), en.Id)
	if err != nil || got.ExpiryNotifiedAt == nil {
		t.Fatalf("not reminded: %+v %v", got, err)
	}
	first := *got.ExpiryNotifiedAt
	e.h.vaultHousekeeping(ctx, time.Now().UTC().Add(time.Hour))
	if got, _ = e.db.GetVaultEntry(store.Unscoped(ctx), en.Id); !got.ExpiryNotifiedAt.Equal(first) {
		t.Fatal("reminded twice")
	}
	// A new expiry date arms the reminder again.
	later := time.Now().Add(60 * 24 * time.Hour)
	admin.do("PATCH", "/vault/"+en.Id, api.VaultEntryInput{ExpiresAt: &later}, nil)
	if got, _ = e.db.GetVaultEntry(store.Unscoped(ctx), en.Id); got.ExpiryNotifiedAt != nil {
		t.Fatal("reminder not reset")
	}
	if !strings.Contains(strings.Join(eventNames(), ","), eventVaultExpiring) {
		t.Fatal("event not registered")
	}
}

func eventNames() []string {
	var out []string
	for _, e := range notificationEvents {
		out = append(out, e.name)
	}
	return out
}
