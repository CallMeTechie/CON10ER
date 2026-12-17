package monitoring

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/netguard"
)

// Kinds of uptime checks.
const (
	KindHTTP = "http"
	KindTCP  = "tcp"
	KindTLS  = "tls"
)

// ProbeRequest is one run of an uptime check. It is also what the server
// sends to an agent that runs the check as second probe.
type ProbeRequest struct {
	Kind         string `json:"kind"`
	Target       string `json:"target"`
	ExpectStatus string `json:"expectStatus,omitempty"`
	ExpectBody   string `json:"expectBody,omitempty"`
	TimeoutMs    int    `json:"timeoutMs"`
	// AllowInternal lets the check reach private, loopback and metadata
	// addresses (set by a platform administrator for this check).
	AllowInternal bool `json:"allowInternal,omitempty"`
}

// ProbeResult is the outcome of one run.
type ProbeResult struct {
	OK         bool       `json:"ok"`
	LatencyMs  int64      `json:"latencyMs"`
	StatusCode int        `json:"statusCode,omitempty"`
	Error      string     `json:"error,omitempty"`
	TLSExpires *time.Time `json:"tlsExpires,omitempty"`
	// Blocked is set when the target is an internal address.
	Blocked bool `json:"blocked,omitempty"`
}

// ErrInternalTarget is returned when a target points into an internal
// network and the check may not go there.
var ErrInternalTarget = errors.New("interne Adresse (privat, Loopback oder Metadaten): nur ein Plattform-Administrator kann sie für einen Check erlauben")

// ParseTarget checks a target and returns host and port. HTTP checks take
// an http or https URL, TCP and TLS checks host:port (TLS: port 443 if
// missing).
func ParseTarget(kind, target string) (host, port string, err error) {
	target = strings.TrimSpace(target)
	switch kind {
	case KindHTTP:
		u, err := url.Parse(target)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return "", "", errors.New("erwartet eine Adresse mit http:// oder https://")
		}
		if u.User != nil {
			return "", "", errors.New("zugangsdaten in der Adresse sind nicht erlaubt")
		}
		port := u.Port()
		if port == "" {
			port = "80"
			if u.Scheme == "https" {
				port = "443"
			}
		}
		return u.Hostname(), port, nil
	case KindTCP, KindTLS:
		h, p, err := net.SplitHostPort(target)
		if err != nil {
			if kind == KindTLS && !strings.Contains(target, ":") {
				h, p = target, "443"
			} else {
				return "", "", errors.New("erwartet host:port")
			}
		}
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return "", "", errors.New("ungültiger Port")
		}
		if h == "" {
			return "", "", errors.New("host fehlt")
		}
		return h, p, nil
	}
	return "", "", fmt.Errorf("unbekannte Art %q (http, tcp oder tls)", kind)
}

// InternalLiteral reports whether host is an IP address in a network that
// checks may only reach with AllowInternal.
func InternalLiteral(host string) bool {
	a, err := netip.ParseAddr(host)
	if err != nil {
		return strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost")
	}
	blocked, _ := netguard.Classify(a, false)
	return blocked
}

// Policy returns the network policy of a check.
func Policy(host string, allowInternal bool) netguard.Policy {
	if allowInternal {
		return netguard.Policy{AllowPrivate: true, AllowHosts: []string{host}}
	}
	return netguard.Policy{}
}

// Prober runs probes. Resolver is used for name lookups (nil: system).
type Prober struct {
	Resolver netguard.Resolver
	// RootCAs verifies certificates (nil: system pool).
	RootCAs *x509.CertPool
	Now     func() time.Time
}

