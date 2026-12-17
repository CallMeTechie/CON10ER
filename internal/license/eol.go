package license

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// End of life (EOL): once the vendor ends the support of CON10ER, ACTIV.8
// publishes a signed EOL file. With a verified EOL file lifetime licences
// keep running without ACTIV.8 (no online check needed, no lapse).

// EOL file and token values of ACTIV.8.
const (
	EOLFormat    = "gatecontrol-eol" // historical identifier, the same for every vendor
	EOLTokenType = "gc-eol+jwt"      //nolint:gosec // token type, not a credential
	// EOLInterval is the time between two EOL fetches; a 404 (not released)
	// is the normal answer.
	EOLInterval = 24 * time.Hour
)

// Errors of the EOL check.
var (
	ErrEOLFile    = errors.New("keine EOL-Datei von ACTIV.8")
	ErrEOLType    = errors.New("EOL-Token: falscher Typ")
	ErrEOLClaims  = errors.New("EOL-Token: Angaben passen nicht zu CON10ER")
	ErrEOLMessage = errors.New("EOL-Token: Hinweistext fehlt")
)

// EOLFile is the answer of GET /v/{vendor}/eol/{product} and the file of the
// customer area.
type EOLFile struct {
	Format  string `json:"format"`
	V       int    `json:"v"`
	Product string `json:"product"`
	Token   string `json:"token"`
}

// EOLClaims are the verified claims of an EOL token.
type EOLClaims struct {
	Iss     string            `json:"iss"`
	Typ     string            `json:"typ"`
	Product string            `json:"product"`
	Scope   string            `json:"scope"`
	Message map[string]string `json:"message"`
}

// ParseEOLFile reads an EOL file and checks its frame (format, version,
// product); the token is verified with VerifyEOL.
func ParseEOLFile(raw []byte) (EOLFile, error) {
	var f EOLFile
	if err := json.Unmarshal(raw, &f); err != nil || f.Format != EOLFormat || f.V != 1 || f.Token == "" {
		return f, fmt.Errorf("%w (format %s, Version 1)", ErrEOLFile, EOLFormat)
	}
	if f.Product != ProductSlug {
		return f, fmt.Errorf("die EOL-Datei gehört zum Produkt %q, nicht zu CON10ER", f.Product)
	}
	return f, nil
}

// VerifyEOL checks an EOL token: alg EdDSA, header typ gc-eol+jwt, signature
// with the vendor's JWKS (key ID from the header), iss, typ "eol", product
// and scope "lifetime", and a message in German and English.
func (v *Verifier) VerifyEOL(ctx context.Context, token string) (*EOLClaims, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return nil, ErrMalformed
	}
	hraw, err1 := base64.RawURLEncoding.DecodeString(parts[0])
	praw, err2 := base64.RawURLEncoding.DecodeString(parts[1])
	sig, err3 := base64.RawURLEncoding.DecodeString(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return nil, ErrMalformed
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
		Typ string `json:"typ"`
	}
	if err := json.Unmarshal(hraw, &header); err != nil {
		return nil, ErrMalformed
	}
	if header.Alg != "EdDSA" {
		return nil, ErrAlgorithm
	}
	if header.Typ != EOLTokenType {
		return nil, ErrEOLType
	}
	key, err := v.key(ctx, header.Kid)
	if err != nil {
		return nil, err
	}
	if len(sig) != ed25519.SignatureSize || !ed25519.Verify(key, []byte(parts[0]+"."+parts[1]), sig) {
		return nil, ErrSignature
	}
	var c EOLClaims
	if err := json.Unmarshal(praw, &c); err != nil {
		return nil, ErrMalformed
	}
	if c.Iss != v.Issuer || c.Typ != "eol" || c.Product != v.Product || c.Scope != "lifetime" {
		return nil, ErrEOLClaims
	}
	if strings.TrimSpace(c.Message["de"]) == "" || strings.TrimSpace(c.Message["en"]) == "" {
		return nil, ErrEOLMessage
	}
	return &c, nil
}

