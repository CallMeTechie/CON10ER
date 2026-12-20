// Package extscan checks the public face of a domain: TLS (versions,
// weak cipher suites, certificate chain, expiry, host name, OCSP stapling),
// a small set of TCP ports, the security headers of HTTP, the redirect from
// HTTP to HTTPS and what the server tells about its software. It grades the
// result from A+ to F (see Grade and docs/externer-scan-api.md).
//
// The package has no dependency on the CON10ER server: the CON10ER scanning
// service of the vendor uses the same code (vendored or copied), so that a
// scan from the internet and a scan from a CON10ER server ("local") give
// the same findings. Which domains may be checked is decided by the caller
// (see Verified for the DNS proof).
package extscan

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// SchemaVersion is the version of the JSON contract (Request, Response).
const SchemaVersion = "con10er.external-scan/v1"

// DefaultPorts are the TCP ports checked when a request names none.
var DefaultPorts = []int{21, 22, 23, 25, 80, 443, 2375, 2376, 3306, 5432, 6379, 8080, 8443, 9090, 9100, 27017}

// MaxDomains and MaxPorts bound one request.
const (
	MaxDomains = 20
	MaxPorts   = 32
)

// Severities of findings, highest first.
const (
	SevCritical = "critical"
	SevHigh     = "high"
	SevMedium   = "medium"
	SevLow      = "low"
	SevInfo     = "info"
)

// Areas of findings.
const (
	AreaTLS         = "tls"
	AreaCertificate = "certificate"
	AreaPorts       = "ports"
	AreaHeaders     = "headers"
	AreaHTTP        = "http"
)

// Port risks.
const (
	RiskOK       = "ok"
	RiskReview   = "review"
	RiskHigh     = "high"
	RiskCritical = "critical"
)

// Request asks for a check of domains (the body of the remote service).
type Request struct {
	Domains []string `json:"domains"`
	// Ports to check (DefaultPorts when empty).
	Ports []int `json:"ports,omitempty"`
	// VerifyToken is the token of the installation in the TXT records
	// _con10er-verify.<domain>; the service may check it itself.
	VerifyToken string `json:"verifyToken,omitempty"`
}

// Response is the answer of a check.
type Response struct {
	SchemaVersion string   `json:"schemaVersion"`
	Scanner       Scanner  `json:"scanner"`
	Results       []Report `json:"results"`
}

// Scanner says where a check ran.
type Scanner struct {
	// Mode is remote (the scanning service on the internet) or local (the
	// CON10ER server itself, not from outside).
	Mode     string `json:"mode"`
	Location string `json:"location,omitempty"`
	Version  string `json:"version,omitempty"`
}

// Report is the result for one domain.
type Report struct {
	Domain    string    `json:"domain"`
	Addresses []string  `json:"addresses"`
	CheckedAt time.Time `json:"checkedAt"`
	// Grade is A+, A, B, C, D or F; Reasons explain every cap.
	Grade       string         `json:"grade"`
	Reasons     []string       `json:"reasons"`
	TLS         *TLSInfo       `json:"tls,omitempty"`
	Certificate *CertInfo      `json:"certificate,omitempty"`
	Ports       []PortResult   `json:"ports"`
	Headers     []HeaderResult `json:"headers"`
	Redirect    *RedirectInfo  `json:"redirect,omitempty"`
	// Server and PoweredBy are the software the server names.
	Server    string    `json:"server,omitempty"`
	PoweredBy string    `json:"poweredBy,omitempty"`
	Findings  []Finding `json:"findings"`
	// Error is set when the domain could not be checked at all (no DNS
	// record); Grade is then empty.
	Error string `json:"error,omitempty"`
}

// TLSInfo describes the TLS of port 443.
type TLSInfo struct {
	Reachable bool `json:"reachable"`
	// Versions lists TLS 1.0 … 1.3 and whether the server accepts them.
	Versions []VersionSupport `json:"versions"`
	// WeakCiphers are accepted suites without forward secrecy, with CBC
	// and SHA-1, 3DES or RC4 (TLS 1.2 and older).
	WeakCiphers []string `json:"weakCiphers"`
	Cipher      string   `json:"cipher,omitempty"`
	OCSPStapled bool     `json:"ocspStapled"`
	Error       string   `json:"error,omitempty"`
}

