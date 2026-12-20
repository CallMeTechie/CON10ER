package scanmods

import (
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"
)

// Kubernetes check: read-only rules on a snapshot of a cluster (RBAC, pod
// security, network, resources, images, secrets). Like the configuration
// check the rules are data: K8sRules describes every rule (title,
// severity, area, why and fix), and one check function per rule finds the
// objects it applies to. Collecting the snapshot is the job of package
// kube; nothing here talks to a cluster.

// Areas of the Kubernetes check (Finding.Section).
const (
	K8sAreaRBAC      = "rbac"
	K8sAreaPod       = "pod"
	K8sAreaNetwork   = "network"
	K8sAreaResources = "resources"
	K8sAreaImages    = "images"
	K8sAreaSecrets   = "secrets"
)

// K8sAreas lists the areas in display order.
var K8sAreas = []string{K8sAreaRBAC, K8sAreaPod, K8sAreaNetwork, K8sAreaResources, K8sAreaImages, K8sAreaSecrets}

// Kubernetes rule IDs.
//
//nolint:gosec // G101: rule names, not credentials
const (
	K8sClusterAdmin     = "k8s-rbac-cluster-admin"
	K8sRBACWildcard     = "k8s-rbac-wildcard"
	K8sRBACSecrets      = "k8s-rbac-secrets-read"
	K8sDefaultSARights  = "k8s-rbac-default-sa"
	K8sAutomountToken   = "k8s-sa-automount-token"
	K8sPrivileged       = "k8s-pod-privileged"
	K8sHostNamespace    = "k8s-pod-host-namespace"
	K8sHostPath         = "k8s-pod-hostpath"
	K8sRunAsRoot        = "k8s-pod-run-as-root"
	K8sPrivEscalation   = "k8s-pod-privilege-escalation"
	K8sCapabilities     = "k8s-pod-capabilities"
	K8sWritableRootfs   = "k8s-pod-writable-rootfs"
	K8sNetpolMissing    = "k8s-netpol-missing"
	K8sServiceExposed   = "k8s-svc-exposed"
	K8sNoLimits         = "k8s-res-no-limits"
	K8sNoRequests       = "k8s-res-no-requests"
	K8sImageLatest      = "k8s-image-latest"
	K8sImageNoDigest    = "k8s-image-no-digest"
	K8sSecretEnvLiteral = "k8s-secret-env-literal"
)

// K8sRule describes a rule of the Kubernetes check.
type K8sRule struct {
	ID       string `json:"id"`
	Area     string `json:"area"`
	Title    string `json:"title"`
	Severity string `json:"severity"`
	Why      string `json:"why"`
	Fix      string `json:"fix"`
	check    func(s *K8sSnapshot, r K8sRule) []Finding
}

