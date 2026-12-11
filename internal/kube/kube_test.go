package kube

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestNormalizeToken(t *testing.T) {
	c, err := Credentials{Server: " https://k8s.example.de:6443/ ", Token: " abc ", Namespaces: []string{"shop", " monitoring", "shop", ""}}.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	if c.Server != "https://k8s.example.de:6443" || c.Token != "abc" {
		t.Fatalf("not trimmed: %+v", c)
	}
	if strings.Join(c.Namespaces, ",") != "monitoring,shop" {
		t.Fatalf("namespaces = %v", c.Namespaces)
	}
	if c.Connection() != "token" || c.AllNamespaces() || !c.InScope("shop") || c.InScope("kube-system") {
		t.Fatalf("scope wrong: %+v", c)
	}
	for _, bad := range []Credentials{
		{Server: "http://k8s:6443", Token: "x"},
		{Server: "https://k8s:6443"},
		{Token: "x"},
		{Server: "https://k8s:6443", Token: "x", CA: "not pem"},
		{Server: "https://k8s:6443", Token: "x", Namespaces: []string{"Bad_NS"}},
	} {
		if _, err := bad.Normalize(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: err = %v, want ErrInvalid", bad, err)
		}
	}
}

const kubeconfigTemplate = `apiVersion: v1
kind: Config
current-context: prod
clusters:
- name: hel1
  cluster:
    server: https://k8s-hel1.example.de:6443
    %s
contexts:
- name: prod
  context: {cluster: hel1, user: admin, namespace: shop}
- name: other
  context: {cluster: hel1, user: admin}
users:
- name: admin
  user:
    %s
`

func TestKubeconfig(t *testing.T) {
	ok := fmt.Sprintf(kubeconfigTemplate, "insecure-skip-tls-verify: true", "token: secret-token")
	ctxs, err := Contexts(ok)
	if err != nil {
		t.Fatal(err)
	}
	if len(ctxs) != 2 || ctxs[0].Name != "other" || !ctxs[1].Current || ctxs[1].Namespace != "shop" || ctxs[1].Server != "https://k8s-hel1.example.de:6443" {
		t.Fatalf("contexts = %+v", ctxs)
	}
	c, err := Credentials{Kubeconfig: ok, Server: "ignored"}.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	if c.Server != "" || c.Endpoint() != "https://k8s-hel1.example.de:6443" || c.BearerToken() != "secret-token" || c.Connection() != "kubeconfig" {
		t.Fatalf("kubeconfig credentials = %+v endpoint %q", c, c.Endpoint())
	}
	for name, kc := range map[string]string{
		"exec":       fmt.Sprintf(kubeconfigTemplate, "", "exec: {apiVersion: client.authentication.k8s.io/v1, command: aws}"),
		"ca file":    fmt.Sprintf(kubeconfigTemplate, "certificate-authority: /etc/ca.pem", "token: x"),
		"token file": fmt.Sprintf(kubeconfigTemplate, "", "tokenFile: /var/run/token"),
		"cert file":  fmt.Sprintf(kubeconfigTemplate, "", "client-certificate: /home/me/cert.pem"),
		"yaml":       "clusters: [",
	} {
		if _, err := (Credentials{Kubeconfig: kc}).Normalize(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if _, err := (Credentials{Kubeconfig: ok, Context: "missing"}).Normalize(); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Errorf("missing context: %v", err)
	}
}

func TestTokenExpiry(t *testing.T) {
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"exp":1893456000,"sub":"system:serviceaccount:con10er:con10er"}`))
	if got := TokenExpiry("eyJhbGciOiJSUzI1NiJ9." + payload + ".sig"); !got.Equal(time.Unix(1893456000, 0)) {
		t.Fatalf("expiry = %v", got)
	}
	if !TokenExpiry("not-a-jwt").IsZero() {
		t.Fatal("expected zero")
	}
}

func TestPodStatus(t *testing.T) {
	now := metav1.Now()
	cases := []struct {
		name string
		pod  corev1.Pod
		want string
	}{
		{"running", corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{
			{Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}}}, "Running"},
		{"crashloop", corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{
			{State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}}}}}, "CrashLoopBackOff"},
		{"completed", corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodSucceeded, ContainerStatuses: []corev1.ContainerStatus{
			{State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "Completed"}}}}}}, "Completed"},
		{"terminating", corev1.Pod{ObjectMeta: metav1.ObjectMeta{DeletionTimestamp: &now}}, "Terminating"},
		{"init", corev1.Pod{Spec: corev1.PodSpec{InitContainers: []corev1.Container{{}, {}}}, Status: corev1.PodStatus{Phase: corev1.PodPending,
			InitContainerStatuses: []corev1.ContainerStatus{{State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{}}},
				{State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}}}, "Init:1/2"},
		{"pull", corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodPending, ContainerStatuses: []corev1.ContainerStatus{
			{State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}}}}}}, "ImagePullBackOff"},
	}
	for _, c := range cases {
		if got := PodStatus(c.pod); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	p := FromPod(corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "w"}}}, Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{
		{Name: "w", RestartCount: 7, LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "Error", ExitCode: 1, FinishedAt: now}}}}}})
	if p.Restarts != 7 || p.LastTerm == nil || p.LastTerm.ExitCode != 1 || p.LastTerm.Container != "w" {
		t.Fatalf("pod = %+v", p)
	}
}

func TestParseManifest(t *testing.T) {
	objs, err := ParseManifest(`
apiVersion: v1
kind: ConfigMap
metadata: {name: a}
---
# comment only
---
{"apiVersion": "v1", "kind": "List", "items": [{"apiVersion": "v1", "kind": "Secret", "metadata": {"name": "b"}}]}
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 2 || objs[0].GetName() != "a" || objs[1].GetKind() != "Secret" {
		t.Fatalf("objects = %v", objs)
	}
	for _, bad := range []string{"", "kind: ConfigMap\nmetadata: {name: a}", "apiVersion: v1\nkind: ConfigMap\nmetadata: {generateName: a-}", "a: [", "apiVersion: v1\nkind: ConfigMap"} {
		if _, err := ParseManifest(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
}

func TestCleanYAML(t *testing.T) {
	u := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": "a", "resourceVersion": "5", "uid": "x", "managedFields": []any{}, "creationTimestamp": "2026-01-01T00:00:00Z",
			"annotations": map[string]any{"kubectl.kubernetes.io/last-applied-configuration": "{}"}},
		"data": map[string]any{"k": "v"}, "status": map[string]any{"x": int64(1)}}}
	got := cleanYAML(u)
	for _, gone := range []string{"resourceVersion", "uid", "managedFields", "creationTimestamp", "last-applied", "status", "annotations"} {
		if strings.Contains(got, gone) {
			t.Errorf("%q still in\n%s", gone, got)
		}
	}
	if !strings.Contains(got, "k: v") {
		t.Errorf("data missing:\n%s", got)
	}
	if s := SummaryLine([]ObjectChange{{Kind: "Deployment", Namespace: "shop", Name: "web", Action: ActionChanged}, {Kind: "Namespace", Name: "x", Action: ActionNew}}); s != "Deployment shop/web geändert, Namespace x neu" {
		t.Errorf("summary = %q", s)
	}
}

