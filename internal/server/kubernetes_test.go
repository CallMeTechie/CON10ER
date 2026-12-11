package server

import (
	"context"
	"encoding/pem"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/kube"
)

// fakeKubeAPI answers the requests of a connection test and the list calls
// of the workloads page like a small cluster with the namespace "shop".
func fakeKubeAPI(t *testing.T, token string) *httptest.Server {
	t.Helper()
	list := func(kind string, items ...string) string {
		version := "v1"
		if kind != "NodeList" {
			version = "apps/v1"
		}
		return `{"kind":"` + kind + `","apiVersion":"` + version + `","metadata":{},"items":[` + strings.Join(items, ",") + `]}`
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","message":"Unauthorized","reason":"Unauthorized","code":401}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch p := r.URL.Path; {
		case p == "/version":
			_, _ = io.WriteString(w, `{"major":"1","minor":"31","gitVersion":"v1.31.4+k3s1","platform":"linux/amd64"}`)
		case p == "/api/v1/nodes":
			_, _ = io.WriteString(w, list("NodeList", `{"metadata":{"name":"n1"},"status":{"nodeInfo":{"osImage":"K3s"}}}`))
		case strings.HasPrefix(p, "/api/v1/namespaces/") && strings.Count(p, "/") == 4:
			ns := strings.TrimPrefix(p, "/api/v1/namespaces/")
			if ns != "shop" && ns != "default" {
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`)
				return
			}
			_, _ = io.WriteString(w, `{"kind":"Namespace","apiVersion":"v1","metadata":{"name":"`+ns+`"}}`)
		case p == "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews":
			_, _ = io.WriteString(w, `{"kind":"SelfSubjectAccessReview","apiVersion":"authorization.k8s.io/v1","spec":{},"status":{"allowed":true}}`)
		case p == "/apis/apps/v1/namespaces/shop/deployments":
			_, _ = io.WriteString(w, list("DeploymentList", `{"metadata":{"name":"web","namespace":"shop","creationTimestamp":"2026-12-01T00:00:00Z"},
				"spec":{"replicas":2,"selector":{"matchLabels":{"app":"web"}},"template":{"spec":{"containers":[{"name":"web","image":"nginx:1.27"}]}}},
				"status":{"readyReplicas":1}}`))
		case p == "/apis/apps/v1/namespaces/shop/statefulsets":
			_, _ = io.WriteString(w, list("StatefulSetList"))
		case p == "/apis/apps/v1/namespaces/shop/daemonsets":
			_, _ = io.WriteString(w, list("DaemonSetList"))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`)
		}
	})
	srv := httptest.NewUnstartedServer(mux)
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func TestKubernetesEnvironment(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	srv := fakeKubeAPI(t, "good-token")
	caPEM := pemCert(srv.Certificate().Raw)
	conn := api.KubernetesConnection{Auth: api.KubernetesConnectionAuthToken, Server: ptr(srv.URL), Ca: ptr(caPEM), Token: ptr("good-token"),
		Namespaces: &[]string{"shop"}}

	var res api.KubernetesConnectionTestResult
	if code := admin.do("POST", "/kubernetes-connection-tests", conn, &res); code != 200 || !res.Ok {
		t.Fatalf("test: %d %+v %s", code, res, deref(res.Message))
	}
	if *res.Version != "v1.31.4+k3s1" || *res.Nodes != 1 || len(*res.Granted) != 4 || res.CaFingerprint == nil || len(*res.Namespaces) != 1 {
		t.Fatalf("probe: %+v", res)
	}

	// A wrong token and a missing CA fail with readable messages.
	bad := conn
	bad.Token = ptr("wrong")
	res = api.KubernetesConnectionTestResult{}
	admin.do("POST", "/kubernetes-connection-tests", bad, &res)
	if res.Ok || res.Message == nil || !strings.Contains(*res.Message, "Anmeldung") {
		t.Fatalf("wrong token: %+v", res)
	}
	noCA := conn
	noCA.Ca = nil
	res = api.KubernetesConnectionTestResult{}
	admin.do("POST", "/kubernetes-connection-tests", noCA, &res)
	if res.Ok || res.Message == nil || !strings.Contains(*res.Message, "CA") {
		t.Fatalf("no CA: %+v", res)
	}
	// Kubeconfigs that would run programs are refused.
	exec := api.KubernetesConnection{Auth: api.KubernetesConnectionAuthKubeconfig, Kubeconfig: ptr(`apiVersion: v1
kind: Config
current-context: c
clusters: [{name: k, cluster: {server: "` + srv.URL + `"}}]
contexts: [{name: c, context: {cluster: k, user: u}}]
users: [{name: u, user: {exec: {apiVersion: client.authentication.k8s.io/v1, command: /bin/evil}}}]
`)}
	res = api.KubernetesConnectionTestResult{}
	admin.do("POST", "/kubernetes-connection-tests", exec, &res)
	if res.Ok || res.Message == nil || !strings.Contains(*res.Message, "exec-Plugin") {
		t.Fatalf("exec kubeconfig: %+v", res)
	}

	// Creating stores the credentials sealed.
	var env api.Environment
	if code := admin.do("POST", "/kubernetes-environments", api.CreateKubernetesEnvironmentRequest{Name: "k8s-hel1", Connection: conn,
		Labels: &[]string{"env=staging"}}, &env); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if env.Kind != api.EnvironmentKindKubernetes || env.Status != api.EnvironmentStatusOnline || *env.Runtime != api.EnvironmentRuntimeKubernetes ||
		*env.Connection != api.EnvironmentConnectionToken || *env.RuntimeVersion != "v1.31.4+k3s1" || len(*env.Features) != 0 {
		t.Fatalf("env: %+v", env)
	}
	stored, err := e.db.GetEnvironment(context.Background(), env.Id)
	if err != nil || len(stored.TLS) == 0 || strings.Contains(string(stored.TLS), "good-token") {
		t.Fatalf("stored credentials: %v %q", err, stored.TLS)
	}
	creds, err := openKube(e.h.opts.Secrets, env.Id, stored.TLS)
	if err != nil || creds.Token != "good-token" || !slices.Equal(creds.Namespaces, []string{"shop"}) {
		t.Fatalf("open: %+v %v", creds, err)
	}
	if _, err := openKube(e.h.opts.Secrets, "other", stored.TLS); err == nil {
		t.Fatal("sealed credentials opened for another environment")
	}

	// Workloads of the scope; other namespaces are refused.
	var wl []api.KubernetesWorkload
	if code := admin.do("GET", "/environments/"+env.Id+"/kubernetes/workloads", nil, &wl); code != 200 || len(wl) != 1 ||
		wl[0].Name != "web" || wl[0].Ready != 1 || wl[0].Desired != 2 || wl[0].Images[0] != "nginx:1.27" {
		t.Fatalf("workloads: %d %+v", code, wl)
	}
	if code := admin.do("GET", "/environments/"+env.Id+"/kubernetes/workloads?namespace=kube-system", nil, nil); code != 403 {
		t.Fatalf("out of scope: %d", code)
	}
	if code := admin.do("POST", "/environments/"+env.Id+"/kubernetes/manifest-previews", api.KubernetesManifestRequest{Manifest: "kind: x"}, nil); code != 200 {
		t.Fatalf("preview of an invalid manifest: %d", code)
	}

	// A viewer may read but not scale or apply.
	viewer := e.userWithRole(admin, "viewer1", "viewer")
	if code := viewer.do("GET", "/environments/"+env.Id+"/kubernetes/workloads", nil, nil); code != 200 {
		t.Fatalf("viewer read: %d", code)
	}
	if code := viewer.do("POST", "/environments/"+env.Id+"/kubernetes/workloads/shop/Deployment/web/scale", map[string]int{"replicas": 1}, nil); code != 403 {
		t.Fatalf("viewer scale: %d", code)
	}
	if code := viewer.do("POST", "/environments/"+env.Id+"/kubernetes/manifest-applies", api.KubernetesManifestRequest{Manifest: "a: b"}, nil); code != 403 {
		t.Fatalf("viewer apply: %d", code)
	}
	// Kubernetes calls on a Docker environment are refused.
	var envs []api.Environment
	admin.do("GET", "/environments", nil, &envs)
	for _, other := range envs {
		if other.Kind == api.EnvironmentKindLocal {
			if code := admin.do("GET", "/environments/"+other.Id+"/kubernetes/workloads", nil, nil); code != 409 {
				t.Fatalf("docker env: %d", code)
			}
		}
	}

	// Deleting forgets the client.
	if code := admin.do("DELETE", "/environments/"+env.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if _, ok := e.h.kubeRegistry().Get(env.Id); ok {
		t.Fatal("client still registered")
	}
}

func TestKubernetesTools(t *testing.T) {
	want := map[string]string{"k8s_list_workloads": catRead, "k8s_get_workload": catRead, "k8s_get_pod_logs": catRead,
		"k8s_restart_workload": catChange, "k8s_scale_workload": catChange, "k8s_apply_manifest": catChange}
	for _, d := range assistantTools() {
		if c, ok := want[d.name]; ok {
			if d.category != c {
				t.Errorf("%s: category %s, want %s", d.name, d.category, c)
			}
			delete(want, d.name)
		}
	}
	if len(want) > 0 {
		t.Errorf("missing tools: %v", want)
	}
	if kube.FieldManager != "con10er" {
		t.Fatal("field manager")
	}
}

func pemCert(der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}
