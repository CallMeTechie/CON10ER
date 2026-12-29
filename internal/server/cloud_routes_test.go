package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// Every operation of api/openapi.yaml with an ID in its path is called by a
// customer of CON10ER Cloud with the IDs of another customer, and must say
// 403 or 404. The things really exist, their owner proves it.
//
// A new operation needs nothing here as long as its IDs are known below. A
// new kind of ID needs a row in foreignThings (or notAnID, for a parameter
// that is no ID), an operation that rightly answers something else a line
// with the reason in otherAnswers.

// notAnID are the path parameters that name no thing of a customer.
var notAnID = map[string]string{
	"/environments/{envId}/containers/{containerId}/actions/{action}": "restart",
	"/apps/{appId}":                          "stirling-pdf",
	"/handbook/articles/{chapter}":           "start",
	"/handbook/articles/{chapter}/{article}": "start",
	"/approval-rules/{rule}":                 store.RuleBackupRestore,
	"/scan-modules/{module}":                 "secrets",
	// Of the server, only for the operator.
	"/scan-modules/admin/addon-keys/{keyId}": "k1",
	// They count for a stack or host, whose ID comes first.
	"/stacks/{stackId}/revisions/{revision}":                               "1",
	"/stacks/{stackId}/secrets/{name}":                                     "PASSWORD",
	"/environments/{envId}/compose-projects/{project}":                     "shop",
	"/environments/{envId}/swarm/nodes/{nodeId}":                           "n1",
	"/environments/{envId}/swarm/services/{serviceId}":                     "web",
	"/environments/{envId}/swarm/stacks/{stackName}":                       "shop",
	"/environments/{envId}/swarm/configs/{objectId}":                       "c1",
	"/environments/{envId}/swarm/secrets/{objectId}":                       "s1",
	"/environments/{envId}/kubernetes/workloads/{namespace}":               "default",
	"/environments/{envId}/kubernetes/workloads/{namespace}/{kind}":        "Deployment",
	"/environments/{envId}/kubernetes/workloads/{namespace}/{kind}/{name}": "web",
	"/environments/{envId}/kubernetes/pods/{namespace}":                    "default",
	"/environments/{envId}/kubernetes/pods/{namespace}/{name}":             "web-1",
	"/environments/{envId}/containers/{containerId}":                       "shop-web-1",
	"/environments/{envId}/images/{imageId}":                               "sha256:" + strings.Repeat("a", 64),
	"/environments/{envId}/networks/{networkId}":                           "shop_default",
	"/environments/{envId}/volumes/{volumeName}":                           "shop_data",
	"/stacks/{stackId}/actions/{action}":                                   "restart",
	"/backup-repositories/{repositoryId}/snapshots/{snapshotId}":           strings.Repeat("ab", 32),
	"/approvals/{approvalId}/steps/{step}":                                 "1",
	"/approvals/{approvalId}/steps/{stepNumber}":                           "1",
	"/scan-modules/admin/offers/{tenantId}/{module}":                       "secrets",
	"/support/requests/{number}/vendor-files/{attachmentId}":               "1",
}

// otherAnswers are the operations that may answer something else.
var otherAnswers = map[string]string{
	"POST /setup/restore/{importId}/apply":                    "409 before anything is looked up: the server is set up",
	"POST /setup/restore/{importId}/unlock":                   "409 before anything is looked up: the server is set up",
	"POST /stacks/{stackId}/cloud-backups/{backupId}/restore": "410 backup_gone, the same as for an ID that does not exist",
	"GET /public/status/{slug}":                               "public: whoever has the link may read the page",
}

