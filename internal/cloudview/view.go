// Package cloudview lets CON10ER work with a place on a shared host as if it
// were a host of its own.
//
// On the host, everything of a customer begins with the customer's prefix; the
// filter (package cloudproxy) insists on that. The rest of the server and the
// customer know the names without it. The view sits in front of the filter,
// adds the prefix to requests and takes it out of answers. It decides nothing:
// a name it does not recognise goes on unchanged and the filter refuses it.
//
// Docker Compose does not go through the view, it gets files with the full
// names and talks to the filter directly.
package cloudview

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

const projectLabel = "com.docker.compose.project"

var (
	// idRE are container and network IDs, whole or shortened.
	idRE = regexp.MustCompile(`^[0-9a-f]{12,64}$`)
	// anonymousRE are the names of anonymous volumes.
	anonymousRE = regexp.MustCompile(`^[0-9a-f]{64}$`)
	replaceRE   = regexp.MustCompile(`^[0-9a-f]{12}_`)
	statsRE     = regexp.MustCompile(`^(/v[0-9.]+)?/containers/[^/]+/stats$`)
	inspectRE   = regexp.MustCompile(`^(/v[0-9.]+)?/containers/[^/]+/json$`)
	versionRE   = regexp.MustCompile(`^v[0-9.]+$`)
)

// maxBody bounds the JSON requests that are rewritten.
const maxBody = 8 << 20

// View adds and removes the prefix of one customer.
type View struct {
	// Public is for a view whose answers customers see: they hold neither
	// the limits of a container nor its use of the host (stats).
	Public bool

	prefix string
	next   http.Handler
	server *http.Server

	mu    sync.Mutex
	conns map[*pipeConn]bool
}

// New returns a view on next for the customer with the prefix.
func New(prefix string, next http.Handler) *View {
	v := &View{prefix: prefix, next: next, conns: map[*pipeConn]bool{}}
	v.server = &http.Server{Handler: v, ReadHeaderTimeout: 30 * time.Second, IdleTimeout: 5 * time.Minute,
		ErrorLog: slog.NewLogLogger(slog.DiscardHandler, slog.LevelError)}
	return v
}

// Dial opens a connection to the view, for docker.Registry.AddRemote.
func (v *View) Dial(ctx context.Context) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	client, server := newPipe()
	v.mu.Lock()
	v.conns[client] = true
	v.mu.Unlock()
	go func() {
		_ = v.server.Serve(&oneConn{conn: server})
		<-client.closed
		v.mu.Lock()
		delete(v.conns, client)
		v.mu.Unlock()
	}()
	return client, nil
}

// CloseAll ends everything that is open: terminals, logs, downloads.
func (v *View) CloseAll() {
	v.mu.Lock()
	list := make([]*pipeConn, 0, len(v.conns))
	for c := range v.conns {
		list = append(list, c)
	}
	v.mu.Unlock()
	for _, c := range list {
		_ = c.Close()
	}
}

// ServeHTTP answers one Docker API request.
func (v *View) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if v.Public && statsRE.MatchString(r.URL.Path) {
		refuse(w, http.StatusForbidden, "CON10ER Cloud: Auslastungswerte gibt es hier nicht")
		return
	}
	out := r.Clone(r.Context())
	if err := v.request(out); err != nil {
		refuse(w, http.StatusBadRequest, "CON10ER Cloud: ungültige Anfrage")
		return
	}
	if v.Public && inspectRE.MatchString(r.URL.Path) {
		b := &buffered{ResponseWriter: w, status: http.StatusOK}
		v.next.ServeHTTP(b, out)
		v.inspect(w, b)
		return
	}
	a := &answer{ResponseWriter: w, prefix: v.prefix, pull: v.Public && strings.HasSuffix(r.URL.Path, "/images/create"), public: v.Public}
	v.next.ServeHTTP(a, out)
	a.finish()
}

func refuse(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": msg})
}

// buffered keeps a whole answer.
type buffered struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (b *buffered) WriteHeader(status int)      { b.status = status }
func (b *buffered) Write(p []byte) (int, error) { return b.body.Write(p) }

// limitFields are the upper limits of the operator in the definition of a
// container.
var limitFields = []string{"Memory", "MemorySwap", "MemoryReservation", "NanoCpus", "CpuShares", "CpuPeriod", "CpuQuota", "CpusetCpus",
	"CpusetMems", "PidsLimit", "Ulimits", "ShmSize", "LogConfig"}

