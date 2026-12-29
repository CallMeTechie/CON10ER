// Package edge is CON10ER Edge (M30): the reverse proxy built into the
// CON10ER server. It accepts HTTP, HTTPS and TCP on the addresses of the
// server and of the tenants (M35), obtains certificates per hostname with
// ACME HTTP-01 and forwards to the services of the projects: on the local
// host directly to the container address in the project network, on other
// hosts through the existing agent connection (a proxy stream). It uses
// only the Go standard library and golang.org/x/crypto/acme.
package edge

import (
	"fmt"
	"net/netip"
	"slices"
	"sort"
	"strings"
)

// ServerGroup is the address group of the server: routes of the tenant
// "Standard" and of tenants without an own address answer there.
const ServerGroup = ""

// Route kinds.
const (
	KindHTTP = "http"
	KindTCP  = "tcp"
)

// Target kinds.
const (
	// TargetLocal is a container on the host CON10ER runs on (or a host
	// whose Docker API the server reaches directly): the dialer connects to
	// the container address in the project network.
	TargetLocal = "local"
	// TargetAgent is a container on a host with an agent: the connection
	// goes through a proxy stream of the agent connection.
	TargetAgent = "agent"
	// TargetUI is the web interface of CON10ER itself (in-process).
	TargetUI = "ui"
	// TargetKubernetes is a Service in a Kubernetes cluster (M31): the
	// connection goes through a port forward of the API server to the Edge
	// agent in the namespace con10er-system, which dials
	// <Service>.<Project>.svc.
	TargetKubernetes = "kubernetes"
)

// Platforms of a local or agent target (M31).
const (
	// PlatformCompose: a container of a Compose project.
	PlatformCompose = ""
	// PlatformSwarm: the tasks of a swarm service in an attachable overlay
	// network (Service is the service of the stack Project).
	PlatformSwarm = "swarm"
)

// Login methods of a route.
const (
	LoginNone    = ""
	LoginUsers   = "users"
	LoginCON10ER = "con10er"
)

// Target is where a route forwards to.
type Target struct {
	Kind  string
	EnvID string
	// Platform of local and agent targets: Compose or Swarm.
	Platform string
	// Project, Service and Network name the container: the agent resolves
	// <Service>.<Network> through the Docker API. For Kubernetes Project is
	// the namespace and Service the name of the Service.
	Project string
	Service string
	Network string
	Port    int
	// BackendHTTPS talks HTTPS to the target (certificate not checked).
	BackendHTTPS bool
}

// String is a short form for logs and errors.
func (t Target) String() string {
	if t.Kind == TargetUI {
		return "CON10ER"
	}
	if t.Kind == TargetKubernetes {
		return fmt.Sprintf("%s.%s.svc:%d", t.Service, t.Project, t.Port)
	}
	return fmt.Sprintf("%s.%s:%d", t.Service, t.Network, t.Port)
}

// Login is the route login of a route.
type Login struct {
	Method string
	// Groups limits the CON10ER sign-in to members of these groups (IDs).
	Groups []string
	// MFA asks for a second factor in the CON10ER session.
	MFA bool
	// From is the route without path whose login a path route inherits
	// ("" for a login of its own). Route users of that route may open the
	// path route as long as no route user is assigned to it directly.
	From string
}

// Route is one route as Edge serves it.
type Route struct {
	ID       string
	TenantID string
	Kind     string
	Hostname string
	// PathPrefix ("" for the route of the whole hostname) and StripPrefix.
	PathPrefix  string
	StripPrefix bool
	// EntryPort is the public port of a TCP route.
	EntryPort int
	// TLS: HTTPS with a certificate for Hostname (HTTP), TLS termination
	// (TCP).
	TLS           bool
	RedirectHTTPS bool
	HSTS          bool
	// MaxBodyBytes limits request bodies (0: no limit).
	MaxBodyBytes int64
	IPAllow      []netip.Prefix
	// RateLimit is requests per minute and client address (0: none).
	RateLimit int
	Login     Login
	Target    Target
	// Aliases are more hostnames of a route without path: they answer with
	// the routes of Hostname, or with RedirectAliases a 301 to Hostname.
	Aliases         []string
	RedirectAliases bool
	// RedirectTo is set on the entries of redirecting aliases: the
	// hostname requests are sent to (permanent redirect, same path).
	RedirectTo string
	// Off answers every request with a neutral page instead of the target:
	// what is behind the address stands still on purpose.
	Off bool
	// Upkeep answers every request with a page that says so: the target is
	// back in a moment.
	Upkeep bool
}

