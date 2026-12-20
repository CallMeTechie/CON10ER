package kube

import (
	"context"
	"os"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/callmetechie/con10er/internal/scanmods"
)

// TestScanSnapshotRealCluster runs the Kubernetes check against a real
// cluster (e.g. k3s in Docker). It needs CON10ER_TEST_KUBECONFIG (path of a
// kubeconfig with cluster-admin) and is skipped otherwise. It creates the
// namespace c10-scan-test and deletes it afterwards.
func TestScanSnapshotRealCluster(t *testing.T) {
	path := os.Getenv("CON10ER_TEST_KUBECONFIG")
	if path == "" {
		t.Skip("CON10ER_TEST_KUBECONFIG not set")
	}
	raw, err := os.ReadFile(path) //nolint:gosec // path of the test cluster from the environment
	if err != nil {
		t.Fatal(err)
	}
	creds, err := Credentials{Kubeconfig: string(raw)}.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(creds)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	const manifest = `apiVersion: v1
kind: Namespace
metadata: {name: c10-scan-test}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: api, namespace: c10-scan-test}
spec:
  replicas: 1
  selector: {matchLabels: {app: api}}
  template:
    metadata: {labels: {app: api}}
    spec:
      containers:
      - name: api
        image: busybox:latest
        command: ["sleep", "3600"]
        securityContext: {privileged: true}
        env: [{name: DB_PASSWORD, value: "Sommer2024-geheim"}]
---
apiVersion: v1
kind: Service
metadata: {name: api, namespace: c10-scan-test}
spec:
  type: NodePort
  selector: {app: api}
  ports: [{port: 80}]
`
	if _, err := c.Apply(ctx, manifest, "", false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = c.Dyn.Resource(gvrNamespaces).Delete(context.Background(), "c10-scan-test", metav1.DeleteOptions{})
	})
	snap, err := c.ScanSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range scanmods.EvaluateK8s(snap) {
		if f.Location == "c10-scan-test" {
			got[f.RuleID] = true
		}
	}
	for _, want := range []string{scanmods.K8sPrivileged, scanmods.K8sNetpolMissing, scanmods.K8sServiceExposed, scanmods.K8sImageLatest,
		scanmods.K8sSecretEnvLiteral, scanmods.K8sNoLimits, scanmods.K8sAutomountToken} {
		if !got[want] {
			t.Errorf("missing %s in %v", want, got)
		}
	}
	if len(snap.ClusterRoleBindings) == 0 || len(snap.Notes) != 0 {
		t.Errorf("cluster-wide RBAC not read: %d bindings, notes %v", len(snap.ClusterRoleBindings), snap.Notes)
	}
	// After the default-deny policy the namespace is covered.
	for _, f := range scanmods.EvaluateK8s(snap) {
		if f.RuleID == scanmods.K8sNetpolMissing && f.Location == "c10-scan-test" {
			if _, err := c.Apply(ctx, f.Detail.Manifest, "", false); err != nil {
				t.Fatalf("apply suggested policy: %v", err)
			}
		}
	}
	snap, err = c.ScanSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range scanmods.EvaluateK8s(snap) {
		if f.RuleID == scanmods.K8sNetpolMissing && f.Location == "c10-scan-test" {
			t.Error("namespace still without NetworkPolicy after applying the suggestion")
		}
	}
}
