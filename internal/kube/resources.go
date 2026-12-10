package kube

import (
	"bufio"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/yaml"
)

// Workload kinds.
const (
	KindDeployment  = "Deployment"
	KindStatefulSet = "StatefulSet"
	KindDaemonSet   = "DaemonSet"
)

// WorkloadKinds lists the kinds of the workloads page in display order.
var WorkloadKinds = []string{KindDeployment, KindStatefulSet, KindDaemonSet}

// ErrOutOfScope is returned for namespaces outside the environment's scope.
type ErrOutOfScope struct{ Namespace string }

func (e ErrOutOfScope) Error() string {
	return fmt.Sprintf("Der Namespace %s gehört nicht zur Reichweite dieser Umgebung", e.Namespace)
}

// namespaces returns the namespaces to list: one (checked against the
// scope), all of the scope, or "" for all namespaces of the cluster.
func (c *Client) namespaces(ns string) ([]string, error) {
	if ns != "" {
		if !c.Creds.InScope(ns) {
			return nil, ErrOutOfScope{ns}
		}
		return []string{ns}, nil
	}
	if c.Creds.AllNamespaces() {
		return []string{""}, nil
	}
	return c.Creds.Namespaces, nil
}

// eachNamespace calls fn for every namespace to list. A namespace of the
// scope that was deleted in the cluster is skipped.
func (c *Client) eachNamespace(ns string, fn func(ns string) error) error {
	list, err := c.namespaces(ns)
	if err != nil {
		return err
	}
	for _, n := range list {
		if err := fn(n); err != nil && !(apierrors.IsNotFound(err) && n != "") {
			return err
		}
	}
	return nil
}

// Workload is a Deployment, StatefulSet or DaemonSet.
type Workload struct {
	Kind      string
	Namespace string
	Name      string
	Desired   int
	Ready     int
	Updated   int
	Available int
	Images    []string
	Strategy  string
	Selector  string
	CreatedAt time.Time
	// Paused is set for paused Deployments.
	Paused bool
}

func images(spec corev1.PodSpec) []string {
	out := make([]string, 0, len(spec.Containers))
	for _, c := range spec.Containers {
		out = append(out, c.Image)
	}
	return out
}

func selectorString(s *metav1.LabelSelector) string {
	if s == nil {
		return ""
	}
	sel, err := metav1.LabelSelectorAsSelector(s)
	if err != nil {
		return ""
	}
	return sel.String()
}

func fromDeployment(d appsv1.Deployment) Workload {
	desired := 1
	if d.Spec.Replicas != nil {
		desired = int(*d.Spec.Replicas)
	}
	return Workload{Kind: KindDeployment, Namespace: d.Namespace, Name: d.Name, Desired: desired, Ready: int(d.Status.ReadyReplicas),
		Updated: int(d.Status.UpdatedReplicas), Available: int(d.Status.AvailableReplicas), Images: images(d.Spec.Template.Spec),
		Strategy: string(d.Spec.Strategy.Type), Selector: selectorString(d.Spec.Selector), CreatedAt: d.CreationTimestamp.Time, Paused: d.Spec.Paused}
}

func fromStatefulSet(s appsv1.StatefulSet) Workload {
	desired := 1
	if s.Spec.Replicas != nil {
		desired = int(*s.Spec.Replicas)
	}
	return Workload{Kind: KindStatefulSet, Namespace: s.Namespace, Name: s.Name, Desired: desired, Ready: int(s.Status.ReadyReplicas),
		Updated: int(s.Status.UpdatedReplicas), Available: int(s.Status.AvailableReplicas), Images: images(s.Spec.Template.Spec),
		Strategy: string(s.Spec.UpdateStrategy.Type), Selector: selectorString(s.Spec.Selector), CreatedAt: s.CreationTimestamp.Time}
}

