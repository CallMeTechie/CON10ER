// Package kube connects CON10ER to Kubernetes clusters (M22).
//
// A Kubernetes environment is reached directly over the API server, with a
// service account token or an uploaded kubeconfig; nothing runs inside the
// cluster. The credentials are sealed by package server and opened here into
// a rest.Config. Only the typed clients CON10ER needs (core, apps,
// networking, authorization) plus the dynamic client for "Manifest anwenden"
// are created, so the dependency stays small.
package kube

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/dynamic"
	appsv1 "k8s.io/client-go/kubernetes/typed/apps/v1"
	authzv1 "k8s.io/client-go/kubernetes/typed/authorization/v1"
	corev1 "k8s.io/client-go/kubernetes/typed/core/v1"
	netv1 "k8s.io/client-go/kubernetes/typed/networking/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"k8s.io/klog/v2"
)

func init() {
	// client-go reports stream hiccups (e.g. a closed terminal) through klog
	// on stderr; CON10ER logs what matters itself.
	klog.SetLogger(logr.Discard())
}

// FieldManager is the field manager of server-side apply.
const FieldManager = "con10er"

// Credentials is what CON10ER stores (sealed) for a cluster: either an API
// server URL with CA and service account token, or a kubeconfig and the
// chosen context. Namespaces limits what CON10ER shows and changes; empty
// means all namespaces.
type Credentials struct {
	Server     string   `json:"server,omitempty"`
	CA         string   `json:"ca,omitempty"`
	Token      string   `json:"token,omitempty"`
	Kubeconfig string   `json:"kubeconfig,omitempty"`
	Context    string   `json:"context,omitempty"`
	Namespaces []string `json:"namespaces,omitempty"`
}

// Connection is "kubeconfig" or "token" (runtimes.Connection).
func (c Credentials) Connection() string {
	if c.Kubeconfig != "" {
		return "kubeconfig"
	}
	return "token"
}

// AllNamespaces reports whether the scope is the whole cluster.
func (c Credentials) AllNamespaces() bool { return len(c.Namespaces) == 0 }

// InScope reports whether namespace ns may be shown and changed.
func (c Credentials) InScope(ns string) bool {
	return c.AllNamespaces() || slices.Contains(c.Namespaces, ns)
}

// ErrInvalid marks problems with the entered credentials (shown as they are).
var ErrInvalid = errors.New("invalid credentials")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// InvalidMessage returns the message of an ErrInvalid error without prefix.
func InvalidMessage(err error) string {
	return strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": ")
}

// MaxCredentialSize bounds kubeconfig, CA and token together.
const MaxCredentialSize = 256 << 10

// Normalize trims the fields and checks them. Namespaces are de-duplicated
// and sorted.
func (c Credentials) Normalize() (Credentials, error) {
	c.Server, c.CA, c.Token = strings.TrimSpace(c.Server), strings.TrimSpace(c.CA), strings.TrimSpace(c.Token)
	c.Kubeconfig, c.Context = strings.TrimSpace(c.Kubeconfig), strings.TrimSpace(c.Context)
	if len(c.Server)+len(c.CA)+len(c.Token)+len(c.Kubeconfig) > MaxCredentialSize {
		return c, invalid("Die Zugangsdaten sind zu groß")
	}
	var ns []string
	for _, n := range c.Namespaces {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if !ValidName(n) {
			return c, invalid("%q ist kein gültiger Namespace", n)
		}
		ns = append(ns, n)
	}
	slices.Sort(ns)
	c.Namespaces = slices.Compact(ns)
	if len(c.Namespaces) > 100 {
		return c, invalid("Höchstens 100 Namespaces")
	}
	if c.Kubeconfig != "" {
		c.Server, c.CA, c.Token = "", "", ""
		_, err := c.RESTConfig()
		return c, err
	}
	c.Context = ""
	if c.Server == "" {
		return c, invalid("Die API-Server-URL fehlt")
	}
	if c.Token == "" {
		return c, invalid("Das Dienstkonto-Token fehlt")
	}
	u, err := url.Parse(c.Server)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return c, invalid("Die API-Server-URL muss mit https:// beginnen, z. B. https://k8s.example.de:6443")
	}
	c.Server = strings.TrimRight(c.Server, "/")
	if c.CA != "" && !strings.Contains(c.CA, "-----BEGIN CERTIFICATE-----") {
		return c, invalid("Das CA-Zertifikat muss im PEM-Format sein (-----BEGIN CERTIFICATE-----)")
	}
	return c, nil
}

