package server

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/store"
)

// TestCloudApps: customers get the apps that run in CON10ER Cloud, with
// volumes instead of folders, their address and the login the template wants.
func TestCloudApps(t *testing.T) {
	s := newStackCloud(t, 20)
	set := defaultCloudConfig()
	set.AppDomain = "apps.example.net"
	if err := s.h.saveCloudSettings(context.Background(), set); err != nil {
		t.Fatal(err)
	}
	_, lena := s.order(t, cloudOrder("lena"))
	b := cloudOrder("team")
	b.Plan = "team"
	_, team := s.order(t, b)

	list := func(c *cl) map[string]*api.AppCloud {
		var l api.AppList
		if code := c.do("GET", "/apps", nil, &l); code != 200 {
			t.Fatalf("apps: %d", code)
		}
		out := map[string]*api.AppCloud{}
		for _, a := range l.Apps {
			out[a.Id] = a.Cloud
		}
		return out
	}
	start := list(lena)
	if _, ok := start["jellyfin"]; ok || len(start) != 27 || start["immich"] == nil || !start["immich"].Supported {
		t.Errorf("start: %d apps %s", len(start), asJSON(start))
	}
	all := list(team)
	if j := all["jellyfin"]; len(all) != 40 || j == nil || j.Supported || j.Reason == nil || !all["paperless-ngx"].Supported {
		t.Errorf("team: %d apps %s", len(all), asJSON(all["jellyfin"]))
	}
	if op := list(s.admin); len(op) != 40 || op["jellyfin"] != nil {
		t.Errorf("operator: %d apps", len(op))
	}

	// The form leaves out what is settled in the cloud.
	var d api.AppDetail
	lena.do("GET", "/apps/paperless-ngx", nil, &d)
	hidden := []string{}
	for _, p := range d.Parameters {
		if deref(p.CloudHidden) {
			hidden = append(hidden, p.Name)
		}
	}
	if d.Cloud == nil || !slices.Contains(hidden, "PAPERLESS_CONSUME") || !slices.Contains(hidden, "WEB_PORT") || slices.Contains(hidden, "PAPERLESS_OCR_LANGUAGE") {
		t.Errorf("hidden: %v", hidden)
	}

	for _, path := range []string{"preview", "install"} {
		code, body := team.keyed("POST", "/apps/jellyfin/"+path, map[string]any{"environmentId": "cloud", "stackName": "tv", "values": map[string]any{}}, "")
		if code != 422 || !strings.Contains(body, "cloud_app_unsupported") || !strings.Contains(body, "eigenen Hosts") {
			t.Errorf("jellyfin %s: %d %s", path, code, body)
		}
	}
	if testCompose(t) == nil {
		t.Skip("docker compose is missing")
	}

	var pv api.AppInstallPreview
	in := map[string]any{"environmentId": "cloud", "stackName": "akten", "values": map[string]any{}}
	if code := lena.do("POST", "/apps/paperless-ngx/preview", in, &pv); code != 200 || !pv.Valid || pv.Validation == nil || !pv.Validation.Valid ||
		!strings.Contains(pv.Env, "PAPERLESS_CONSUME='consume'") || !strings.Contains(pv.Env, "PAPERLESS_URL='https://akten-lena.apps.example.net'") {
		t.Errorf("preview: %d %s", code, asJSON(pv))
	}
	for _, v := range pv.Volumes {
		if v.BindMount {
			t.Errorf("folder in the cloud: %+v", v)
		}
	}
	install := func(c *cl, app, stack string) (api.AppInstallResult, store.Stack) {
		t.Helper()
		code, body := c.keyed("POST", "/apps/"+app+"/install", map[string]any{"environmentId": "cloud", "stackName": stack,
			"values": map[string]any{}, "deploy": false}, "")
		var r api.AppInstallResult
		if json.Unmarshal([]byte(body), &r) != nil || code != 201 {
			t.Fatalf("%s: %d %s", app, code, body)
		}
		st, err := s.db.GetStack(store.Unscoped(context.Background()), r.StackId)
		if err != nil {
			t.Fatal(err)
		}
		return r, st
	}
	route := func(stackID string) (store.ProxyRoute, int) {
		t.Helper()
		sd, err := s.db.GetStackDomain(store.Unscoped(context.Background()), stackID)
		if err != nil {
			t.Fatal(err)
		}
		rs, err := s.db.ListProxyRoutes(store.Unscoped(context.Background()), "")
		if err != nil {
			t.Fatal(err)
		}
		var out store.ProxyRoute
		n := 0
		for _, r := range rs {
			if strings.HasSuffix(r.Hostname, sd.Domain) {
				out = r
				n++
			}
		}
		return out, n
	}
	r, st := install(lena, "immich", "fotos")
	if rt, n := route(r.StackId); deref(r.Domain) != "fotos-lena.apps.example.net" || n != 1 || rt.TargetService != "immich-server" ||
		rt.TargetPort != 2283 || rt.RouteLogin || strings.Contains(st.DraftCompose, "localtime") {
		t.Errorf("immich: %v %d %+v", deref(r.Domain), n, rt)
	}
	// A new template version keeps the volume.
	r, _ = install(lena, "paperless-ngx", "akten")
	ctx := store.Unscoped(context.Background())
	inst, err := s.db.GetAppInstall(ctx, r.StackId)
	if err != nil {
		t.Fatal(err)
	}
	inst.TemplateVersion = 1
	if err := s.db.PutAppInstall(ctx, inst); err != nil {
		t.Fatal(err)
	}
	var sa api.StackApp
	if code := lena.do("GET", "/stacks/"+r.StackId+"/app", nil, &sa); code != 200 || sa.Update == nil || sa.Update.Problems != nil ||
		!strings.Contains(sa.Update.NewEnv, "PAPERLESS_CONSUME='consume'") || !strings.Contains(sa.Update.NewEnv, "https://akten-lena.apps.example.net") {
		t.Errorf("update: %d %s", code, asJSON(sa))
	}
	// Node-RED has no login of its own: the address asks for one.
	r, _ = install(lena, "node-red", "flows")
	if rt, n := route(r.StackId); n != 1 || rt.TargetPort != 1880 || !rt.RouteLogin {
		t.Errorf("node-red: %d %+v", n, rt)
	}
	// Two web services, one name below the app domain.
	r, _ = install(team, "matrix-synapse", "chat")
	if rt, n := route(r.StackId); n != 1 || rt.TargetService != "synapse" {
		t.Errorf("matrix: %d %+v", n, rt)
	}
}
