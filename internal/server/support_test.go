package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/logging"
)

func TestRedactSupport(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`{"password":"hunter2","name":"x"}`, `{"password":"[REDACTED]","name":"x"}`},
		{`{"apiKey": "sk-123456"}`, `{"apiKey": "[REDACTED]"}`},
		{`level=INFO msg=login token=abc.def user=anna`, `level=INFO msg=login token=[REDACTED] user=anna`},
		{`DB_PASSWORD="x y" next`, `DB_PASSWORD=[REDACTED] next`},
		{`Authorization: Bearer abcdefghijklmnop`, `Authorization: Bearer [REDACTED]`},
		{`postgres://con10er:geheim@db:5432/c10`, `postgres://REDACTED@db:5432/c10`},
		{`mail to anna@kanzlei-weber.de sent`, `mail to [E-MAIL] sent`},
		{`used c10t_AbCdEf0123456789xyz`, `used [REDACTED TOKEN]`},
		{"-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----", "[REDACTED KEY]"},
		{`{"msg":"stack deployed","stack":"dms"}`, `{"msg":"stack deployed","stack":"dms"}`},
	} {
		if got := redactSupport(c.in); got != c.want {
			t.Errorf("redactSupport(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSupportStatusAndBundle(t *testing.T) {
	ring := logging.NewRing(100)
	_, _ = ring.Write([]byte(`{"time":"2000-01-01T00:00:00Z","level":"INFO","msg":"too old"}` + "\n"))
	_, _ = ring.Write([]byte(`{"level":"INFO","msg":"login","user":"anna@example.org","password":"geheim1234"}` + "\n"))
	e := newEnvWith(t, func(o *Options) {
		o.LogRing = ring
		o.Config = map[string]any{"ListenAddr": ":8080", "DBDSN": "postgres://u:REDACTED@db/x"}
		o.DataDir = t.TempDir()
	})
	admin := e.admin()

	var st api.SupportStatus
	if code := admin.do("GET", "/support/status", nil, &st); code != 200 {
		t.Fatalf("status: %d", code)
	}
	if !st.Database.Ok || st.Database.SizeBytes == nil || *st.Database.SizeBytes <= 0 {
		t.Fatalf("database: %+v", st.Database)
	}
	if st.Disk == nil || st.Disk.TotalBytes <= 0 {
		t.Fatalf("disk: %+v", st.Disk)
	}
	if st.License.Reachable != api.SupportStatusLicenseReachableUnknown {
		t.Fatalf("licence without key: %+v", st.License)
	}

	// Preview: the same files as the ZIP, redacted.
	req := api.SupportBundleRequest{Logs: true, Status: true, Settings: true, Inventory: true}
	var prev api.SupportBundlePreview
	if code := admin.do("POST", "/support/bundle/preview", req, &prev); code != 200 {
		t.Fatalf("preview: %d", code)
	}
	names := map[string]string{}
	for _, f := range prev.Files {
		names[f.Name] = f.Content
	}
	for _, n := range []string{"README.txt", "status.json", "config.json", "settings-keys.json", "logs.txt", "inventory.json"} {
		if _, ok := names[n]; !ok {
			t.Fatalf("preview misses %s: %v", n, prev.Files)
		}
	}
	logs := names["logs.txt"]
	if strings.Contains(logs, "too old") || !strings.Contains(logs, `"msg":"login"`) {
		t.Fatalf("logs not limited to 24 hours: %q", logs)
	}
	if strings.Contains(logs, "geheim1234") || strings.Contains(logs, "anna@example.org") {
		t.Fatalf("logs not redacted: %q", logs)
	}

	// ZIP download.
	b, _ := json.Marshal(api.SupportBundleRequest{Logs: false, Status: true, Settings: false, Inventory: false})
	code, hdr, data := admin.raw("POST", "/support/bundle", "application/json", bytes.NewReader(b), nil)
	if code != 200 || hdr.Get("Content-Type") != "application/zip" {
		t.Fatalf("bundle: %d %s %s", code, hdr.Get("Content-Type"), data)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range zr.File {
		got = append(got, f.Name)
		if f.Name == "status.json" {
			rc, _ := f.Open()
			raw, _ := io.ReadAll(rc)
			_ = rc.Close()
			if !strings.Contains(string(raw), `"version"`) {
				t.Fatalf("status.json: %s", raw)
			}
		}
	}
	if strings.Join(got, ",") != "README.txt,status.json" {
		t.Fatalf("zip files: %v", got)
	}

	// Both are in the audit log.
	var page api.AuditPage
	admin.do("GET", "/audit?action=support.bundle", nil, &page)
	if len(page.Items) != 2 {
		t.Fatalf("audit events: %+v", page.Items)
	}
}

func TestSupportBundleOnlyOperator(t *testing.T) {
	f := newTenantFixture(t)
	// A tenant administrator reads the status but gets no bundle.
	if code := f.adminA.do("GET", "/support/status", nil, nil); code != 200 {
		t.Fatalf("tenant status: %d", code)
	}
	req := api.SupportBundleRequest{Logs: true, Status: true}
	if code := f.adminA.do("POST", "/support/bundle/preview", req, nil); code != 403 {
		t.Fatalf("tenant preview: %d", code)
	}
	b, _ := json.Marshal(req)
	if code, _, _ := f.adminA.raw("POST", "/support/bundle", "application/json", bytes.NewReader(b), nil); code != 403 {
		t.Fatalf("tenant bundle: %d", code)
	}
	if code := f.adminA.do("GET", "/audit?scope=server", nil, nil); code != 403 {
		t.Fatalf("tenant server audit: %d", code)
	}
}

func TestServerAuditScope(t *testing.T) {
	f := newTenantFixture(t)
	// The operator works in tenant A: the tenant log shows A, the server log everything.
	if code := f.admin.do("PUT", "/auth/me/tenant", api.SwitchTenantRequest{TenantId: f.a.Id}, nil); code != 200 {
		t.Fatalf("switch tenant: %d", code)
	}
	var tenant, server api.AuditPage
	f.admin.do("GET", "/audit?limit=500", nil, &tenant)
	f.admin.do("GET", "/audit?limit=500&scope=server", nil, &server)
	tenants := map[string]bool{}
	for _, e := range tenant.Items {
		if e.TenantId != nil && *e.TenantId != f.a.Id {
			t.Fatalf("tenant log holds event of %s", *e.TenantId)
		}
	}
	for _, e := range server.Items {
		if e.TenantId != nil {
			tenants[*e.TenantId] = true
		}
	}
	if !tenants[f.a.Id] || !tenants[f.b.Id] || len(server.Items) <= len(tenant.Items) {
		t.Fatalf("server log: %d events of %v, tenant log %d", len(server.Items), tenants, len(tenant.Items))
	}
}

func TestTenantReadsOwnAddresses(t *testing.T) {
	f := newTenantFixture(t)
	if code := f.admin.do("POST", "/tenant-addresses", api.TenantAddressInput{TenantId: f.a.Id, Ip: "203.0.113.21"}, nil); code != 201 {
		t.Fatalf("add address: %d", code)
	}
	var la, lb api.TenantAddressList
	if code := f.adminA.do("GET", "/tenant-addresses", nil, &la); code != 200 {
		t.Fatalf("tenant A: %d", code)
	}
	if len(la.Addresses) != 1 || la.Addresses[0].Ip != "203.0.113.21" || len(la.Server) != 0 {
		t.Fatalf("tenant A addresses: %+v", la)
	}
	f.adminB.do("GET", "/tenant-addresses", nil, &lb)
	if len(lb.Addresses) != 0 {
		t.Fatalf("tenant B sees: %+v", lb.Addresses)
	}
	// Changing stays with the operator.
	if code := f.adminA.do("POST", "/tenant-addresses", api.TenantAddressInput{TenantId: f.a.Id, Ip: "203.0.113.22"}, nil); code != 403 {
		t.Fatalf("tenant adds address: %d", code)
	}
}
