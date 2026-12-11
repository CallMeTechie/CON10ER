package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/version"
)

// CON10ER talks to the API server with the dynamic client and converts the
// few kinds it shows into the typed structs of k8s.io/api. The typed
// clientsets and the discovery client would register every API group of
// Kubernetes in the binary; this keeps it to core, apps and networking.

// Resources CON10ER reads and changes.
var (
	gvrPods        = schema.GroupVersionResource{Version: "v1", Resource: "pods"}
	gvrNodes       = schema.GroupVersionResource{Version: "v1", Resource: "nodes"}
	gvrNamespaces  = schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}
	gvrServices    = schema.GroupVersionResource{Version: "v1", Resource: "services"}
	gvrConfigMaps  = schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}
	gvrSecrets     = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}
	gvrDeployments = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
	gvrStatefulSet = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "statefulsets"}
	gvrDaemonSets  = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "daemonsets"}
	gvrIngresses   = schema.GroupVersionResource{Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"}
	gvrSSAR        = schema.GroupVersionResource{Group: "authorization.k8s.io", Version: "v1", Resource: "selfsubjectaccessreviews"}
)

// workloadGVR maps a workload kind to its resource.
func workloadGVR(kind string) (schema.GroupVersionResource, error) {
	switch kind {
	case KindDeployment:
		return gvrDeployments, nil
	case KindStatefulSet:
		return gvrStatefulSet, nil
	case KindDaemonSet:
		return gvrDaemonSets, nil
	}
	return schema.GroupVersionResource{}, invalid("unbekannte Art %q", kind)
}

// listAs lists a resource in a namespace ("" = all) and converts the items.
func listAs[T any](ctx context.Context, c *Client, gvr schema.GroupVersionResource, ns, selector string) ([]T, error) {
	var (
		l   *unstructured.UnstructuredList
		err error
	)
	opts := metav1.ListOptions{LabelSelector: selector}
	if ns == "" {
		l, err = c.Dyn.Resource(gvr).List(ctx, opts)
	} else {
		l, err = c.Dyn.Resource(gvr).Namespace(ns).List(ctx, opts)
	}
	if err != nil {
		return nil, err
	}
	out := make([]T, len(l.Items))
	for i := range l.Items {
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(l.Items[i].Object, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// getAs reads one object ("" namespace for cluster-scoped ones).
func getAs[T any](ctx context.Context, c *Client, gvr schema.GroupVersionResource, ns, name string) (*T, error) {
	var (
		u   *unstructured.Unstructured
		err error
	)
	if ns == "" {
		u, err = c.Dyn.Resource(gvr).Get(ctx, name, metav1.GetOptions{})
	} else {
		u, err = c.Dyn.Resource(gvr).Namespace(ns).Get(ctx, name, metav1.GetOptions{})
	}
	if err != nil {
		return nil, err
	}
	var out T
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(u.Object, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// patch sends a patch to a namespaced object or one of its subresources.
func (c *Client) patch(ctx context.Context, gvr schema.GroupVersionResource, ns, name string, pt types.PatchType, data []byte, sub ...string) error {
	_, err := c.Dyn.Resource(gvr).Namespace(ns).Patch(ctx, name, pt, data, metav1.PatchOptions{FieldManager: FieldManager}, sub...)
	return err
}

// apiURL builds a URL below the API server (e.g. /api/v1/...).
func (c *Client) apiURL(p string, q url.Values) (*url.URL, error) {
	u, err := url.Parse(c.cfg.Host)
	if err != nil {
		return nil, err
	}
	u.Path = path.Join(u.Path, p)
	u.RawQuery = q.Encode()
	return u, nil
}

// get performs a GET below the API server and returns the open response.
// Non-2xx answers become API errors (401 → Unauthorized and so on).
func (c *Client) get(ctx context.Context, p string, q url.Values) (*http.Response, error) {
	u, err := c.apiURL(p, q)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json, */*")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		var st metav1.Status
		if json.Unmarshal(body, &st) == nil && st.Kind == "Status" {
			if st.Code == 0 {
				st.Code = int32(resp.StatusCode) //nolint:gosec // HTTP status
			}
			return nil, &apierrors.StatusError{ErrStatus: st}
		}
		return nil, apierrors.NewGenericServerResponse(resp.StatusCode, http.MethodGet, schema.GroupResource{}, "", strings.TrimSpace(string(body)), 0, false)
	}
	return resp, nil
}

// getJSON reads a JSON document below the API server.
func (c *Client) getJSON(ctx context.Context, p string, out any) error {
	resp, err := c.get(ctx, p, nil)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

// ServerVersion asks the API server for its version.
func (c *Client) ServerVersion(ctx context.Context) (version.Info, error) {
	var v version.Info
	err := c.getJSON(ctx, "/version", &v)
	return v, err
}

// mapping is the resource of a kind and whether it lives in namespaces.
type mapping struct {
	gvr        schema.GroupVersionResource
	namespaced bool
}

// resourceFor finds the resource of apiVersion/kind from the API server's
// discovery document of that group version (cached per client).
func (c *Client) resourceFor(ctx context.Context, apiVersion, kind string) (mapping, error) {
	gv, err := schema.ParseGroupVersion(apiVersion)
	if err != nil {
		return mapping{}, invalid("apiVersion %q ist ungültig", apiVersion)
	}
	for attempt := 0; attempt < 2; attempt++ {
		c.discoMu.Lock()
		list, ok := c.disco[apiVersion]
		c.discoMu.Unlock()
		if !ok || attempt == 1 {
			p := "/apis/" + apiVersion
			if gv.Group == "" {
				p = "/api/" + gv.Version
			}
			var l metav1.APIResourceList
			if err := c.getJSON(ctx, p, &l); err != nil {
				if apierrors.IsNotFound(err) {
					return mapping{}, invalid("Den Typ %s (%s) kennt der Cluster nicht", kind, apiVersion)
				}
				return mapping{}, err
			}
			list = &l
			c.discoMu.Lock()
			c.disco[apiVersion] = list
			c.discoMu.Unlock()
		}
		for _, r := range list.APIResources {
			if r.Kind == kind && !strings.Contains(r.Name, "/") {
				return mapping{gvr: gv.WithResource(r.Name), namespaced: r.Namespaced}, nil
			}
		}
	}
	return mapping{}, invalid("Den Typ %s (%s) kennt der Cluster nicht", kind, apiVersion)
}

// toObject converts a typed object for the dynamic client.
func toObject(v any) (*unstructured.Unstructured, error) {
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(v)
	if err != nil {
		return nil, fmt.Errorf("convert: %w", err)
	}
	return &unstructured.Unstructured{Object: m}, nil
}