func TestMessage(t *testing.T) {
	if m := Message(errors.New("dial tcp 10.0.0.1:6443: connect: connection refused"), "https://k8s:6443"); !strings.Contains(m, "k8s:6443") || !strings.Contains(m, "abgelehnt") {
		t.Errorf("refused: %q", m)
	}
	if m := Message(errors.New("x509: certificate signed by unknown authority"), "https://k8s:6443"); !strings.Contains(m, "CA") {
		t.Errorf("ca: %q", m)
	}
	if m := Message(invalid("Kaputt"), ""); m != "Kaputt" {
		t.Errorf("invalid: %q", m)
	}
}

// TestCluster runs against a real cluster when CON10ER_TEST_KUBE_SERVER,
// CON10ER_TEST_KUBE_TOKEN and CON10ER_TEST_KUBE_CA (PEM file) are set, e.g.
// a throwaway k3s. It expects the namespace CON10ER_TEST_KUBE_NAMESPACE
// (default shop-staging) to be writable.
func TestCluster(t *testing.T) {
	server, token, caFile := os.Getenv("CON10ER_TEST_KUBE_SERVER"), os.Getenv("CON10ER_TEST_KUBE_TOKEN"), os.Getenv("CON10ER_TEST_KUBE_CA")
	if server == "" || token == "" {
		t.Skip("no test cluster configured")
	}
	ns := os.Getenv("CON10ER_TEST_KUBE_NAMESPACE")
	if ns == "" {
		ns = "shop-staging"
	}
	ca, _ := os.ReadFile(caFile) //nolint:gosec // test input
	creds, err := Credentials{Server: server, Token: token, CA: string(ca), Namespaces: []string{ns}}.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(creds)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	res, err := c.ProbeDetails(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Version == "" || len(res.Namespaces) != 1 || !res.Namespaces[0].Allowed["read"] {
		t.Fatalf("probe = %+v", res)
	}
	if _, err := c.Workloads(ctx, "kube-system"); !errors.As(err, new(ErrOutOfScope)) {
		t.Fatalf("out of scope: %v", err)
	}
	// A fixed name, so repeated runs reuse one object (the service account
	// of con10er-rbac.yaml may not delete).
	value := fmt.Sprint(time.Now().UnixNano())
	manifest := "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: con10er-test}\ndata: {a: \"" + value + "\"}\n"
	changes, err := c.Apply(ctx, manifest, ns, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 || changes[0].Action == ActionUnchanged || changes[0].Namespace != ns || !strings.Contains(changes[0].After, value) {
		t.Fatalf("dry run = %+v", changes)
	}
	if live, err := c.Dyn.Resource(gvrConfigMaps).Namespace(ns).Get(ctx, "con10er-test", metav1.GetOptions{}); err == nil {
		if v, _, _ := unstructured.NestedString(live.Object, "data", "a"); v == value {
			t.Fatal("dry run stored the object")
		}
	}
	if changes, err = c.Apply(ctx, manifest, ns, false); err != nil || changes[0].Action == ActionUnchanged {
		t.Fatalf("apply = %+v, %v", changes, err)
	}
	again, err := c.Apply(ctx, manifest, ns, true)
	if err != nil || again[0].Action != ActionUnchanged {
		t.Fatalf("second dry run = %+v, %v", again, err)
	}
	changed, err := c.Apply(ctx, strings.Replace(manifest, value, value+"0", 1), ns, true)
	if err != nil || changed[0].Action != ActionChanged {
		t.Fatalf("change dry run = %+v, %v", changed, err)
	}
}