// Config is everything Edge serves; Apply replaces it as a whole.
type Config struct {
	Routes []Route
	// TenantAddrs are the own addresses of tenants. Routes of a tenant with
	// addresses answer only there; the others on the server addresses.
	TenantAddrs map[string][]netip.Addr
	// HSTSMaxAge in seconds for routes with HSTS.
	HSTSMaxAge int
	// SessionHours is how long a route login lasts (default 12).
	SessionHours int
}

// Table is the compiled routing table.
type Table struct {
	groupOf map[netip.Addr]string
	groups  map[string][]netip.Addr
	http    map[string]map[string][]*Route // group → host → routes (longest prefix first)
	tcp     map[string]map[int]*Route      // group → port → route
	// Problems per route ID: why a route is not served.
	Problems map[string]string
	// Hosts are the hostnames that need a certificate.
	Hosts []string
}

// GroupOfRoute is the address group a route of tenant answers on.
func GroupOfRoute(tenant string, addrs map[string][]netip.Addr) string {
	if tenant != "" && len(addrs[tenant]) > 0 {
		return tenant
	}
	return ServerGroup
}

// Compile builds the routing table. Conflicts (the same hostname and path
// twice, a TCP port taken twice on one address group, a TCP port that is
// one of the Edge ports) leave the later route out with a problem.
func Compile(c Config, reserved []int) *Table {
	t := &Table{groupOf: map[netip.Addr]string{}, groups: map[string][]netip.Addr{}, http: map[string]map[string][]*Route{},
		tcp: map[string]map[int]*Route{}, Problems: map[string]string{}}
	for tenant, addrs := range c.TenantAddrs {
		for _, a := range addrs {
			a = a.Unmap()
			if other, ok := t.groupOf[a]; ok && other != tenant {
				continue // an address belongs to one tenant (the database ensures it)
			}
			t.groupOf[a] = tenant
			t.groups[tenant] = append(t.groups[tenant], a)
		}
	}
	hosts := map[string]bool{}
	routes := slices.Clone(c.Routes)
	sort.SliceStable(routes, func(i, j int) bool { return routes[i].ID < routes[j].ID })
	for i := range routes {
		r := &routes[i]
		g := GroupOfRoute(r.TenantID, t.groups)
		switch r.Kind {
		case KindHTTP:
			host := strings.ToLower(r.Hostname)
			if t.http[g] == nil {
				t.http[g] = map[string][]*Route{}
			}
			if slices.ContainsFunc(t.http[g][host], func(o *Route) bool { return o.PathPrefix == r.PathPrefix }) {
				t.Problems[r.ID] = "Hostname und Pfad gibt es schon"
				continue
			}
			// A hostname answers on one address group only.
			if other := t.hostGroup(host); other != g && other != "-" {
				t.Problems[r.ID] = "Der Hostname gehört schon zu einem anderen Mandanten"
				continue
			}
			t.http[g][host] = append(t.http[g][host], r)
			if r.TLS {
				hosts[host] = true
			}
		case KindTCP:
			if slices.Contains(reserved, r.EntryPort) {
				t.Problems[r.ID] = fmt.Sprintf("Port %d gehört CON10ER Edge oder dem Server", r.EntryPort)
				continue
			}
			if t.tcp[g] == nil {
				t.tcp[g] = map[int]*Route{}
			}
			if _, ok := t.tcp[g][r.EntryPort]; ok {
				t.Problems[r.ID] = fmt.Sprintf("Port %d ist auf dieser IP schon belegt", r.EntryPort)
				continue
			}
			t.tcp[g][r.EntryPort] = r
			if r.TLS && r.Hostname != "" {
				hosts[strings.ToLower(r.Hostname)] = true
			}
		}
	}
	for _, m := range t.http {
		for h := range m {
			sort.SliceStable(m[h], func(i, j int) bool { return len(m[h][i].PathPrefix) > len(m[h][j].PathPrefix) })
			// As with GateControl the route without path carries the options
			// of the hostname: TLS, redirect and HSTS always, login and IP
			// allow list when the path route has none of its own.
			main := m[h][len(m[h])-1]
			if main.PathPrefix != "" {
				continue
			}
			for _, r := range m[h][:len(m[h])-1] {
				r.TLS, r.RedirectHTTPS, r.HSTS = main.TLS, main.RedirectHTTPS, main.HSTS
				if r.Login.Method == LoginNone && main.Login.Method != LoginNone {
					r.Login = main.Login
					r.Login.From = main.ID
				}
				if len(r.IPAllow) == 0 {
					r.IPAllow = main.IPAllow
				}
			}
		}
	}
	t.addAliases(hosts)
	for h := range hosts {
		t.Hosts = append(t.Hosts, h)
	}
	sort.Strings(t.Hosts)
	return t
}

