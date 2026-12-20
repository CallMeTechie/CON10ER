package scanmods

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

func ptrTo[T any](v T) *T { return &v }

// hardened is a container that passes every pod rule.
func hardened(name, image string) corev1.Container {
	return corev1.Container{Name: name, Image: image,
		SecurityContext: &corev1.SecurityContext{RunAsNonRoot: ptrTo(true), RunAsUser: ptrTo(int64(1000)),
			AllowPrivilegeEscalation: ptrTo(false), ReadOnlyRootFilesystem: ptrTo(true)},
		Resources: corev1.ResourceRequirements{
			Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m"), corev1.ResourceMemory: resource.MustParse("256Mi")},
			Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("128Mi")}}}
}

const goodImage = "nginx:1.27.3@sha256:0000000000000000000000000000000000000000000000000000000000000000"

// cleanSnapshot is a namespace with one hardened Deployment and a policy.
func cleanSnapshot() *K8sSnapshot {
	return &K8sSnapshot{
		Namespaces: []string{"shop", "kube-system"},
		Workloads: []K8sWorkload{{Kind: "Deployment", Namespace: "shop", Name: "web", Pods: 2,
			Spec: corev1.PodSpec{ServiceAccountName: "web", Containers: []corev1.Container{hardened("web", goodImage)}}}},
		NetworkPolicies: []networkingv1.NetworkPolicy{{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "default-deny"}}},
		Services: []corev1.Service{{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "web"},
			Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP}}},
		ClusterRoleBindings: []rbacv1.ClusterRoleBinding{{ObjectMeta: metav1.ObjectMeta{Name: "system:kube-controller"},
			RoleRef:  rbacv1.RoleRef{Kind: "ClusterRole", Name: "cluster-admin"},
			Subjects: []rbacv1.Subject{{Kind: "User", Name: "system:kube-controller-manager"}}}},
		ClusterRoles: []rbacv1.ClusterRole{{ObjectMeta: metav1.ObjectMeta{Name: "cluster-admin"},
			Rules: []rbacv1.PolicyRule{{Verbs: []string{"*"}, APIGroups: []string{"*"}, Resources: []string{"*"}}}}},
	}
}

func rulesOf(fs []Finding) map[string][]Finding {
	out := map[string][]Finding{}
	for _, f := range fs {
		out[f.RuleID] = append(out[f.RuleID], f)
	}
	return out
}

func TestK8sCleanSnapshotHasNoFindings(t *testing.T) {
	if fs := EvaluateK8s(cleanSnapshot()); len(fs) != 0 {
		for _, f := range fs {
			t.Errorf("unexpected finding %s %s: %s", f.RuleID, f.Service, f.Title)
		}
	}
}

func TestK8sRulesAreComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range K8sRules {
		if seen[r.ID] || r.check == nil || r.Title == "" || r.Why == "" || r.Fix == "" || Rank(r.Severity) == 0 {
			t.Errorf("rule %s incomplete or duplicate", r.ID)
		}
		seen[r.ID] = true
		if _, ok := K8sRuleByID(r.ID); !ok {
			t.Errorf("rule %s not found", r.ID)
		}
	}
}