// K8sRules lists the rules of the Kubernetes check in display order.
var K8sRules = []K8sRule{
	{K8sClusterAdmin, K8sAreaRBAC, "Konto mit cluster-admin", SevCritical,
		"cluster-admin darf alles im ganzen Cluster: Secrets aller Namespaces lesen, Pods mit Host-Rechten starten, Rechte vergeben. Wer dieses Konto übernimmt, übernimmt den Cluster.",
		"Die Bindung entfernen und dem Konto nur die Rechte geben, die es braucht – eine Role im eigenen Namespace statt einer ClusterRole.",
		checkClusterAdmin},
	{K8sRBACWildcard, K8sAreaRBAC, "Rolle mit Platzhalter (*)", SevHigh,
		"Ein * bei Verben oder Ressourcen gibt auch Rechte, die erst später dazukommen (neue Ressourcen, CRDs) – niemand sieht, was die Rolle wirklich darf.",
		"Verben und Ressourcen einzeln aufzählen (get, list, watch …).",
		checkRBACWildcard},
	{K8sRBACSecrets, K8sAreaRBAC, "Rolle darf Secrets lesen", SevMedium,
		"Wer Secrets lesen darf, kennt die Passwörter und Tokens aller Anwendungen im Namespace.",
		"Secrets aus der Rolle nehmen oder auf einzelne Secrets begrenzen (resourceNames).",
		checkRBACSecrets},
	{K8sDefaultSARights, K8sAreaRBAC, "Standard-Dienstkonto hat Rechte", SevMedium,
		"Jeder Pod ohne eigenes Dienstkonto läuft als default – mit einer Bindung bekommen alle diese Pods die Rechte.",
		"Ein eigenes Dienstkonto für die Anwendung anlegen und die Bindung dorthin umziehen.",
		checkDefaultSA},
	{K8sAutomountToken, K8sAreaRBAC, "Dienstkonto-Token automatisch eingebunden", SevLow,
		"Der Pod bekommt ein Token für die Kubernetes-API, auch wenn die Anwendung es nie braucht. Nach einem Einbruch ist es der nächste Schritt.",
		"automountServiceAccountToken: false im Pod (oder im Dienstkonto) setzen.",
		checkAutomount},
	{K8sPrivileged, K8sAreaPod, "Privilegierter Container", SevHigh,
		"Ein privilegierter Container hat praktisch alle Rechte des Nodes: Geräte, Kernel-Module, alle Capabilities.",
		"privileged: false setzen; braucht die Anwendung einzelne Rechte, gezielt Capabilities vergeben.",
		checkPrivileged},
	{K8sHostNamespace, K8sAreaPod, "Host-Netzwerk / Host-PID / Host-IPC", SevHigh,
		"Mit dem Netzwerk, den Prozessen oder der IPC des Nodes fällt die Trennung zwischen Pod und Node weg.",
		"hostNetwork, hostPID und hostIPC entfernen (false).",
		checkHostNamespace},
	{K8sHostPath, K8sAreaPod, "hostPath-Volume eingebunden", SevMedium,
		"Ein hostPath-Volume gibt dem Pod Dateien des Nodes – oft genug, um aus dem Container auszubrechen.",
		"Ein PersistentVolumeClaim, emptyDir oder ConfigMap statt hostPath verwenden; wenn es sein muss, readOnly: true.",
		checkHostPath},
	{K8sRunAsRoot, K8sAreaPod, "Läuft als root", SevMedium,
		"Läuft der Container als root, wird aus einer Lücke in der Anwendung schnell root im Container – ein Schritt näher am Node.",
		"runAsNonRoot: true und eine runAsUser über 0 im securityContext setzen.",
		checkRunAsRoot},
	{K8sPrivEscalation, K8sAreaPod, "Rechteausweitung erlaubt", SevMedium,
		"Ohne allowPrivilegeEscalation: false kann ein Prozess im Container mehr Rechte bekommen als sein Elternprozess (setuid).",
		"allowPrivilegeEscalation: false im securityContext jedes Containers setzen.",
		checkPrivEscalation},
	{K8sCapabilities, K8sAreaPod, "Zusätzliche Capabilities", SevHigh,
		"Capabilities wie SYS_ADMIN oder NET_ADMIN geben dem Container Rechte, die einem Ausbruch den Weg ebnen.",
		"capabilities.add entfernen, capabilities.drop: [ALL] setzen und nur das Nötigste wieder hinzufügen.",
		checkCapabilities},
	{K8sWritableRootfs, K8sAreaPod, "Schreibbares Root-Dateisystem", SevLow,
		"Ein schreibgeschütztes Root-Dateisystem erschwert es, nach einem Einbruch Werkzeuge abzulegen.",
		"readOnlyRootFilesystem: true setzen und Schreibpfade als emptyDir einbinden.",
		checkWritableRootfs},
	{K8sNetpolMissing, K8sAreaNetwork, "Keine NetworkPolicy im Namespace", SevHigh,
		"Ohne NetworkPolicy erreicht jeder Pod im Cluster die Pods dieses Namespaces – auch die Datenbank.",
		"Eine NetworkPolicy „default-deny“ anlegen, die nur Verkehr aus dem eigenen Namespace und vom Ingress erlaubt.",
		checkNetpolMissing},
	{K8sServiceExposed, K8sAreaNetwork, "Service nach außen offen", SevMedium,
		"Ein Service vom Typ LoadBalancer oder NodePort ist an allen Nodes bzw. von außen erreichbar – an einem Ingress und seiner TLS vorbei.",
		"type: ClusterIP setzen und den Dienst über einen Ingress veröffentlichen.",
		checkServiceExposed},
	{K8sNoLimits, K8sAreaResources, "Keine CPU-/Speicherlimits", SevMedium,
		"Ohne Limit kann ein Container den Speicher oder die CPU des Nodes aufbrauchen und andere Pods mitreißen.",
		"resources.limits für cpu und memory setzen.",
		checkNoLimits},
	{K8sNoRequests, K8sAreaResources, "Keine Requests gesetzt", SevLow,
		"Ohne Requests weiß der Scheduler nicht, was der Pod braucht; unter Last wird er zuerst verdrängt.",
		"resources.requests für cpu und memory setzen.",
		checkNoRequests},
	{K8sImageLatest, K8sAreaImages, "Image ohne feste Version (latest)", SevMedium,
		"Ohne feste Version startet bei jedem Neustart vielleicht etwas anderes – Updates kommen ungeprüft, ein Rollback ist schwer.",
		"Eine feste Version angeben (z. B. nginx:1.27.3).",
		checkImageLatest},
	{K8sImageNoDigest, K8sAreaImages, "Image ohne Digest", SevLow,
		"Ein Tag kann neu vergeben werden; nur der Digest (@sha256:…) garantiert, dass immer dasselbe Image läuft.",
		"Das Image mit Digest angeben (image: name:tag@sha256:…).",
		checkImageNoDigest},
	{K8sSecretEnvLiteral, K8sAreaSecrets, "Secret im Klartext in der Umgebung", SevHigh,
		"Der Wert steht im Manifest – jeder, der das Deployment lesen darf, sieht ihn, auch in Git und Backups.",
		"Den Wert in ein Secret legen und mit valueFrom.secretKeyRef einbinden.",
		checkSecretEnv},
}

