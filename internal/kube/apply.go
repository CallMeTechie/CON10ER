package kube

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/yaml"
)

// MaxManifestSize bounds an uploaded manifest.
const MaxManifestSize = 1 << 20

// MaxManifestObjects bounds the objects of one manifest.
const MaxManifestObjects = 100

// Object actions of a preview.
const (
	ActionNew       = "new"
	ActionChanged   = "changed"
	ActionUnchanged = "unchanged"
)

// ObjectChange is one object of a manifest after a server-side dry run (or
// after applying it).
type ObjectChange struct {
	APIVersion string
	Kind       string
	Namespace  string
	Name       string
	Action     string
	// Before and After are the live object and the result, as YAML without
	// status and server-managed metadata; Before is empty for new objects.
	Before string
	After  string
	// Rollout is set after apply with wait for Deployments, StatefulSets and
	// DaemonSets: "ok", "timeout" or a message.
	Rollout string
}

// ParseManifest splits a multi-document YAML or JSON manifest into objects.
// List kinds (v1 List) are expanded.
func ParseManifest(manifest string) ([]*unstructured.Unstructured, error) {
	if len(manifest) > MaxManifestSize {
		return nil, invalid("Das Manifest ist größer als 1 MiB")
	}
	dec := utilyaml.NewYAMLOrJSONDecoder(strings.NewReader(manifest), 4096)
	var out []*unstructured.Unstructured
	for i := 1; ; i++ {
		var raw map[string]any
		if err := dec.Decode(&raw); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, invalid("Dokument %d ist kein gültiges YAML: %s", i, firstLine(err.Error()))
		}
		if len(raw) == 0 {
			continue
		}
		u := &unstructured.Unstructured{Object: raw}
		if u.IsList() {
			list, err := u.ToList()
			if err != nil {
				return nil, invalid("Dokument %d: %s", i, firstLine(err.Error()))
			}
			for j := range list.Items {
				out = append(out, &list.Items[j])
			}
			continue
		}
		out = append(out, u)
	}
	if len(out) == 0 {
		return nil, invalid("Das Manifest enthält keine Objekte")
	}
	if len(out) > MaxManifestObjects {
		return nil, invalid("Höchstens %d Objekte pro Manifest", MaxManifestObjects)
	}
	for i, u := range out {
		switch {
		case u.GetAPIVersion() == "" || u.GetKind() == "":
			return nil, invalid("Objekt %d hat kein apiVersion oder kind", i+1)
		case u.GetName() == "" && u.GetGenerateName() != "":
			return nil, invalid("%s: generateName geht mit server-seitigem Apply nicht, setze metadata.name", u.GetKind())
		case u.GetName() == "":
			return nil, invalid("Objekt %d (%s) hat keinen Namen", i+1, u.GetKind())
		}
	}
	return out, nil
}

// target resolves the resource and namespace of a manifest object.
func (c *Client) target(u *unstructured.Unstructured, defaultNS string) (dynamic.ResourceInterface, string, error) {
	gvk := schema.FromAPIVersionAndKind(u.GetAPIVersion(), u.GetKind())
	m, err := c.Mapper().RESTMapping(gvk.GroupKind(), gvk.Version)
	if meta.IsNoMatchError(err) {
		c.resetMapper()
		m, err = c.Mapper().RESTMapping(gvk.GroupKind(), gvk.Version)
	}
	if err != nil {
		if meta.IsNoMatchError(err) {
			return nil, "", invalid("Den Typ %s (%s) kennt der Cluster nicht", gvk.Kind, u.GetAPIVersion())
		}
		return nil, "", err
	}
	if m.Scope.Name() != meta.RESTScopeNameNamespace {
		if !c.Creds.AllNamespaces() {
			return nil, "", invalid("%s %s gilt clusterweit; diese Umgebung darf nur in ihren Namespaces ändern", gvk.Kind, u.GetName())
		}
		u.SetNamespace("")
		return c.Dyn.Resource(m.Resource), "", nil
	}
	ns := u.GetNamespace()
	if ns == "" {
		ns = defaultNS
	}
	if ns == "" {
		return nil, "", invalid("%s %s hat keinen Namespace; wähle einen Namespace oder trage metadata.namespace ein", gvk.Kind, u.GetName())
	}
	if !c.Creds.InScope(ns) {
		return nil, "", ErrOutOfScope{ns}
	}
	u.SetNamespace(ns)
	return c.Dyn.Resource(m.Resource).Namespace(ns), ns, nil
}

// cleanYAML renders an object for the diff: without status and the
// metadata the server maintains.
func cleanYAML(u *unstructured.Unstructured) string {
	if u == nil {
		return ""
	}
	o := u.DeepCopy()
	unstructured.RemoveNestedField(o.Object, "status")
	for _, f := range []string{"managedFields", "resourceVersion", "uid", "creationTimestamp", "generation", "selfLink"} {
		unstructured.RemoveNestedField(o.Object, "metadata", f)
	}
	ann := o.GetAnnotations()
	delete(ann, "kubectl.kubernetes.io/last-applied-configuration")
	delete(ann, "deployment.kubernetes.io/revision")
	if len(ann) == 0 {
		unstructured.RemoveNestedField(o.Object, "metadata", "annotations")
	} else {
		o.SetAnnotations(ann)
	}
	b, err := yaml.Marshal(o.Object)
	if err != nil {
		return ""
	}
	return string(b)
}

