package kube

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/yaml"
)

// CON10ER Edge in a Kubernetes cluster (M31): CON10ER deploys the agent
// image as Deployment con10er-agent in the namespace con10er-system, in the
// mode kube-proxy. Edge reaches it through a port forward of the API server
// and asks it, over the proxy stream, for a connection to
// <service>.<namespace>.svc:<port>. A NetworkPolicy lets the pod reach only
// the cluster DNS and the pods behind the Services that have a route.

// Names of the objects of the Edge agent.
const (
	SystemNamespace = "con10er-system"
	EdgeAgentName   = "con10er-agent"
	// EdgeAgentSelector selects the pods of the Edge agent.
	EdgeAgentSelector = "app.kubernetes.io/name=" + EdgeAgentName
	// EdgeAgentPort is where the agent listens in its pod (127.0.0.1).
	EdgeAgentPort = 8443
	labelName     = "app.kubernetes.io/name"
	labelManaged  = "app.kubernetes.io/managed-by"
	annotSpec     = "con10er.io/spec"
)

var gvrNetworkPolicies = schema.GroupVersionResource{Group: "networking.k8s.io", Version: "v1", Resource: "networkpolicies"}
var gvrServiceAccounts = schema.GroupVersionResource{Version: "v1", Resource: "serviceaccounts"}

// ServiceRef names a Service and one of its ports (the target of a route).
type ServiceRef struct {
	Namespace string
	Service   string
	Port      int
}

// EdgeTarget is a Service with a route as the NetworkPolicy needs it: the
// labels of its pods and the ports in the pods.
type EdgeTarget struct {
	Namespace string
	Service   string
	Selector  map[string]string
	Ports     []intstr.IntOrString
}

// EdgeTargets reads the Services of the routes. Routes whose Service is
// missing, has no selector or no such port get a problem (German, shown at
// the route).
func (c *Client) EdgeTargets(ctx context.Context, refs []ServiceRef) ([]EdgeTarget, map[ServiceRef]string) {
	problems := map[ServiceRef]string{}
	byKey := map[string]*EdgeTarget{}
	for _, r := range refs {
		if !ValidName(r.Namespace) || !ValidName(r.Service) {
			problems[r] = "Ungültiger Namespace oder Service-Name"
			continue
		}
		if !c.Creds.InScope(r.Namespace) {
			problems[r] = "Der Namespace " + r.Namespace + " liegt außerhalb des Zugriffs dieser Umgebung"
			continue
		}
		svc, err := getAs[corev1.Service](ctx, c, gvrServices, r.Namespace, r.Service)
		if err != nil {
			if apierrors.IsNotFound(err) {
				problems[r] = "Service " + r.Service + " gibt es im Namespace " + r.Namespace + " nicht"
			} else {
				problems[r] = "Service " + r.Service + " ist nicht lesbar: " + firstLine(err.Error())
			}
			continue
		}
		if len(svc.Spec.Selector) == 0 {
			problems[r] = "Service " + r.Service + " hat keinen Selector; CON10ER Edge braucht Pods hinter dem Service"
			continue
		}
		var target *intstr.IntOrString
		for _, p := range svc.Spec.Ports {
			if int(p.Port) == r.Port && (p.Protocol == "" || p.Protocol == corev1.ProtocolTCP) {
				t := p.TargetPort
				if t.Type == intstr.Int && t.IntVal == 0 || t.Type == intstr.String && t.StrVal == "" {
					t = intstr.FromInt32(p.Port)
				}
				target = &t
			}
		}
		if target == nil {
			problems[r] = fmt.Sprintf("Service %s hat keinen TCP-Port %d", r.Service, r.Port)
			continue
		}
		key := r.Namespace + "/" + r.Service
		et := byKey[key]
		if et == nil {
			et = &EdgeTarget{Namespace: r.Namespace, Service: r.Service, Selector: svc.Spec.Selector}
			byKey[key] = et
		}
		if !slices.Contains(et.Ports, *target) {
			et.Ports = append(et.Ports, *target)
		}
	}
	out := make([]EdgeTarget, 0, len(byKey))
	for _, t := range byKey {
		sort.Slice(t.Ports, func(i, j int) bool { return t.Ports[i].String() < t.Ports[j].String() })
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Namespace+"/"+out[i].Service < out[j].Namespace+"/"+out[j].Service
	})
	return out, problems
}

// EdgeAgentSpec is what CON10ER deploys.
type EdgeAgentSpec struct {
	Image   string
	Token   string
	Targets []EdgeTarget
}