// K8sRuleByID returns a rule of the Kubernetes check.
func K8sRuleByID(id string) (K8sRule, bool) {
	i := slices.IndexFunc(K8sRules, func(r K8sRule) bool { return r.ID == id })
	if i < 0 {
		return K8sRule{}, false
	}
	return K8sRules[i], true
}

// K8sWorkload is an object that runs pods: Deployment, StatefulSet,
// DaemonSet, CronJob, Job or a bare Pod.
type K8sWorkload struct {
	Kind      string
	Namespace string
	Name      string
	Pods      int
	Spec      corev1.PodSpec
}

// K8sSnapshot is what the Kubernetes check reads of a cluster.
type K8sSnapshot struct {
	// Namespaces in the scope of the environment.
	Namespaces      []string
	Workloads       []K8sWorkload
	Services        []corev1.Service
	ServiceAccounts []corev1.ServiceAccount
	NetworkPolicies []networkingv1.NetworkPolicy
	Roles           []rbacv1.Role
	ClusterRoles    []rbacv1.ClusterRole
	RoleBindings    []rbacv1.RoleBinding
	// ClusterRoleBindings are nil when the account may not read them.
	ClusterRoleBindings []rbacv1.ClusterRoleBinding
	// IngressNamespaces are namespaces of ingress controllers (the
	// suggested NetworkPolicy lets them in).
	IngressNamespaces []string
	// Notes are parts that could not be read (no right).
	Notes []string
}

// SystemNamespace reports whether ns belongs to Kubernetes itself; pods
// there are checked by the provider of the cluster, not by its users.
func SystemNamespace(ns string) bool {
	return ns == "kube-system" || ns == "kube-public" || ns == "kube-node-lease"
}

func systemSubject(s rbacv1.Subject) bool {
	return strings.HasPrefix(s.Name, "system:") || SystemNamespace(s.Namespace)
}

func systemRoleName(name string) bool {
	return strings.HasPrefix(name, "system:") || name == "cluster-admin" || name == "admin" || name == "edit" || name == "view"
}

// K8sObjectLabel is the text of an object in a finding ("Deployment shop/api").
func K8sObjectLabel(o ObjectRef) string {
	if o.Namespace == "" {
		return o.Kind + " " + o.Name
	}
	return o.Kind + " " + o.Namespace + "/" + o.Name
}

func k8sFinding(r K8sRule, o ObjectRef, title string, d Detail) Finding {
	if title == "" {
		title = r.Title
	}
	d.Object = &o
	if d.Why == "" {
		d.Why = r.Why
	}
	if d.Fix == "" {
		d.Fix = r.Fix
	}
	return Finding{RuleID: r.ID, Severity: r.Severity, Title: title, Section: r.Area, Service: K8sObjectLabel(o), Location: o.Namespace,
		Fingerprint: SecretFingerprint(r.ID, o.Kind, o.Namespace, o.Name), Detail: d}
}

