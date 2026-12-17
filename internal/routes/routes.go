// Package routes holds the route model of CON10ER (M25/M26): a hostname
// (with an optional path) or a TCP port, forwarded to a service of a
// project or to the CON10ER web interface. The routes are applied as
// managed routes in GateControl (internal/gatecontrol); without
// GateControl they stay stored and the services are only reachable
// internally.
package routes

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Route kinds.
const (
	KindHTTP = "http"
	KindTCP  = "tcp"
)

// Target kinds: a service of a project (Compose project or Swarm stack) or
// the CON10ER web interface itself.
const (
	TargetService = "service"
	TargetUI      = "ui"
)

// TLS modes of a route. GateControl obtains one certificate per hostname;
// none serves the hostname without TLS. For TCP routes auto means "TLS by
// GateControl" (it terminates TLS with a certificate for the hostname and
// forwards plain TCP); none forwards the connection as it is.
const (
	TLSAuto = "auto"
	TLSNone = "none"
)

// ReservedPorts cannot be the entry port of a TCP route: they belong to
// GateControl (SSH, HTTP, HTTPS, WireGuard).
var ReservedPorts = []int{22, 80, 443, 51820}

// Route is one hostname (and optional path) or TCP port.
type Route struct {
	ID         string
	Kind       string
	Hostname   string
	PathPrefix string
	// EntryPort is the public port of a TCP route on GateControl (unique
	// over all hosts).
	EntryPort  int
	TargetKind string
	Project    string
	Service    string
	Port       int
	TLS        string
	Options    Options
	// RouteLogin switches on the route login of GateControl (route_auth);
	// the login method is set in GateControl.
	RouteLogin bool
	// StripPrefix removes PathPrefix before forwarding (HTTP routes with a
	// path only).
	StripPrefix bool
	Enabled     bool
}

// Options override the defaults for one route.
type Options struct {
	RedirectHTTPS *bool    `json:"redirectHttps,omitempty"`
	HSTS          *bool    `json:"hsts,omitempty"`
	MaxUploadMB   *int     `json:"maxUploadMb,omitempty"`
	IPAllow       []string `json:"ipAllow,omitempty"`
	// BackendHTTPS talks HTTPS to the target (certificate not checked).
	BackendHTTPS bool `json:"backendHttps,omitempty"`
	// WAF switches the web application firewall of GateControl on or off
	// for this route (nil: the default).
	WAF *bool `json:"waf,omitempty"`
	// Aliases are more hostnames of an HTTP route without path (e.g.
	// www.example.de next to example.de). CON10ER Edge serves them with the
	// same target, or with RedirectAliases a permanent redirect (301) to
	// the hostname of the route; each gets its own certificate (HTTP-01).
	Aliases         []string `json:"aliases,omitempty"`
	RedirectAliases bool     `json:"redirectAliases,omitempty"`
}

// MaxAliases limits the additional hostnames of a route.
const MaxAliases = 10

// Defaults apply to every route unless it overrides them.
type Defaults struct {
	RedirectHTTPS bool `json:"redirectHttps"`
	HSTS          bool `json:"hsts"`
	// MaxUploadMB limits request bodies (0: no limit).
	MaxUploadMB int `json:"maxUploadMb"`
	// WAF of GateControl for public HTTP routes (needs the license value waf).
	WAF bool `json:"waf"`
}

// DefaultDefaults are the defaults of a new installation.
func DefaultDefaults() Defaults {
	return Defaults{RedirectHTTPS: true, HSTS: true, MaxUploadMB: 0}
}

var (
	labelRE   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	pathRE    = regexp.MustCompile(`^/[A-Za-z0-9._~!$&'()*+,;=:@%/-]*$`)
	projectRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
)

// ValidHostname reports whether h is a lower-case DNS name with at least two labels.
func ValidHostname(h string) bool {
	if len(h) == 0 || len(h) > 253 {
		return false
	}
	labels := strings.Split(h, ".")
	if len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if !labelRE.MatchString(l) {
			return false
		}
	}
	return true
}

// ValidPath reports whether p is a path prefix GateControl accepts: it
// starts with /, is not / itself and has no .. segment.
func ValidPath(p string) bool {
	if p == "" || p == "/" || !pathRE.MatchString(p) || strings.Contains(p, "`") {
		return false
	}
	return !slices.Contains(strings.Split(p, "/"), "..")
}

// Validate checks a route on its own with the ports of GateControl
// reserved (conflicts between routes are checked by the server).
func (r Route) Validate() error { return r.ValidateWith(ReservedPorts) }

