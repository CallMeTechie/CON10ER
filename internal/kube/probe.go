package kube

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"

	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/callmetechie/con10er/internal/runtimes"
)

// Message turns an error of the Kubernetes API into a readable German hint.
func Message(err error, server string) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, ErrInvalid) {
		return InvalidMessage(err)
	}
	host := server
	if u, perr := url.Parse(server); perr == nil && u.Host != "" {
		host = u.Host
	}
	msg := err.Error()
	low := strings.ToLower(msg)
	var se *apierrors.StatusError
	switch {
	case apierrors.IsUnauthorized(err):
		return "Der API-Server lehnt die Anmeldung ab. Ist das Token abgelaufen oder gehört es zu einem anderen Cluster?"
	case apierrors.IsForbidden(err):
		if errors.As(err, &se) && se.ErrStatus.Message != "" {
			return "Keine Berechtigung: " + se.ErrStatus.Message
		}
		return "Keine Berechtigung für diese Aktion."
	case apierrors.IsNotFound(err):
		if errors.As(err, &se) && se.ErrStatus.Message != "" {
			return "Nicht gefunden: " + se.ErrStatus.Message
		}
		return "Nicht gefunden."
	case apierrors.IsConflict(err) || apierrors.IsInvalid(err) || apierrors.IsBadRequest(err):
		if errors.As(err, &se) && se.ErrStatus.Message != "" {
			return se.ErrStatus.Message
		}
	case strings.Contains(low, "certificate signed by unknown authority") || strings.Contains(low, "unknown authority"):
		return "Das Zertifikat des API-Servers ist nicht von der angegebenen CA signiert. Trage das CA-Zertifikat des Clusters ein (certificate-authority-data aus der Kubeconfig)."
	case strings.Contains(low, "certificate is valid for") || strings.Contains(low, "doesn't contain any ip sans") || strings.Contains(low, "not valid for any names"):
		return "Das Zertifikat des API-Servers passt nicht zu " + host + ". Nutze den Namen oder die IP-Adresse aus dem Zertifikat (bei k3s z. B. --tls-san)."
	case strings.Contains(low, "certificate has expired"):
		return "Das Zertifikat des API-Servers ist abgelaufen."
	case strings.Contains(low, "server gave http response to https client") || strings.Contains(low, "first record does not look like a tls handshake"):
		return "Auf " + host + " antwortet kein TLS-Dienst. Ist das der Port des API-Servers (meist 6443)?"
	case errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(low, "connection refused"):
		return "Verbindung zu " + host + " abgelehnt. Läuft der API-Server und ist der Port erreichbar?"
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(low, "timeout") || strings.Contains(low, "i/o timeout"):
		return "Keine Antwort von " + host + " (Zeitüberschreitung). Firewall oder Adresse prüfen."
	case strings.Contains(low, "no such host"):
		return "Der Host " + host + " ist nicht auflösbar."
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return "Netzwerkfehler bei " + host + ": " + firstLine(msg)
	}
	return firstLine(msg)
}

// Check is one permission CON10ER needs in a namespace.
type Check struct {
	Key         string // read, change, logs, exec
	Label       string
	Verb        string
	Group       string
	Resource    string
	Subresource string
}

// Checks are the permissions the connection test asks for.
var Checks = []Check{
	{Key: "read", Label: "lesen", Verb: "list", Resource: "pods"},
	{Key: "change", Label: "Deployments ändern", Verb: "patch", Group: "apps", Resource: "deployments"},
	{Key: "logs", Label: "Logs", Verb: "get", Resource: "pods", Subresource: "log"},
	{Key: "exec", Label: "exec", Verb: "create", Resource: "pods", Subresource: "exec"},
}

// NamespaceRights are the results of Checks in one namespace ("" = cluster-wide).
type NamespaceRights struct {
	Namespace string
	Exists    bool
	Allowed   map[string]bool
}

// ProbeResult is the outcome of a connection test.
type ProbeResult struct {
	runtimes.Probe
	Server      string
	Nodes       int // -1 when nodes may not be listed
	Namespaces  []NamespaceRights
	TokenExpiry time.Time
	Warnings    []string
}

// Probe implements runtimes.Prober for a cluster.
func (c *Client) Probe(ctx context.Context) (runtimes.Probe, error) {
	r, err := c.ProbeDetails(ctx)
	return r.Probe, err
}