func (v *View) inspect(w http.ResponseWriter, b *buffered) {
	raw := bytes.ReplaceAll(b.body.Bytes(), []byte(v.prefix), nil)
	if b.status >= http.StatusBadRequest {
		raw = Scrub(raw)
	}
	if b.status == http.StatusOK {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var m map[string]any
		if err := dec.Decode(&m); err != nil {
			refuse(w, http.StatusBadGateway, "CON10ER Cloud ist gerade nicht erreichbar")
			return
		}
		if hc, ok := m["HostConfig"].(map[string]any); ok {
			for _, f := range limitFields {
				delete(hc, f)
			}
		}
		raw, _ = json.Marshal(m)
	}
	w.Header().Del("Content-Length")
	w.WriteHeader(b.status)
	_, _ = w.Write(raw)
}

// answer strips the prefix from JSON answers. Logs, terminals and files of
// the customer pass unchanged.
type answer struct {
	http.ResponseWriter
	prefix  string
	started bool
	strip   *Stripper
	// Messages of Docker (errors, the progress of a pull) are scrubbed.
	public, pull bool
	scrub        *Scrubber
}

func (a *answer) WriteHeader(status int) {
	if !a.started {
		a.started = true
		ct, _, _ := mime.ParseMediaType(a.Header().Get("Content-Type"))
		if ct == "application/json" || ct == "application/x-ndjson" || ct == "application/json-seq" {
			a.Header().Del("Content-Length")
			var next io.Writer = a.ResponseWriter
			if a.pull || a.public && status >= http.StatusBadRequest {
				a.scrub = NewScrubber(next)
				next = a.scrub
			}
			a.strip = NewStripper(next, a.prefix)
		}
	}
	a.ResponseWriter.WriteHeader(status)
}

func (a *answer) Write(b []byte) (int, error) {
	if !a.started {
		a.WriteHeader(http.StatusOK)
	}
	if a.strip != nil {
		return a.strip.Write(b)
	}
	return a.ResponseWriter.Write(b)
}

func (a *answer) finish() {
	if a.strip != nil {
		_ = a.strip.Flush()
	}
	if a.scrub != nil {
		_ = a.scrub.Flush()
	}
}

// Unwrap lets http.ResponseController flush and hijack.
func (a *answer) Unwrap() http.ResponseWriter { return a.ResponseWriter }

func (v *View) add(name string) string {
	if name == "" || strings.HasPrefix(name, v.prefix) {
		return name
	}
	return v.prefix + name
}

// container gives a container reference its full name; IDs stay.
func (v *View) container(ref string) string {
	if ref == "" || idRE.MatchString(ref) {
		return ref
	}
	slash := ""
	if rest, ok := strings.CutPrefix(ref, "/"); ok {
		slash, ref = "/", rest
	}
	// The temporary name of a container that compose replaces.
	if old := replaceRE.FindString(ref); old != "" {
		return slash + old + v.add(ref[len(old):])
	}
	return slash + v.add(ref)
}

func (v *View) volume(name string) string {
	// Host paths go on as they are: the filter refuses them.
	if anonymousRE.MatchString(name) || strings.HasPrefix(name, "/") || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "~") {
		return name
	}
	return v.add(name)
}

func (v *View) network(ref string) string {
	switch ref {
	case "", "default", "bridge", "host", "none":
		return ref
	}
	if idRE.MatchString(ref) {
		return ref
	}
	return v.add(ref)
}

// mode is a network, PID or IPC mode.
func (v *View) mode(m string, network bool) string {
	if ref, ok := strings.CutPrefix(m, "container:"); ok {
		return "container:" + v.container(ref)
	}
	if network {
		return v.network(m)
	}
	return m
}

func (v *View) label(l string) string {
	if p, ok := strings.CutPrefix(l, projectLabel+"="); ok {
		return projectLabel + "=" + v.add(p)
	}
	return l
}

