// Package gctest is a fake GateControl for tests: an httptest server that
// implements the integration API of docs/gatecontrol-vertrag.md in memory,
// including token binding, pairing, the declarative route sync with
// conflicts against manual routes, certificates and the access log.
package gctest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/callmetechie/con10er/internal/gatecontrol"
)

const base = "/api/v1/integrations/con10er"

// Fake is the fake GateControl server.
type Fake struct {
	*httptest.Server

	mu sync.Mutex
	// Token is the integration token the fake accepts.
	Token string
	// Bound is the installation the token is bound to ("" until register).
	Bound string
	// InfoValue is returned by GET info (installation_id is filled in).
	InfoValue gatecontrol.Info
	// ManualDomains and ManualPorts exist in GateControl already
	// (manually or of another installation): routes with them conflict.
	ManualDomains map[string]bool
	ManualPorts   map[int]bool
	// Offline makes every gateway report alive false.
	Offline bool
	// OfflineRefs makes the gateways of these external refs report alive
	// false.
	OfflineRefs map[string]bool
	// V01 hides the additions of contract V0.2 (capability, token info,
	// requests per minute, check, waf, l4 tls).
	V01 bool
	// RequestsPerMinute is reported for every gateway (V0.2).
	RequestsPerMinute float64

	gateways map[int]*gatecontrol.Gateway
	codes    map[string]int
	routes   map[string]stored
	nextID   int
	certs    map[string]gatecontrol.Certificate
	retried  []string
	// Calls counts requests per "METHOD path" (paths without IDs).
	Calls map[string]int
	// Access are the entries of the access log.
	Access []gatecontrol.AccessEntry
}

type stored struct {
	id   int
	spec gatecontrol.RouteSpec
}

// New starts a fake GateControl accepting token.
func New(token string) *Fake {
	f := &Fake{Token: token, ManualDomains: map[string]bool{}, ManualPorts: map[int]bool{}, OfflineRefs: map[string]bool{}, gateways: map[int]*gatecontrol.Gateway{},
		codes: map[string]int{}, routes: map[string]stored{}, nextID: 100, certs: map[string]gatecontrol.Certificate{},
		Calls: map[string]int{}}
	f.InfoValue = gatecontrol.Info{GateControlVersion: "1.352.0", APILevel: 1, APILevelMin: 1, PublicIPv4: "203.0.113.5",
		PublicIPv6: "2001:db8:5::5", WireGuardPort: 51820,
		License: gatecontrol.License{Plan: "pro", APITokens: true, HTTPRoutes: gatecontrol.Usage{Used: 0, Limit: 100},
			L4Routes: gatecontrol.Usage{Limit: 20}, GatewayPeers: gatecontrol.Usage{Limit: 10}, GatewayTCPRouting: true, RouteAuth: true, WAF: true},
		Capabilities: []string{"transport-tunnel", "transport-direct", "transport-local", "path-routes", gatecontrol.CapV02},
		ACME:         gatecontrol.ACME{Email: "admin@example.de"}}
	created := time.Date(2026, 12, 12, 9, 30, 0, 0, time.UTC)
	f.InfoValue.Token = &gatecontrol.TokenInfo{CreatedAt: &created, CreatedBy: "admin", Scope: "integration"}
	f.RequestsPerMinute = 12.5
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	f.InfoValue.ServerURL, f.InfoValue.UIURL = f.URL, f.URL
	return f
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, code, msg, field string) {
	e := map[string]string{"code": code, "message": msg}
	if field != "" {
		e["field"] = field
	}
	writeJSON(w, status, map[string]any{"ok": false, "error": e})
}