func wlRef(w K8sWorkload) ObjectRef {
	return ObjectRef{Kind: w.Kind, Namespace: w.Namespace, Name: w.Name}
}

// containers returns the containers and init containers of a pod spec.
func containers(spec corev1.PodSpec) []corev1.Container {
	out := slices.Clone(spec.InitContainers)
	return append(out, spec.Containers...)
}

// snippet renders a YAML fragment.
func snippet(v any) string {
	b, err := yaml.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// workloadsWhere returns one finding per workload whose containers match.
func workloadsWhere(s *K8sSnapshot, r K8sRule, match func(w K8sWorkload, c corev1.Container) bool, patch func(names []string) any) []Finding {
	var out []Finding
	for _, w := range s.Workloads {
		if SystemNamespace(w.Namespace) {
			continue
		}
		var names []string
		for _, c := range containers(w.Spec) {
			if match(w, c) {
				names = append(names, c.Name)
			}
		}
		if len(names) == 0 {
			continue
		}
		d := Detail{Affected: w.Pods, Value: "Container: " + strings.Join(names, ", ")}
		if patch != nil {
			d.Patch = snippet(patch(names))
		}
		out = append(out, k8sFinding(r, wlRef(w), "", d))
	}
	return out
}

// containerPatch is a patch of the securityContext or resources of containers.
func containerPatch(names []string, field string, value any) any {
	cs := make([]map[string]any, 0, len(names))
	for _, n := range names {
		cs = append(cs, map[string]any{"name": n, field: value})
	}
	return map[string]any{"spec": map[string]any{"template": map[string]any{"spec": map[string]any{"containers": cs}}}}
}

// EvaluateK8s runs all rules on a snapshot and returns the findings,
// sorted by severity.
func EvaluateK8s(s *K8sSnapshot) []Finding {
	var out []Finding
	for _, r := range K8sRules {
		out = append(out, r.check(s, r)...)
	}
	SortFindings(out)
	return out
}

// ---- RBAC ----

func subjectLabel(sub rbacv1.Subject) ObjectRef {
	return ObjectRef{Kind: sub.Kind, Namespace: sub.Namespace, Name: sub.Name}
}

func checkClusterAdmin(s *K8sSnapshot, r K8sRule) []Finding {
	var out []Finding
	add := func(bindingKind, bindingNS, binding string, subs []rbacv1.Subject) {
		for _, sub := range subs {
			if systemSubject(sub) {
				continue
			}
			o := subjectLabel(sub)
			if o.Kind == rbacv1.ServiceAccountKind && o.Namespace == "" {
				o.Namespace = bindingNS
			}
			title := "Konto mit cluster-admin"
			if sub.Kind == rbacv1.ServiceAccountKind {
				title = "ServiceAccount mit cluster-admin"
			}
			d := Detail{Value: bindingKind + " " + binding}
			d.Patch = "# Bindung entfernen:\nkubectl delete " + strings.ToLower(bindingKind) + " " + binding
			if bindingNS != "" {
				d.Patch += " -n " + bindingNS
			}
			d.Patch += "\n"
			out = append(out, k8sFinding(r, o, title, d))
		}
	}
	for _, b := range s.ClusterRoleBindings {
		if b.RoleRef.Kind == "ClusterRole" && b.RoleRef.Name == "cluster-admin" && !strings.HasPrefix(b.Name, "system:") {
			add("ClusterRoleBinding", "", b.Name, b.Subjects)
		}
	}
	for _, b := range s.RoleBindings {
		if b.RoleRef.Kind == "ClusterRole" && b.RoleRef.Name == "cluster-admin" && !SystemNamespace(b.Namespace) {
			add("RoleBinding", b.Namespace, b.Name, b.Subjects)
		}
	}
	return out
}

func wildcard(rules []rbacv1.PolicyRule) bool {
	for _, p := range rules {
		if slices.Contains(p.Verbs, "*") || slices.Contains(p.Resources, "*") {
			return true
		}
	}
	return false
}

func readsSecrets(rules []rbacv1.PolicyRule) bool {
	for _, p := range rules {
		if len(p.ResourceNames) > 0 || (!slices.Contains(p.APIGroups, "") && !slices.Contains(p.APIGroups, "*")) {
			continue
		}
		if !slices.Contains(p.Resources, "secrets") && !slices.Contains(p.Resources, "*") {
			continue
		}
		for _, v := range p.Verbs {
			if v == "get" || v == "list" || v == "watch" || v == "*" {
				return true
			}
		}
	}
	return false
}

func checkRBACWildcard(s *K8sSnapshot, r K8sRule) []Finding {
	var out []Finding
	for _, x := range s.ClusterRoles {
		if !systemRoleName(x.Name) && x.AggregationRule == nil && wildcard(x.Rules) {
			out = append(out, k8sFinding(r, ObjectRef{Kind: "ClusterRole", Name: x.Name}, "", Detail{}))
		}
	}
	for _, x := range s.Roles {
		if !SystemNamespace(x.Namespace) && wildcard(x.Rules) {
			out = append(out, k8sFinding(r, ObjectRef{Kind: "Role", Namespace: x.Namespace, Name: x.Name}, "", Detail{}))
		}
	}
	return out
}

func checkRBACSecrets(s *K8sSnapshot, r K8sRule) []Finding {
	var out []Finding
	for _, x := range s.Roles {
		// Roles with a wildcard are reported by k8s-rbac-wildcard already.
		if !SystemNamespace(x.Namespace) && !wildcard(x.Rules) && readsSecrets(x.Rules) {
			out = append(out, k8sFinding(r, ObjectRef{Kind: "Role", Namespace: x.Namespace, Name: x.Name}, "Rolle darf Secrets lesen (list/get)",
				Detail{}))
		}
	}
	for _, x := range s.ClusterRoles {
		if !systemRoleName(x.Name) && x.AggregationRule == nil && !wildcard(x.Rules) && readsSecrets(x.Rules) {
			out = append(out, k8sFinding(r, ObjectRef{Kind: "ClusterRole", Name: x.Name}, "Clusterrolle darf Secrets lesen (list/get)", Detail{}))
		}
	}
	return out
}

func checkDefaultSA(s *K8sSnapshot, r K8sRule) []Finding {
	var out []Finding
	seen := map[string]bool{}
	add := func(kind, ns, binding, role string, subs []rbacv1.Subject) {
		for _, sub := range subs {
			if sub.Kind != rbacv1.ServiceAccountKind || sub.Name != "default" {
				continue
			}
			sns := sub.Namespace
			if sns == "" {
				sns = ns
			}
			if SystemNamespace(sns) || seen[sns+"/"+binding] {
				continue
			}
			seen[sns+"/"+binding] = true
			out = append(out, k8sFinding(r, ObjectRef{Kind: "ServiceAccount", Namespace: sns, Name: "default"}, "",
				Detail{Value: kind + " " + binding + " → " + role}))
		}
	}
	for _, b := range s.ClusterRoleBindings {
		if !strings.HasPrefix(b.Name, "system:") {
			add("ClusterRoleBinding", "", b.Name, b.RoleRef.Name, b.Subjects)
		}
	}
	for _, b := range s.RoleBindings {
		add("RoleBinding", b.Namespace, b.Name, b.RoleRef.Name, b.Subjects)
	}
	return out
}

func checkAutomount(s *K8sSnapshot, r K8sRule) []Finding {
	saOff := map[string]bool{}
	for _, sa := range s.ServiceAccounts {
		if sa.AutomountServiceAccountToken != nil && !*sa.AutomountServiceAccountToken {
			saOff[sa.Namespace+"/"+sa.Name] = true
		}
	}
	var out []Finding
	for _, w := range s.Workloads {
		if SystemNamespace(w.Namespace) {
			continue
		}
		sa := w.Spec.ServiceAccountName
		if sa == "" {
			sa = "default"
		}
		// Only the default account: an own account usually exists because
		// the application talks to the API.
		if sa != "default" || saOff[w.Namespace+"/"+sa] {
			continue
		}
		if w.Spec.AutomountServiceAccountToken != nil && !*w.Spec.AutomountServiceAccountToken {
			continue
		}
		patch := map[string]any{"spec": map[string]any{"template": map[string]any{"spec": map[string]any{"automountServiceAccountToken": false}}}}
		out = append(out, k8sFinding(r, wlRef(w), "", Detail{Affected: w.Pods, Patch: snippet(patch)}))
	}
	return out
}

// ---- pod security ----

func sc(c corev1.Container) *corev1.SecurityContext {
	if c.SecurityContext == nil {
		return &corev1.SecurityContext{}
	}
	return c.SecurityContext
}

func checkPrivileged(s *K8sSnapshot, r K8sRule) []Finding {
	return workloadsWhere(s, r, func(_ K8sWorkload, c corev1.Container) bool {
		x := sc(c)
		return x.Privileged != nil && *x.Privileged
	}, func(names []string) any {
		return containerPatch(names, "securityContext", map[string]any{"privileged": false})
	})
}

func checkHostNamespace(s *K8sSnapshot, r K8sRule) []Finding {
	var out []Finding
	for _, w := range s.Workloads {
		if SystemNamespace(w.Namespace) {
			continue
		}
		var on []string
		patch := map[string]any{}
		if w.Spec.HostNetwork {
			on, patch["hostNetwork"] = append(on, "hostNetwork"), false
		}
		if w.Spec.HostPID {
			on, patch["hostPID"] = append(on, "hostPID"), false
		}
		if w.Spec.HostIPC {
			on, patch["hostIPC"] = append(on, "hostIPC"), false
		}
		if len(on) == 0 {
			continue
		}
		p := map[string]any{"spec": map[string]any{"template": map[string]any{"spec": patch}}}
		out = append(out, k8sFinding(r, wlRef(w), "", Detail{Affected: w.Pods, Value: strings.Join(on, ", "), Patch: snippet(p)}))
	}
	return out
}

func checkHostPath(s *K8sSnapshot, r K8sRule) []Finding {
	var out []Finding
	for _, w := range s.Workloads {
		if SystemNamespace(w.Namespace) {
			continue
		}
		var paths []string
		for _, v := range w.Spec.Volumes {
			if v.HostPath != nil {
				paths = append(paths, v.HostPath.Path)
			}
		}
		if len(paths) == 0 {
			continue
		}
		d := Detail{Affected: w.Pods, Value: strings.Join(paths, ", ")}
		for _, p := range paths {
			if p == "/" || p == "/var/run/docker.sock" || p == "/run/containerd/containerd.sock" || p == "/etc" || p == "/proc" {
				f := k8sFinding(r, wlRef(w), "hostPath-Volume mit "+p, d)
				f.Severity = SevHigh
				out = append(out, f)
				d.Value = ""
				break
			}
		}
		if d.Value != "" {
			out = append(out, k8sFinding(r, wlRef(w), "", d))
		}
	}
	return out
}

// runsAsRoot reports whether a container may run as root: runAsUser 0, or
// neither runAsNonRoot nor a runAsUser above 0 in the pod or container.
func runsAsRoot(spec corev1.PodSpec, c corev1.Container) bool {
	var user *int64
	var nonRoot *bool
	if p := spec.SecurityContext; p != nil {
		user, nonRoot = p.RunAsUser, p.RunAsNonRoot
	}
	if x := c.SecurityContext; x != nil {
		if x.RunAsUser != nil {
			user = x.RunAsUser
		}
		if x.RunAsNonRoot != nil {
			nonRoot = x.RunAsNonRoot
		}
	}
	if user != nil {
		return *user == 0
	}
	return nonRoot == nil || !*nonRoot
}

func checkRunAsRoot(s *K8sSnapshot, r K8sRule) []Finding {
	return workloadsWhere(s, r, func(w K8sWorkload, c corev1.Container) bool { return runsAsRoot(w.Spec, c) },
		func(names []string) any {
			return containerPatch(names, "securityContext", map[string]any{"runAsNonRoot": true, "runAsUser": 10001})
		})
}

func checkPrivEscalation(s *K8sSnapshot, r K8sRule) []Finding {
	return workloadsWhere(s, r, func(_ K8sWorkload, c corev1.Container) bool {
		x := sc(c)
		return x.AllowPrivilegeEscalation == nil || *x.AllowPrivilegeEscalation
	}, func(names []string) any {
		return containerPatch(names, "securityContext", map[string]any{"allowPrivilegeEscalation": false})
	})
}

func checkCapabilities(s *K8sSnapshot, r K8sRule) []Finding {
	var out []Finding
	for _, w := range s.Workloads {
		if SystemNamespace(w.Namespace) {
			continue
		}
		var caps []string
		dangerous := false
		var names []string
		for _, c := range containers(w.Spec) {
			x := sc(c)
			if x.Capabilities == nil {
				continue
			}
			found := false
			for _, cp := range x.Capabilities.Add {
				name := strings.TrimPrefix(strings.ToUpper(string(cp)), "CAP_")
				if name == "NET_BIND_SERVICE" {
					continue
				}
				found = true
				if !slices.Contains(caps, name) {
					caps = append(caps, name)
				}
				if slices.Contains(dangerousCaps, name) {
					dangerous = true
				}
			}
			if found {
				names = append(names, c.Name)
			}
		}
		if len(caps) == 0 {
			continue
		}
		f := k8sFinding(r, wlRef(w), "Zusätzliche Capabilities: "+strings.Join(caps, ", "), Detail{Affected: w.Pods, Value: strings.Join(caps, ", "),
			Patch: snippet(containerPatch(names, "securityContext", map[string]any{"capabilities": map[string]any{"drop": []string{"ALL"}}}))})
		if !dangerous {
			f.Severity = SevMedium
		}
		out = append(out, f)
	}
	return out
}

func checkWritableRootfs(s *K8sSnapshot, r K8sRule) []Finding {
	return workloadsWhere(s, r, func(_ K8sWorkload, c corev1.Container) bool {
		x := sc(c)
		return x.ReadOnlyRootFilesystem == nil || !*x.ReadOnlyRootFilesystem
	}, func(names []string) any {
		return containerPatch(names, "securityContext", map[string]any{"readOnlyRootFilesystem": true})
	})
}

// ---- network ----

// DefaultDenyPolicy is the NetworkPolicy suggested for a namespace without
// one: pods of the namespace may talk to each other, ingress controllers
// may reach them, everything else is denied.
func DefaultDenyPolicy(ns string, ingressNamespaces []string) string {
	from := []any{map[string]any{"podSelector": map[string]any{}}}
	for _, in := range ingressNamespaces {
		if in == ns {
			continue
		}
		from = append(from, map[string]any{"namespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": in}}})
	}
	p := map[string]any{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "NetworkPolicy",
		"metadata":   map[string]any{"name": "default-deny", "namespace": ns},
		"spec": map[string]any{
			"podSelector": map[string]any{},
			"policyTypes": []string{"Ingress"},
			"ingress":     []any{map[string]any{"from": from}},
		},
	}
	return snippet(p)
}