// foreignThings gives every customer one of each kind and returns the IDs by
// the path they stand in.
func foreignThings(t *testing.T, s *stackCloud, slug, tenantID, user, slotEnv, stackID string) map[string]string {
	t.Helper()
	ctx := store.Unscoped(context.Background())
	db := s.db
	seq := int64(0)
	// row fills all columns of a table: IDs of the customer, what fixed says,
	// else something that is easily valid.
	row := func(table, id string, fixed map[string]any) string {
		t.Helper()
		cols, err := db.Columns(ctx, table)
		if err != nil {
			t.Fatal(err)
		}
		var names, marks []string
		var args []any
		for _, c := range cols {
			v, ok := fixed[c.Name]
			seq++
			switch {
			case ok:
			case c.Name == "id":
				v = id
			case c.Name == "tenant_id" || c.Name == "active_tenant_id":
				v = tenantID
			case c.Name == "environment_id":
				v = slotEnv
			case c.Name == "stack_id":
				v = stackID
			case c.Name == "user_id" || c.Name == "requester_id" || c.Name == "requested_by_id" || c.Name == "target_user_id":
				v = user
			case c.Name == "enabled":
				v = true
			case strings.HasSuffix(c.Name, "expires_at") || c.Name == "undo_until" || c.Name == "valid_until":
				v = time.Now().Add(24 * time.Hour).UnixMicro()
			case c.Name == "created_at" || c.Name == "updated_at" || c.Name == "started_at":
				v = time.Now().UnixMicro()
			case strings.HasSuffix(c.Name, "_at") || c.Kind == store.ColBlob || strings.HasSuffix(c.Name, "_id"):
				continue // the default
			case c.Kind == store.ColInt || c.Kind == store.ColReal:
				continue
			case c.Kind == store.ColBool:
				continue
			case slices.Contains([]string{"name", "title", "username", "token_hash", "name_key", "slug", "code", "created_by", "domain", "ip"}, c.Name):
				v = fmt.Sprintf("%s-%s-%d", slug, table, seq)
			default:
				continue
			}
			names, marks, args = append(names, c.Name), append(marks, "?"), append(args, v)
		}
		// What must be there and has no default is empty.
		for {
			_, err := db.ExecContext(ctx, sqlFor(db, "INSERT INTO "+table+" ("+strings.Join(names, ", ")+") VALUES ("+strings.Join(marks, ", ")+")"), args...)
			if err == nil {
				return id
			}
			col := notNullColumn(err, table)
			i := slices.IndexFunc(cols, func(c store.Column) bool { return c.Name == col })
			if i < 0 || slices.Contains(names, cols[i].Name) {
				t.Fatalf("%s: %v", table, err)
			}
			var v any = ""
			if k := cols[i].Kind; k != store.ColText {
				v = 0
			}
			names, marks, args = append(names, cols[i].Name), append(marks, "?"), append(args, v)
		}
	}
	type m = map[string]any
	out := map[string]string{}
	n := func(kind string) string { return kind + "-" + slug }
	number := map[string]int64{"lena": 7001, "bob": 7002}[slug]
	domain := slug + "-things.example"

	out["/environments/{envId}"] = slotEnv
	out["/stacks/{stackId}"] = stackID
	out["/tenants/{tenantId}"] = tenantID
	out["/users/{userId}"] = row("users", n("user"), m{"kind": "user", "role": "", "auth_source": "local"})
	out["/service-accounts/{userId}"] = row("users", n("svc"), m{"kind": "service", "role": "", "auth_source": "local"})
	row("role_bindings", n("svcbinding"), m{"subject_type": "user", "subject_id": n("svc"), "role": auth.RoleViewer, "environment_id": ""})
	token := row("api_tokens", n("token"), m{"user_id": n("svc"), "permissions": "[]"})
	out["/service-accounts/{userId}/tokens/{tokenId}"], out["/api-tokens/{tokenId}"] = token, token
	out["/auth/tokens/{tokenId}"] = row("api_tokens", n("mytoken"), m{"permissions": "[]"})
	out["/auth/sessions/{sessionId}"] = row("sessions", n("session"), nil)
	out["/auth/webauthn/credentials/{credentialId}"] = row("webauthn_credentials", n("passkey"), m{"credential_id": n("pk"), "data": "{}"})
	out["/groups/{groupId}"] = row("user_groups", n("group"), nil)
	out["/groups/{groupId}/members/{userId}"] = out["/users/{userId}"]
	out["/roles/{roleName}"] = n("role")
	row("roles", "", m{"name": n("role"), "builtin": false})
	out["/role-bindings/{bindingId}"] = row("role_bindings", n("binding"), m{"subject_type": "group", "subject_id": n("group"), "role": auth.RoleViewer, "environment_id": ""})
	out["/jobs/{jobId}"] = row("jobs", n("job"), m{"type": "image_prune", "status": "queued", "target": "{}", "result": "", "run_after": time.Now().Add(24 * time.Hour).UnixMicro()})
	out["/schedules/{scheduleId}"] = row("schedules", n("schedule"), m{"job_type": "image_prune", "cron": "0 3 * * *", "timezone": "UTC", "target": "{}"})
	out["/scans/{scanId}"] = row("scan_runs", n("scan"), m{"image_ref": "alpine:3.22", "status": "succeeded", "summary": "{}"})
	out["/scan-policies/{policyId}"] = row("scan_policies", n("scanpolicy"), m{"scope": "stack", "critical_fixed": "block", "critical_unfixed": "warn", "high_fixed": "warn"})
	out["/scan-modules/runs/{runId}"] = row("module_scan_runs", n("modulerun"), m{"module": "secrets", "target_kind": "stack", "target_id": stackID, "status": "succeeded", "summary": "{}"})
	out["/notification-channels/{channelId}"] = row("notification_channels", n("channel"), m{"kind": "webhook", "config": `{"url":"https://hooks.example.com"}`, "secret_fields": "[]"})
	out["/notification-rules/{ruleId}"] = row("notification_rules", n("rule"), m{"channel_id": n("channel"), "events": "[]", "environments": "[]"})
	repo := row("backup_repositories", n("repo"), m{"kind": "local", "config": "{}", "secret_fields": "[]", "environment_id": nil})
	out["/backup-repositories/{repositoryId}"] = repo
	out["/backup-policies/{policyId}"] = row("backup_policies", n("backuppolicy"), m{"repository_id": repo, "sources": "[]", "tags": "[]", "excludes": "[]", "hooks": "{}", "retention": "{}"})
	out["/approvals/{approvalId}"] = row("approval_requests", n("approval"), m{"actor_kind": "user", "requested_by": n("user"), "requested_by_id": out["/users/{userId}"], "plan": `{"steps":[]}`,
		"environments": "[]", "level": "approve", "required": 1, "status": "pending", "selection": ""})
	out["/assistant/conversations/{conversationId}"] = row("assistant_conversations", n("conversation"), nil)
	out["/assistant/windows/{windowId}"] = row("maintenance_windows", n("window"), m{"labels": "[]", "start_minute": 60, "end_minute": 120, "weekdays": 127})
	idp := row("identity_providers", n("idp"), m{"kind": "oidc", "config": `{"issuer":"https://idp.example"}`, "secret_fields": "[]", "default_role": ""})
	out["/identity-providers/{providerId}"], out["/cloud/workspace/sso/{providerId}"], out["/auth/ldap/{providerId}"] = idp, idp, idp
	out["/users/{userId}/identities/{identityId}"] = row("user_identities", n("identity"), m{"user_id": out["/users/{userId}"], "provider_id": idp, "external_id": n("ext")})
	zone := row("dns_zones", n("zone"), m{"name": domain, "mode": "provider", "state": "ready"})
	out["/dns/zones/{zoneId}"] = zone
	out["/dns/zones/{zoneId}/records/{recordId}"] = row("dns_records", n("record"), m{"zone_id": zone, "name": "www", "type": "A", "value": "203.0.113.9"})
	out["/edge/wildcards/{wildcardId}"] = row("edge_wildcards", n("wildcard"), m{"domain": domain, "method": "managed", "zone_id": zone})
	out["/proxy/routes/{routeId}"] = row("proxy_routes", n("route"), m{"kind": "http", "hostname": "www." + domain, "target_kind": "service", "target_project": "shop",
		"target_service": "web", "target_port": 80, "tls_mode": "auto", "options": "{}", "source": "manual"})
	row("proxy_certificates", "", m{"name": "www." + domain, "status": "failed"})
	out["/proxy/certificates/{name}"] = "www." + domain
	out["/edge/route-users/{userId}"] = row("route_users", n("routeuser"), m{"route_ids": "[]", "password_hash": "x"})
	out["/tenant-addresses/{addressId}"] = row("tenant_addresses", n("address"), m{"ip": fmt.Sprintf("203.0.113.%d", number-7000), "family": "4"})
	out["/app-catalogs/{sourceId}"] = row("app_catalog_sources", n("catalog"), m{"url": "https://git.example/" + slug, "files": "{}"})
	check := row("uptime_checks", n("check"), m{"kind": "http", "target": "https://" + domain, "interval_seconds": 60, "timeout_seconds": 10, "status": "up", "probes": "[]"})
	out["/monitoring/uptime-checks/{checkId}"] = check
	out["/monitoring/incidents/{incidentId}"] = row("monitoring_incidents", n("incident"), m{"check_id": check, "kind": "down"})
	out["/monitoring/alert-rules/{ruleId}"] = row("alert_rules", n("alert"), m{"metric": "container_cpu", "operator": ">", "environments": "[]", "stacks": "[]", "checks": "[]", "steps": "[]"})
	out["/monitoring/status-pages/{pageId}"] = row("status_pages", n("page"), m{"entries": "[]", "slug": n("slug")})
	vault := func(id, kind string) string {
		return row("vault_entries", id, m{"kind": kind, "targets": "[]", "host": "git.example", "secret": []byte("x"), "username": "u", "auth_mode": "https"})
	}
	out["/vault/{entryId}"] = vault(n("vault"), store.VaultToken)
	out["/git-credentials/{gitCredentialId}"] = vault(n("git"), store.VaultGit)
	out["/registry-credentials/{credentialId}"] = vault(n("registry"), store.VaultRegistry)
	out["/stack-groups/{groupId}"] = row("stack_groups", n("stackgroup"), nil)
	out["/stacks/{stackId}/operations/{operationId}"] = row("stack_operations", n("operation"), m{"kind": "deploy", "status": "succeeded"})
	row("stack_revisions", "", m{"revision": 1, "compose": cloudCompose})
	row("stack_secrets", "", m{"name": "PASSWORD", "value": []byte("x")})
	out["/stacks/{stackId}/cloud-backups/{backupId}"] = row("cloud_backups", n("cloudbackup"), m{"repository_id": repo, "snapshot_id": "snap", "volumes": "[]", "status": "ok"})
	cast := filepath.Join(t.TempDir(), "x.cast")
	if err := os.WriteFile(cast, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out["/terminal-sessions/{sessionId}"] = row("terminal_sessions", n("terminal"), m{"container_id": "x", "recording": cast})
	ticket := row("support_tickets", n("ticket"), m{"number": number, "subject": "Hilfe", "topic": "other", "urgency": "normal", "refs": "[]", "context": "{}", "level": "provider", "status": "open"})
	message := row("support_ticket_messages", n("message"), m{"ticket_id": ticket, "kind": "message", "level": "provider", "audience": "all", "body": "x", "data": "{}"})
	out["/support/requests/{number}"] = fmt.Sprint(number)
	out["/support/requests/{number}/messages/{messageId}"] = message
	out["/support/requests/{number}/files/{fileId}"] = row("support_ticket_files", n("file"), m{"ticket_id": ticket, "message_id": message, "kind": "file", "content_type": "text/plain", "data": []byte("x"), "size": 1})
	out["/remote-support/grants/{grantId}"] = row("support_grants", n("grant"), m{"tenant_ids": `["` + tenantID + `"]`, "mode": "read"})
	out["/view-sessions/{viewId}"] = row("view_sessions", n("view"), m{"kind": "tenant", "mode": "read", "operator_id": user})
	out["/full-backups/files/{fileId}"] = row("fullbackup_files", n("backupfile"), m{"scope": store.FullBackupTenantScope(tenantID), "kind": "config", "origin": "manual", "summary": "{}", "status": "ok"})
	run := row("fullbackup_runs", n("import"), m{"scope": store.FullBackupTenantScope(tenantID), "kind": "import", "status": "uploaded", "steps": "[]", "log": "[]", "report": "{}", "created_by_id": user})
	out["/full-backups/imports/{importId}"], out["/setup/restore/{importId}"] = run, run
	row("external_domains", "", m{"domain": domain})
	out["/cloud/moves/{moveId}"] = row("cloud_moves", n("move"), m{"kind": "host", "host_env_id": "env-cloudhost-1", "host_name": "h", "status": "done"})
	out["/cloud/leftovers/{leftoverId}"] = row("cloud_cleanups", n("leftover"), m{"kind": store.CloudCleanupLeft, "host_env_id": "env-cloudhost-9", "prefix": "x-"})
	out["/external-scan/domains/{domain}"] = domain
	out["/external-scan/runs/{runId}"] = row("external_scan_runs", n("extrun"), m{"domain": domain, "status": "succeeded", "report": "{}"})
	out["/oauth/grants/{grantId}"] = row("oauth_grants", n("oauthgrant"), m{"api_token_id": n("mytoken"), "client_id": "c"})
	row("oauth_clients", "", m{"client_id": n("client"), "redirect_uris": "[]"})
	out["/oauth/requests/{requestId}"] = row("oauth_requests", n("oauthrequest"), m{"client_id": n("client"), "redirect_uri": "https://client.example/cb"})
	out["/public/status/{slug}"] = n("slug")
	out["/scan-exceptions/{exceptionId}"] = row("scan_exceptions", n("exception"), m{"module": store.ExceptionSecrets, "image": stackID, "vuln_id": "x", "severity": "high"})
	return out
}

func TestCloudForeignIDs(t *testing.T) {
	s := newStackCloud(t, 10)
	ctx := store.Unscoped(context.Background())
	type customer struct {
		c   *cl
		ids map[string]string
		env string // a host of their own
	}
	who := map[string]*customer{}
	for _, slug := range []string{"lena", "bob"} {
		b := cloudOrder(slug)
		b.Plan = "team"
		ct, c := s.order(t, b)
		st, code, e := s.stack(t, c, "shop")
		if code != 201 {
			t.Fatalf("stack: %d %+v", code, e)
		}
		sl := s.slot(t, st.EnvironmentId)
		s.hosts["env-cloudhost-1"].add(sl.Prefix, "shop")
		var me struct{ ID string }
		c.do("GET", "/auth/me", nil, &struct {
			User *struct{ ID string }
		}{&me})
		if me.ID == "" {
			t.Fatal("no user")
		}
		own := "host-" + slug
		if err := s.db.CreateEnvironment(ctx, store.Environment{ID: own, Name: own, Kind: store.EnvironmentAgent, TenantID: ct.TenantId, CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		who[slug] = &customer{c, foreignThings(t, s, slug, ct.TenantId, me.ID, sl.EnvID, *st.Id), own}
	}
	lena, bob := who["lena"], who["bob"]

	ops := slices.SortedFunc(maps.Values(apiOperations()), func(a, b apiOp) int { return strings.Compare(a.Path+a.Method, b.Path+b.Method) })
	param := regexp.MustCompile(`\{(\w+)\}`)
	// fill puts IDs into a path: from own up to the parameter number "from",
	// from the others after it. It also tells whether both are in it.
	fill := func(op apiOp, own, other map[string]string, from int) (string, bool) {
		at, out, n, foreign := 0, "", 0, false
		for _, m := range param.FindAllStringIndex(op.Path, -1) {
			key := op.Path[:m[1]]
			out += op.Path[at:m[0]]
			at = m[1]
			v, ok := notAnID[key]
			if !ok {
				ids := other
				if n < from {
					ids = own
				}
				v, ok = ids[key]
				if !ok {
					base := "/" + key[strings.LastIndex(key[:strings.LastIndex(key, "/")], "/")+1:]
					for _, k := range []string{base, "/tenants" + key[strings.LastIndex(key, "/"):], "/environments" + key[strings.LastIndex(key, "/"):]} {
						if v, ok = ids[k]; ok && (strings.HasSuffix(k, "{tenantId}") || strings.HasSuffix(k, "{envId}")) {
							break
						}
						ok = false
					}
				}
				if !ok {
					t.Errorf("%s %s: what is %s? See the comment at the top of this file.", op.Method, op.Path, key)
				}
				foreign = foreign || n >= from
				n++
			}
			out += v
		}
		return out + op.Path[at:], foreign && n > from
	}
	query := func(op apiOp) string {
		q := ""
		for _, p := range op.Params {
			if p.In == "query" && p.Required {
				q += "&" + p.Name + "=" + map[string]string{"path": "/", "kind": "Pod", "name": "web"}[p.Name]
			}
		}
		if q != "" {
			q = "?" + q[1:]
		}
		return q
	}
	call := func(c *customer, op apiOp, path string) (int, string) {
		var body []byte
		if op.Body != nil {
			v := exampleOf(op.Body, "")
			// What the body names belongs to the caller, so that only the path
			// can be the reason.
			if o, ok := v.(map[string]any); ok {
				for k, from := range map[string]string{"environmentId": "/environments/{envId}", "channelId": "/notification-channels/{channelId}",
					"repositoryId": "/backup-repositories/{repositoryId}", "providerId": "/identity-providers/{providerId}", "tenantId": "/tenants/{tenantId}"} {
					if o[k] != nil {
						o[k] = c.ids[from]
					}
				}
			}
			body, _ = json.Marshal(v)
		}
		code, _, answer := c.c.raw(op.Method, path+query(op), "application/json", bytes.NewReader(body), nil)
		return code, string(answer)
	}

	// The owner sees the things: the rest of the test means something.
	seen := func() map[string]string {
		out := map[string]string{}
		for _, op := range ops {
			if op.Method != http.MethodGet || !strings.Contains(op.Path, "{") {
				continue
			}
			path, _ := fill(op, bob.ids, bob.ids, 0)
			code, body := call(bob, op, path)
			out[op.Path] = fmt.Sprint(code)
			if code >= 400 {
				out[op.Path] += " " + body
			}
		}
		return out
	}
	before := seen()

	tried, used := 0, map[string]bool{}
	for _, op := range ops {
		if !strings.Contains(op.Path, "{") {
			continue
		}
		for from := range 2 {
			path, foreign := fill(op, lena.ids, bob.ids, from)
			if !foreign {
				continue
			}
			paths := []string{path}
			if from == 0 && strings.Contains(op.Path, "/{envId}") {
				paths = append(paths, strings.Replace(path, bob.ids["/environments/{envId}"], bob.env, 1))
			}
			for _, p := range paths {
				tried++
				code, body := call(lena, op, p)
				if code == 403 || code == 404 {
					continue
				}
				if otherAnswers[op.Method+" "+op.Path] != "" {
					used[op.Method+" "+op.Path] = true
					continue
				}
				t.Errorf("%s %s with the ID of somebody else: %d %.200s", op.Method, p, code, body)
			}
		}
	}
	for k := range otherAnswers {
		if !used[k] {
			t.Errorf("otherAnswers: %s needs no exception (any more)", k)
		}
	}
	after := seen()
	n := 0
	for p, a := range before {
		if a == "200" {
			n++
			if after[p] != a {
				t.Errorf("the owner of %s afterwards: %s", p, after[p])
			}
		} else {
			t.Logf("the owner of %s: %.160s", p, a)
		}
	}
	if tried < 400 || n < 50 {
		t.Errorf("%d calls, the owner sees %d things: is the list of operations complete?", tried, n)
	}
}

// exampleOf makes the smallest value a schema allows.
func exampleOf(s map[string]any, name string) any {
	if e, ok := s["enum"].([]any); ok && len(e) > 0 {
		return e[0]
	}
	switch s["type"] {
	case "object":
		out := map[string]any{}
		props, _ := s["properties"].(map[string]any)
		req, _ := s["required"].([]any)
		for _, r := range req {
			n, _ := r.(string)
			p, _ := props[n].(map[string]any)
			out[n] = exampleOf(p, n)
		}
		return out
	case "array":
		if n, _ := s["minItems"].(float64); n > 0 {
			i, _ := s["items"].(map[string]any)
			return []any{exampleOf(i, name)}
		}
		return []any{}
	case "integer", "number":
		if n, ok := s["minimum"].(float64); ok {
			return n
		}
		return 1
	case "boolean":
		return true
	}
	switch {
	case s["format"] == "date-time":
		return time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	case strings.Contains(strings.ToLower(name), "url"):
		return "https://git.example/x"
	case name == "domain" || name == "hostname":
		return "new.example.org"
	case name == "compose":
		return cloudCompose
	}
	n, _ := s["minLength"].(float64)
	return strings.Repeat("x", max(int(n), 1))
}
