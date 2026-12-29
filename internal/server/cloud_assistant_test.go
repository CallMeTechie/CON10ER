package server

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/dnscheck"
	"github.com/callmetechie/con10er/internal/store"
)

// The server CON10ER runs on is the operator's: its name, addresses, disk,
// database and licence are nothing for a customer, on no way.
func TestCloudServerStaysHidden(t *testing.T) {
	s := newStackCloud(t, 10)
	_, jana := s.order(t, cloudOrder("lena"))
	_, token := s.assistantBot(jana, "bot", auth.RoleAssistant)

	secrets := []string{`"localAddresses":["`, `"host":"`, "totalBytes", "freeBytes", "sizeBytes", `"driver":"sqlite"`, "schemaVersion\":8"}
	for _, a := range dnscheck.LocalAddrs() {
		secrets = append(secrets, a.String())
	}
	clean := func(where, body string) {
		t.Helper()
		for _, x := range secrets {
			if strings.Contains(strings.ReplaceAll(body, `\"`, `"`), x) {
				t.Errorf("%s shows %s: %s", where, x, body)
			}
		}
	}
	code, body := jana.keyed("GET", "/dns/server", nil, "")
	if code != 200 {
		t.Errorf("dns server: %d %s", code, body)
	}
	clean("/dns/server", body)
	if code, body = jana.keyed("GET", "/support/status", nil, ""); code != 403 || !strings.Contains(body, "cloud_not_supported") {
		t.Errorf("status of the server: %d %s", code, body)
	}
	_, body = jana.keyed("GET", "/backup-overview", nil, "")
	clean("/backup-overview", body)
	for _, tool := range []string{"dns_server_status", "get_support_status", "get_backup_overview"} {
		clean("tool "+tool, asJSON(s.mcpTool(token, tool, map[string]any{})))
	}

	// Certificates of others do not count.
	if err := s.db.PutProxyCertificate(t.Context(), store.ProxyCertificate{Name: "app.operator.example", Status: "valid",
		NotAfter: ptr(time.Now().Add(60 * 24 * time.Hour)), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	var ps api.ProxySettings
	if code := jana.do("GET", "/proxy/settings", nil, &ps); code != 200 || ps.Certificates != 0 || ps.NextRenewal != nil {
		t.Errorf("proxy settings: %d %s", code, asJSON(ps))
	}
	if code := s.admin.do("GET", "/proxy/settings", nil, &ps); code != 200 || ps.Certificates != 1 {
		t.Errorf("operator, proxy settings: %d %s", code, asJSON(ps))
	}

	// The operator still sees all of it.
	var srv api.DnsServerStatus
	if code := s.admin.do("GET", "/dns/server", nil, &srv); code != 200 || srv.Host == nil && len(srv.LocalAddresses) == 0 {
		t.Errorf("operator, dns server: %d %+v", code, srv)
	}
	var st api.SupportStatus
	if code := s.admin.do("GET", "/support/status", nil, &st); code != 200 || st.Disk == nil || st.Database.Driver == "" {
		t.Errorf("operator, status: %d %+v", code, st)
	}
}

// offered are the tools a client can use now.
func offered(t *testing.T, c *cl) []string {
	t.Helper()
	var list []api.AssistantTool
	if code := c.do("GET", "/assistant/tools", nil, &list); code != 200 {
		t.Fatalf("tools: %d", code)
	}
	var out []string
	for _, x := range list {
		if x.Available {
			out = append(out, x.Name)
		}
	}
	return out
}

// The assistant of a customer gets the tools that make sense for its plan
// and learns the rules of CON10ER Cloud; the limits stop it before a person
// is asked to approve something that cannot work.
func TestCloudAssistantKnowsTheCloud(t *testing.T) {
	s := newStackCloud(t, 50)
	ct, jana := s.order(t, cloudOrder("lena"))
	_, token := s.assistantBot(jana, "bot", auth.RoleAssistant)

	server := []string{"dns_server_status", "get_support_status"}
	hosts := []string{"environment_create", "get_host_stats", "host_ports_check", "swarm_list_nodes", "k8s_list_pods", "gateway_setup", "gatecontrol_connect",
		"backup_target_create", "prune_resources"}
	start := offered(t, jana)
	for _, n := range append(slices.Clone(server), hosts...) {
		if slices.Contains(start, n) {
			t.Errorf("plan Start offers %s", n)
		}
	}
	for _, n := range []string{"stack_create", "stack_deploy", "app_install", "app_publish", "stack_delete", "list_containers", "domains_apply", "propose_plan"} {
		if !slices.Contains(start, n) {
			t.Errorf("plan Start misses %s", n)
		}
	}
	if out := asJSON(s.mcpTool(token, "swarm_list_nodes", map[string]any{})); !strings.Contains(out, "cloud_not_supported") {
		t.Errorf("a hidden tool answers: %s", out)
	}
	for name := range cloudServerTools {
		if _, ok := s.h.toolByName(name); !ok {
			t.Errorf("unknown tool %s", name)
		}
	}
	for name := range cloudHostTools {
		if _, ok := s.h.toolByName(name); !ok {
			t.Errorf("unknown tool %s", name)
		}
	}

	// The rules, with the plan and the addresses of this customer.
	ctx := store.WithTenant(t.Context(), ct.TenantId)
	if p := s.h.cloudInstructions(ctx); !strings.Contains(p, "Cloud Start") || !strings.Contains(p, "3 Stacks") || !strings.Contains(p, `"cloud"`) {
		t.Errorf("instructions: %q", p)
	}
	if p := s.h.cloudInstructions(t.Context()); p != "" {
		t.Errorf("instructions outside of the cloud: %q", p)
	}

	// Limits: refused at once, no plan nobody can carry out.
	for _, n := range []string{"eins", "zwei", "drei"} {
		if _, code, _ := s.stack(t, jana, n); code != 201 {
			t.Fatalf("stack %s: %d", n, code)
		}
	}
	for tool, args := range map[string]map[string]any{
		"stack_create": {"envId": "cloud", "name": "x", "compose": cloudCompose},
		"app_install":  {"appId": "uptime-kuma", "environmentId": "cloud", "stackName": "kuma"},
	} {
		if out := asJSON(s.mcpTool(token, tool, args)); !strings.Contains(out, "plan_limit") || strings.Contains(out, "approvalId") {
			t.Errorf("%s above the limit: %s", tool, out)
		}
	}

	// Team: own hosts and what belongs to them; the server stays hidden.
	s.patch(t, ct.TenantId, map[string]any{"plan": "team"})
	team := offered(t, jana)
	for _, n := range hosts {
		if !slices.Contains(team, n) {
			t.Errorf("plan Team misses %s", n)
		}
	}
	for _, n := range server {
		if slices.Contains(team, n) {
			t.Errorf("plan Team offers %s", n)
		}
	}
	out := asJSON(s.mcpTool(token, "app_install", map[string]any{"appId": "uptime-kuma", "environmentId": "cloud", "stackName": "kuma"}))
	if !strings.Contains(out, "approvalId") || !strings.Contains(out, "CON10ER Cloud") || strings.Contains(out, "**cloud**") {
		t.Errorf("plan for the customer: %s", out)
	}
	// The operator keeps every tool.
	op := offered(t, s.admin)
	for _, n := range append(slices.Clone(server), hosts...) {
		if !slices.Contains(op, n) {
			t.Errorf("the operator misses %s", n)
		}
	}
}