var idRE = regexp.MustCompile(`/[0-9]+$`)

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := r.Method + " " + idRE.ReplaceAllString(r.URL.Path, "/{id}")
	if strings.HasPrefix(r.URL.Path, base+"/certificates/") && strings.HasSuffix(r.URL.Path, "/retry") {
		key = r.Method + " " + base + "/certificates/{domain}/retry"
	}
	f.Calls[key]++
	if r.URL.Path == "/api/v1/gateway/pair" && r.Method == http.MethodPost {
		f.pair(w, r)
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, base)
	if !ok {
		fail(w, http.StatusNotFound, "not_found", "unknown path", "")
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+f.Token {
		fail(w, http.StatusUnauthorized, "unauthorized", "Token fehlt oder ist ungültig", "")
		return
	}
	switch {
	case path == "/register" && r.Method == http.MethodPost:
		var b struct {
			InstallationID string `json:"installation_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		if b.InstallationID == "" {
			fail(w, http.StatusBadRequest, "invalid", "installation_id fehlt", "installation_id")
			return
		}
		if f.Bound != "" && f.Bound != b.InstallationID {
			fail(w, http.StatusForbidden, "installation_mismatch", "Token gehört zu einer anderen Installation", "")
			return
		}
		f.Bound = b.InstallationID
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "installation_id": b.InstallationID})
		return
	case path == "/info" && r.Method == http.MethodGet:
		info := f.InfoValue
		if f.Bound != "" {
			id := f.Bound
			info.InstallationID = &id
		}
		info.License.HTTPRoutes.Used, info.License.L4Routes.Used = 0, 0
		for _, s := range f.routes {
			if s.spec.Type == "l4" {
				info.License.L4Routes.Used++
			} else {
				info.License.HTTPRoutes.Used++
			}
		}
		info.License.GatewayPeers.Used = len(f.gateways)
		if f.V01 {
			info.Token = nil
			caps := []string{}
			for _, c := range info.Capabilities {
				if c != gatecontrol.CapV02 {
					caps = append(caps, c)
				}
			}
			info.Capabilities = caps
		}
		b, _ := json.Marshal(info)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		m["ok"] = true
		writeJSON(w, http.StatusOK, m)
		return
	}
	if inst := r.Header.Get("X-Con10er-Installation"); f.Bound == "" || inst != f.Bound {
		fail(w, http.StatusForbidden, "installation_mismatch", "Installation passt nicht zum Token", "")
		return
	}
	switch {
	case path == "/gateways" && r.Method == http.MethodGet:
		list := []gatecontrol.Gateway{}
		for _, id := range f.gatewayIDs() {
			list = append(list, f.view(f.gateways[id]))
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "gateways": list})
	case path == "/gateways" && r.Method == http.MethodPost:
		f.createGateway(w, r)
	case strings.HasPrefix(path, "/gateways/") && strings.HasSuffix(path, "/check") && r.Method == http.MethodPost && !f.V01:
		id, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(path, "/gateways/"), "/check"))
		g, ok := f.gateways[id]
		if !ok {
			fail(w, http.StatusNotFound, "not_found", "Gateway nicht gefunden", "")
			return
		}
		alive := g.Paired && !f.Offline
		res := map[string]any{"ok": alive,
			"gc_to_gateway":  map[string]any{"ok": alive, "latency_ms": 23, "error": nil},
			"probe":          map[string]any{"ok": alive, "status": 200, "error": nil},
			"port_reachable": nil}
		if g.Transport == gatecontrol.ModeDirect {
			res["port_reachable"] = map[string]any{"ok": alive, "error": nil}
		}
		if !alive {
			res["error"] = map[string]any{"code": "gateway_offline", "message": "Gateway nicht erreichbar"}
			res["gc_to_gateway"] = map[string]any{"ok": false, "latency_ms": 0, "error": "timeout"}
			res["probe"] = map[string]any{"ok": false, "status": 0, "error": "timeout"}
			writeJSON(w, http.StatusServiceUnavailable, res)
			return
		}
		writeJSON(w, http.StatusOK, res)
	case strings.HasPrefix(path, "/gateways/"):
		id, err := strconv.Atoi(strings.TrimPrefix(path, "/gateways/"))
		g, ok := f.gateways[id]
		if err != nil || !ok {
			fail(w, http.StatusNotFound, "not_found", "Gateway nicht gefunden", "")
			return
		}
		switch r.Method {
		case http.MethodPatch:
			var in gatecontrol.GatewayInput
			_ = json.NewDecoder(r.Body).Decode(&in)
			var pairing *gatecontrol.Pairing
			if in.Transport != "" {
				if !gatecontrol.ValidMode(in.Transport) {
					fail(w, http.StatusBadRequest, "invalid", "transport ungültig", "transport")
					return
				}
				if in.Transport != g.Transport {
					g.Paired = false
					code := fmt.Sprintf("PAIR-%d-%d", g.ID, len(f.codes)+1)
					f.codes[code] = g.ID
					pairing = &gatecontrol.Pairing{Code: code, ExpiresAt: time.Now().Add(10 * time.Minute).UTC()}
				}
				g.Transport = in.Transport
			}
			if in.Transport == gatecontrol.ModeDirect && in.Endpoint == nil && g.Endpoint == nil {
				fail(w, http.StatusBadRequest, "invalid", "endpoint fehlt", "endpoint")
				return
			}
			if in.Endpoint != nil {
				g.Endpoint = in.Endpoint
			}
			if g.Transport != gatecontrol.ModeDirect {
				g.Endpoint = nil
			}
			if in.Name != "" {
				g.Name = in.Name
			}
			out := map[string]any{"ok": true, "gateway": f.view(g)}
			if pairing != nil {
				out["pairing"] = pairing
			}
			writeJSON(w, http.StatusOK, out)
		case http.MethodDelete:
			delete(f.gateways, id)
			for ref, s := range f.routes {
				if s.spec.GatewayID == id {
					delete(f.routes, ref)
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		default:
			fail(w, http.StatusMethodNotAllowed, "invalid", "method", "")
		}
	case path == "/routes" && r.Method == http.MethodPut:
		f.putRoutes(w, r)
	case path == "/routes" && r.Method == http.MethodGet:
		list := []gatecontrol.RouteState{}
		for _, ref := range f.refs() {
			s := f.routes[ref]
			login := (*string)(nil)
			if s.spec.HTTP != nil && s.spec.HTTP.RouteLogin {
				m := "password"
				login = &m
			}
			list = append(list, gatecontrol.RouteState{RouteSpec: s.spec, ID: s.id, TLS: f.tls(s.spec),
				UIURL: f.URL + "/routes/" + strconv.Itoa(s.id), Protection: &gatecontrol.Protection{RouteAuth: login,
					IPFilter: s.spec.HTTP != nil && len(s.spec.HTTP.IPAllow) > 0}})
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "routes": list})
	case path == "/certificates" && r.Method == http.MethodGet:
		list := []gatecontrol.Certificate{}
		for _, ref := range f.refs() {
			s := f.routes[ref]
			if s.spec.Type != "http" && (s.spec.L4 == nil || s.spec.L4.TLS != "terminate") {
				continue
			}
			list = append(list, f.cert(s.spec.Domain))
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "certificates": list})
	case strings.HasPrefix(path, "/certificates/") && strings.HasSuffix(path, "/retry") && r.Method == http.MethodPost:
		d := strings.TrimSuffix(strings.TrimPrefix(path, "/certificates/"), "/retry")
		if !slices.ContainsFunc(f.refs(), func(ref string) bool { return f.routes[ref].spec.Domain == d }) {
			fail(w, http.StatusNotFound, "not_found", "Domain gehört nicht zu dieser Installation", "")
			return
		}
		f.retried = append(f.retried, d)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case path == "/access-log" && r.Method == http.MethodGet:
		out := []gatecontrol.AccessEntry{}
		for _, e := range f.Access {
			if slices.ContainsFunc(f.refs(), func(ref string) bool { return f.routes[ref].spec.Domain == e.Domain }) {
				out = append(out, e)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "entries": out})
	default:
		fail(w, http.StatusNotFound, "not_found", "unknown path", "")
	}
}

func (f *Fake) gatewayIDs() []int {
	ids := make([]int, 0, len(f.gateways))
	for id := range f.gateways {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	return ids
}

func (f *Fake) refs() []string {
	out := make([]string, 0, len(f.routes))
	for ref := range f.routes {
		out = append(out, ref)
	}
	sort.Strings(out)
	return out
}

func (f *Fake) view(g *gatecontrol.Gateway) gatecontrol.Gateway {
	v := *g
	v.Alive = g.Paired && !f.Offline && !f.OfflineRefs[g.ExternalRef]
	v.RouteCount = 0
	if !f.V01 {
		rpm := f.RequestsPerMinute
		v.RequestsPerMinute = &rpm
	}
	for _, s := range f.routes {
		if s.spec.GatewayID == g.ID {
			v.RouteCount++
		}
	}
	return v
}

func (f *Fake) createGateway(w http.ResponseWriter, r *http.Request) {
	var in gatecontrol.GatewayInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.ExternalRef == "" {
		fail(w, http.StatusBadRequest, "invalid", "external_ref fehlt", "external_ref")
		return
	}
	if !gatecontrol.ValidMode(in.Transport) {
		fail(w, http.StatusBadRequest, "invalid", "transport ungültig", "transport")
		return
	}
	if in.Transport == gatecontrol.ModeDirect && (in.Endpoint == nil || in.Endpoint.Host == "" || in.Endpoint.Port == 0) {
		fail(w, http.StatusBadRequest, "invalid", "endpoint fehlt", "endpoint")
		return
	}
	var g *gatecontrol.Gateway
	for _, x := range f.gateways {
		if x.ExternalRef == in.ExternalRef {
			g = x
		}
	}
	status := http.StatusOK
	if g == nil {
		if l := f.InfoValue.License.GatewayPeers.Limit; l >= 0 && len(f.gateways) >= l {
			fail(w, http.StatusPaymentRequired, "license_limit", "Lizenzwert gateway_peers erreicht", "gateway_peers")
			return
		}
		f.nextID++
		g = &gatecontrol.Gateway{ID: f.nextID, ExternalRef: in.ExternalRef, Name: in.Name, Transport: in.Transport,
			Capabilities: []string{}, Networks: []string{}}
		f.gateways[g.ID] = g
		status = http.StatusCreated
	}
	if in.Transport == gatecontrol.ModeDirect {
		g.Endpoint = in.Endpoint
	}
	code := fmt.Sprintf("PAIR-%d-%d", g.ID, len(f.codes)+1)
	f.codes[code] = g.ID
	writeJSON(w, status, map[string]any{"ok": true, "gateway": f.view(g),
		"pairing": gatecontrol.Pairing{Code: code, ExpiresAt: time.Now().Add(10 * time.Minute).UTC()}})
}

func (f *Fake) pair(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Code    string `json:"code"`
		Profile string `json:"profile"`
	}
	_ = json.NewDecoder(r.Body).Decode(&b)
	b.Code = strings.ToUpper(strings.TrimSpace(b.Code))
	id, ok := f.codes[b.Code]
	g, gok := f.gateways[id]
	if !ok || !gok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid_or_expired"})
		return
	}
	if b.Profile != "container" {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "profile_mismatch"})
		return
	}
	delete(f.codes, b.Code)
	g.Paired = true
	now := time.Now().UTC()
	g.LastSeen, g.Version = &now, "1.60.0"
	g.Capabilities = []string{"profile-container", "docker-dns", "transport-" + g.Transport, "path-routes"}
	// Tokens in the formats of the gateway: gc_gw_<64 hex> and <64 hex>.
	api := sha256.Sum256([]byte(fmt.Sprintf("api-%d", g.ID)))
	gw := sha256.Sum256([]byte(fmt.Sprintf("gw-%d", g.ID)))
	env := fmt.Sprintf("GC_SERVER_URL=%s\nGC_API_TOKEN=gc_gw_%s\nGC_GATEWAY_TOKEN=%s\nGC_PROFILE=container\nGC_TRANSPORT=%s\n", f.URL,
		hex.EncodeToString(api[:]), hex.EncodeToString(gw[:]), g.Transport)
	if g.Transport == gatecontrol.ModeDirect && g.Endpoint != nil {
		env += "GC_DIRECT_PORT=" + strconv.Itoa(g.Endpoint.Port) + "\n"
	}
	if g.Transport == gatecontrol.ModeTunnel {
		env += "WG_PRIVATE_KEY=fake\nWG_ADDRESS=10.8.0." + strconv.Itoa(g.ID%250) + "/32\n"
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "envContent": env})
}

var fqdnRE = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,}$`)

func (f *Fake) putRoutes(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Routes []gatecontrol.RouteSpec `json:"routes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		fail(w, http.StatusBadRequest, "invalid", "Body nicht lesbar", "")
		return
	}
	results := []gatecontrol.RouteResult{}
	keep := map[string]bool{}
	domains := map[string]string{}
	for _, s := range b.Routes {
		res := gatecontrol.RouteResult{ExternalRef: s.ExternalRef}
		bad := func(code, msg, field string) {
			res.Status, res.Error = gatecontrol.StatusError, &gatecontrol.Error{Code: code, Message: msg, Field: field}
			if code == "conflict_domain" || code == "conflict_port" {
				res.Status = gatecontrol.StatusConflict
			}
		}
		switch {
		case s.Type == "http" && (s.HTTP == nil || !fqdnRE.MatchString(s.Domain)):
			bad("invalid", "Domain ungültig", "domain")
		case s.Type == "l4" && (s.L4 == nil || s.L4.ListenPort < 1 || slices.Contains([]int{22, 80, 443, 51820}, s.L4.ListenPort)):
			bad("invalid", "Port gesperrt oder ungültig", "listen_port")
		case f.gateways[s.GatewayID] == nil:
			bad("invalid", "Gateway unbekannt", "gateway_id")
		case s.Type == "http" && f.ManualDomains[s.Domain]:
			bad("conflict_domain", s.Domain+" gibt es in GateControl schon als manuelle Route", "domain")
		case s.Type == "l4" && f.ManualPorts[s.L4.ListenPort]:
			bad("conflict_port", "Port "+strconv.Itoa(s.L4.ListenPort)+" ist belegt", "listen_port")
		case s.Type == "http" && domains[s.Domain] != "":
			bad("conflict_domain", s.Domain+" kommt doppelt vor", "domain")
		}
		if s.Type == "http" {
			domains[s.Domain] = s.ExternalRef
		}
		if f.V01 && (s.HTTP != nil && s.HTTP.WAF != nil || s.L4 != nil && s.L4.TLS != "") {
			bad("invalid", "Feld unbekannt (Vertrag V0.1)", "waf/tls")
		}
		if res.Error == nil {
			keep[s.ExternalRef] = true
			old, ok := f.routes[s.ExternalRef]
			a, _ := json.Marshal(old.spec)
			c, _ := json.Marshal(s)
			switch {
			case ok && string(a) == string(c):
				res.Status = gatecontrol.StatusUnchanged
			default:
				res.Status = gatecontrol.StatusApplied
				if !ok {
					f.nextID++
					old.id = f.nextID
				}
				f.routes[s.ExternalRef] = stored{id: old.id, spec: s}
			}
			res.ID = f.routes[s.ExternalRef].id
			res.TLS = f.tls(s)
			if s.HTTP != nil && s.HTTP.WAF != nil && *s.HTTP.WAF && !f.InfoValue.License.WAF {
				res.Error = &gatecontrol.Error{Code: "license_limit", Message: "WAF ist in dieser Edition nicht enthalten", Field: "waf"}
			}
			res.UIURL = f.URL + "/routes/" + strconv.Itoa(res.ID)
		}
		results = append(results, res)
	}
	for ref := range f.routes {
		if !keep[ref] {
			delete(f.routes, ref)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config_hash": fmt.Sprintf("h%d", len(f.routes)), "results": results})
}

func (f *Fake) tls(s gatecontrol.RouteSpec) *gatecontrol.TLSState {
	if s.Type != "http" && (s.L4 == nil || s.L4.TLS != "terminate") {
		return &gatecontrol.TLSState{Status: "none"}
	}
	c := f.cert(s.Domain)
	return &gatecontrol.TLSState{Status: c.Status, NotAfter: c.NotAfter}
}

func (f *Fake) cert(domain string) gatecontrol.Certificate {
	if c, ok := f.certs[domain]; ok {
		return c
	}
	return gatecontrol.Certificate{Domain: domain, Status: "pending"}
}

// SetCertificate sets the certificate state of a domain.
func (f *Fake) SetCertificate(c gatecontrol.Certificate) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.certs[c.Domain] = c
}

// Routes returns the stored route specs by external_ref.
func (f *Fake) Routes() map[string]gatecontrol.RouteSpec {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]gatecontrol.RouteSpec{}
	for ref, s := range f.routes {
		out[ref] = s.spec
	}
	return out
}

// Gateways returns the gateways by ID.
func (f *Fake) Gateways() map[int]gatecontrol.Gateway {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[int]gatecontrol.Gateway{}
	for id, g := range f.gateways {
		out[id] = f.view(g)
	}
	return out
}

// Retried returns the domains whose certificate was retried.
func (f *Fake) Retried() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.retried)
}

// CallCount returns how often "METHOD path" was called.
func (f *Fake) CallCount(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Calls[key]
}

// UpdateGateway changes the gateway of an external ref (version, last
// heartbeat, networks, …); false when there is none.
func (f *Fake) UpdateGateway(ref string, fn func(g *gatecontrol.Gateway)) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, g := range f.gateways {
		if g.ExternalRef == ref {
			fn(g)
			return true
		}
	}
	return false
}

// Lock runs fn with the fake locked (to change its fields in tests).
func (f *Fake) Lock(fn func(f *Fake)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}
