// Package cloudproxy is the Docker API filter in front of the shared hosts of
// CON10ER Cloud. Several customers use one Docker daemon; each of them only
// sees and changes the containers, networks and volumes whose names begin with
// the customer's prefix.
//
// The rules:
//
//   - Only the endpoints in routes.go exist. Paths with escapes, empty or dot
//     segments are refused, and the request to Docker is written anew: path,
//     query, headers and body of the customer are never passed on as they came.
//   - Every container, network and exec session is looked up first. The action
//     then goes to the full ID that was checked, never to a name. Volumes only
//     have names; the prefix belongs to one customer.
//   - Container, network and volume definitions are decoded strictly, copied
//     field by field and encoded again. A field nobody decided about is
//     refused, also one that a later Docker version adds.
//   - Objects of others are answered with 404 as if they did not exist,
//     forbidden requests with 403 and a short German reason.
//
// The filter does not replace the separation on the host itself (user
// namespaces or gVisor, firewall, disk quotas).
package cloudproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Policy is what one customer may do on the host. It is read again for every
// request; streams that are already open (logs, terminals) go on.
type Policy struct {
	TenantID string
	// Prefix starts the name of every object of the customer: lower case
	// letters and digits (6 to 32) and one final "-". Without a valid prefix
	// every request is refused.
	Prefix string
	// Upper limits per container, 0 = none. Higher or missing values are
	// lowered to the limit without an error.
	MemoryBytes, NanoCPUs, Pids int64
	// MaxContainers is the limit per Compose project, 0 = none.
	MaxContainers int
	// Runtime is forced on every container, "" = the daemon's default.
	Runtime string
	// ReadOnly allows reading only (cancelled customers). It also applies
	// with System.
	ReadOnly bool
	// NoPull refuses pulls with this text, "" = allowed. It does not apply
	// with System.
	NoPull string
	// KeepVolumes leaves the anonymous volumes of removed containers.
	KeepVolumes bool
	// Hidden is what CON10ER is bringing here or about to remove: it does not
	// exist for the customer. Frozen may be read but not changed; the text is
	// the reason. Both hold for System too.
	Hidden, Frozen Objects
	FrozenText     string
	// System is for CON10ER's own helper containers (backup, restore, file
	// browser, edge proxy). Never set it for requests whose content a customer
	// writes, such as docker compose. Give the helpers a Proxy of their own.
	//
	// What it adds: containers without Compose project and name (they get the
	// prefix and the label OwnerLabel, customers do not see them), io.con10er.*
	// labels, any image, the default bridge network, the log driver "none",
	// CAP_DAC_READ_SEARCH, no forced runtime, and connecting containers with
	// the label io.con10er.role (agent, server) to a network of the customer.
	//
	// What stays: only networks and volumes of this customer, no host paths
	// and no shared cache volumes, no privileges, no devices.
	System bool
}

// Images knows which images the customer pulled on this host. References are
// always in the long form, "docker.io/library/alpine:3.22" or
// "ghcr.io/acme/app@sha256:…"; IDs are "sha256:" and 64 hex digits.
type Images interface {
	// Allowed is asked with a reference or with an ID, and must know both
	// from earlier calls of Pulled.
	Allowed(ctx context.Context, ref string) (bool, error)
	// Pulled records that the registry gave the customer ref, and that the
	// host stores it under id. An earlier id of ref stays allowed, because
	// containers may still use it.
	Pulled(ctx context.Context, ref, id string) error
}

// Proxy filters the Docker API for one customer on one host.
type Proxy struct {
	policy    func(context.Context) (Policy, error)
	images    Images
	dial      func(context.Context) (net.Conn, error)
	log       *slog.Logger
	transport *http.Transport
	server    *http.Server

	// createMu makes counting and creating one step (limits per project).
	createMu sync.Mutex
}