func (p Prober) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// Probe runs one check.
func (p Prober) Probe(ctx context.Context, req ProbeRequest) ProbeResult {
	host, port, err := ParseTarget(req.Kind, req.Target)
	if err != nil {
		return ProbeResult{Error: err.Error()}
	}
	timeout := time.Duration(req.TimeoutMs) * time.Millisecond
	if timeout <= 0 || timeout > time.Minute {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	d := &netguard.Dialer{Policy: Policy(host, req.AllowInternal), Resolver: p.Resolver, Timeout: timeout}
	start := time.Now()
	var res ProbeResult
	switch req.Kind {
	case KindHTTP:
		res = p.probeHTTP(ctx, d, req, timeout)
	case KindTCP:
		conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
		if err == nil {
			_ = conn.Close()
			res.OK = true
		} else {
			res = failed(err)
		}
	case KindTLS:
		res = p.probeTLS(ctx, d, host, port)
	}
	res.LatencyMs = time.Since(start).Milliseconds()
	return res
}

// failed turns an error of a connection into a result.
func failed(err error) ProbeResult {
	switch {
	case errors.Is(err, netguard.ErrBlocked):
		return ProbeResult{Blocked: true, Error: ErrInternalTarget.Error()}
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded):
		return ProbeResult{Error: "Zeitüberschreitung"}
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return ProbeResult{Error: "Zeitüberschreitung"}
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return ProbeResult{Error: err.Error()}
}

func (p Prober) probeHTTP(ctx context.Context, d *netguard.Dialer, req ProbeRequest, timeout time.Duration) ProbeResult {
	c := d.Client(timeout)
	if t, ok := c.Transport.(*http.Transport); ok && p.RootCAs != nil {
		t.TLSClientConfig = &tls.Config{RootCAs: p.RootCAs, MinVersion: tls.VersionTLS12}
	}
	defer c.CloseIdleConnections()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, req.Target, nil)
	if err != nil {
		return ProbeResult{Error: err.Error()}
	}
	r.Header.Set("User-Agent", "con10er-uptime")
	res, err := c.Do(r)
	if err != nil {
		return failed(err)
	}
	defer func() { _ = res.Body.Close() }()
	out := ProbeResult{StatusCode: res.StatusCode}
	if res.TLS != nil && len(res.TLS.PeerCertificates) > 0 {
		exp := res.TLS.PeerCertificates[0].NotAfter.UTC()
		out.TLSExpires = &exp
	}
	if !StatusMatches(req.ExpectStatus, res.StatusCode) {
		want := req.ExpectStatus
		if want == "" {
			want = "200-399"
		}
		out.Error = fmt.Sprintf("Status %d (erwartet %s)", res.StatusCode, want)
		return out
	}
	if req.ExpectBody != "" {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		if !strings.Contains(string(body), req.ExpectBody) {
			out.Error = "erwarteter Inhalt fehlt in der Antwort"
			return out
		}
	} else {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
	}
	out.OK = true
	return out
}

func (p Prober) probeTLS(ctx context.Context, d *netguard.Dialer, host, port string) ProbeResult {
	raw, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return failed(err)
	}
	defer func() { _ = raw.Close() }()
	// The certificate is read even when it does not verify, so an expired
	// or wrong certificate is reported with its date; the verification
	// error follows.
	var verifyErr error
	cfg := &tls.Config{ServerName: host, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12, //nolint:gosec // G402: verified below by hand
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("kein Zertifikat")
			}
			opts := x509.VerifyOptions{DNSName: host, Roots: p.RootCAs, Intermediates: x509.NewCertPool(), CurrentTime: p.now()}
			for _, c := range cs.PeerCertificates[1:] {
				opts.Intermediates.AddCert(c)
			}
			_, verifyErr = cs.PeerCertificates[0].Verify(opts)
			return nil
		}}
	conn := tls.Client(raw, cfg)
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if err := conn.HandshakeContext(ctx); err != nil {
		return failed(err)
	}
	cs := conn.ConnectionState()
	exp := cs.PeerCertificates[0].NotAfter.UTC()
	out := ProbeResult{TLSExpires: &exp, OK: true}
	switch {
	case !exp.After(p.now()):
		out.OK, out.Error = false, "Zertifikat ist abgelaufen"
	case verifyErr != nil:
		out.OK, out.Error = false, "Zertifikat ungültig: "+verifyErr.Error()
	}
	return out
}

// StatusMatches checks a status code against an expectation: "" means
// 200–399, else a comma separated list of codes and ranges ("200,204",
// "200-299").
func StatusMatches(expect string, code int) bool {
	expect = strings.TrimSpace(expect)
	if expect == "" {
		return code >= 200 && code < 400
	}
	for part := range strings.SplitSeq(expect, ",") {
		part = strings.TrimSpace(part)
		lo, hi, isRange := strings.Cut(part, "-")
		a, err := strconv.Atoi(strings.TrimSpace(lo))
		if err != nil {
			continue
		}
		b := a
		if isRange {
			if b, err = strconv.Atoi(strings.TrimSpace(hi)); err != nil {
				continue
			}
		}
		if code >= a && code <= b {
			return true
		}
	}
	return false
}

// ValidStatusExpectation reports whether expect can be parsed.
func ValidStatusExpectation(expect string) bool {
	if strings.TrimSpace(expect) == "" {
		return true
	}
	for part := range strings.SplitSeq(expect, ",") {
		lo, hi, isRange := strings.Cut(strings.TrimSpace(part), "-")
		a, err := strconv.Atoi(strings.TrimSpace(lo))
		if err != nil || a < 100 || a > 599 {
			return false
		}
		if isRange {
			b, err := strconv.Atoi(strings.TrimSpace(hi))
			if err != nil || b < a || b > 599 {
				return false
			}
		}
	}
	return true
}