// Hash identifies the spec (token included; the token is never shown).
func (s EdgeAgentSpec) Hash() string {
	m, _ := yaml.Marshal(s)
	sum := sha256.Sum256(m)
	return hex.EncodeToString(sum[:8])
}

// EdgeAgentManifest renders the objects of the Edge agent: namespace,
// service account without API token, Secret with the shared token,
// Deployment and NetworkPolicy.
func EdgeAgentManifest(s EdgeAgentSpec) (string, error) {
	if s.Image == "" || s.Token == "" {
		return "", errors.New("image and token are required")
	}
	labels := map[string]any{labelName: EdgeAgentName, labelManaged: "con10er"}
	meta := func(name string) map[string]any {
		return map[string]any{"name": name, "namespace": SystemNamespace, "labels": labels}
	}
	hash := s.Hash()
	objs := []map[string]any{
		{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": SystemNamespace,
			"labels": map[string]any{labelManaged: "con10er", "pod-security.kubernetes.io/enforce": "restricted"}}},
		{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": meta(EdgeAgentName), "automountServiceAccountToken": false},
		{"apiVersion": "v1", "kind": "Secret", "metadata": meta(EdgeAgentName), "type": "Opaque",
			"stringData": map[string]any{"token": s.Token}},
		{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": meta(EdgeAgentName), "spec": map[string]any{
			"replicas": 1,
			"selector": map[string]any{"matchLabels": map[string]any{labelName: EdgeAgentName}},
			"template": map[string]any{
				"metadata": map[string]any{"labels": labels, "annotations": map[string]any{annotSpec: hash}},
				"spec": map[string]any{
					"serviceAccountName":           EdgeAgentName,
					"automountServiceAccountToken": false,
					"enableServiceLinks":           false,
					"securityContext": map[string]any{"runAsNonRoot": true, "runAsUser": 65532, "runAsGroup": 65532, "fsGroup": 65532,
						"seccompProfile": map[string]any{"type": "RuntimeDefault"}},
					"containers": []any{map[string]any{
						"name": "proxy", "image": s.Image, "args": []any{"kube-proxy"},
						"env":   []any{map[string]any{"name": "CON10ER_LOG_FORMAT", "value": "json"}},
						"ports": []any{map[string]any{"name": "proxy", "containerPort": EdgeAgentPort}},
						"securityContext": map[string]any{"allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true,
							"capabilities": map[string]any{"drop": []any{"ALL"}}},
						"resources": map[string]any{"requests": map[string]any{"cpu": "10m", "memory": "32Mi"},
							"limits": map[string]any{"memory": "128Mi"}},
						"volumeMounts": []any{map[string]any{"name": "token", "mountPath": "/var/run/secrets/con10er", "readOnly": true}},
					}},
					"volumes": []any{map[string]any{"name": "token", "secret": map[string]any{"secretName": EdgeAgentName, "defaultMode": 0o440}}},
				},
			},
		}},
		{"apiVersion": "networking.k8s.io/v1", "kind": "NetworkPolicy", "metadata": meta(EdgeAgentName), "spec": networkPolicySpec(s.Targets)},
	}
	var b strings.Builder
	for i, o := range objs {
		y, err := yaml.Marshal(o)
		if err != nil {
			return "", err
		}
		if i > 0 {
			b.WriteString("---\n")
		}
		b.Write(y)
	}
	return b.String(), nil
}

// networkPolicySpec allows no ingress (the port forward does not pass the
// pod network) and egress only to the cluster DNS and the pods of the
// Services with a route, on their target ports.
func networkPolicySpec(targets []EdgeTarget) map[string]any {
	dnsPorts := []any{map[string]any{"protocol": "UDP", "port": 53}, map[string]any{"protocol": "TCP", "port": 53}}
	egress := []any{map[string]any{
		"to": []any{map[string]any{"namespaceSelector": map[string]any{},
			"podSelector": map[string]any{"matchLabels": map[string]any{"k8s-app": "kube-dns"}}}},
		"ports": dnsPorts,
	}}
	for _, t := range targets {
		sel := map[string]any{}
		for k, v := range t.Selector {
			sel[k] = v
		}
		var ports []any
		for _, p := range t.Ports {
			if p.Type == intstr.Int {
				ports = append(ports, map[string]any{"protocol": "TCP", "port": p.IntVal})
			} else {
				ports = append(ports, map[string]any{"protocol": "TCP", "port": p.StrVal})
			}
		}
		egress = append(egress, map[string]any{
			"to": []any{map[string]any{
				"namespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": t.Namespace}},
				"podSelector":       map[string]any{"matchLabels": sel},
			}},
			"ports": ports,
		})
	}
	return map[string]any{
		"podSelector": map[string]any{"matchLabels": map[string]any{labelName: EdgeAgentName}},
		"policyTypes": []any{"Ingress", "Egress"},
		"ingress":     []any{},
		"egress":      egress,
	}
}