// New returns a filter. dial opens a connection to the Docker API of the host.
// Use one Proxy per customer and host, so that parallel requests cannot get
// past the limits per project.
func New(policy func(context.Context) (Policy, error), images Images, dial func(context.Context) (net.Conn, error), log *slog.Logger) *Proxy {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	p := &Proxy{policy: policy, images: images, dial: dial, log: log}
	p.transport = &http.Transport{
		DialContext:         func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
		DisableCompression:  true,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     90 * time.Second,
	}
	p.server = &http.Server{
		Handler:           p,
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       5 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(slog.DiscardHandler, slog.LevelError),
	}
	return p
}

// maxBody bounds the JSON bodies of requests, maxAnswer those of Docker.
const (
	maxBody   = 4 << 20
	maxAnswer = 64 << 20
)

// refusal is an error that the customer sees.
type refusal struct {
	status  int
	message string
}

func (e *refusal) Error() string { return e.message }

func forbidden(format string, args ...any) error {
	return &refusal{http.StatusForbidden, "CON10ER Cloud: " + fmt.Sprintf(format, args...)}
}

// notFound answers like Docker does, for missing and foreign objects alike.
func notFound(kind, ref string) error {
	return &refusal{http.StatusNotFound, "No such " + kind + ": " + ref}
}

// call is one request on its way through the filter.
type call struct {
	*Proxy
	w     http.ResponseWriter
	r     *http.Request
	pol   Policy
	route route
	query url.Values
}

var prefixRE = regexp.MustCompile(`^[a-z0-9]{6,32}-$`)

// ServeHTTP answers one Docker API request.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c := &call{Proxy: p, w: w, r: r}
	err := c.serve()
	if err == nil {
		return
	}
	var ref *refusal
	if !errors.As(err, &ref) {
		p.log.Warn("cloud proxy request failed", "tenant", c.pol.TenantID, "error", err)
		ref = &refusal{http.StatusServiceUnavailable, "CON10ER Cloud ist gerade nicht erreichbar"}
	} else if ref.status == http.StatusForbidden {
		p.log.Info("cloud proxy refused a request", "tenant", c.pol.TenantID, "method", r.Method, "reason", ref.message)
	}
	writeJSON(w, ref.status, map[string]string{"message": ref.message})
}

func (c *call) serve() error {
	pol, err := c.policy(c.r.Context())
	if err != nil {
		return fmt.Errorf("policy: %w", err)
	}
	if !prefixRE.MatchString(pol.Prefix) {
		return errors.New("policy without a valid prefix")
	}
	c.pol = pol
	rt, h := match(c.r.Method, c.r.URL.EscapedPath())
	if h == nil {
		return forbidden("dieser Docker-Aufruf ist nicht erlaubt")
	}
	c.route = rt
	if pol.ReadOnly && c.r.Method != http.MethodGet && c.r.Method != http.MethodHead {
		return forbidden("nur Lesen ist möglich")
	}
	if c.query, err = url.ParseQuery(c.r.URL.RawQuery); err != nil {
		return forbidden("ungültige Parameter")
	}
	return h(c)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// ok answers with v.
func (c *call) ok(v any) error {
	writeJSON(c.w, http.StatusOK, v)
	return nil
}

// pick returns the named query parameters, each at most once. Everything else
// the customer sent is dropped.
func (c *call) pick(names ...string) url.Values {
	out := url.Values{}
	for _, n := range names {
		if v, ok := c.query[n]; ok {
			out.Set(n, v[0])
		}
	}
	return out
}

// decode reads the JSON body into v and refuses fields v does not have. Only
// v is passed on, so keys that come twice or in another case cannot mean one
// thing here and another to Docker.
func (c *call) decode(v any) error {
	raw, err := io.ReadAll(io.LimitReader(c.r.Body, maxBody+1))
	if err != nil {
		return forbidden("Anfrage nicht lesbar")
	}
	if len(raw) > maxBody {
		return &refusal{http.StatusRequestEntityTooLarge, "CON10ER Cloud: Anfrage zu groß"}
	}
	return decodeStrict(raw, v)
}

func decodeStrict(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if f, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
			return forbidden("unbekannte Angabe %s", f)
		}
		return forbidden("ungültige Anfrage")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return forbidden("ungültige Anfrage")
	}
	return nil
}

