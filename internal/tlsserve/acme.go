package tlsserve

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/acme"

	"github.com/callmetechie/con10er/internal/store"
)

// acmeIssuer obtains certificates with the HTTP-01 challenge only (no
// TLS-ALPN-01 attempts that would count as failed validations) and keeps
// account key and certificate encrypted in the database.
type acmeIssuer struct {
	m *Manager
	s Settings

	mu     sync.Mutex
	cert   *tls.Certificate
	tokens map[string]string // challenge path → key authorization
}

const cacheAAD = "tls/acme-cache/"

func (m *Manager) newACME(ctx context.Context, s Settings) *acmeIssuer {
	a := &acmeIssuer{m: m, s: s, tokens: map[string]string{}}
	if c, err := a.load(ctx); err == nil {
		a.cert = c
	}
	return a
}

func (a *acmeIssuer) current() *tls.Certificate {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cert
}

func (a *acmeIssuer) serveChallenge(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	v, ok := a.tokens[r.URL.Path]
	a.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write([]byte(v))
}

// certKey names the cached certificate: the directory and the domains.
func (a *acmeIssuer) certKey() string {
	sum := sha256.Sum256([]byte(a.s.DirectoryURL() + "|" + strings.Join(a.s.ACMEDomains, ",")))
	return "cert:" + hex.EncodeToString(sum[:8])
}

func (a *acmeIssuer) accountKey() string {
	sum := sha256.Sum256([]byte(a.s.DirectoryURL()))
	return "account:" + hex.EncodeToString(sum[:8])
}

func (a *acmeIssuer) get(ctx context.Context, key string) ([]byte, error) {
	if a.m.o.DB == nil {
		return nil, store.ErrNotFound
	}
	v, err := a.m.o.DB.GetACMECache(ctx, key)
	if err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return nil, err
	}
	return a.m.o.Box.Open(raw, cacheAAD+key)
}

func (a *acmeIssuer) put(ctx context.Context, key string, data []byte) error {
	if a.m.o.DB == nil {
		return nil
	}
	return a.m.o.DB.PutACMECache(ctx, key, base64.StdEncoding.EncodeToString(a.m.o.Box.Seal(data, cacheAAD+key)))
}

// load reads the cached certificate (key PEM followed by the chain).
func (a *acmeIssuer) load(ctx context.Context) (*tls.Certificate, error) {
	data, err := a.get(ctx, a.certKey())
	if err != nil {
		return nil, err
	}
	c, err := tls.X509KeyPair(data, data)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (a *acmeIssuer) client(ctx context.Context) (*acme.Client, error) {
	var key crypto.Signer
	if data, err := a.get(ctx, a.accountKey()); err == nil {
		if b, _ := pem.Decode(data); b != nil {
			if k, err := x509.ParseECPrivateKey(b.Bytes); err == nil {
				key = k
			}
		}
	}
	fresh := key == nil
	if fresh {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		der, err := x509.MarshalECPrivateKey(k)
		if err != nil {
			return nil, err
		}
		if err := a.put(ctx, a.accountKey(), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})); err != nil {
			return nil, err
		}
		key = k
	}
	c := &acme.Client{Key: key, DirectoryURL: a.s.DirectoryURL(), HTTPClient: a.m.o.ACMEClient, UserAgent: "con10er"}
	acct := &acme.Account{}
	if a.s.ACMEEmail != "" {
		acct.Contact = []string{"mailto:" + a.s.ACMEEmail}
	}
	if _, err := c.Register(ctx, acct, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return nil, fmt.Errorf("ACME-Konto: %w", err)
	}
	return c, nil
}