// VersionSupport is one TLS version.
type VersionSupport struct {
	Version   string `json:"version"`
	Supported bool   `json:"supported"`
}

// CertInfo describes the certificate of port 443.
type CertInfo struct {
	Subject       string    `json:"subject"`
	Issuer        string    `json:"issuer"`
	SANs          []string  `json:"sans"`
	NotBefore     time.Time `json:"notBefore"`
	NotAfter      time.Time `json:"notAfter"`
	DaysLeft      int       `json:"daysLeft"`
	Expired       bool      `json:"expired"`
	HostnameMatch bool      `json:"hostnameMatch"`
	ChainValid    bool      `json:"chainValid"`
	ChainError    string    `json:"chainError,omitempty"`
	SelfSigned    bool      `json:"selfSigned"`
	KeyType       string    `json:"keyType,omitempty"`
	KeyBits       int       `json:"keyBits,omitempty"`
	SignatureAlg  string    `json:"signatureAlgorithm,omitempty"`
}

// PortResult is one checked TCP port.
type PortResult struct {
	Port    int    `json:"port"`
	Service string `json:"service"`
	Open    bool   `json:"open"`
	// Risk of the open port: ok, review, high, critical (empty when closed).
	Risk string `json:"risk,omitempty"`
	Note string `json:"note,omitempty"`
}

// HeaderResult is one security header of the HTTPS answer.
type HeaderResult struct {
	Name    string `json:"name"`
	Present bool   `json:"present"`
	OK      bool   `json:"ok"`
	Value   string `json:"value,omitempty"`
	Note    string `json:"note,omitempty"`
}

// RedirectInfo is the answer of port 80.
type RedirectInfo struct {
	HTTPReachable bool   `json:"httpReachable"`
	ToHTTPS       bool   `json:"toHttps"`
	Status        int    `json:"status,omitempty"`
	Location      string `json:"location,omitempty"`
}