// EdgeAgentStatus is what the cluster reports about the Edge agent.
type EdgeAgentStatus struct {
	// Exists: the Deployment is there.
	Exists bool
	// Ready and Desired replicas.
	Ready, Desired int
	Image          string
	// Spec is the hash of the spec CON10ER applied last.
	Spec string
	// Policy: the NetworkPolicy is there; PolicyTargets counts its target rules.
	Policy        bool
	PolicyTargets int
}

// GetEdgeAgent reads the Deployment and the NetworkPolicy of the Edge agent.
func (c *Client) GetEdgeAgent(ctx context.Context) (EdgeAgentStatus, error) {
	var st EdgeAgentStatus
	d, err := getAs[appsv1.Deployment](ctx, c, gvrDeployments, SystemNamespace, EdgeAgentName)
	if apierrors.IsNotFound(err) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	st.Exists = true
	st.Ready = int(d.Status.ReadyReplicas)
	st.Desired = 1
	if d.Spec.Replicas != nil {
		st.Desired = int(*d.Spec.Replicas)
	}
	st.Spec = d.Spec.Template.Annotations[annotSpec]
	if cs := d.Spec.Template.Spec.Containers; len(cs) > 0 {
		st.Image = cs[0].Image
	}
	np, err := c.Dyn.Resource(gvrNetworkPolicies).Namespace(SystemNamespace).Get(ctx, EdgeAgentName, metav1.GetOptions{})
	if err == nil {
		st.Policy = true
		if eg, ok, _ := unstructuredSlice(np.Object, "spec", "egress"); ok && len(eg) > 0 {
			st.PolicyTargets = len(eg) - 1
		}
	}
	return st, nil
}

// ApplyEdgeAgent deploys (or updates) the Edge agent by server-side apply.
// The namespace con10er-system belongs to CON10ER itself: it is used even
// when the scope of the environment lists other namespaces only. It is
// created when missing (that needs the right to create namespaces; the RBAC
// file of CON10ER creates it beforehand).
func (c *Client) ApplyEdgeAgent(ctx context.Context, s EdgeAgentSpec) error {
	m, err := EdgeAgentManifest(s)
	if err != nil {
		return err
	}
	objs, err := ParseManifest(m)
	if err != nil {
		return err
	}
	if _, err := c.Dyn.Resource(gvrNamespaces).Get(ctx, SystemNamespace, metav1.GetOptions{}); err == nil {
		objs = objs[1:] // exists: leave it as the administrator made it
	}
	for _, o := range objs {
		mp, err := c.resourceFor(ctx, o.GetAPIVersion(), o.GetKind())
		if err != nil {
			return err
		}
		ri := c.Dyn.Resource(mp.gvr)
		var ap interface {
			Apply(ctx context.Context, name string, obj *unstructured.Unstructured, options metav1.ApplyOptions, subresources ...string) (*unstructured.Unstructured, error)
		} = ri
		if mp.namespaced {
			ap = ri.Namespace(SystemNamespace)
		}
		if _, err := ap.Apply(ctx, o.GetName(), o, metav1.ApplyOptions{FieldManager: FieldManager, Force: true}); err != nil {
			return fmt.Errorf("%s %s: %w", o.GetKind(), o.GetName(), err)
		}
	}
	return nil
}

// RemoveEdgeAgent deletes the objects of the Edge agent (the namespace stays).
func (c *Client) RemoveEdgeAgent(ctx context.Context) error {
	for _, gvr := range []schema.GroupVersionResource{gvrDeployments, gvrNetworkPolicies, gvrSecrets, gvrServiceAccounts} {
		err := c.Dyn.Resource(gvr).Namespace(SystemNamespace).Delete(ctx, EdgeAgentName, metav1.DeleteOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

func unstructuredSlice(obj map[string]any, fields ...string) ([]any, bool, error) {
	var cur any = obj
	for _, f := range fields {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false, nil
		}
		cur, ok = m[f]
		if !ok {
			return nil, false, nil
		}
	}
	s, ok := cur.([]any)
	return s, ok, nil
}