func checkNetpolMissing(s *K8sSnapshot, r K8sRule) []Finding {
	covered := map[string]bool{}
	for _, p := range s.NetworkPolicies {
		covered[p.Namespace] = true
	}
	pods := map[string]int{}
	// Namespaces with workloads; the value is the number of their pods.
	for _, w := range s.Workloads {
		pods[w.Namespace] += max(w.Pods, 0)
	}
	var out []Finding
	for _, ns := range s.Namespaces {
		n, has := pods[ns]
		if SystemNamespace(ns) || covered[ns] || !has || slices.Contains(s.IngressNamespaces, ns) {
			continue
		}
		title := fmt.Sprintf("Keine NetworkPolicy im Namespace „%s“", ns)
		why := fmt.Sprintf("Jeder Pod im Cluster erreicht die Pods in %s – auch Datenbanken und interne Dienste.", ns)
		out = append(out, k8sFinding(r, ObjectRef{Kind: "Namespace", Name: ns, Namespace: ns}, title,
			Detail{Why: why, Affected: n, Manifest: DefaultDenyPolicy(ns, s.IngressNamespaces), ManifestName: ns + "/networkpolicy.yaml"}))
	}
	return out
}

func checkServiceExposed(s *K8sSnapshot, r K8sRule) []Finding {
	var out []Finding
	for _, svc := range s.Services {
		if SystemNamespace(svc.Namespace) || slices.Contains(s.IngressNamespaces, svc.Namespace) {
			continue
		}
		t := svc.Spec.Type
		if t != corev1.ServiceTypeLoadBalancer && t != corev1.ServiceTypeNodePort {
			continue
		}
		var ports []string
		for _, p := range svc.Spec.Ports {
			if p.NodePort > 0 {
				ports = append(ports, fmt.Sprintf("%d→%d", p.NodePort, p.Port))
			} else {
				ports = append(ports, fmt.Sprint(p.Port))
			}
		}
		patch := map[string]any{"spec": map[string]any{"type": "ClusterIP"}}
		out = append(out, k8sFinding(r, ObjectRef{Kind: "Service", Namespace: svc.Namespace, Name: svc.Name},
			"Service vom Typ "+string(t), Detail{Value: string(t) + " · " + strings.Join(ports, ", "), Patch: snippet(patch)}))
	}
	return out
}