// FetchEOL asks ACTIV.8 for the EOL file of CON10ER. It returns nil without
// error while nothing is released (404).
func (c *Client) FetchEOL(ctx context.Context) (*EOLFile, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		strings.TrimRight(c.BaseURL, "/")+"/v/"+VendorSlug+"/eol/"+ProductSlug, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, &ErrUnavailable{Err: fmt.Errorf("ACTIV.8 nicht erreichbar: %w", err)}
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return nil, &ErrUnavailable{Err: fmt.Errorf("ACTIV.8: Antwort abgebrochen: %w", err)}
	}
	switch resp.StatusCode {
	case http.StatusNotFound:
		return nil, nil //nolint:nilnil // not released is the normal case
	case http.StatusOK:
		f, err := ParseEOLFile(data)
		if err != nil {
			return nil, &ErrUnavailable{Status: resp.StatusCode, Err: err}
		}
		return &f, nil
	default:
		return nil, &ErrUnavailable{Status: resp.StatusCode}
	}
}

// ImportKeys stores an uploaded JWKS file with the public keys of ACTIV.8
// (servers without internet). The keys are added to the cache; the stored
// licence and EOL file are verified again. It returns the key IDs.
func (m *Manager) ImportKeys(ctx context.Context, raw []byte) ([]string, Status, error) {
	kids, err := m.ver.ImportKeys(raw)
	if err != nil {
		return nil, Status{}, &ActivationError{Code: "file_invalid", Message: "Die Schlüsseldatei wurde nicht übernommen: " + err.Error()}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return nil, Status{}, err
	}
	m.files.KeysUploadedAt = m.now()
	if err := m.saveFilesLocked(ctx); err != nil {
		return nil, Status{}, err
	}
	m.verifyStoredLocked(ctx)
	return kids, m.statusLocked(), nil
}

// ImportEOL stores an uploaded EOL file after verifying it.
func (m *Manager) ImportEOL(ctx context.Context, raw []byte) (Status, error) {
	f, err := ParseEOLFile(raw)
	if err != nil {
		return Status{}, &ActivationError{Code: "file_invalid", Message: err.Error()}
	}
	c, err := m.ver.VerifyEOL(ctx, f.Token)
	if err != nil {
		return Status{}, &ActivationError{Code: "token_invalid", Message: "Die EOL-Datei ließ sich nicht prüfen: " + err.Error()}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return Status{}, err
	}
	m.files.EOLToken, m.files.EOLSource, m.files.EOLAt = f.Token, EOLSourceUpload, m.now()
	m.eol = c
	if err := m.saveFilesLocked(ctx); err != nil {
		return Status{}, err
	}
	return m.statusLocked(), nil
}

// RefreshEOL asks ACTIV.8 for an EOL file. Not released (404) is the normal
// answer and no error. A file that does not verify is ignored.
func (m *Manager) RefreshEOL(ctx context.Context) error {
	f, ferr := m.client.FetchEOL(ctx)
	var c *EOLClaims
	if ferr == nil && f != nil {
		var verr error
		if c, verr = m.ver.VerifyEOL(ctx, f.Token); verr != nil {
			ferr = fmt.Errorf("EOL-Datei von ACTIV.8 nicht prüfbar: %w", verr)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return err
	}
	now := m.now()
	m.files.EOLLastFetch = now
	if ferr != nil {
		m.files.EOLNextFetch = now.Add(6 * RetryInterval)
	} else {
		m.files.EOLNextFetch = now.Add(EOLInterval)
		if c != nil && (m.eol == nil || m.files.EOLToken != f.Token) {
			m.files.EOLToken, m.files.EOLSource, m.files.EOLAt = f.Token, EOLSourceOnline, now
			m.eol = c
		}
	}
	if err := m.saveFilesLocked(ctx); err != nil {
		return err
	}
	return ferr
}

// eolDue reports whether the EOL file should be fetched: only installations
// that talk to ACTIV.8 anyway (a key, not offline), once a day.
func (m *Manager) eolDue(ctx context.Context) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return false
	}
	return m.hasKey && !m.st.Offline && !m.now().Before(m.files.EOLNextFetch)
}
