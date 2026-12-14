package proxy

import (
	"bufio"
	"bytes"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"slices"
	"strings"
	"time"
)

// Certificate is one certificate in an acme.json storage.
type Certificate struct {
	Resolver  string
	Main      string
	SANs      []string
	NotBefore time.Time
	NotAfter  time.Time
	Issuer    string
}

// Names returns the main name and the SANs.
func (c Certificate) Names() []string {
	out := []string{c.Main}
	for _, s := range c.SANs {
		if s != c.Main {
			out = append(out, s)
		}
	}
	return out
}

// Covers reports whether the certificate serves host.
func (c Certificate) Covers(host string) bool {
	return slices.ContainsFunc(c.Names(), func(n string) bool { return certCovers(n, host) })
}

// Account is the ACME account of a resolver.
type Account struct {
	Resolver string
	Email    string
	Status   string
}

type acmeFile map[string]*struct {
	Account *struct {
		Email        string `json:"Email"`
		Registration *struct {
			Body struct {
				Status string `json:"status"`
			} `json:"body"`
		} `json:"Registration"`
	} `json:"Account"`
	Certificates []struct {
		Domain struct {
			Main string   `json:"main"`
			SANs []string `json:"sans"`
		} `json:"domain"`
		Certificate string `json:"certificate"`
	} `json:"Certificates"`
}

// ParseACME reads an acme.json storage. Private keys are never parsed.
func ParseACME(data []byte) ([]Certificate, []Account, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil, nil
	}
	var f acmeFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, nil, err
	}
	var certs []Certificate
	var accounts []Account
	for resolver, r := range f {
		if r == nil {
			continue
		}
		if r.Account != nil {
			a := Account{Resolver: resolver, Email: r.Account.Email}
			if r.Account.Registration != nil {
				a.Status = r.Account.Registration.Body.Status
			}
			accounts = append(accounts, a)
		}
		for _, c := range r.Certificates {
			pemData, err := base64.StdEncoding.DecodeString(c.Certificate)
			if err != nil {
				continue
			}
			block, _ := pem.Decode(pemData)
			if block == nil {
				continue
			}
			x, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				continue
			}
			issuer := x.Issuer.CommonName
			if len(x.Issuer.Organization) > 0 {
				issuer = x.Issuer.Organization[0] + " " + issuer
			}
			certs = append(certs, Certificate{Resolver: resolver, Main: c.Domain.Main, SANs: c.Domain.SANs,
				NotBefore: x.NotBefore.UTC(), NotAfter: x.NotAfter.UTC(), Issuer: strings.TrimSpace(issuer)})
		}
	}
	slices.SortFunc(certs, func(a, b Certificate) int { return strings.Compare(a.Main, b.Main) })
	return certs, accounts, nil
}

// RemoveCertificate drops the certificates whose main name is name from an
// acme.json storage (to make Traefik request a new one).
func RemoveCertificate(data []byte, name string) ([]byte, bool, error) {
	var f map[string]map[string]json.RawMessage
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, false, err
	}
	removed := false
	for _, r := range f {
		raw, ok := r["Certificates"]
		if !ok {
			continue
		}
		var list []map[string]json.RawMessage
		if err := json.Unmarshal(raw, &list); err != nil || list == nil {
			continue
		}
		kept := list[:0]
		for _, c := range list {
			var d struct {
				Main string `json:"main"`
			}
			_ = json.Unmarshal(c["domain"], &d)
			if d.Main == name {
				removed = true
				continue
			}
			kept = append(kept, c)
		}
		b, _ := json.Marshal(kept)
		r["Certificates"] = b
	}
	out, err := json.MarshalIndent(f, "", "  ")
	return out, removed, err
}

// AccessEntry is one request in the access log.
type AccessEntry struct {
	Time       time.Time `json:"time"`
	Status     int       `json:"status"`
	Host       string    `json:"host"`
	Method     string    `json:"method"`
	Path       string    `json:"path"`
	Scheme     string    `json:"scheme"`
	RouteID    string    `json:"routeId"`
	Upstream   string    `json:"upstream"`
	DurationMS int64     `json:"durationMs"`
	ClientIP   string    `json:"clientIp"`
}

// Failure is an error Traefik logged about a certificate.
type Failure struct {
	Time     time.Time
	Resolver string
	Domains  []string
	Message  string
}

type logLine struct {
	// Access log.
	StartUTC         string `json:"StartUTC"`
	DownstreamStatus int    `json:"DownstreamStatus"`
	RequestHost      string `json:"RequestHost"`
	RequestMethod    string `json:"RequestMethod"`
	RequestPath      string `json:"RequestPath"`
	RequestScheme    string `json:"RequestScheme"`
	RouterName       string `json:"RouterName"`
	ServiceAddr      string `json:"ServiceAddr"`
	Duration         int64  `json:"Duration"`
	ClientHost       string `json:"ClientHost"`
	// Traefik log.
	Level        string   `json:"level"`
	Message      string   `json:"message"`
	Msg          string   `json:"msg"`
	Error        string   `json:"error"`
	Time         string   `json:"time"`
	Domains      []string `json:"domains"`
	ProviderName string   `json:"providerName"`
}

// routeIDOf maps a router name (r-<id>@file, r-<id>-http@file) to the route ID.
func routeIDOf(router string) string {
	router, _, _ = strings.Cut(router, "@")
	id, ok := strings.CutPrefix(router, "r-")
	if !ok {
		return ""
	}
	return strings.TrimSuffix(id, "-http")
}

// ParseLogs splits the container output into access log entries and
// certificate failures. Other lines are ignored.
func ParseLogs(r io.Reader) ([]AccessEntry, []Failure, error) {
	var entries []AccessEntry
	var failures []Failure
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Bytes()
		// docker logs with timestamps: "2026-…Z {json}".
		if i := bytes.IndexByte(line, '{'); i > 0 {
			line = line[i:]
		}
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var l logLine
		if json.Unmarshal(line, &l) != nil {
			continue
		}
		if l.RequestMethod != "" {
			t, _ := time.Parse(time.RFC3339Nano, l.StartUTC)
			entries = append(entries, AccessEntry{Time: t.UTC(), Status: l.DownstreamStatus, Host: l.RequestHost,
				Method: l.RequestMethod, Path: l.RequestPath, Scheme: l.RequestScheme, RouteID: routeIDOf(l.RouterName),
				Upstream: l.ServiceAddr, DurationMS: l.Duration / int64(time.Millisecond), ClientIP: l.ClientHost})
			continue
		}
		msg := l.Message
		if msg == "" {
			msg = l.Msg
		}
		if (l.Level == "error" || l.Level == "warn") && strings.Contains(strings.ToLower(msg), "acme") && len(l.Domains) > 0 {
			t, _ := time.Parse(time.RFC3339Nano, l.Time)
			text := msg
			if l.Error != "" {
				text += ": " + l.Error
			}
			failures = append(failures, Failure{Time: t.UTC(), Resolver: strings.TrimSuffix(l.ProviderName, ".acme"),
				Domains: l.Domains, Message: text})
		}
	}
	if err := sc.Err(); err != nil && !errors.Is(err, io.EOF) {
		return entries, failures, err
	}
	return entries, failures, nil
}