// addAliases registers the aliases of routes without path: a redirect entry
// or copies of all routes of the main hostname (path routes included). An
// alias that is a hostname of its own or another alias is left out.
func (t *Table) addAliases(hosts map[string]bool) {
	type alias struct {
		group, host string
		main        *Route
	}
	var list []alias
	for g, m := range t.http {
		for h, rs := range m {
			main := rs[len(rs)-1]
			if main.PathPrefix != "" || len(main.Aliases) == 0 || main.Hostname != h && strings.ToLower(main.Hostname) != h {
				continue
			}
			for _, a := range main.Aliases {
				list = append(list, alias{group: g, host: strings.ToLower(a), main: main})
			}
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].main.ID+list[i].host < list[j].main.ID+list[j].host })
	for _, a := range list {
		if t.hostGroup(a.host) != "-" {
			t.Problems[a.main.ID] = "Der Zusatzname " + a.host + " ist schon vergeben"
			continue
		}
		mainHost := strings.ToLower(a.main.Hostname)
		var entries []*Route
		if a.main.RedirectAliases {
			r := *a.main
			r.Aliases, r.RedirectTo, r.Login, r.IPAllow = nil, mainHost, Login{}, nil
			entries = []*Route{&r}
		} else {
			for _, src := range t.http[a.group][mainHost] {
				r := *src
				r.Aliases = nil
				entries = append(entries, &r)
			}
		}
		t.http[a.group][a.host] = entries
		if a.main.TLS {
			hosts[a.host] = true
		}
	}
}

// hostGroup returns the group a hostname is served in ("-" for none).
func (t *Table) hostGroup(host string) string {
	for g, m := range t.http {
		if len(m[host]) > 0 {
			return g
		}
	}
	return "-"
}

// Group returns the address group of a local address.
func (t *Table) Group(local netip.Addr) string {
	if g, ok := t.groupOf[local.Unmap()]; ok {
		return g
	}
	return ServerGroup
}

// TenantAddrs returns the addresses of the tenant groups.
func (t *Table) TenantAddrs() map[string][]netip.Addr { return t.groups }

// MatchPrefix reports whether path is below prefix at a segment boundary:
// /api matches /api and /api/x, not /apix.
func MatchPrefix(prefix, path string) bool {
	if prefix == "" {
		return true
	}
	return path == prefix || strings.HasPrefix(path, strings.TrimSuffix(prefix, "/")+"/")
}

// HTTP finds the route of a request that arrived on the local address
// local: the route of the hostname with the longest matching path prefix.
func (t *Table) HTTP(local netip.Addr, host, path string) *Route {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, r := range t.http[t.Group(local)][host] {
		if MatchPrefix(r.PathPrefix, path) {
			return r
		}
	}
	return nil
}

// HasHost reports whether a hostname has a route on the local address.
func (t *Table) HasHost(local netip.Addr, host string) bool {
	return len(t.http[t.Group(local)][strings.ToLower(host)]) > 0
}

// TCP finds the TCP route of a port on the local address.
func (t *Table) TCP(local netip.Addr, port int) *Route {
	return t.tcp[t.Group(local)][port]
}

// TCPPorts returns the ports of the TCP routes per address group.
func (t *Table) TCPPorts() map[string][]int {
	out := map[string][]int{}
	for g, m := range t.tcp {
		for p := range m {
			out[g] = append(out[g], p)
		}
		slices.Sort(out[g])
	}
	return out
}

// Routes returns the routes served (copies).
func (t *Table) Routes() []Route {
	var out []Route
	for _, m := range t.http {
		for _, rs := range m {
			for _, r := range rs {
				out = append(out, *r)
			}
		}
	}
	for _, m := range t.tcp {
		for _, r := range m {
			out = append(out, *r)
		}
	}
	return out
}

// Count returns the number of routes served.
func (t *Table) Count() int {
	n := 0
	for _, m := range t.http {
		for _, rs := range m {
			n += len(rs)
		}
	}
	for _, m := range t.tcp {
		n += len(m)
	}
	return n
}

// StripPath removes the prefix of a route from a request path.
func StripPath(prefix, path string) string {
	rest := strings.TrimPrefix(path, strings.TrimSuffix(prefix, "/"))
	if rest == "" || rest[0] != '/' {
		rest = "/" + rest
	}
	return rest
}