// request rewrites the path, the query and the body of r.
func (v *View) request(r *http.Request) error {
	seg := strings.Split(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/")
	i := 0
	if versionRE.MatchString(seg[0]) {
		i = 1
	}
	at := func(n int) string {
		if len(seg) > i+n {
			return seg[i+n]
		}
		return ""
	}
	kind, ref, action := at(0), at(1), at(2)
	if ref != "" {
		switch {
		case kind == "containers" && ref != "json" && ref != "create" && ref != "prune":
			seg[i+1] = v.container(ref)
		case kind == "volumes" && ref != "create" && ref != "prune":
			seg[i+1] = v.volume(ref)
		case kind == "networks" && ref != "create" && ref != "prune":
			seg[i+1] = v.network(ref)
		}
		// Escapes stay in the path, the filter refuses them.
		if p := "/" + strings.Join(seg, "/"); !strings.Contains(p, "%") {
			r.URL.Path, r.URL.RawPath = p, ""
		}
	}
	q := r.URL.Query()
	changed := false
	if n := q.Get("name"); n != "" && kind == "containers" {
		q.Set("name", v.container(n))
		changed = true
	}
	if f := q.Get("filters"); f != "" {
		nf, err := v.filters(kind, f)
		if err != nil {
			return err
		}
		q.Set("filters", nf)
		changed = true
	}
	if changed {
		r.URL.RawQuery = q.Encode()
	}
	if r.Method != http.MethodPost {
		return nil
	}
	var edit func(map[string]any)
	switch {
	case kind == "containers" && ref == "create":
		edit = v.createContainer
	case kind == "volumes" && ref == "create":
		edit = func(m map[string]any) { set(m, "Name", v.volume); v.labels(m) }
	case kind == "networks" && ref == "create":
		edit = func(m map[string]any) { set(m, "Name", v.network); v.labels(m) }
	case kind == "networks" && (action == "connect" || action == "disconnect"):
		edit = func(m map[string]any) { set(m, "Container", v.container) }
	default:
		return nil
	}
	return rewriteBody(r, edit)
}

func rewriteBody(r *http.Request, edit func(map[string]any)) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return err
	}
	if len(raw) > maxBody {
		return errors.New("body too large")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // 64 bit limits stay exact
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return err
	}
	edit(m)
	if raw, err = json.Marshal(m); err != nil {
		return err
	}
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(raw)), int64(len(raw))
	return nil
}

func set(m map[string]any, key string, f func(string) string) {
	if s, ok := m[key].(string); ok {
		m[key] = f(s)
	}
}

func (v *View) labels(m map[string]any) {
	if l, ok := m["Labels"].(map[string]any); ok {
		set(l, projectLabel, v.add)
	}
}

func (v *View) createContainer(m map[string]any) {
	v.labels(m)
	if hc, ok := m["HostConfig"].(map[string]any); ok {
		if binds, ok := hc["Binds"].([]any); ok {
			for i, b := range binds {
				if s, ok := b.(string); ok {
					src, rest, _ := strings.Cut(s, ":")
					binds[i] = v.volume(src) + ":" + rest
				}
			}
		}
		if mounts, ok := hc["Mounts"].([]any); ok {
			for _, x := range mounts {
				if mt, ok := x.(map[string]any); ok && mt["Type"] == "volume" {
					set(mt, "Source", v.volume)
				}
			}
		}
		if from, ok := hc["VolumesFrom"].([]any); ok {
			for i, x := range from {
				if s, ok := x.(string); ok {
					from[i] = v.container(s)
				}
			}
		}
		set(hc, "NetworkMode", func(s string) string { return v.mode(s, true) })
		set(hc, "PidMode", func(s string) string { return v.mode(s, false) })
		set(hc, "IpcMode", func(s string) string { return v.mode(s, false) })
	}
	if nc, ok := m["NetworkingConfig"].(map[string]any); ok {
		if eps, ok := nc["EndpointsConfig"].(map[string]any); ok {
			out := make(map[string]any, len(eps))
			for k, ep := range eps {
				out[v.network(k)] = ep
			}
			nc["EndpointsConfig"] = out
		}
	}
}

// filters rewrites the names in a filter; Docker knows it as lists and as sets.
func (v *View) filters(kind, raw string) (string, error) {
	var in map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return "", err
	}
	out := map[string]map[string]bool{}
	for k, val := range in {
		var list []string
		if json.Unmarshal(val, &list) != nil {
			var set map[string]bool
			if err := json.Unmarshal(val, &set); err != nil {
				return "", err
			}
			for s, on := range set {
				if on {
					list = append(list, s)
				}
			}
		}
		out[k] = map[string]bool{}
		for _, s := range list {
			switch k {
			case "label":
				s = v.label(s)
			case "volume":
				s = v.volume(s)
			case "network":
				s = v.network(s)
			case "container":
				s = v.container(s)
			case "name":
				s = v.nameFilter(kind, s)
			}
			out[k][s] = true
		}
	}
	b, err := json.Marshal(out)
	return string(b), err
}

// nameFilter handles patterns that are bound to the beginning of a name;
// others match somewhere in the name, with and without the prefix.
func (v *View) nameFilter(kind, s string) string {
	switch rest, bound := strings.CutPrefix(s, "^"); {
	case bound && strings.HasPrefix(rest, "/"):
		return "^/" + v.add(rest[1:])
	case bound:
		return "^" + v.add(rest)
	case kind == "containers" && strings.HasPrefix(s, "/"):
		return "/" + v.add(s[1:])
	}
	return s
}
