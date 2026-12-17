package kube

import (
	"bufio"
	"context"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/yaml"

	"github.com/callmetechie/con10er/internal/edgeproxy"
)

func TestEdgeAgentManifest(t *testing.T) {
	s := EdgeAgentSpec{Image: "ghcr.io/callmetechie/con10er-agent:0.4.0", Token: "secret-token", Targets: []EdgeTarget{
		{Namespace: "kanzlei", Service: "dms", Selector: map[string]string{"app": "dms"}, Ports: []intstr.IntOrString{intstr.FromInt32(8080), intstr.FromString("metrics")}},
	}}
	m, err := EdgeAgentManifest(s)
	if err != nil {
		t.Fatal(err)
	}
	objs, err := ParseManifest(m)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, o := range objs {
		kinds = append(kinds, o.GetKind())
		if o.GetKind() != "Namespace" && o.GetNamespace() != SystemNamespace {
			t.Errorf("%s in %q", o.GetKind(), o.GetNamespace())
		}
	}
	if strings.Join(kinds, ",") != "Namespace,ServiceAccount,Secret,Deployment,NetworkPolicy" {
		t.Fatalf("kinds = %v", kinds)
	}
	np := objs[4].Object
	raw, _ := yaml.Marshal(np)
	for _, want := range []string{"kubernetes.io/metadata.name: kanzlei", "app: dms", "port: 8080", "port: metrics", "k8s-app: kube-dns",
		"ingress: []", "- Egress"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("NetworkPolicy lacks %q:\n%s", want, raw)
		}
	}
	dep, _ := yaml.Marshal(objs[3].Object)
	for _, want := range []string{"readOnlyRootFilesystem: true", "runAsNonRoot: true", "automountServiceAccountToken: false", "- kube-proxy",
		"con10er.io/spec: " + s.Hash()} {
		if !strings.Contains(string(dep), want) {
			t.Errorf("Deployment lacks %q", want)
		}
	}
	if strings.Contains(string(dep), "secret-token") {
		t.Error("token in the Deployment")
	}
	s2 := s
	s2.Token = "other"
	if s.Hash() == s2.Hash() {
		t.Error("hash ignores the token")
	}
}

// TestEdgeAgentCluster deploys the Edge agent into a real cluster (e.g. a
// throwaway k3s) when CON10ER_TEST_KUBE_SERVER, _TOKEN, _CA and
// CON10ER_TEST_KUBE_AGENT_IMAGE (an agent image the cluster can run) are
// set, plus CON10ER_TEST_KUBE_WEB_IMAGE: an image that serves HTTP on 8080.
// The token needs cluster-admin (it creates namespaces).
func TestEdgeAgentCluster(t *testing.T) {
	server, token, caFile := os.Getenv("CON10ER_TEST_KUBE_SERVER"), os.Getenv("CON10ER_TEST_KUBE_TOKEN"), os.Getenv("CON10ER_TEST_KUBE_CA")
	image, web := os.Getenv("CON10ER_TEST_KUBE_AGENT_IMAGE"), os.Getenv("CON10ER_TEST_KUBE_WEB_IMAGE")
	if server == "" || token == "" || image == "" || web == "" {
		t.Skip("no test cluster with agent image configured")
	}
	ca, _ := os.ReadFile(caFile) //nolint:gosec // test input
	creds, err := Credentials{Server: server, Token: token, CA: string(ca)}.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(creds)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	const ns = "c10-edge-test"
	app := func(name string) string {
		return `apiVersion: apps/v1
kind: Deployment
metadata: {name: ` + name + `, namespace: ` + ns + `}
spec:
  selector: {matchLabels: {app: ` + name + `}}
  template:
    metadata: {labels: {app: ` + name + `}}
    spec:
      containers: [{name: web, image: ` + web + `, imagePullPolicy: IfNotPresent, ports: [{containerPort: 8080, name: http}]}]
---
apiVersion: v1
kind: Service
metadata: {name: ` + name + `, namespace: ` + ns + `}
spec:
  selector: {app: ` + name + `}
  ports: [{port: 80, targetPort: http}]
`
	}
	if _, err := c.Apply(ctx, "apiVersion: v1\nkind: Namespace\nmetadata: {name: "+ns+"}\n---\n"+app("dms")+"---\n"+app("other"), ns, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), time.Minute)
		defer ccancel()
		_ = c.RemoveEdgeAgent(cctx)
		_ = c.Dyn.Resource(gvrNamespaces).Delete(cctx, ns, metav1.DeleteOptions{})
	})
	targets, problems := c.EdgeTargets(ctx, []ServiceRef{{Namespace: ns, Service: "dms", Port: 80}, {Namespace: ns, Service: "missing", Port: 80}})
	if len(targets) != 1 || targets[0].Ports[0].String() != "http" || len(problems) != 1 {
		t.Fatalf("targets %+v problems %v", targets, problems)
	}
	spec := EdgeAgentSpec{Image: image, Token: "test-token-123", Targets: targets}
	if err := c.ApplyEdgeAgent(ctx, spec); err != nil {
		t.Fatal(err)
	}
	var st EdgeAgentStatus
	for ctx.Err() == nil {
		st, err = c.GetEdgeAgent(ctx)
		if err == nil && st.Ready == 1 && st.Spec == spec.Hash() {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if st.Ready != 1 || !st.Policy || st.PolicyTargets != 1 {
		t.Fatalf("status %+v, %v", st, err)
	}
	get := func(svc, tok string) (string, error) {
		pod, err := c.ReadyPod(ctx, SystemNamespace, EdgeAgentSelector)
		if err != nil {
			return "", err
		}
		stream, err := c.DialPod(ctx, SystemNamespace, pod, EdgeAgentPort)
		if err != nil {
			return "", err
		}
		conn, err := edgeproxy.Open(ctx, stream, edgeproxy.Request{Mode: edgeproxy.ModeKubernetes, Project: ns, Service: svc, Port: 80, Token: tok})
		if err != nil {
			return "", err
		}
		defer func() { _ = conn.Close() }()
		req, _ := http.NewRequest(http.MethodGet, "http://dms/", nil)
		if err := req.Write(conn); err != nil {
			return "", err
		}
		res, err := http.ReadResponse(bufio.NewReader(conn), req)
		if err != nil {
			return "", err
		}
		defer func() { _ = res.Body.Close() }()
		b := make([]byte, 64)
		n, _ := res.Body.Read(b)
		return res.Status + " " + strings.TrimSpace(string(b[:n])), nil
	}
	// The target pods may need a moment to become ready.
	var out string
	for range 30 {
		if out, err = get("dms", spec.Token); err == nil {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if err != nil || out != "200 OK c10-edge-ok" {
		t.Fatalf("routed service: %q, %v", out, err)
	}
	if _, err := get("dms", "wrong"); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("wrong token: %v", err)
	}
	// The NetworkPolicy blocks Services without a route.
	if out, err := get("other", spec.Token); err == nil {
		t.Fatalf("service without route reachable: %q", out)
	} else {
		t.Logf("service without route: %v", err)
	}
}
