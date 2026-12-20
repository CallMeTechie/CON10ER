package extscan

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// Runner modes.
const (
	ModeRemote = "remote"
	ModeLocal  = "local"
)

// ScanRunner runs a check: from the vendor's scanning service on the
// internet (Remote) or from the server itself (Local).
type ScanRunner interface {
	Mode() string
	Scan(ctx context.Context, req Request) (Response, error)
}

// Local runs the checks in this process (not from outside).
type Local struct {
	Checker *Checker
}

// Mode returns ModeLocal.
func (l Local) Mode() string { return ModeLocal }

// Scan runs the checks.
func (l Local) Scan(ctx context.Context, req Request) (Response, error) {
	c := l.Checker
	if c == nil {
		c = &Checker{}
	}
	cc := *c
	cc.Mode = ModeLocal
	return cc.Run(ctx, req)
}

// DefaultEndpoint is the scanning service of the vendor.
const DefaultEndpoint = "https://con10er.com/api/scan/external/v1"

// ScanPath is the path below the endpoint that takes a Request.
const ScanPath = "/scans"

// Header names of the remote service.
const (
	HeaderInstallation = "X-CON10ER-Installation"
	HeaderVersion      = "X-CON10ER-Version"
	HeaderIdempotency  = "Idempotency-Key"
)

// MaxResponse bounds the answer of the remote service.
const MaxResponse = 4 << 20

// Remote calls the vendor's scanning service.
type Remote struct {
	// Endpoint (DefaultEndpoint when empty).
	Endpoint string
	// LicenceKey is sent as bearer token, Installation in X-C10-Installation.
	LicenceKey, Installation, Version string
	HTTP                              *http.Client
}

// Mode returns ModeRemote.
func (r Remote) Mode() string { return ModeRemote }

// RemoteError is a refusal of the remote service.
type RemoteError struct {
	Status  int
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *RemoteError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("Prüfdienst: %s (%d %s)", e.Message, e.Status, e.Code)
	}
	return fmt.Sprintf("Prüfdienst antwortet mit %d", e.Status)
}

// ErrNoLicence is returned when the remote service has no key: needs the licence key of the installation.
var ErrNoLicence = errors.New("der Prüfdienst braucht einen Lizenzschlüssel dieser Installation")

// Scan posts the request to the service.
func (r Remote) Scan(ctx context.Context, req Request) (Response, error) {
	if r.LicenceKey == "" {
		return Response{}, ErrNoLicence
	}
	ep := strings.TrimRight(r.Endpoint, "/")
	if ep == "" {
		ep = DefaultEndpoint
	}
	body, err := json.Marshal(req)
	if err != nil {
		return Response{}, err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, ep+ScanPath, bytes.NewReader(body))
	if err != nil {
		return Response{}, err
	}
	hreq.Header.Set("Authorization", "Bearer "+r.LicenceKey)
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("Accept", "application/json")
	if r.Installation != "" {
		hreq.Header.Set(HeaderInstallation, r.Installation)
	}
	if r.Version != "" {
		hreq.Header.Set(HeaderVersion, r.Version)
		hreq.Header.Set("User-Agent", "con10er/"+r.Version)
	}
	hreq.Header.Set(HeaderIdempotency, newID())
	cl := r.HTTP
	if cl == nil {
		cl = &http.Client{Timeout: 5 * time.Minute}
	}
	res, err := cl.Do(hreq) //nolint:gosec // G704: the endpoint comes from the configuration
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return Response{}, errors.New("der Prüfdienst antwortet nicht (Zeitüberschreitung)")
		}
		return Response{}, fmt.Errorf("der Prüfdienst ist nicht erreichbar: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, MaxResponse+1))
	if err != nil {
		return Response{}, err
	}
	if len(raw) > MaxResponse {
		return Response{}, errors.New("die Antwort des Prüfdienstes ist zu groß")
	}
	if res.StatusCode != http.StatusOK {
		re := &RemoteError{Status: res.StatusCode}
		var wrap struct {
			Error RemoteError `json:"error"`
		}
		if json.Unmarshal(raw, &wrap) == nil {
			re.Code, re.Message = wrap.Error.Code, wrap.Error.Message
		}
		return Response{}, re
	}
	var out Response
	if err := json.Unmarshal(raw, &out); err != nil {
		return Response{}, fmt.Errorf("die Antwort des Prüfdienstes ist kein gültiges JSON: %w", err)
	}
	if out.SchemaVersion != SchemaVersion {
		return Response{}, fmt.Errorf("unbekannte Version der Antwort: %q", out.SchemaVersion)
	}
	if out.Scanner.Mode == "" {
		out.Scanner.Mode = ModeRemote
	}
	// Only results for the requested domains are taken.
	want := map[string]bool{}
	for _, d := range req.Domains {
		want[strings.ToLower(d)] = true
	}
	kept := out.Results[:0]
	for _, x := range out.Results {
		if want[strings.ToLower(x.Domain)] {
			fill(&x)
			kept = append(kept, x)
		}
	}
	out.Results = kept
	return out, nil
}

// fill sets empty lists so that a report always has the same shape, and
// derives findings and grade when the service left them out.
func fill(r *Report) {
	if r.Ports == nil {
		r.Ports = []PortResult{}
	}
	if r.Headers == nil {
		r.Headers = []HeaderResult{}
	}
	if r.Findings == nil {
		r.Findings = []Finding{}
	}
	if r.Addresses == nil {
		r.Addresses = []string{}
	}
	if r.Reasons == nil {
		r.Reasons = []string{}
	}
	// A service that sends only the facts gets the findings of this package.
	if len(r.Findings) == 0 && r.Error == "" {
		r.Findings = findings(*r)
	}
	if r.Grade == "" && r.Error == "" {
		r.Grade, r.Reasons = Grade(*r)
	}
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---- verification ----

// VerifyPrefix is the name below which the TXT record lives.
const VerifyPrefix = "_con10er-verify."

// VerifyValue is the content of the TXT record for a token.
func VerifyValue(token string) string { return "con10er-verify=" + token }

// TXTResolver looks up TXT records.
type TXTResolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// Verified reports whether domain (or a parent domain) carries the TXT
// record _con10er-verify.<domain> with the token, and on which name it
// was found.
func Verified(ctx context.Context, res TXTResolver, domain, token string) (bool, string) {
	if token == "" {
		return false, ""
	}
	if res == nil {
		res = net.DefaultResolver
	}
	want := VerifyValue(token)
	labels := strings.Split(domain, ".")
	for i := 0; i+1 < len(labels); i++ {
		name := strings.Join(labels[i:], ".")
		recs, err := res.LookupTXT(ctx, VerifyPrefix+name)
		if err != nil {
			continue
		}
		for _, r := range recs {
			if strings.TrimSpace(r) == want {
				return true, name
			}
		}
	}
	return false, ""
}

// NewToken returns a new verification token.
func NewToken() string { return newID() }
