package portcheck

import (
	"cmp"
	"context"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// States of a port.
const (
	// StateFree: nothing holds the port; the deploy can bind it.
	StateFree = "free"
	// StateBusy: something definitely holds the port; the deploy would
	// fail with "address already in use".
	StateBusy = "busy"
	// StateUnknown: the check could not find out (no probe possible).
	StateUnknown = "unknown"
	// StateOwn: a container of the same stack holds it; a redeploy
	// replaces that container.
	StateOwn = "own"
)

// Holder kinds.
const (
	HolderContainer = "container" // another container on the host
	HolderCon10er   = "con10er"   // CON10ER itself (server, Edge, DNS, TCP route)
	HolderProcess   = "process"   // a program outside Docker
	HolderDenied    = "denied"    // the host does not allow the port (rootless engine below 1024)
	HolderFile      = "file"      // another entry of the same Compose file
)

// Hint codes. The interface links each to an anchor of the handbook.
const (
	HintPort53     = "port53"     // systemd-resolved stub, own DNS server
	HintPrivileged = "privileged" // below 1024
	HintUDP        = "udp"        // firewalls must allow UDP; Edge does not forward UDP
	HintEdge       = "edge"       // 80/443 belong to CON10ER Edge on this host
	HintDNS        = "con10er_dns"
	HintCon10er    = "con10er" // another port CON10ER listens on (web interface, TLS, TCP route)
	HintRange      = "range"   // Docker picks one free port of the range
)

// Probe results.
const (
	ProbeDone        = "done"        // every port without container was probed
	ProbeOff         = "off"         // switched off (CON10ER_PORT_PROBE=off)
	ProbeUnsupported = "unsupported" // the runtime of the host cannot be probed
	ProbeFailed      = "failed"      // the host is not reachable or the probe failed
	ProbeNone        = "none"        // nothing to probe
)

// Container is a running container with its published ports.
type Container struct {
	ID      string
	Name    string
	Project string // com.docker.compose.project
	// Role is the label io.con10er.role (server for CON10ER itself).
	Role  string
	Ports []Published
}

// Published is a host port a container holds.
type Published struct {
	HostIP   string
	Port     int
	Protocol string
}

// Reserved is a port CON10ER listens on on this host.
type Reserved struct {
	Port     int
	Protocol string
	// What says which part: server, tls, edge, dns or route.
	What string
}

// Engine is the Docker API of one host.
type Engine interface {
	// Containers returns the running containers with published ports.
	Containers(ctx context.Context) ([]Container, error)
	// Probe publishes the bindings in a short-lived container and returns
	// the error of the engine when it could not bind them (nil: free).
	Probe(ctx context.Context, b []Binding) error
}

// Options steer one check.
type Options struct {
	// Project is the Compose project of the stack: its own containers
	// do not count as conflicts.
	Project string
	// Reserved are the ports of CON10ER when the host is the server's
	// machine (empty otherwise).
	Reserved []Reserved
	// Probe enables the probe container for ports no container holds.
	Probe bool
	// ProbeState replaces ProbeDone/ProbeNone when Probe is false
	// (ProbeOff or ProbeUnsupported).
	ProbeState string
	// Suggest looks for the next free port of every busy port.
	Suggest bool
	// MaxRuns caps the probe containers per check (default 16).
	MaxRuns int
}

// Holder is what holds a port.
type Holder struct {
	Kind      string
	Container *Container
	// What is the part of CON10ER (HolderCon10er) or the service of the
	// other entry (HolderFile).
	What string
}

// Entry is the result of one binding.
type Entry struct {
	Binding
	State      string
	Holder     *Holder
	Hints      []string
	Suggestion int
	// Detail is the message of the engine for busy or unknown ports.
	Detail string
}

// Result is a whole check.
type Result struct {
	Entries []Entry
	// Containers reports that the containers of the host were read.
	Containers bool
	Probe      string
	// Error says why the host could not be checked (empty when it was).
	Error string
}

// Blocking reports whether a port is definitely taken.
func (r Result) Blocking() bool {
	return slices.ContainsFunc(r.Entries, func(e Entry) bool { return e.State == StateBusy })
}

// Busy returns the busy entries.
func (r Result) Busy() []Entry {
	var out []Entry
	for _, e := range r.Entries {
		if e.State == StateBusy {
			out = append(out, e)
		}
	}
	return out
}

// Hints returns the static hints of a binding (independent of the host
// state, except reserved ports of CON10ER).
func Hints(b Binding, reserved []Reserved) []string {
	var out []string
	if b.Port == 53 {
		out = append(out, HintPort53)
	} else if b.Port < 1024 {
		out = append(out, HintPrivileged)
	}
	if b.Protocol == UDP {
		out = append(out, HintUDP)
	}
	if b.PortEnd > 0 {
		out = append(out, HintRange)
	}
	for _, r := range reserved {
		if r.Port == b.Port && r.Protocol == b.Protocol {
			switch r.What {
			case "edge":
				out = append(out, HintEdge)
			case "dns":
				out = append(out, HintDNS)
			default:
				out = append(out, HintCon10er)
			}
			break
		}
	}
	return slices.Compact(out)
}

// Check looks at every binding. eng nil (host not reachable) leaves every
// port unknown with the static hints.
func Check(ctx context.Context, eng Engine, bindings []Binding, o Options) Result {
	res := Result{Probe: ProbeNone, Entries: make([]Entry, len(bindings))}
	if len(bindings) > MaxPorts {
		bindings = bindings[:MaxPorts]
		res.Entries = res.Entries[:MaxPorts]
	}
	for i, b := range bindings {
		res.Entries[i] = Entry{Binding: b, State: StateUnknown, Hints: Hints(b, o.Reserved)}
	}
	// The same socket twice in the request: the second one cannot bind.
	for i := range res.Entries {
		e := &res.Entries[i]
		if e.PortEnd > 0 {
			continue
		}
		for j := range i {
			o := res.Entries[j]
			if o.PortEnd == 0 && o.State != StateBusy && o.Port == e.Port && o.Protocol == e.Protocol && Overlap(o.HostIP, e.HostIP) {
				e.State, e.Holder = StateBusy, &Holder{Kind: HolderFile, What: o.Service}
				break
			}
		}
	}
	if eng == nil {
		res.Probe = ProbeFailed
		return res
	}
	containers, err := eng.Containers(ctx)
	if err != nil {
		res.Probe, res.Error = ProbeFailed, err.Error()
		return res
	}
	res.Containers = true
	var pending []int
	for i := range res.Entries {
		e := &res.Entries[i]
		if e.State == StateBusy {
			continue
		}
		holders := holdersOf(e.Binding, containers)
		if e.PortEnd > 0 {
			// Docker takes any free port of the range.
			if len(holders) >= e.PortEnd-e.Port+1 {
				e.State, e.Holder = StateBusy, holderOf(holders[0], e.Binding, o)
			} else {
				e.State = StateFree
			}
			continue
		}
		if len(holders) == 0 {
			pending = append(pending, i)
			continue
		}
		c := holders[0]
		if o.Project != "" && c.Project == o.Project {
			e.State, e.Holder = StateOwn, &Holder{Kind: HolderContainer, Container: &c}
			continue
		}
		e.State, e.Holder = StateBusy, holderOf(c, e.Binding, o)
	}
	switch {
	case len(pending) == 0:
		res.Probe = ProbeNone
	case !o.Probe:
		res.Probe = cmp.Or(o.ProbeState, ProbeOff)
	default:
		p := &prober{eng: eng, budget: cmp.Or(o.MaxRuns, 16), out: map[int]probeOut{}}
		p.run(ctx, res.Entries, pending)
		res.Probe = ProbeDone
		for _, i := range pending {
			r, ok := p.out[i]
			e := &res.Entries[i]
			if !ok {
				continue
			}
			e.State, e.Detail = r.state, r.detail
			if r.state == StateBusy {
				e.Holder = &Holder{Kind: r.kind}
				if r.kind == HolderProcess {
					if w := reservedWhat(e.Binding, o.Reserved); w != "" {
						e.Holder = &Holder{Kind: HolderCon10er, What: w}
					}
				}
			}
			if r.state == StateUnknown && r.failed {
				res.Probe = ProbeFailed
			}
		}
	}
	if o.Suggest {
		suggest(ctx, eng, &res, containers, o)
	}
	return res
}

func portProto(b Binding) string { return strings.SplitN(b.Key(), "|", 2)[1] }

// holdersOf returns the containers that publish the port of b on an
// overlapping address (for a range: one per port of the range).
func holdersOf(b Binding, cs []Container) []Container {
	var out []Container
	end := max(b.PortEnd, b.Port)
	for p := b.Port; p <= end; p++ {
		for _, c := range cs {
			if slices.ContainsFunc(c.Ports, func(x Published) bool {
				return x.Port == p && x.Protocol == b.Protocol && Overlap(x.HostIP, b.HostIP)
			}) {
				out = append(out, c)
				break
			}
		}
	}
	return out
}

func holderOf(c Container, b Binding, o Options) *Holder {
	if c.Role == "server" {
		return &Holder{Kind: HolderCon10er, Container: &c, What: cmp.Or(reservedWhat(b, o.Reserved), "server")}
	}
	return &Holder{Kind: HolderContainer, Container: &c}
}

func reservedWhat(b Binding, rs []Reserved) string {
	for _, r := range rs {
		if r.Port == b.Port && r.Protocol == b.Protocol {
			return r.What
		}
	}
	return ""
}

type probeOut struct {
	state, kind, detail string
	failed              bool
}

// prober probes the pending entries in as few containers as possible: one
// container with all ports; when the engine names the port it could not
// bind, that one is busy and the rest is probed again; when it does not,
// the set is split in halves.
type prober struct {
	eng    Engine
	budget int
	out    map[int]probeOut
}

func (p *prober) run(ctx context.Context, entries []Entry, idx []int) {
	for len(idx) > 0 {
		if p.budget <= 0 || ctx.Err() != nil {
			for _, i := range idx {
				p.out[i] = probeOut{state: StateUnknown, detail: "nicht geprüft (zu viele Ports belegt)"}
			}
			return
		}
		p.budget--
		bs := make([]Binding, len(idx))
		for k, i := range idx {
			bs[k] = entries[i].Binding
		}
		err := p.eng.Probe(ctx, bs)
		if err == nil {
			for _, i := range idx {
				p.out[i] = probeOut{state: StateFree}
			}
			return
		}
		be, ok := ParseBindError(err.Error())
		if !ok {
			for _, i := range idx {
				p.out[i] = probeOut{state: StateUnknown, detail: err.Error(), failed: true}
			}
			return
		}
		if k := be.match(bs); k >= 0 {
			p.out[idx[k]] = probeOut{state: StateBusy, kind: be.Kind, detail: be.Message}
			idx = slices.Delete(slices.Clone(idx), k, k+1)
			continue
		}
		if len(idx) == 1 {
			p.out[idx[0]] = probeOut{state: StateBusy, kind: be.Kind, detail: be.Message}
			return
		}
		mid := len(idx) / 2
		p.run(ctx, entries, idx[:mid])
		p.run(ctx, entries, idx[mid:])
		return
	}
}

// suggestions per busy entry: the next port above it that is free for all
// protocols the same parameter (or the same port of a service) publishes.
func suggest(ctx context.Context, eng Engine, res *Result, cs []Container, o Options) {
	type group struct {
		ip     string
		port   int
		protos []string
		idx    []int
	}
	groups := map[string]*group{}
	var order []string
	for i, e := range res.Entries {
		if e.PortEnd > 0 {
			continue
		}
		k := e.Param
		if k == "" {
			k = e.Service
		}
		k += "|" + normIP(e.HostIP) + "|" + itoa(e.Port)
		g := groups[k]
		if g == nil {
			g = &group{ip: e.HostIP, port: e.Port}
			groups[k] = g
			order = append(order, k)
		}
		g.protos = append(g.protos, e.Protocol)
		g.idx = append(g.idx, i)
	}
	taken := map[string]bool{}
	for _, e := range res.Entries {
		taken[portProto(e.Binding)] = true
	}
	for _, r := range o.Reserved {
		taken[itoa(r.Port)+"/"+r.Protocol] = true
	}
	for _, k := range order {
		g := groups[k]
		busy := slices.ContainsFunc(g.idx, func(i int) bool { return res.Entries[i].State == StateBusy })
		if !busy {
			continue
		}
		var cands []Binding
		var ports []int
		for p := g.port + 1; p <= 65535 && len(ports) < 8; p++ {
			if g.port >= 1024 && p < 1024 {
				continue
			}
			ok := true
			for _, proto := range g.protos {
				b := Binding{HostIP: g.ip, Port: p, Protocol: proto}
				if taken[itoa(p)+"/"+proto] || len(holdersOf(b, cs)) > 0 {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			ports = append(ports, p)
			for _, proto := range g.protos {
				cands = append(cands, Binding{HostIP: g.ip, Port: p, Protocol: proto})
			}
		}
		if len(ports) == 0 {
			continue
		}
		pick := ports[0]
		if o.Probe {
			es := make([]Entry, len(cands))
			idx := make([]int, len(cands))
			for i, b := range cands {
				es[i], idx[i] = Entry{Binding: b}, i
			}
			p := &prober{eng: eng, budget: 6, out: map[int]probeOut{}}
			p.run(ctx, es, idx)
			pick = 0
			for _, port := range ports {
				free := true
				for i, b := range cands {
					if b.Port == port && p.out[i].state != StateFree {
						free = false
					}
				}
				if free {
					pick = port
					break
				}
			}
		}
		if pick == 0 {
			continue
		}
		for _, proto := range g.protos {
			taken[itoa(pick)+"/"+proto] = true
		}
		for _, i := range g.idx {
			res.Entries[i].Suggestion = pick
		}
	}
}

// Sorted returns the entries ordered by port, protocol and address.
func Sorted(es []Entry) []Entry {
	out := slices.Clone(es)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Port != b.Port {
			return a.Port < b.Port
		}
		if a.Protocol != b.Protocol {
			return a.Protocol < b.Protocol
		}
		return a.HostIP < b.HostIP
	})
	return out
}

func itoa(n int) string { return strconv.Itoa(n) }

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