// Finding is a problem found.
type Finding struct {
	ID       string `json:"id"`
	Area     string `json:"area"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Why      string `json:"why"`
	Fix      string `json:"fix"`
}

// Checker runs the checks.
type Checker struct {
	// Dial replaces the dialer (tests map addresses to local listeners).
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// Resolve replaces the DNS lookup of a domain.
	Resolve func(ctx context.Context, host string) ([]string, error)
	// RootCAs replaces the system roots (tests).
	RootCAs *x509.CertPool
	// Timeout of one connection (default 5 s).
	Timeout time.Duration
	// Now replaces the clock (tests).
	Now func() time.Time
	// Mode and Location are reported in Scanner.
	Mode, Location, Version string
}

func (c *Checker) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return 5 * time.Second
}

func (c *Checker) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Checker) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()
	if c.Dial != nil {
		return c.Dial(ctx, network, addr)
	}
	var d net.Dialer
	return d.DialContext(ctx, network, addr)
}

func (c *Checker) resolve(ctx context.Context, host string) ([]string, error) {
	if c.Resolve != nil {
		return c.Resolve(ctx, host)
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(ips))
	for _, ip := range ips {
		out = append(out, ip.IP.String())
	}
	return out, nil
}

// ErrInvalidDomain marks a domain that is not a host name.
var ErrInvalidDomain = errors.New("invalid domain")

// NormalizeDomain lower-cases a domain and checks that it is a host name
// (no IP address, no port, at least one dot).
func NormalizeDomain(d string) (string, error) {
	d = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(d)), ".")
	if d == "" || len(d) > 253 || !strings.Contains(d, ".") || net.ParseIP(d) != nil {
		return "", ErrInvalidDomain
	}
	for _, label := range strings.Split(d, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", ErrInvalidDomain
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return "", ErrInvalidDomain
			}
		}
	}
	return d, nil
}

// ValidPorts checks a port list (nil: DefaultPorts).
func ValidPorts(ports []int) ([]int, error) {
	if len(ports) == 0 {
		return slices.Clone(DefaultPorts), nil
	}
	if len(ports) > MaxPorts {
		return nil, fmt.Errorf("at most %d ports", MaxPorts)
	}
	out := slices.Clone(ports)
	for _, p := range out {
		if p < 1 || p > 65535 {
			return nil, fmt.Errorf("invalid port %d", p)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// Run checks all domains of a request.
func (c *Checker) Run(ctx context.Context, req Request) (Response, error) {
	if len(req.Domains) == 0 || len(req.Domains) > MaxDomains {
		return Response{}, fmt.Errorf("1 to %d domains", MaxDomains)
	}
	ports, err := ValidPorts(req.Ports)
	if err != nil {
		return Response{}, err
	}
	out := Response{SchemaVersion: SchemaVersion, Scanner: Scanner{Mode: c.Mode, Location: c.Location, Version: c.Version}}
	for _, d := range req.Domains {
		dn, err := NormalizeDomain(d)
		if err != nil {
			out.Results = append(out.Results, Report{Domain: d, CheckedAt: c.now().UTC(), Error: "Keine gültige Domain", Ports: []PortResult{},
				Headers: []HeaderResult{}, Findings: []Finding{}, Reasons: []string{}, Addresses: []string{}})
			continue
		}
		out.Results = append(out.Results, c.Check(ctx, dn, ports))
	}
	return out, nil
}

// Check checks one domain.
func (c *Checker) Check(ctx context.Context, domain string, ports []int) Report {
	r := Report{Domain: domain, CheckedAt: c.now().UTC(), Ports: []PortResult{}, Headers: []HeaderResult{}, Findings: []Finding{},
		Reasons: []string{}, Addresses: []string{}}
	addrs, err := c.resolve(ctx, domain)
	if err != nil || len(addrs) == 0 {
		r.Error = "Die Domain hat keinen DNS-Eintrag (A/AAAA)"
		return r
	}
	r.Addresses = addrs
	r.Ports = c.checkPorts(ctx, domain, ports)
	r.TLS, r.Certificate = c.checkTLS(ctx, domain)
	r.Redirect = c.checkRedirect(ctx, domain)
	if r.TLS.Reachable {
		c.checkHeaders(ctx, domain, &r)
	}
	r.Findings = findings(r)
	r.Grade, r.Reasons = Grade(r)
	return r
}

// ---- ports ----

type portInfo struct {
	service, risk, note string
}

// portTable classifies the checked ports when they are open.
var portTable = map[int]portInfo{
	21:    {"FTP", RiskHigh, "Anmeldung im Klartext"},
	22:    {"SSH", RiskReview, "für alle offen"},
	23:    {"Telnet", RiskHigh, "Anmeldung im Klartext"},
	25:    {"SMTP", RiskReview, "Mailserver?"},
	80:    {"HTTP", RiskOK, ""},
	443:   {"HTTPS", RiskOK, "erwartet"},
	2375:  {"Docker-API", RiskCritical, "ohne Verschlüsselung – Übernahme des Hosts"},
	2376:  {"Docker-API (TLS)", RiskCritical, "Docker-API aus dem Internet erreichbar"},
	3306:  {"MySQL/MariaDB", RiskCritical, "Datenbank offen"},
	5432:  {"PostgreSQL", RiskCritical, "Datenbank offen"},
	6379:  {"Redis", RiskCritical, "Datenbank offen, oft ohne Anmeldung"},
	8080:  {"HTTP (alternativ)", RiskReview, "Dienst am Proxy vorbei?"},
	8443:  {"HTTPS (alternativ)", RiskReview, "Dienst am Proxy vorbei?"},
	9090:  {"Prometheus", RiskCritical, "Metriken ohne Anmeldung"},
	9100:  {"node-exporter", RiskCritical, "Metriken ohne Anmeldung"},
	27017: {"MongoDB", RiskCritical, "Datenbank offen"},
}

// PortService names the service of a port.
func PortService(p int) string {
	if i, ok := portTable[p]; ok {
		return i.service
	}
	return "TCP " + strconv.Itoa(p)
}

func (c *Checker) checkPorts(ctx context.Context, domain string, ports []int) []PortResult {
	type res struct {
		i    int
		open bool
	}
	out := make([]PortResult, len(ports))
	ch := make(chan res, len(ports))
	sem := make(chan struct{}, 8)
	for i, p := range ports {
		go func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			conn, err := c.dial(ctx, "tcp", net.JoinHostPort(domain, strconv.Itoa(p)))
			if err == nil {
				_ = conn.Close()
			}
			ch <- res{i, err == nil}
		}()
	}
	for range ports {
		x := <-ch
		p := ports[x.i]
		pr := PortResult{Port: p, Service: PortService(p), Open: x.open}
		if x.open {
			info, ok := portTable[p]
			pr.Risk, pr.Note = RiskReview, "unerwartet offen"
			if ok {
				pr.Risk, pr.Note = info.risk, info.note
			}
		}
		out[x.i] = pr
	}
	return out
}

// ---- TLS ----

var tlsVersions = []struct {
	v    uint16
	name string
}{{tls.VersionTLS13, "TLS 1.3"}, {tls.VersionTLS12, "TLS 1.2"}, {tls.VersionTLS11, "TLS 1.1"}, {tls.VersionTLS10, "TLS 1.0"}}

// weakSuites are suites a good server no longer accepts.
var weakSuites = func() []uint16 {
	var out []uint16
	for _, s := range tls.CipherSuites() {
		if strings.Contains(s.Name, "_CBC_SHA") && !strings.HasSuffix(s.Name, "SHA256") && !strings.HasSuffix(s.Name, "SHA384") ||
			strings.HasPrefix(s.Name, "TLS_RSA_") {
			out = append(out, s.ID)
		}
	}
	for _, s := range tls.InsecureCipherSuites() {
		out = append(out, s.ID)
	}
	return out
}()

func (c *Checker) handshake(ctx context.Context, domain string, cfg *tls.Config) (*tls.ConnectionState, error) {
	raw, err := c.dial(ctx, "tcp", net.JoinHostPort(domain, "443"))
	if err != nil {
		return nil, err
	}
	defer func() { _ = raw.Close() }()
	_ = raw.SetDeadline(time.Now().Add(c.timeout()))
	conn := tls.Client(raw, cfg)
	if err := conn.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	st := conn.ConnectionState()
	return &st, nil
}

func (c *Checker) checkTLS(ctx context.Context, domain string) (*TLSInfo, *CertInfo) {
	info := &TLSInfo{Versions: []VersionSupport{}, WeakCiphers: []string{}}
	var state *tls.ConnectionState
	for _, v := range tlsVersions {
		//nolint:gosec // G402: probing which versions the server accepts; the chain is checked below
		cfg := &tls.Config{ServerName: domain, MinVersion: v.v, MaxVersion: v.v, InsecureSkipVerify: true}
		if v.v < tls.VersionTLS12 {
			cfg.CipherSuites = allSuites()
		}
		st, err := c.handshake(ctx, domain, cfg)
		info.Versions = append(info.Versions, VersionSupport{Version: v.name, Supported: err == nil})
		if err == nil && state == nil {
			state = st
		}
		if err != nil && info.Error == "" && v.v == tls.VersionTLS12 && state == nil {
			info.Error = shortErr(err)
		}
	}
	if state == nil {
		if info.Error == "" {
			info.Error = "Port 443 antwortet nicht mit TLS"
		}
		return info, nil
	}
	info.Reachable, info.Error = true, ""
	info.Cipher = tls.CipherSuiteName(state.CipherSuite)
	info.OCSPStapled = len(state.OCSPResponse) > 0
	// Weak suites: offer only weak ones and remove each accepted one.
	remaining := slices.Clone(weakSuites)
	for range 12 {
		if len(remaining) == 0 {
			break
		}
		//nolint:gosec // G402: probing weak suites on purpose
		cfg := &tls.Config{ServerName: domain, MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS12, InsecureSkipVerify: true,
			CipherSuites: remaining}
		st, err := c.handshake(ctx, domain, cfg)
		if err != nil {
			break
		}
		info.WeakCiphers = append(info.WeakCiphers, tls.CipherSuiteName(st.CipherSuite))
		remaining = slices.DeleteFunc(remaining, func(id uint16) bool { return id == st.CipherSuite })
	}
	return info, c.certInfo(domain, state)
}

func allSuites() []uint16 {
	var out []uint16
	for _, s := range tls.CipherSuites() {
		out = append(out, s.ID)
	}
	for _, s := range tls.InsecureCipherSuites() {
		out = append(out, s.ID)
	}
	return out
}

func shortErr(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 && strings.Contains(s, "remote error") {
		return s[i+2:]
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func (c *Checker) certInfo(domain string, st *tls.ConnectionState) *CertInfo {
	if len(st.PeerCertificates) == 0 {
		return nil
	}
	leaf := st.PeerCertificates[0]
	now := c.now()
	ci := &CertInfo{Subject: leaf.Subject.CommonName, Issuer: issuerName(leaf), SANs: slices.Clone(leaf.DNSNames), NotBefore: leaf.NotBefore.UTC(),
		NotAfter: leaf.NotAfter.UTC(), SignatureAlg: leaf.SignatureAlgorithm.String()}
	if ci.SANs == nil {
		ci.SANs = []string{}
	}
	ci.DaysLeft = int(leaf.NotAfter.Sub(now).Hours() / 24)
	ci.Expired = now.After(leaf.NotAfter)
	ci.HostnameMatch = leaf.VerifyHostname(domain) == nil
	ci.SelfSigned = leaf.Subject.String() == leaf.Issuer.String() && leaf.CheckSignatureFrom(leaf) == nil
	ci.KeyType, ci.KeyBits = keyOf(leaf)
	inter := x509.NewCertPool()
	for _, x := range st.PeerCertificates[1:] {
		inter.AddCert(x)
	}
	// The chain is checked at a time inside the validity, so that an
	// expired certificate is reported as expired and not as an untrusted chain.
	at := now
	if ci.Expired || now.Before(leaf.NotBefore) {
		at = leaf.NotAfter.Add(-time.Minute)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: c.RootCAs, Intermediates: inter, CurrentTime: at}); err != nil {
		ci.ChainError = shortErr(err)
	} else {
		ci.ChainValid = true
	}
	return ci
}

func issuerName(cert *x509.Certificate) string {
	org := ""
	if len(cert.Issuer.Organization) > 0 {
		org = cert.Issuer.Organization[0]
	}
	switch {
	case org != "" && cert.Issuer.CommonName != "" && org != cert.Issuer.CommonName:
		return org + " · " + cert.Issuer.CommonName
	case cert.Issuer.CommonName != "":
		return cert.Issuer.CommonName
	}
	return org
}

// ---- HTTP ----

func (c *Checker) httpClient(follow bool) *http.Client {
	tr := &http.Transport{
		DialContext: c.dial,
		//nolint:gosec // G402: the headers are read even from a server with a bad certificate; the chain is checked separately
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS10},
		TLSHandshakeTimeout:   c.timeout(),
		ResponseHeaderTimeout: c.timeout(),
		DisableKeepAlives:     true,
		Proxy:                 nil,
	}
	cl := &http.Client{Transport: tr, Timeout: 3 * c.timeout()}
	cl.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !follow || len(via) >= 3 || req.URL.Scheme != "https" || req.URL.Hostname() != via[0].URL.Hostname() {
			return http.ErrUseLastResponse
		}
		return nil
	}
	return cl
}

func (c *Checker) checkRedirect(ctx context.Context, domain string) *RedirectInfo {
	ri := &RedirectInfo{}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+domain+"/", nil)
	if err != nil {
		return ri
	}
	req.Header.Set("User-Agent", "CON10ER-ExternalScan/1")
	res, err := c.httpClient(false).Do(req) //nolint:gosec // G704: the domain is checked by the caller (managed or verified)
	if err != nil {
		return ri
	}
	_ = res.Body.Close()
	ri.HTTPReachable, ri.Status = true, res.StatusCode
	loc := res.Header.Get("Location")
	ri.Location = loc
	if res.StatusCode >= 300 && res.StatusCode < 400 && strings.HasPrefix(strings.ToLower(loc), "https://") {
		ri.ToHTTPS = true
	}
	return ri
}

// HSTSMinAge is the max-age HSTS needs to count (180 days).
const HSTSMinAge = 15552000

func (c *Checker) checkHeaders(ctx context.Context, domain string, r *Report) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+domain+"/", nil)
	if err != nil {
		return
	}
	req.Header.Set("User-Agent", "CON10ER-ExternalScan/1")
	res, err := c.httpClient(true).Do(req) //nolint:gosec // G704: the domain is checked by the caller (managed or verified)
	if err != nil {
		return
	}
	_ = res.Body.Close()
	r.Headers = EvaluateHeaders(res.Header)
	r.Server = res.Header.Get("Server")
	r.PoweredBy = res.Header.Get("X-Powered-By")
	if v := res.Header.Get("X-AspNet-Version"); v != "" && r.PoweredBy == "" {
		r.PoweredBy = "ASP.NET " + v
	}
}

// Header names in display order.
const (
	HeaderHSTS        = "Strict-Transport-Security"
	HeaderCSP         = "Content-Security-Policy"
	HeaderXCTO        = "X-Content-Type-Options"
	HeaderFrame       = "X-Frame-Options"
	HeaderReferrer    = "Referrer-Policy"
	HeaderPermissions = "Permissions-Policy"
)

// EvaluateHeaders rates the security headers of an HTTPS answer.
func EvaluateHeaders(h http.Header) []HeaderResult {
	out := []HeaderResult{}
	get := func(n string) (string, bool) {
		v, ok := h[http.CanonicalHeaderKey(n)]
		if !ok || len(v) == 0 {
			return "", false
		}
		return strings.TrimSpace(v[0]), true
	}
	// HSTS
	v, ok := get(HeaderHSTS)
	hr := HeaderResult{Name: HeaderHSTS, Present: ok, Value: v}
	switch age := hstsMaxAge(v); {
	case !ok:
		hr.Note = "fehlt · erzwingt HTTPS"
	case age < HSTSMinAge:
		hr.Note = fmt.Sprintf("max-age %d zu kurz (mind. %d)", age, HSTSMinAge)
	default:
		hr.OK = true
	}
	out = append(out, hr)
	csp, cspOK := get(HeaderCSP)
	hr = HeaderResult{Name: HeaderCSP, Present: cspOK, Value: csp, OK: cspOK}
	if !cspOK {
		hr.Note = "fehlt · gegen fremdes Script"
	}
	out = append(out, hr)
	v, ok = get(HeaderXCTO)
	hr = HeaderResult{Name: HeaderXCTO, Present: ok, Value: v, OK: strings.EqualFold(v, "nosniff")}
	if !hr.OK {
		hr.Note = "fehlt · Browser raten den Typ"
	}
	out = append(out, hr)
	v, ok = get(HeaderFrame)
	frameAncestors := strings.Contains(strings.ToLower(csp), "frame-ancestors")
	hr = HeaderResult{Name: HeaderFrame, Present: ok || frameAncestors, Value: v,
		OK: frameAncestors || strings.EqualFold(v, "DENY") || strings.EqualFold(v, "SAMEORIGIN")}
	if !ok && frameAncestors {
		hr.Value = "CSP frame-ancestors"
	}
	if !hr.OK {
		hr.Note = "fehlt · Seite lässt sich einbetten (Clickjacking)"
	}
	out = append(out, hr)
	v, ok = get(HeaderReferrer)
	hr = HeaderResult{Name: HeaderReferrer, Present: ok, Value: v, OK: ok && !strings.EqualFold(v, "unsafe-url")}
	if !hr.OK {
		hr.Note = "fehlt · URLs werden weitergegeben"
	}
	out = append(out, hr)
	v, ok = get(HeaderPermissions)
	hr = HeaderResult{Name: HeaderPermissions, Present: ok, Value: v, OK: ok}
	if !ok {
		hr.Note = "fehlt · Kamera, Mikrofon, Standort nicht gesperrt"
	}
	out = append(out, hr)
	return out
}

func hstsMaxAge(v string) int {
	for _, part := range strings.Split(v, ";") {
		k, val, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), "max-age") {
			n, err := strconv.Atoi(strings.Trim(strings.TrimSpace(val), `"`))
			if err == nil {
				return n
			}
		}
	}
	return 0
}

// versionLeak reports whether a header names a software version.
func versionLeak(v string) bool {
	for i := 0; i+1 < len(v); i++ {
		if (v[i] == '/' || v[i] == ' ') && v[i+1] >= '0' && v[i+1] <= '9' {
			return true
		}
	}
	return false
}