func fromDaemonSet(d appsv1.DaemonSet) Workload {
	return Workload{Kind: KindDaemonSet, Namespace: d.Namespace, Name: d.Name, Desired: int(d.Status.DesiredNumberScheduled),
		Ready: int(d.Status.NumberReady), Updated: int(d.Status.UpdatedNumberScheduled), Available: int(d.Status.NumberAvailable),
		Images: images(d.Spec.Template.Spec), Strategy: string(d.Spec.UpdateStrategy.Type), Selector: selectorString(d.Spec.Selector),
		CreatedAt: d.CreationTimestamp.Time}
}

// Workloads lists the Deployments, StatefulSets and DaemonSets of a
// namespace ("" = the whole scope), ordered by kind, namespace and name.
func (c *Client) Workloads(ctx context.Context, ns string) ([]Workload, error) {
	var out []Workload
	err := c.eachNamespace(ns, func(n string) error {
		ds, err := c.Apps.Deployments(n).List(ctx, metav1.ListOptions{})
		if err != nil {
			return err
		}
		for _, d := range ds.Items {
			out = append(out, fromDeployment(d))
		}
		ss, err := c.Apps.StatefulSets(n).List(ctx, metav1.ListOptions{})
		if err != nil {
			return err
		}
		for _, s := range ss.Items {
			out = append(out, fromStatefulSet(s))
		}
		dss, err := c.Apps.DaemonSets(n).List(ctx, metav1.ListOptions{})
		if err != nil {
			return err
		}
		for _, d := range dss.Items {
			out = append(out, fromDaemonSet(d))
		}
		return nil
	})
	slices.SortStableFunc(out, func(a, b Workload) int {
		if d := slices.Index(WorkloadKinds, a.Kind) - slices.Index(WorkloadKinds, b.Kind); d != 0 {
			return d
		}
		if a.Namespace != b.Namespace {
			return strings.Compare(a.Namespace, b.Namespace)
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, err
}

// Workload returns one workload.
func (c *Client) Workload(ctx context.Context, ns, kind, name string) (Workload, error) {
	if !c.Creds.InScope(ns) {
		return Workload{}, ErrOutOfScope{ns}
	}
	switch kind {
	case KindDeployment:
		d, err := c.Apps.Deployments(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return Workload{}, err
		}
		return fromDeployment(*d), nil
	case KindStatefulSet:
		s, err := c.Apps.StatefulSets(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return Workload{}, err
		}
		return fromStatefulSet(*s), nil
	case KindDaemonSet:
		d, err := c.Apps.DaemonSets(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return Workload{}, err
		}
		return fromDaemonSet(*d), nil
	}
	return Workload{}, fmt.Errorf("%w: unbekannte Art %q", ErrInvalid, kind)
}

// Restart triggers a rolling restart like kubectl rollout restart: it sets
// an annotation on the pod template.
func (c *Client) Restart(ctx context.Context, ns, kind, name string, now time.Time) error {
	if !c.Creds.InScope(ns) {
		return ErrOutOfScope{ns}
	}
	patch := fmt.Appendf(nil, `{"spec":{"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":%q}}}}}`, now.Format(time.RFC3339))
	opts := metav1.PatchOptions{FieldManager: FieldManager}
	var err error
	switch kind {
	case KindDeployment:
		_, err = c.Apps.Deployments(ns).Patch(ctx, name, types.StrategicMergePatchType, patch, opts)
	case KindStatefulSet:
		_, err = c.Apps.StatefulSets(ns).Patch(ctx, name, types.StrategicMergePatchType, patch, opts)
	case KindDaemonSet:
		_, err = c.Apps.DaemonSets(ns).Patch(ctx, name, types.StrategicMergePatchType, patch, opts)
	default:
		err = fmt.Errorf("%w: unbekannte Art %q", ErrInvalid, kind)
	}
	return err
}

// Scale sets the replicas of a Deployment or StatefulSet. It returns the
// previous number.
func (c *Client) Scale(ctx context.Context, ns, kind, name string, replicas int32) (int32, error) {
	if !c.Creds.InScope(ns) {
		return 0, ErrOutOfScope{ns}
	}
	switch kind {
	case KindDeployment:
		s, err := c.Apps.Deployments(ns).GetScale(ctx, name, metav1.GetOptions{})
		if err != nil {
			return 0, err
		}
		old := s.Spec.Replicas
		s.Spec.Replicas = replicas
		_, err = c.Apps.Deployments(ns).UpdateScale(ctx, name, s, metav1.UpdateOptions{FieldManager: FieldManager})
		return old, err
	case KindStatefulSet:
		s, err := c.Apps.StatefulSets(ns).GetScale(ctx, name, metav1.GetOptions{})
		if err != nil {
			return 0, err
		}
		old := s.Spec.Replicas
		s.Spec.Replicas = replicas
		_, err = c.Apps.StatefulSets(ns).UpdateScale(ctx, name, s, metav1.UpdateOptions{FieldManager: FieldManager})
		return old, err
	}
	return 0, fmt.Errorf("%w: %s lässt sich nicht skalieren (DaemonSets laufen auf jedem Node)", ErrInvalid, kind)
}

// Termination is the last time a container ended.
type Termination struct {
	Container  string
	Reason     string
	Message    string
	ExitCode   int
	FinishedAt time.Time
}

// Pod is one pod with its derived status.
type Pod struct {
	Namespace  string
	Name       string
	Status     string // Running, Pending, CrashLoopBackOff, Completed, …
	Phase      string
	Ready      int
	Total      int
	Restarts   int
	Node       string
	IP         string
	CreatedAt  time.Time
	Containers []string
	Owner      string // kind/name of the controlling object
	LastTerm   *Termination
}

// PodStatus derives the status column of kubectl get pods.
func PodStatus(p corev1.Pod) string {
	if p.DeletionTimestamp != nil {
		return "Terminating"
	}
	reason := string(p.Status.Phase)
	if p.Status.Reason != "" {
		reason = p.Status.Reason
	}
	for i := len(p.Status.InitContainerStatuses) - 1; i >= 0; i-- {
		s := p.Status.InitContainerStatuses[i]
		switch {
		case s.State.Terminated != nil && s.State.Terminated.ExitCode == 0:
			continue
		case s.State.Terminated != nil:
			if s.State.Terminated.Reason != "" {
				return "Init:" + s.State.Terminated.Reason
			}
			return fmt.Sprintf("Init:ExitCode:%d", s.State.Terminated.ExitCode)
		case s.State.Waiting != nil && s.State.Waiting.Reason != "" && s.State.Waiting.Reason != "PodInitializing":
			return "Init:" + s.State.Waiting.Reason
		case s.State.Running != nil || s.State.Waiting != nil:
			return fmt.Sprintf("Init:%d/%d", i, len(p.Spec.InitContainers))
		}
	}
	running := false
	for i := len(p.Status.ContainerStatuses) - 1; i >= 0; i-- {
		s := p.Status.ContainerStatuses[i]
		switch {
		case s.State.Waiting != nil && s.State.Waiting.Reason != "":
			reason = s.State.Waiting.Reason
		case s.State.Terminated != nil && s.State.Terminated.Reason != "":
			reason = s.State.Terminated.Reason
		case s.State.Terminated != nil:
			reason = fmt.Sprintf("ExitCode:%d", s.State.Terminated.ExitCode)
		case s.Ready && s.State.Running != nil:
			running = true
		}
	}
	if reason == "Completed" && running {
		reason = "Running"
	}
	if reason == string(corev1.PodSucceeded) {
		reason = "Completed"
	}
	return reason
}

// FromPod converts a pod.
func FromPod(p corev1.Pod) Pod {
	out := Pod{Namespace: p.Namespace, Name: p.Name, Status: PodStatus(p), Phase: string(p.Status.Phase), Total: len(p.Spec.Containers),
		Node: p.Spec.NodeName, IP: p.Status.PodIP, CreatedAt: p.CreationTimestamp.Time}
	for _, c := range p.Spec.Containers {
		out.Containers = append(out.Containers, c.Name)
	}
	for _, s := range p.Status.ContainerStatuses {
		out.Restarts += int(s.RestartCount)
		if s.Ready {
			out.Ready++
		}
		if t := s.LastTerminationState.Terminated; t != nil && (out.LastTerm == nil || t.FinishedAt.After(out.LastTerm.FinishedAt)) {
			out.LastTerm = &Termination{Container: s.Name, Reason: t.Reason, Message: strings.TrimSpace(t.Message), ExitCode: int(t.ExitCode), FinishedAt: t.FinishedAt.Time}
		}
	}
	for _, o := range p.OwnerReferences {
		if o.Controller != nil && *o.Controller {
			out.Owner = o.Kind + "/" + o.Name
		}
	}
	return out
}

// Pods lists the pods of a namespace ("" = whole scope), optionally only
// those matching a label selector.
func (c *Client) Pods(ctx context.Context, ns, selector string) ([]Pod, error) {
	var out []Pod
	err := c.eachNamespace(ns, func(n string) error {
		list, err := c.Core.Pods(n).List(ctx, metav1.ListOptions{LabelSelector: selector})
		if err != nil {
			return err
		}
		for _, p := range list.Items {
			out = append(out, FromPod(p))
		}
		return nil
	})
	slices.SortFunc(out, func(a, b Pod) int {
		if a.Namespace != b.Namespace {
			return strings.Compare(a.Namespace, b.Namespace)
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, err
}

// WorkloadPods lists the pods a workload selects. For pods that crashed
// before and have no termination message, the last line of the previous
// container's log is used as message (what a crash usually prints).
func (c *Client) WorkloadPods(ctx context.Context, ns, kind, name string) (Workload, []Pod, error) {
	w, err := c.Workload(ctx, ns, kind, name)
	if err != nil {
		return w, nil, err
	}
	if w.Selector == "" || w.Selector == labels.Everything().String() {
		return w, nil, nil
	}
	pods, err := c.Pods(ctx, ns, w.Selector)
	if err != nil {
		return w, nil, err
	}
	for i := range pods {
		t := pods[i].LastTerm
		if t == nil || t.Message != "" {
			continue
		}
		if line, err := c.PreviousLogLine(ctx, ns, pods[i].Name, t.Container); err == nil {
			t.Message = line
		}
	}
	return w, pods, nil
}

// PreviousLogLine returns the last non-empty log line of the previous
// instance of a container.
func (c *Client) PreviousLogLine(ctx context.Context, ns, pod, container string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tail := int64(5)
	raw, err := c.Core.Pods(ns).GetLogs(pod, &corev1.PodLogOptions{Container: container, Previous: true, TailLines: &tail, LimitBytes: ptr(int64(8 << 10))}).DoRaw(ctx)
	if err != nil {
		return "", err
	}
	last := ""
	sc := bufio.NewScanner(strings.NewReader(string(raw)))
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" {
			last = l
		}
	}
	if len(last) > 300 {
		last = last[:300] + "…"
	}
	return last, nil
}

func ptr[T any](v T) *T { return &v }

// Logs returns the last lines of a container's log.
func (c *Client) Logs(ctx context.Context, ns, pod, container string, tail int64, previous bool) (string, error) {
	if !c.Creds.InScope(ns) {
		return "", ErrOutOfScope{ns}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, err := c.Core.Pods(ns).GetLogs(pod, &corev1.PodLogOptions{Container: container, TailLines: &tail, Previous: previous,
		LimitBytes: ptr(int64(1 << 20))}).DoRaw(ctx)
	return string(raw), err
}

// Service is a Kubernetes Service.
type Service struct {
	Namespace  string
	Name       string
	Type       string
	ClusterIP  string
	ExternalIP []string
	Ports      []string // "80/TCP→8080", "443:30443/TCP"
	Selector   string
	CreatedAt  time.Time
}

// IngressRule is one host/path of an Ingress.
type IngressRule struct {
	Host    string
	Path    string
	Service string
	Port    string
}

// Ingress is a networking.k8s.io/v1 Ingress.
type Ingress struct {
	Namespace string
	Name      string
	Class     string
	Rules     []IngressRule
	TLS       bool
	Address   []string
	CreatedAt time.Time
}

// Services lists services and ingresses.
func (c *Client) Services(ctx context.Context, ns string) ([]Service, []Ingress, error) {
	var svcs []Service
	var ings []Ingress
	err := c.eachNamespace(ns, func(n string) error {
		list, err := c.Core.Services(n).List(ctx, metav1.ListOptions{})
		if err != nil {
			return err
		}
		for _, s := range list.Items {
			svcs = append(svcs, fromService(s))
		}
		il, err := c.Net.Ingresses(n).List(ctx, metav1.ListOptions{})
		if err != nil {
			return err
		}
		for _, i := range il.Items {
			ings = append(ings, fromIngress(i))
		}
		return nil
	})
	return svcs, ings, err
}

func fromService(s corev1.Service) Service {
	out := Service{Namespace: s.Namespace, Name: s.Name, Type: string(s.Spec.Type), ClusterIP: s.Spec.ClusterIP,
		ExternalIP: s.Spec.ExternalIPs, CreatedAt: s.CreationTimestamp.Time}
	if out.ExternalIP == nil {
		out.ExternalIP = []string{}
	}
	for _, i := range s.Status.LoadBalancer.Ingress {
		if i.IP != "" {
			out.ExternalIP = append(out.ExternalIP, i.IP)
		} else if i.Hostname != "" {
			out.ExternalIP = append(out.ExternalIP, i.Hostname)
		}
	}
	if s.Spec.ExternalName != "" {
		out.ExternalIP = append(out.ExternalIP, s.Spec.ExternalName)
	}
	for _, p := range s.Spec.Ports {
		var b strings.Builder
		fmt.Fprintf(&b, "%d", p.Port)
		if p.NodePort != 0 {
			fmt.Fprintf(&b, ":%d", p.NodePort)
		}
		fmt.Fprintf(&b, "/%s", p.Protocol)
		if t := p.TargetPort.String(); t != "" && t != "0" && t != fmt.Sprint(p.Port) {
			fmt.Fprintf(&b, "→%s", t)
		}
		out.Ports = append(out.Ports, b.String())
	}
	if len(s.Spec.Selector) > 0 {
		out.Selector = labels.SelectorFromSet(s.Spec.Selector).String()
	}
	return out
}

func fromIngress(i networkingv1.Ingress) Ingress {
	out := Ingress{Namespace: i.Namespace, Name: i.Name, TLS: len(i.Spec.TLS) > 0, CreatedAt: i.CreationTimestamp.Time, Address: []string{}}
	if i.Spec.IngressClassName != nil {
		out.Class = *i.Spec.IngressClassName
	}
	for _, r := range i.Spec.Rules {
		if r.HTTP == nil {
			out.Rules = append(out.Rules, IngressRule{Host: r.Host})
			continue
		}
		for _, p := range r.HTTP.Paths {
			rule := IngressRule{Host: r.Host, Path: p.Path}
			if p.Backend.Service != nil {
				rule.Service = p.Backend.Service.Name
				if p.Backend.Service.Port.Name != "" {
					rule.Port = p.Backend.Service.Port.Name
				} else {
					rule.Port = fmt.Sprint(p.Backend.Service.Port.Number)
				}
			}
			out.Rules = append(out.Rules, rule)
		}
	}
	for _, a := range i.Status.LoadBalancer.Ingress {
		if a.IP != "" {
			out.Address = append(out.Address, a.IP)
		} else if a.Hostname != "" {
			out.Address = append(out.Address, a.Hostname)
		}
	}
	return out
}

// ConfigObject is a ConfigMap or Secret with its keys; values are never
// read into it.
type ConfigObject struct {
	Kind      string // ConfigMap or Secret
	Namespace string
	Name      string
	Type      string // secret type
	Keys      []string
	CreatedAt time.Time
}

// Configs lists ConfigMaps and Secrets (keys only).
func (c *Client) Configs(ctx context.Context, ns string) ([]ConfigObject, error) {
	var out []ConfigObject
	err := c.eachNamespace(ns, func(n string) error {
		cms, err := c.Core.ConfigMaps(n).List(ctx, metav1.ListOptions{})
		if err != nil {
			return err
		}
		for _, cm := range cms.Items {
			keys := make([]string, 0, len(cm.Data)+len(cm.BinaryData))
			for k := range cm.Data {
				keys = append(keys, k)
			}
			for k := range cm.BinaryData {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			out = append(out, ConfigObject{Kind: "ConfigMap", Namespace: cm.Namespace, Name: cm.Name, Keys: keys, CreatedAt: cm.CreationTimestamp.Time})
		}
		secs, err := c.Core.Secrets(n).List(ctx, metav1.ListOptions{})
		if err != nil {
			return err
		}
		for _, s := range secs.Items {
			keys := make([]string, 0, len(s.Data))
			for k := range s.Data {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			out = append(out, ConfigObject{Kind: "Secret", Namespace: s.Namespace, Name: s.Name, Type: string(s.Type), Keys: keys, CreatedAt: s.CreationTimestamp.Time})
		}
		return nil
	})
	return out, err
}

// Node is a cluster node.
type Node struct {
	Name             string
	Ready            bool
	Unschedulable    bool
	Roles            []string
	Version          string
	InternalIP       string
	OSImage          string
	Runtime          string
	Architecture     string
	CPU              string
	MemoryBytes      int64
	Pods             int // pods scheduled on the node (in the scope)
	CreatedAt        time.Time
	Conditions       []string // problems such as MemoryPressure
	PodCapacity      int64
	AllocatableCPU   string
	AllocatableBytes int64
}

// Nodes lists the nodes (needs a ClusterRole); pods counts the pods per node.
func (c *Client) Nodes(ctx context.Context, pods []Pod) ([]Node, error) {
	list, err := c.Core.Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	count := map[string]int{}
	for _, p := range pods {
		count[p.Node]++
	}
	out := make([]Node, 0, len(list.Items))
	for _, n := range list.Items {
		node := Node{Name: n.Name, Unschedulable: n.Spec.Unschedulable, Version: n.Status.NodeInfo.KubeletVersion,
			OSImage: n.Status.NodeInfo.OSImage, Runtime: n.Status.NodeInfo.ContainerRuntimeVersion, Architecture: n.Status.NodeInfo.Architecture,
			CPU: n.Status.Capacity.Cpu().String(), MemoryBytes: n.Status.Capacity.Memory().Value(), Pods: count[n.Name],
			CreatedAt: n.CreationTimestamp.Time, PodCapacity: n.Status.Capacity.Pods().Value(), Roles: []string{}, Conditions: []string{},
			AllocatableCPU: n.Status.Allocatable.Cpu().String(), AllocatableBytes: n.Status.Allocatable.Memory().Value()}
		for k := range n.Labels {
			if r, ok := strings.CutPrefix(k, "node-role.kubernetes.io/"); ok && r != "" {
				node.Roles = append(node.Roles, r)
			}
		}
		slices.Sort(node.Roles)
		for _, a := range n.Status.Addresses {
			if a.Type == corev1.NodeInternalIP && node.InternalIP == "" {
				node.InternalIP = a.Address
			}
		}
		for _, cond := range n.Status.Conditions {
			switch {
			case cond.Type == corev1.NodeReady:
				node.Ready = cond.Status == corev1.ConditionTrue
			case cond.Status == corev1.ConditionTrue:
				node.Conditions = append(node.Conditions, string(cond.Type))
			}
		}
		out = append(out, node)
	}
	return out, nil
}

// YAML kinds that "YAML anzeigen" may read. Secrets are left out on purpose.
var yamlKinds = map[string]bool{KindDeployment: true, KindStatefulSet: true, KindDaemonSet: true, "Pod": true, "Service": true,
	"Ingress": true, "ConfigMap": true, "Node": true}

// YAMLKind reports whether YAML of this kind may be shown.
func YAMLKind(kind string) bool { return yamlKinds[kind] }

// ObjectYAML returns an object as YAML without managed fields.
func (c *Client) ObjectYAML(ctx context.Context, kind, ns, name string) (string, error) {
	if !yamlKinds[kind] {
		return "", fmt.Errorf("%w: YAML von %s wird nicht angezeigt", ErrInvalid, kind)
	}
	if kind != "Node" && !c.Creds.InScope(ns) {
		return "", ErrOutOfScope{ns}
	}
	var (
		obj  any
		err  error
		meta *metav1.ObjectMeta
	)
	get := metav1.GetOptions{}
	switch kind {
	case KindDeployment:
		var o *appsv1.Deployment
		if o, err = c.Apps.Deployments(ns).Get(ctx, name, get); err == nil {
			o.APIVersion, o.Kind, meta, obj = "apps/v1", kind, &o.ObjectMeta, o
		}
	case KindStatefulSet:
		var o *appsv1.StatefulSet
		if o, err = c.Apps.StatefulSets(ns).Get(ctx, name, get); err == nil {
			o.APIVersion, o.Kind, meta, obj = "apps/v1", kind, &o.ObjectMeta, o
		}
	case KindDaemonSet:
		var o *appsv1.DaemonSet
		if o, err = c.Apps.DaemonSets(ns).Get(ctx, name, get); err == nil {
			o.APIVersion, o.Kind, meta, obj = "apps/v1", kind, &o.ObjectMeta, o
		}
	case "Pod":
		var o *corev1.Pod
		if o, err = c.Core.Pods(ns).Get(ctx, name, get); err == nil {
			o.APIVersion, o.Kind, meta, obj = "v1", kind, &o.ObjectMeta, o
		}
	case "Service":
		var o *corev1.Service
		if o, err = c.Core.Services(ns).Get(ctx, name, get); err == nil {
			o.APIVersion, o.Kind, meta, obj = "v1", kind, &o.ObjectMeta, o
		}
	case "Ingress":
		var o *networkingv1.Ingress
		if o, err = c.Net.Ingresses(ns).Get(ctx, name, get); err == nil {
			o.APIVersion, o.Kind, meta, obj = "networking.k8s.io/v1", kind, &o.ObjectMeta, o
		}
	case "ConfigMap":
		var o *corev1.ConfigMap
		if o, err = c.Core.ConfigMaps(ns).Get(ctx, name, get); err == nil {
			o.APIVersion, o.Kind, meta, obj = "v1", kind, &o.ObjectMeta, o
		}
	case "Node":
		var o *corev1.Node
		if o, err = c.Core.Nodes().Get(ctx, name, get); err == nil {
			o.APIVersion, o.Kind, meta, obj = "v1", kind, &o.ObjectMeta, o
		}
	}
	if err != nil {
		return "", err
	}
	meta.ManagedFields = nil
	delete(meta.Annotations, "kubectl.kubernetes.io/last-applied-configuration")
	b, err := yaml.Marshal(obj)
	return string(b), err
}

// Overview summarises a cluster for the page header and the sidebar.
type Overview struct {
	Version    string
	Nodes      int // -1 when nodes may not be listed
	Namespaces []string
	AllScope   bool
	Workloads  int
	Pods       int
}

// Overview counts what the scope contains.
func (c *Client) Overview(ctx context.Context) (Overview, error) {
	o := Overview{Nodes: -1, AllScope: c.Creds.AllNamespaces(), Namespaces: c.Creds.Namespaces}
	v, err := c.Disc.ServerVersion()
	if err != nil {
		return o, err
	}
	o.Version = v.GitVersion
	if n, err := c.Core.Nodes().List(ctx, metav1.ListOptions{}); err == nil {
		o.Nodes = len(n.Items)
	}
	if o.AllScope {
		if ns, err := c.ListNamespaces(ctx); err == nil {
			o.Namespaces = ns
		}
	}
	if o.Namespaces == nil {
		o.Namespaces = []string{}
	}
	w, err := c.Workloads(ctx, "")
	if err != nil {
		return o, err
	}
	o.Workloads = len(w)
	p, err := c.Pods(ctx, "", "")
	if err != nil {
		return o, err
	}
	o.Pods = len(p)
	return o, nil
}