// ---- resources ----

func checkNoLimits(s *K8sSnapshot, r K8sRule) []Finding {
	return workloadsWhere(s, r, func(_ K8sWorkload, c corev1.Container) bool {
		l := c.Resources.Limits
		return l.Cpu().IsZero() || l.Memory().IsZero()
	}, func(names []string) any {
		return containerPatch(names, "resources", map[string]any{"limits": map[string]any{"cpu": "500m", "memory": "512Mi"}})
	})
}

func checkNoRequests(s *K8sSnapshot, r K8sRule) []Finding {
	return workloadsWhere(s, r, func(_ K8sWorkload, c corev1.Container) bool {
		q := c.Resources.Requests
		// Limits alone count as requests (Kubernetes copies them).
		l := c.Resources.Limits
		return (q.Cpu().IsZero() && l.Cpu().IsZero()) || (q.Memory().IsZero() && l.Memory().IsZero())
	}, func(names []string) any {
		return containerPatch(names, "resources", map[string]any{"requests": map[string]any{"cpu": "100m", "memory": "128Mi"}})
	})
}

// ---- images ----

func checkImageLatest(s *K8sSnapshot, r K8sRule) []Finding {
	return imageFindings(s, r, imageUntagged)
}

func checkImageNoDigest(s *K8sSnapshot, r K8sRule) []Finding {
	// Images without a version are reported as latest already.
	return imageFindings(s, r, func(ref string) bool { return !strings.Contains(ref, "@") && !imageUntagged(ref) })
}

