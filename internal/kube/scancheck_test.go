package kube

import (
	"context"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynfake "k8s.io/client-go/dynamic/fake"

	"github.com/callmetechie/con10er/internal/scanmods"
)

func unstr(t *testing.T, gvk schema.GroupVersionKind, obj any) *unstructured.Unstructured {
	t.Helper()
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		t.Fatal(err)
	}
	u := &unstructured.Unstructured{Object: m}
	u.SetGroupVersionKind(gvk)
	return u
}

func TestScanSnapshotWithFakeCluster(t *testing.T) {
	gv := func(g, v, k string) schema.GroupVersionKind {
		return schema.GroupVersionKind{Group: g, Version: v, Kind: k}
	}
	objs := []runtime.Object{
		unstr(t, gv("", "v1", "Namespace"), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "shop"}}),
		unstr(t, gv("", "v1", "Namespace"), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ingress"}}),
		unstr(t, gv("apps", "v1", "Deployment"), &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "api"},
			Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "api",
				Image: "shop/api:latest", SecurityContext: &corev1.SecurityContext{Privileged: ptrBool(true)}}}}}},
			Status: appsv1.DeploymentStatus{Replicas: 2}}),
		unstr(t, gv("apps", "v1", "DaemonSet"), &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Namespace: "ingress", Name: "ctrl"},
			Spec: appsv1.DaemonSetSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "c",
				Image: "registry.k8s.io/ingress-nginx/controller:v1.11.0"}}}}}}),
		unstr(t, gv("", "v1", "Pod"), &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "debug"},
			Spec: corev1.PodSpec{HostPID: true, Containers: []corev1.Container{{Name: "d", Image: "busybox"}}}}),
		unstr(t, gv("", "v1", "Service"), &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "api"},
			Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer, Ports: []corev1.ServicePort{{Port: 443}}}}),
		unstr(t, gv("rbac.authorization.k8s.io", "v1", "ClusterRoleBinding"), &rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "ci-admin"}, RoleRef: rbacv1.RoleRef{Kind: "ClusterRole", Name: "cluster-admin"},
			Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Namespace: "ci", Name: "runner"}}}),
	}
	scheme := runtime.NewScheme()
	lists := map[schema.GroupVersionResource]string{
		gvrNamespaces: "NamespaceList", gvrDeployments: "DeploymentList", gvrStatefulSet: "StatefulSetList", gvrDaemonSets: "DaemonSetList",
		gvrCronJobs: "CronJobList", gvrPods: "PodList", gvrServices: "ServiceList", gvrServiceAccounts: "ServiceAccountList",
		gvrNetworkPolicies: "NetworkPolicyList", gvrRoles: "RoleList", gvrRoleBindings: "RoleBindingList", gvrClusterRoles: "ClusterRoleList",
		gvrClusterRoleBindings: "ClusterRoleBindingList",
	}
	c := &Client{Dyn: dynfake.NewSimpleDynamicClientWithCustomListKinds(scheme, lists, objs...)}
	snap, err := c.ScanSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Namespaces) != 2 || len(snap.Workloads) != 3 || len(snap.ClusterRoleBindings) != 1 || len(snap.Services) != 1 {
		t.Fatalf("snapshot = %+v", snap)
	}
	if len(snap.IngressNamespaces) != 1 || snap.IngressNamespaces[0] != "ingress" {
		t.Fatalf("ingress namespaces = %v", snap.IngressNamespaces)
	}
	got := map[string]bool{}
	for _, f := range scanmods.EvaluateK8s(snap) {
		got[f.RuleID+" "+f.Service] = true
	}
	for _, want := range []string{
		scanmods.K8sClusterAdmin + " ServiceAccount ci/runner",
		scanmods.K8sPrivileged + " Deployment shop/api",
		scanmods.K8sHostNamespace + " Pod shop/debug",
		scanmods.K8sNetpolMissing + " Namespace shop/shop",
		scanmods.K8sServiceExposed + " Service shop/api",
		scanmods.K8sImageLatest + " Deployment shop/api",
	} {
		if !got[want] {
			t.Errorf("missing %s in %v", want, got)
		}
	}
	if got[scanmods.K8sNetpolMissing+" Namespace ingress/ingress"] {
		t.Error("namespace of the ingress controller reported")
	}
}

func TestScanSnapshotScopedNamespaces(t *testing.T) {
	scheme := runtime.NewScheme()
	lists := map[schema.GroupVersionResource]string{
		gvrDeployments: "DeploymentList", gvrStatefulSet: "StatefulSetList", gvrDaemonSets: "DaemonSetList",
		gvrCronJobs: "CronJobList", gvrPods: "PodList", gvrServices: "ServiceList", gvrServiceAccounts: "ServiceAccountList",
		gvrNetworkPolicies: "NetworkPolicyList", gvrRoles: "RoleList", gvrRoleBindings: "RoleBindingList", gvrClusterRoles: "ClusterRoleList",
		gvrClusterRoleBindings: "ClusterRoleBindingList",
	}
	c := &Client{Creds: Credentials{Namespaces: []string{"shop"}}, Dyn: dynfake.NewSimpleDynamicClientWithCustomListKinds(scheme, lists)}
	snap, err := c.ScanSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Namespaces) != 1 || snap.Namespaces[0] != "shop" {
		t.Fatalf("namespaces = %v", snap.Namespaces)
	}
}