// ValidateWith checks a route on its own; reserved are the ports a TCP route
// cannot take (they belong to the entrance).
func (r Route) ValidateWith(reserved []int) error {
	var errs []string
	switch r.Kind {
	case KindHTTP:
		if r.EntryPort != 0 {
			errs = append(errs, "Eingangsport gibt es nur bei TCP-Routen")
		}
		if r.PathPrefix != "" && !ValidPath(r.PathPrefix) {
			errs = append(errs, "Pfad muss mit / beginnen, z. B. /api")
		}
		if r.StripPrefix && r.PathPrefix == "" {
			errs = append(errs, "Den Präfix entfernen geht nur bei Routen mit Pfad")
		}
	case KindTCP:
		if r.EntryPort < 1 || r.EntryPort > 65535 {
			errs = append(errs, "TCP-Routen brauchen einen Eingangsport (1–65535)")
		} else if slices.Contains(reserved, r.EntryPort) {
			ps := make([]string, 0, len(reserved))
			for _, p := range reserved {
				ps = append(ps, strconv.Itoa(p))
			}
			errs = append(errs, fmt.Sprintf("Port %d gehört dem Eingang (gesperrt: %s)", r.EntryPort, strings.Join(ps, ", ")))
		}
		if r.PathPrefix != "" || r.StripPrefix {
			errs = append(errs, "TCP-Routen haben keinen Pfad")
		}
		if r.TargetKind == TargetUI {
			errs = append(errs, "Die CON10ER-Oberfläche ist nur über HTTP erreichbar")
		}
		if r.Options.MaxUploadMB != nil || r.RouteLogin || r.Options.HSTS != nil || r.Options.RedirectHTTPS != nil || r.Options.BackendHTTPS ||
			r.Options.WAF != nil {
			errs = append(errs, "Routen-Login, WAF, HSTS, Umleitung und Upload-Grenze gibt es nur bei HTTP-Routen")
		}
	default:
		errs = append(errs, "Art muss http oder tcp sein")
	}
	if !ValidHostname(r.Hostname) {
		errs = append(errs, "Hostname muss ein Domainname wie app.example.de sein (Kleinbuchstaben)")
	}
	if len(r.Options.Aliases) > 0 || r.Options.RedirectAliases {
		if r.Kind != KindHTTP || r.PathPrefix != "" {
			errs = append(errs, "Zusatznamen gibt es nur bei HTTP-Routen ohne Pfad")
		}
		if len(r.Options.Aliases) > MaxAliases {
			errs = append(errs, fmt.Sprintf("Höchstens %d Zusatznamen", MaxAliases))
		}
		seen := map[string]bool{r.Hostname: true}
		for _, a := range r.Options.Aliases {
			switch {
			case !ValidHostname(a):
				errs = append(errs, "Zusatzname "+a+" ist kein Domainname wie www.example.de")
			case seen[a]:
				errs = append(errs, "Zusatzname "+a+" doppelt oder gleich dem Hostnamen")
			}
			seen[a] = true
		}
	}
	switch r.TargetKind {
	case TargetService:
		if !projectRE.MatchString(r.Project) || !projectRE.MatchString(r.Service) {
			errs = append(errs, "Ziel braucht Projekt und Dienst")
		}
		if r.Port < 1 || r.Port > 65535 {
			errs = append(errs, "Zielport muss zwischen 1 und 65535 liegen")
		}
	case TargetUI:
		if r.Project != "" || r.Service != "" || r.Port != 0 {
			errs = append(errs, "Die CON10ER-Oberfläche als Ziel hat kein Projekt, keinen Dienst und keinen Port")
		}
	default:
		errs = append(errs, "Ziel muss service oder ui sein")
	}
	switch r.TLS {
	case TLSAuto, TLSNone:
	default:
		errs = append(errs, "TLS muss auto oder none sein (Zertifikate holt der Eingang per HTTP-01 pro Hostname)")
	}
	for _, c := range r.Options.IPAllow {
		if _, err := ParseCIDR(c); err != nil {
			errs = append(errs, fmt.Sprintf("IP-Freigabe %q ist keine IP-Adresse oder kein Netz", c))
		}
	}
	if m := r.Options.MaxUploadMB; m != nil && (*m < 0 || *m > 1<<20) {
		errs = append(errs, "Max. Upload muss zwischen 0 (unbegrenzt) und 1048576 MB liegen")
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// ParseCIDR accepts an address or a network.
func ParseCIDR(s string) (netip.Prefix, error) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// CertCovers reports whether a certificate for name (maybe a wildcard) serves host.
func CertCovers(name, host string) bool {
	if name == host {
		return true
	}
	if rest, ok := strings.CutPrefix(name, "*."); ok {
		i := strings.IndexByte(host, '.')
		return i > 0 && host[i+1:] == rest
	}
	return false
}

// BoolOr returns *p, or def when p is nil.
func BoolOr(p *bool, def bool) bool {
	if p != nil {
		return *p
	}
	return def
}