func imageFindings(s *K8sSnapshot, r K8sRule, match func(string) bool) []Finding {
	var out []Finding
	for _, w := range s.Workloads {
		if SystemNamespace(w.Namespace) {
			continue
		}
		var refs []string
		for _, c := range containers(w.Spec) {
			if match(c.Image) && !slices.Contains(refs, c.Image) {
				refs = append(refs, c.Image)
			}
		}
		if len(refs) > 0 {
			out = append(out, k8sFinding(r, wlRef(w), "", Detail{Affected: w.Pods, Value: strings.Join(refs, ", ")}))
		}
	}
	return out
}

// ---- secrets ----

func checkSecretEnv(s *K8sSnapshot, r K8sRule) []Finding {
	var out []Finding
	for _, w := range s.Workloads {
		if SystemNamespace(w.Namespace) {
			continue
		}
		for _, c := range containers(w.Spec) {
			for _, e := range c.Env {
				if e.ValueFrom != nil || !literalValue(e.Value) {
					continue
				}
				_, kind, sev, ok := envValueRule(e.Name, e.Value)
				if !ok {
					continue
				}
				masked, n := Mask(e.Value)
				secretName := strings.ToLower(w.Name + "-secrets")
				key := strings.ToLower(strings.ReplaceAll(e.Name, "_", "-"))
				f := k8sFinding(r, wlRef(w), kind+" im Klartext ("+e.Name+")", Detail{Affected: w.Pods, Variable: e.Name, Masked: masked, Length: n,
					Kind:   kind,
					Before: []string{"- name: " + e.Name, "  value: \"" + masked + "\""},
					After: []string{"- name: " + e.Name, "  valueFrom:", "    secretKeyRef:", "      name: " + secretName,
						"      key: " + key}})
				f.Severity = sev
				f.Fingerprint = SecretFingerprint(r.ID, w.Kind, w.Namespace, w.Name, c.Name, e.Name)
				f.Detail.Value = "Container " + c.Name
				out = append(out, f)
			}
		}
	}
	return out
}