// Apply runs server-side apply with the field manager "con10er" for every
// object of the manifest. With dryRun the cluster checks schema, admission
// and rights but stores nothing. Conflicting field owners are overridden
// (like kubectl apply --server-side --force-conflicts).
func (c *Client) Apply(ctx context.Context, manifest, defaultNS string, dryRun bool) ([]ObjectChange, error) {
	objs, err := ParseManifest(manifest)
	if err != nil {
		return nil, err
	}
	type prepared struct {
		ri   dynamic.ResourceInterface
		obj  *unstructured.Unstructured
		live *unstructured.Unstructured
	}
	var preps []prepared
	for _, u := range objs {
		ri, _, err := c.target(u, defaultNS)
		if err != nil {
			return nil, err
		}
		live, err := ri.Get(ctx, u.GetName(), metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			live, err = nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", u.GetKind(), u.GetName(), err)
		}
		preps = append(preps, prepared{ri: ri, obj: u, live: live})
	}
	out := make([]ObjectChange, 0, len(preps))
	for _, p := range preps {
		opts := metav1.ApplyOptions{FieldManager: FieldManager, Force: true}
		if dryRun {
			opts.DryRun = []string{metav1.DryRunAll}
		}
		res, err := p.ri.Apply(ctx, p.obj.GetName(), p.obj, opts)
		if err != nil {
			return out, fmt.Errorf("%s %s: %w", p.obj.GetKind(), p.obj.GetName(), err)
		}
		ch := ObjectChange{APIVersion: p.obj.GetAPIVersion(), Kind: p.obj.GetKind(), Namespace: p.obj.GetNamespace(), Name: p.obj.GetName(),
			Before: cleanYAML(p.live), After: cleanYAML(res)}
		switch {
		case p.live == nil:
			ch.Action = ActionNew
		case ch.Before == ch.After:
			ch.Action = ActionUnchanged
		default:
			ch.Action = ActionChanged
		}
		out = append(out, ch)
	}
	return out, nil
}

// WaitRollouts waits until the Deployments, StatefulSets and DaemonSets of
// changes have rolled out, or until the timeout.
func (c *Client) WaitRollouts(ctx context.Context, changes []ObjectChange, timeout time.Duration) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for i := range changes {
		ch := &changes[i]
		if ch.Action == ActionUnchanged || (ch.Kind != KindDeployment && ch.Kind != KindStatefulSet && ch.Kind != KindDaemonSet) {
			continue
		}
		for {
			done, msg, err := c.rolledOut(ctx, ch.Namespace, ch.Kind, ch.Name)
			if err != nil {
				ch.Rollout = Message(err, c.cfg.Host)
				break
			}
			if done {
				ch.Rollout = "ok"
				break
			}
			select {
			case <-ctx.Done():
				ch.Rollout = "timeout: " + msg
			case <-time.After(2 * time.Second):
				continue
			}
			break
		}
	}
}

// rolledOut reports whether a workload finished its rollout, like kubectl
// rollout status.
func (c *Client) rolledOut(ctx context.Context, ns, kind, name string) (bool, string, error) {
	gctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	switch kind {
	case KindDeployment:
		d, err := c.Apps.Deployments(ns).Get(gctx, name, metav1.GetOptions{})
		if err != nil {
			return false, "", err
		}
		want := int32(1)
		if d.Spec.Replicas != nil {
			want = *d.Spec.Replicas
		}
		s := d.Status
		msg := fmt.Sprintf("%d/%d aktualisiert, %d verfügbar", s.UpdatedReplicas, want, s.AvailableReplicas)
		return s.ObservedGeneration >= d.Generation && s.UpdatedReplicas == want && s.Replicas == want && s.AvailableReplicas == want, msg, nil
	case KindStatefulSet:
		st, err := c.Apps.StatefulSets(ns).Get(gctx, name, metav1.GetOptions{})
		if err != nil {
			return false, "", err
		}
		want := int32(1)
		if st.Spec.Replicas != nil {
			want = *st.Spec.Replicas
		}
		s := st.Status
		msg := fmt.Sprintf("%d/%d bereit", s.ReadyReplicas, want)
		return s.ObservedGeneration >= st.Generation && s.ReadyReplicas == want && s.UpdatedReplicas == want &&
			(s.UpdateRevision == "" || s.CurrentRevision == s.UpdateRevision), msg, nil
	case KindDaemonSet:
		ds, err := c.Apps.DaemonSets(ns).Get(gctx, name, metav1.GetOptions{})
		if err != nil {
			return false, "", err
		}
		s := ds.Status
		msg := fmt.Sprintf("%d/%d aktualisiert, %d verfügbar", s.UpdatedNumberScheduled, s.DesiredNumberScheduled, s.NumberAvailable)
		return s.ObservedGeneration >= ds.Generation && s.UpdatedNumberScheduled == s.DesiredNumberScheduled &&
			s.NumberAvailable == s.DesiredNumberScheduled, msg, nil
	}
	return true, "", nil
}

// SummaryLine describes changes for audit entries and plans, e.g.
// "Deployment shop/web geändert, ConfigMap shop/env neu".
func SummaryLine(changes []ObjectChange) string {
	var b bytes.Buffer
	for i, ch := range changes {
		if i > 0 {
			b.WriteString(", ")
		}
		name := ch.Name
		if ch.Namespace != "" {
			name = ch.Namespace + "/" + ch.Name
		}
		fmt.Fprintf(&b, "%s %s %s", ch.Kind, name, map[string]string{ActionNew: "neu", ActionChanged: "geändert", ActionUnchanged: "unverändert"}[ch.Action])
	}
	return b.String()
}