// issue requests a new certificate for all domains.
func (a *acmeIssuer) issue(ctx context.Context) (*tls.Certificate, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	c, err := a.client(ctx)
	if err != nil {
		return nil, err
	}
	order, err := c.AuthorizeOrder(ctx, acme.DomainIDs(a.s.ACMEDomains...))
	if err != nil {
		return nil, err
	}
	for _, u := range order.AuthzURLs {
		z, err := c.GetAuthorization(ctx, u)
		if err != nil {
			return nil, err
		}
		if z.Status == acme.StatusValid {
			continue
		}
		var chal *acme.Challenge
		for _, ch := range z.Challenges {
			if ch.Type == "http-01" {
				chal = ch
			}
		}
		if chal == nil {
			return nil, fmt.Errorf("die CA bietet für %s kein HTTP-01 an", z.Identifier.Value)
		}
		resp, err := c.HTTP01ChallengeResponse(chal.Token)
		if err != nil {
			return nil, err
		}
		path := c.HTTP01ChallengePath(chal.Token)
		a.mu.Lock()
		a.tokens[path] = resp
		a.mu.Unlock()
		_, err = c.Accept(ctx, chal)
		if err == nil {
			_, err = c.WaitAuthorization(ctx, z.URI)
		}
		a.mu.Lock()
		delete(a.tokens, path)
		a.mu.Unlock()
		if err != nil {
			return nil, err
		}
	}
	order, err = c.WaitOrder(ctx, order.URI)
	if err != nil {
		return nil, fmt.Errorf("beim Warten auf den Auftrag: %w", err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: a.s.ACMEDomains}, key)
	if err != nil {
		return nil, err
	}
	ders, _, err := c.CreateCertFromOrder(ctx, order, csr, true)
	if err != nil {
		return nil, fmt.Errorf("beim Abholen des Zertifikats: %w", err)
	}
	kder, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder})
	for _, d := range ders {
		data = append(data, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: d})...)
	}
	cert, err := tls.X509KeyPair(data, data)
	if err != nil {
		return nil, err
	}
	if leaf := leafOf(&cert); leaf == nil || !slices.Contains(leaf.DNSNames, a.s.ACMEDomains[0]) {
		return nil, errors.New("die CA lieferte ein unpassendes Zertifikat")
	}
	if err := a.put(context.WithoutCancel(ctx), a.certKey(), data); err != nil {
		return nil, err
	}
	return &cert, nil
}

// acmeLoop obtains the certificate when needed and checks twice a day
// whether it is due for renewal (RenewBefore before expiry).
func (m *Manager) acmeLoop(ctx context.Context) {
	_ = m.ensureCert(ctx, false)
	t := time.NewTicker(12 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = m.ensureCert(ctx, false)
		}
	}
}

// ensureCert issues a certificate when there is none, it is due for
// renewal, or force is set.
func (m *Manager) ensureCert(ctx context.Context, force bool) error {
	m.mu.Lock()
	iss := m.acmeMgr
	if iss == nil || m.cur.Mode != ModeACME {
		m.mu.Unlock()
		return errors.New("ACME ist nicht aktiv")
	}
	if m.issuing {
		m.mu.Unlock()
		return errors.New("eine Ausstellung läuft bereits")
	}
	old := iss.current()
	if !force {
		if leaf := leafOf(old); leaf != nil && leaf.NotAfter.Sub(m.o.Now()) > RenewBefore {
			m.mu.Unlock()
			return nil
		}
	}
	m.issuing = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.issuing = false
		m.mu.Unlock()
	}()
	c, err := iss.issue(ctx)
	if err != nil {
		msg := "Erneuerung fehlgeschlagen: " + friendlyACMEError(err)
		if old == nil {
			msg = "Ausstellung fehlgeschlagen: " + friendlyACMEError(err)
		}
		m.setErr(msg)
		m.event(ctx, store.TLSEventFailed, msg)
		m.o.Log.Warn("ACME certificate", "domains", iss.s.ACMEDomains, "error", err)
		return errors.New(msg)
	}
	iss.mu.Lock()
	iss.cert = c
	iss.mu.Unlock()
	m.mu.Lock()
	m.lastErr = ""
	m.mu.Unlock()
	kind, msg := store.TLSEventIssued, "Zertifikat ausgestellt"
	if old != nil {
		kind, msg = store.TLSEventRenewed, "Zertifikat erneuert"
	}
	if leaf := leafOf(c); leaf != nil {
		msg += " (gültig bis " + leaf.NotAfter.Format("02.01.2006") + ")"
	}
	m.event(ctx, kind, msg)
	m.o.Log.Info("ACME certificate obtained", "domains", iss.s.ACMEDomains)
	return nil
}

// Renew forces a new ACME certificate now.
func (m *Manager) Renew(ctx context.Context) error { return m.ensureCert(ctx, true) }

func friendlyACMEError(err error) string {
	s := err.Error()
	var ae *acme.Error
	if errors.As(err, &ae) && ae.Detail != "" {
		s = ae.Detail
	}
	var oe *acme.OrderError
	if errors.As(err, &oe) {
		s = "Auftrag " + oe.Status
	}
	low := strings.ToLower(s)
	switch {
	case strings.Contains(low, "connection refused"), strings.Contains(low, "timeout during connect"),
		strings.Contains(low, "fetching http"), strings.Contains(low, "connection reset"):
		return "Port 80 nicht erreichbar (" + truncate(s, 160) + ")"
	case strings.Contains(low, "nxdomain"), strings.Contains(low, "no valid a records"), strings.Contains(low, "dns problem"):
		return "DNS zeigt nicht auf diesen Server (" + truncate(s, 160) + ")"
	case strings.Contains(low, "ratelimit"), strings.Contains(low, "rate limit"):
		return "Ratenlimit der CA erreicht (" + truncate(s, 160) + ")"
	}
	return truncate(s, 200)
}

func truncate(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