// eachRule checks one rule against a change of the clean snapshot.
func TestK8sRules(t *testing.T) {
	type tc struct {
		rule   string
		change func(s *K8sSnapshot)
		want   int
		check  func(t *testing.T, f Finding)
	}
	wl := func(s *K8sSnapshot) *K8sWorkload { return &s.Workloads[0] }
	ctr := func(s *K8sSnapshot) *corev1.Container { return &s.Workloads[0].Spec.Containers[0] }
	cases := []tc{
		{K8sClusterAdmin, func(s *K8sSnapshot) {
			s.ClusterRoleBindings = append(s.ClusterRoleBindings, rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: "runner-admin"},
				RoleRef:  rbacv1.RoleRef{Kind: "ClusterRole", Name: "cluster-admin"},
				Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Namespace: "ci", Name: "gitea-runner"}, {Kind: "Group", Name: "system:masters"}}})
		}, 1, func(t *testing.T, f Finding) {
			if f.Severity != SevCritical || f.Title != "ServiceAccount mit cluster-admin" || f.Service != "ServiceAccount ci/gitea-runner" ||
				!strings.Contains(f.Detail.Patch, "kubectl delete clusterrolebinding runner-admin") {
				t.Errorf("finding = %+v", f)
			}
		}},
		{K8sClusterAdmin, func(s *K8sSnapshot) {
			s.RoleBindings = append(s.RoleBindings, rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "dev"},
				RoleRef: rbacv1.RoleRef{Kind: "ClusterRole", Name: "cluster-admin"}, Subjects: []rbacv1.Subject{{Kind: "User", Name: "anna"}}})
		}, 1, nil},
		{K8sRBACWildcard, func(s *K8sSnapshot) {
			s.Roles = append(s.Roles, rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "all"},
				Rules: []rbacv1.PolicyRule{{Verbs: []string{"*"}, APIGroups: []string{"apps"}, Resources: []string{"deployments"}}}})
			s.ClusterRoles = append(s.ClusterRoles, rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "system:aggregate"},
				Rules: []rbacv1.PolicyRule{{Verbs: []string{"*"}, Resources: []string{"*"}}}})
		}, 1, nil},
		{K8sRBACSecrets, func(s *K8sSnapshot) {
			s.Roles = append(s.Roles, rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "api-reader"},
				Rules: []rbacv1.PolicyRule{{Verbs: []string{"get", "list"}, APIGroups: []string{""}, Resources: []string{"secrets", "configmaps"}}}},
				rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "one-secret"},
					Rules: []rbacv1.PolicyRule{{Verbs: []string{"get"}, APIGroups: []string{""}, Resources: []string{"secrets"}, ResourceNames: []string{"tls"}}}})
		}, 1, func(t *testing.T, f Finding) {
			if f.Service != "Role shop/api-reader" {
				t.Errorf("object = %s", f.Service)
			}
		}},
		{K8sDefaultSARights, func(s *K8sSnapshot) {
			s.RoleBindings = append(s.RoleBindings, rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "default-edit"},
				RoleRef: rbacv1.RoleRef{Kind: "ClusterRole", Name: "edit"}, Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: "default"}}})
		}, 1, func(t *testing.T, f Finding) {
			if f.Service != "ServiceAccount shop/default" || !strings.Contains(f.Detail.Value, "edit") {
				t.Errorf("finding = %+v", f)
			}
		}},
		{K8sAutomountToken, func(s *K8sSnapshot) { wl(s).Spec.ServiceAccountName = "" }, 1, func(t *testing.T, f Finding) {
			if !strings.Contains(f.Detail.Patch, "automountServiceAccountToken: false") {
				t.Errorf("patch = %s", f.Detail.Patch)
			}
		}},
		{K8sAutomountToken, func(s *K8sSnapshot) {
			wl(s).Spec.ServiceAccountName = ""
			s.ServiceAccounts = []corev1.ServiceAccount{{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "default"},
				AutomountServiceAccountToken: ptrTo(false)}}
		}, 0, nil},
		{K8sPrivileged, func(s *K8sSnapshot) { ctr(s).SecurityContext.Privileged = ptrTo(true) }, 1, func(t *testing.T, f Finding) {
			if f.Severity != SevHigh || f.Section != K8sAreaPod || f.Detail.Affected != 2 || !strings.Contains(f.Detail.Patch, "privileged: false") {
				t.Errorf("finding = %+v", f)
			}
		}},
		{K8sHostNamespace, func(s *K8sSnapshot) { wl(s).Spec.HostNetwork, wl(s).Spec.HostPID = true, true }, 1, func(t *testing.T, f Finding) {
			if f.Detail.Value != "hostNetwork, hostPID" {
				t.Errorf("value = %s", f.Detail.Value)
			}
		}},
		{K8sHostPath, func(s *K8sSnapshot) {
			wl(s).Spec.Volumes = []corev1.Volume{{Name: "logs", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/var/log"}}}}
		}, 1, func(t *testing.T, f Finding) {
			if f.Severity != SevMedium {
				t.Errorf("severity = %s", f.Severity)
			}
		}},
		{K8sHostPath, func(s *K8sSnapshot) {
			wl(s).Spec.Volumes = []corev1.Volume{{Name: "sock", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/var/run/docker.sock"}}}}
		}, 1, func(t *testing.T, f Finding) {
			if f.Severity != SevHigh {
				t.Errorf("docker socket severity = %s", f.Severity)
			}
		}},
		{K8sRunAsRoot, func(s *K8sSnapshot) { ctr(s).SecurityContext.RunAsUser, ctr(s).SecurityContext.RunAsNonRoot = nil, nil }, 1, nil},
		{K8sRunAsRoot, func(s *K8sSnapshot) { ctr(s).SecurityContext.RunAsUser = ptrTo(int64(0)) }, 1, nil},
		{K8sRunAsRoot, func(s *K8sSnapshot) {
			ctr(s).SecurityContext.RunAsUser, ctr(s).SecurityContext.RunAsNonRoot = nil, nil
			wl(s).Spec.SecurityContext = &corev1.PodSecurityContext{RunAsNonRoot: ptrTo(true)}
		}, 0, nil},
		{K8sPrivEscalation, func(s *K8sSnapshot) { ctr(s).SecurityContext.AllowPrivilegeEscalation = nil }, 1, nil},
		{K8sCapabilities, func(s *K8sSnapshot) {
			ctr(s).SecurityContext.Capabilities = &corev1.Capabilities{Add: []corev1.Capability{"NET_ADMIN", "NET_BIND_SERVICE"}}
		}, 1, func(t *testing.T, f Finding) {
			if f.Severity != SevHigh || f.Detail.Value != "NET_ADMIN" {
				t.Errorf("finding = %+v", f)
			}
		}},
		{K8sCapabilities, func(s *K8sSnapshot) {
			ctr(s).SecurityContext.Capabilities = &corev1.Capabilities{Add: []corev1.Capability{"CHOWN"}}
		}, 1, func(t *testing.T, f Finding) {
			if f.Severity != SevMedium {
				t.Errorf("harmless cap severity = %s", f.Severity)
			}
		}},
		{K8sWritableRootfs, func(s *K8sSnapshot) { ctr(s).SecurityContext.ReadOnlyRootFilesystem = nil }, 1, nil},
		{K8sNetpolMissing, func(s *K8sSnapshot) {
			s.NetworkPolicies = nil
			s.IngressNamespaces = []string{"ingress"}
		}, 1, func(t *testing.T, f Finding) {
			if f.Title != "Keine NetworkPolicy im Namespace „shop“" || f.Detail.Affected != 2 || f.Detail.ManifestName != "shop/networkpolicy.yaml" {
				t.Errorf("finding = %+v", f)
			}
			var p networkingv1.NetworkPolicy
			if err := yaml.Unmarshal([]byte(f.Detail.Manifest), &p); err != nil {
				t.Fatal(err)
			}
			if p.Kind != "NetworkPolicy" || p.Namespace != "shop" || len(p.Spec.Ingress) != 1 || len(p.Spec.Ingress[0].From) != 2 ||
				p.Spec.Ingress[0].From[1].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "ingress" {
				t.Errorf("manifest = %s", f.Detail.Manifest)
			}
		}},
		{K8sNetpolMissing, func(s *K8sSnapshot) {
			s.NetworkPolicies = nil
			s.Workloads[0].Namespace = "kube-system"
		}, 0, nil},
		{K8sServiceExposed, func(s *K8sSnapshot) {
			s.Services[0].Spec.Type = corev1.ServiceTypeNodePort
			s.Services[0].Spec.Ports = []corev1.ServicePort{{Port: 80, NodePort: 30080}}
		}, 1, func(t *testing.T, f Finding) {
			if f.Detail.Value != "NodePort · 30080→80" || !strings.Contains(f.Detail.Patch, "ClusterIP") {
				t.Errorf("finding = %+v", f)
			}
		}},
		{K8sNoLimits, func(s *K8sSnapshot) { delete(ctr(s).Resources.Limits, corev1.ResourceMemory) }, 1, nil},
		{K8sNoRequests, func(s *K8sSnapshot) { ctr(s).Resources = corev1.ResourceRequirements{} }, 1, nil},
		{K8sNoRequests, func(s *K8sSnapshot) { ctr(s).Resources.Requests = nil }, 0, nil}, // limits count as requests
		{K8sImageLatest, func(s *K8sSnapshot) { ctr(s).Image = "nginx" }, 1, nil},
		{K8sImageLatest, func(s *K8sSnapshot) { ctr(s).Image = "registry:5000/app:latest" }, 1, nil},
		{K8sImageNoDigest, func(s *K8sSnapshot) { ctr(s).Image = "nginx:1.27.3" }, 1, nil},
		{K8sImageNoDigest, func(s *K8sSnapshot) { ctr(s).Image = "nginx:latest" }, 0, nil},
		{K8sSecretEnvLiteral, func(s *K8sSnapshot) {
			ctr(s).Env = []corev1.EnvVar{{Name: "DB_PASSWORD", Value: "s3cr3t-Very-Long"}, {Name: "LOG_LEVEL", Value: "debug-verbose"},
				{Name: "API_TOKEN", ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{Key: "t"}}}}
		}, 1, func(t *testing.T, f Finding) {
			if f.Detail.Variable != "DB_PASSWORD" || strings.Contains(f.Detail.Masked, "s3cr3t-Very") || f.Detail.Length != 16 ||
				!strings.Contains(strings.Join(f.Detail.After, "\n"), "secretKeyRef") {
				t.Errorf("finding = %+v", f)
			}
		}},
	}
	for _, c := range cases {
		s := cleanSnapshot()
		c.change(s)
		got := rulesOf(EvaluateK8s(s))[c.rule]
		if len(got) != c.want {
			t.Errorf("%s: %d findings, want %d: %+v", c.rule, len(got), c.want, got)
			continue
		}
		for _, f := range got {
			if f.Detail.Object == nil || f.Fingerprint == "" || f.Detail.Why == "" || f.Detail.Fix == "" {
				t.Errorf("%s: finding incomplete: %+v", c.rule, f)
			}
			if c.check != nil {
				c.check(t, f)
			}
		}
	}
}

func TestK8sSystemNamespacesAreSkipped(t *testing.T) {
	s := cleanSnapshot()
	s.Workloads = append(s.Workloads, K8sWorkload{Kind: "DaemonSet", Namespace: "kube-system", Name: "proxy", Pods: 3,
		Spec: corev1.PodSpec{HostNetwork: true, Containers: []corev1.Container{{Name: "p", Image: "proxy",
			SecurityContext: &corev1.SecurityContext{Privileged: ptrTo(true)}}}}})
	if fs := EvaluateK8s(s); len(fs) != 0 {
		t.Fatalf("kube-system findings: %+v", fs)
	}
}

func TestK8sFindingsSorted(t *testing.T) {
	s := cleanSnapshot()
	s.NetworkPolicies = nil
	s.Workloads[0].Spec.Containers[0].Image = "nginx"
	s.Workloads[0].Spec.Containers[0].SecurityContext.Privileged = ptrTo(true)
	fs := EvaluateK8s(s)
	for i := 1; i < len(fs); i++ {
		if Rank(fs[i].Severity) > Rank(fs[i-1].Severity) {
			t.Fatalf("not sorted: %v", fs)
		}
	}
}