// ProbeDetails asks the API server for its version, counts the nodes and
// checks the rights of the credentials in every namespace of the scope.
func (c *Client) ProbeDetails(ctx context.Context) (ProbeResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res := ProbeResult{Server: c.cfg.Host, Nodes: -1, TokenExpiry: TokenExpiry(c.Creds.BearerToken())}
	v, err := c.ServerVersion(ctx)
	if err != nil {
		return res, err
	}
	res.Probe = runtimes.Probe{Runtime: runtimes.Kubernetes, Version: v.GitVersion, APIVersion: v.Major + "." + v.Minor,
		Architecture: v.Platform}
	if nodes, err := listAs[corev1.Node](ctx, c, gvrNodes, "", ""); err == nil {
		res.Nodes = len(nodes)
		if len(nodes) > 0 {
			res.OS = nodes[0].Status.NodeInfo.OSImage
		}
	} else if !apierrors.IsForbidden(err) {
		return res, err
	}
	// Who am I? Fails with 401 when the token is wrong, even on clusters
	// that allow anonymous version requests.
	if _, err := c.Dyn.Resource(gvrNamespaces).Get(ctx, "default", metav1.GetOptions{}); err != nil && apierrors.IsUnauthorized(err) {
		return res, err
	}
	scope := c.Creds.Namespaces
	if len(scope) == 0 {
		scope = []string{""}
	}
	for _, ns := range scope {
		nr := NamespaceRights{Namespace: ns, Exists: true, Allowed: map[string]bool{}}
		if ns != "" {
			if _, err := c.Dyn.Resource(gvrNamespaces).Get(ctx, ns, metav1.GetOptions{}); apierrors.IsNotFound(err) {
				nr.Exists = false
			}
		}
		for _, chk := range Checks {
			ok, err := c.can(ctx, ns, chk)
			if err != nil {
				return res, err
			}
			nr.Allowed[chk.Key] = ok
		}
		res.Namespaces = append(res.Namespaces, nr)
	}
	res.Warnings = probeWarnings(res)
	return res, nil
}

func (c *Client) can(ctx context.Context, ns string, chk Check) (bool, error) {
	obj, err := toObject(&authorizationv1.SelfSubjectAccessReview{
		TypeMeta: metav1.TypeMeta{APIVersion: "authorization.k8s.io/v1", Kind: "SelfSubjectAccessReview"},
		Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authorizationv1.ResourceAttributes{
			Namespace: ns, Verb: chk.Verb, Group: chk.Group, Resource: chk.Resource, Subresource: chk.Subresource,
		}},
	})
	if err != nil {
		return false, err
	}
	r, err := c.Dyn.Resource(gvrSSAR).Create(ctx, obj, metav1.CreateOptions{})
	if err != nil {
		return false, err
	}
	allowed, _, _ := unstructured.NestedBool(r.Object, "status", "allowed")
	return allowed, nil
}

func probeWarnings(r ProbeResult) []string {
	var out []string
	for _, nr := range r.Namespaces {
		where := "im Namespace " + nr.Namespace
		if nr.Namespace == "" {
			where = "clusterweit"
		}
		if !nr.Exists {
			out = append(out, fmt.Sprintf("Den Namespace %s gibt es im Cluster nicht.", nr.Namespace))
			continue
		}
		var missing []string
		for _, chk := range Checks {
			if !nr.Allowed[chk.Key] {
				missing = append(missing, chk.Label)
			}
		}
		if len(missing) > 0 {
			out = append(out, fmt.Sprintf("Fehlende Rechte %s: %s.", where, strings.Join(missing, ", ")))
		}
	}
	if r.Nodes < 0 {
		out = append(out, "Nodes dürfen nicht gelesen werden (ClusterRole fehlt); die Seite Nodes bleibt leer.")
	}
	if !r.TokenExpiry.IsZero() && time.Until(r.TokenExpiry) < 14*24*time.Hour {
		out = append(out, fmt.Sprintf("Das Token läuft am %s ab.", r.TokenExpiry.Local().Format("02.01.2006")))
	}
	return out
}

// GrantedLabels lists the checks that passed in every namespace.
func (r ProbeResult) GrantedLabels() []string {
	var out []string
	for _, chk := range Checks {
		ok := len(r.Namespaces) > 0
		for _, nr := range r.Namespaces {
			if !nr.Exists || !nr.Allowed[chk.Key] {
				ok = false
			}
		}
		if ok {
			out = append(out, chk.Label)
		}
	}
	return out
}

// ListNamespaces returns the names of all namespaces (needs list on
// namespaces, i.e. a ClusterRole).
func (c *Client) ListNamespaces(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	list, err := c.Dyn.Resource(gvrNamespaces).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(list.Items))
	for _, n := range list.Items {
		out = append(out, n.GetName())
	}
	slices.Sort(out)
	return out, nil
}