// request builds a request to Docker. path starts with "/" and has no version.
func (c *call) request(method, path string, q url.Values, body io.Reader) (*http.Request, error) {
	u := url.URL{Scheme: "http", Host: "docker", Path: c.route.version + path, RawQuery: q.Encode()}
	req, err := http.NewRequestWithContext(c.r.Context(), method, u.String(), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "con10er-cloudproxy")
	return req, nil
}

func (c *call) do(method, path string, q url.Values, body io.Reader) (*http.Response, error) {
	req, err := c.request(method, path, q, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.transport.RoundTrip(req)
}

func (c *call) doJSON(method, path string, q url.Values, v any) (*http.Response, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return c.do(method, path, q, bytes.NewReader(raw))
}

// errMissing is returned by get when Docker does not have the object.
var errMissing = errors.New("not found")

// get reads a JSON answer of Docker into v.
func (c *call) get(path string, q url.Values, v any) error {
	res, err := c.do(http.MethodGet, path, q, nil)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	switch {
	case res.StatusCode == http.StatusOK:
		return json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(v)
	case res.StatusCode < http.StatusInternalServerError:
		// 400 is an ambiguous short ID: saying so would tell about others.
		return errMissing
	}
	return fmt.Errorf("docker answered %s", res.Status)
}

// forward sends a checked request to Docker and passes the answer on.
func (c *call) forward(method, path string, q url.Values) error {
	res, err := c.do(method, path, q, nil) //nolint:bodyclose // closed by relay
	if err != nil {
		return err
	}
	return c.relay(res)
}

// send runs a prepared request and passes the answer on.
func (c *call) send(req *http.Request) error {
	res, err := c.transport.RoundTrip(req) //nolint:bodyclose // closed by relay
	if err != nil {
		return err
	}
	return c.relay(res)
}

func (c *call) forwardJSON(method, path string, q url.Values, v any) error {
	res, err := c.doJSON(method, path, q, v) //nolint:bodyclose // closed by relay
	if err != nil {
		return err
	}
	return c.relay(res)
}

// answerHeaders are the headers of Docker a customer gets.
var answerHeaders = []string{"Content-Type", "Api-Version", "Ostype", "Builder-Version", "X-Docker-Container-Path-Stat"}

// relay passes an answer on, piece by piece as it arrives.
func (c *call) relay(res *http.Response) error {
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= http.StatusBadRequest {
		return dockerError(res)
	}
	for _, h := range answerHeaders {
		if v := res.Header.Get(h); v != "" {
			c.w.Header().Set(h, v)
		}
	}
	c.w.WriteHeader(res.StatusCode)
	out := flushWriter{c.w}
	out.flush() // "wait" answers with the headers first
	_, _ = io.Copy(out, res.Body)
	return nil
}

type flushWriter struct{ w http.ResponseWriter }

func (f flushWriter) Write(b []byte) (int, error) {
	n, err := f.w.Write(b)
	f.flush()
	return n, err
}

func (f flushWriter) flush() { _ = http.NewResponseController(f.w).Flush() }

// hostPath matches directories of the daemon in error messages.
var hostPath = regexp.MustCompile(`/(?:var/lib|var/run|run)/(?:docker|containerd)[^\s"']*`)

// dockerError turns an error answer of Docker into a refusal without host paths.
func dockerError(res *http.Response) error {
	var body struct {
		Message string `json:"message"`
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&body)
	if body.Message == "" {
		body.Message = http.StatusText(res.StatusCode)
	}
	return &refusal{res.StatusCode, hostPath.ReplaceAllString(body.Message, "…")}
}