// ValidName reports whether s is a DNS-1123 label (namespaces, most names).
func ValidName(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case (r == '-' || r == '.') && i > 0 && i < len(s)-1:
		default:
			return false
		}
	}
	return true
}

// Context is one context of a kubeconfig.
type Context struct {
	Name      string
	Cluster   string
	Server    string
	Namespace string
	User      string
	Current   bool
}

// Contexts lists the contexts of a kubeconfig.
func Contexts(kubeconfig string) ([]Context, error) {
	cfg, err := loadKubeconfig(kubeconfig)
	if err != nil {
		return nil, err
	}
	out := make([]Context, 0, len(cfg.Contexts))
	for name, c := range cfg.Contexts {
		ctx := Context{Name: name, Cluster: c.Cluster, Namespace: c.Namespace, User: c.AuthInfo, Current: name == cfg.CurrentContext}
		if cl := cfg.Clusters[c.Cluster]; cl != nil {
			ctx.Server = cl.Server
		}
		out = append(out, ctx)
	}
	slices.SortFunc(out, func(a, b Context) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

func loadKubeconfig(s string) (*clientcmdapi.Config, error) {
	cfg, err := clientcmd.Load([]byte(s))
	if err != nil {
		return nil, invalid("Die Kubeconfig ist kein gültiges YAML: %s", firstLine(err.Error()))
	}
	if len(cfg.Contexts) == 0 {
		return nil, invalid("Die Kubeconfig enthält keinen Kontext")
	}
	return cfg, nil
}

// checkKubeconfig refuses everything that would make the server read files
// or run programs: only inline certificates, keys and tokens are allowed.
func checkKubeconfig(cfg *clientcmdapi.Config, name string) error {
	c := cfg.Contexts[name]
	if c == nil {
		return invalid("Den Kontext %q gibt es in der Kubeconfig nicht", name)
	}
	cl, user := cfg.Clusters[c.Cluster], cfg.AuthInfos[c.AuthInfo]
	if cl == nil {
		return invalid("Der Cluster %q des Kontexts fehlt in der Kubeconfig", c.Cluster)
	}
	if user == nil {
		return invalid("Der Benutzer %q des Kontexts fehlt in der Kubeconfig", c.AuthInfo)
	}
	switch {
	case cl.CertificateAuthority != "":
		return invalid("Die Kubeconfig verweist auf eine CA-Datei (certificate-authority). Nutze certificate-authority-data, z. B. mit kubectl config view --raw --minify --flatten")
	case user.ClientCertificate != "" || user.ClientKey != "":
		return invalid("Die Kubeconfig verweist auf Zertifikatsdateien. Nutze client-certificate-data und client-key-data (kubectl config view --raw --minify --flatten)")
	case user.TokenFile != "":
		return invalid("Die Kubeconfig verweist auf eine Token-Datei (tokenFile). Füge das Token direkt ein")
	case user.Exec != nil:
		return invalid("Die Kubeconfig nutzt ein exec-Plugin (%s). CON10ER führt keine Programme aus; nutze ein Dienstkonto-Token", user.Exec.Command)
	case user.AuthProvider != nil:
		return invalid("Die Kubeconfig nutzt einen auth-provider (%s). Nutze ein Dienstkonto-Token", user.AuthProvider.Name)
	case cl.Server == "":
		return invalid("Der Cluster %q hat keine Server-URL", c.Cluster)
	}
	return nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// RESTConfig builds the client configuration.
func (c Credentials) RESTConfig() (*rest.Config, error) {
	var cfg *rest.Config
	if c.Kubeconfig != "" {
		kc, err := loadKubeconfig(c.Kubeconfig)
		if err != nil {
			return nil, err
		}
		name := c.Context
		if name == "" {
			name = kc.CurrentContext
		}
		if name == "" {
			return nil, invalid("Wähle einen Kontext der Kubeconfig")
		}
		if err := checkKubeconfig(kc, name); err != nil {
			return nil, err
		}
		cfg, err = clientcmd.NewNonInteractiveClientConfig(*kc, name, &clientcmd.ConfigOverrides{}, nil).ClientConfig()
		if err != nil {
			return nil, invalid("Die Kubeconfig lässt sich nicht verwenden: %s", firstLine(err.Error()))
		}
	} else {
		cfg = &rest.Config{Host: c.Server, BearerToken: c.Token}
		if c.CA != "" {
			cfg.CAData = []byte(c.CA)
		}
	}
	cfg.UserAgent = "con10er"
	cfg.QPS, cfg.Burst = 20, 40
	cfg.Timeout = 0 // streams (logs, exec, watch) must not time out; requests use contexts
	return cfg, nil
}

// Endpoint is the API server URL of the credentials.
func (c Credentials) Endpoint() string {
	if c.Kubeconfig == "" {
		return c.Server
	}
	cfg, err := c.RESTConfig()
	if err != nil {
		return ""
	}
	return cfg.Host
}

// TokenExpiry reads the expiry ("exp") of a JWT service account token
// without checking it. Zero when there is none (legacy secret tokens) or
// the token is not a JWT.
func TokenExpiry(token string) time.Time {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 {
		return time.Time{}
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(raw, &claims) != nil || claims.Exp == 0 {
		return time.Time{}
	}
	return time.Unix(claims.Exp, 0).UTC()
}

// Token is the bearer token in use (also from a kubeconfig).
func (c Credentials) BearerToken() string {
	if c.Kubeconfig == "" {
		return c.Token
	}
	cfg, err := c.RESTConfig()
	if err != nil {
		return ""
	}
	return cfg.BearerToken
}

// Client talks to one cluster.
type Client struct {
	Creds Credentials
	cfg   *rest.Config
	Core  corev1.CoreV1Interface
	Apps  appsv1.AppsV1Interface
	Net   netv1.NetworkingV1Interface
	Authz authzv1.AuthorizationV1Interface
	Disc  discovery.DiscoveryInterface
	Dyn   dynamic.Interface

	mapperOnce sync.Once
	mapper     *restmapper.DeferredDiscoveryRESTMapper
}

// New creates the clients of a cluster. It does not contact the cluster.
func New(c Credentials) (*Client, error) {
	cfg, err := c.RESTConfig()
	if err != nil {
		return nil, err
	}
	cl := &Client{Creds: c, cfg: cfg}
	if cl.Core, err = corev1.NewForConfig(cfg); err != nil {
		return nil, err
	}
	if cl.Apps, err = appsv1.NewForConfig(cfg); err != nil {
		return nil, err
	}
	if cl.Net, err = netv1.NewForConfig(cfg); err != nil {
		return nil, err
	}
	if cl.Authz, err = authzv1.NewForConfig(cfg); err != nil {
		return nil, err
	}
	if cl.Disc, err = discovery.NewDiscoveryClientForConfig(cfg); err != nil {
		return nil, err
	}
	if cl.Dyn, err = dynamic.NewForConfig(cfg); err != nil {
		return nil, err
	}
	return cl, nil
}

// Config returns a copy of the REST configuration (exec and logs need it).
func (c *Client) Config() *rest.Config { return rest.CopyConfig(c.cfg) }

// Mapper maps kinds of manifests to resources; it caches discovery.
func (c *Client) Mapper() meta.RESTMapper {
	c.mapperOnce.Do(func() {
		c.mapper = restmapper.NewDeferredDiscoveryRESTMapper(memory.NewMemCacheClient(c.Disc))
	})
	return c.mapper
}

// resetMapper forgets cached discovery (a manifest may bring new CRDs).
func (c *Client) resetMapper() {
	if c.mapper != nil {
		c.mapper.Reset()
	}
}

// Registry holds the clients of the Kubernetes environments by id.
type Registry struct {
	mu      sync.Mutex
	clients map[string]*Client
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{clients: map[string]*Client{}} }

// Get returns the client of an environment.
func (r *Registry) Get(id string) (*Client, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.clients[id]
	return c, ok
}

// Set stores the client of an environment.
func (r *Registry) Set(id string, c *Client) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clients[id] = c
}

// Remove forgets the client of an environment.
func (r *Registry) Remove(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.clients, id)
}
