package license

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"time"
)

// States of a licence.
const (
	// StateNone: no key, Community.
	StateNone = "none"
	// StateValid: verified token, not expired.
	StateValid = "valid"
	// StateGrace: the licence lapsed (no successful check, licence end),
	// its features stay until GraceUntil.
	StateGrace = "grace"
	// StateExpired: the grace period is over, Community values apply.
	StateExpired = "expired"
	// StateInvalid: ACTIV.8 answered license_invalid, Community values apply.
	StateInvalid = "invalid"
	// StateUnverified: a token is stored but could not be verified (no
	// JWKS yet), Community values apply until it can be.
	StateUnverified = "unverified"
)

// Reasons of a lapse.
const (
	ReasonTokenExpired   = "token_expired"   // no successful online check
	ReasonLicenceExpired = "licence_expired" // licence end (lat) reached
)

// Settings keys.
const (
	stateKey = "license.state"
	// filesKey keeps the EOL file and when public keys were uploaded; it
	// survives removing the licence.
	filesKey = "license.files"
	keyKey   = "license.key"
	keyAAD   = "license-key"
)

// Store keeps the state (settings table).
type Store interface {
	LookupSetting(ctx context.Context, key string) (string, bool, error)
	SetSetting(ctx context.Context, key, value string) error
	DeleteSetting(ctx context.Context, key string) error
}

// Sealer encrypts the key (the server's secrets box).
type Sealer interface {
	Seal(plaintext []byte, aad string) []byte
	Open(sealed []byte, aad string) ([]byte, error)
}

// Event is a notification of the licence (expiry, grace, invalid).
type Event struct {
	Name     string // license.expiring, license.grace, license.expired, license.invalid
	Severity string // info, warning, error
	Title    string
	Body     string
}

// Notification events.
const (
	EventExpiring = "license.expiring"
	EventGrace    = "license.grace"
	EventExpired  = "license.expired"
	EventInvalid  = "license.invalid"
)

// Config configures a Manager.
type Config struct {
	// BaseURL of ACTIV.8 (default DefaultBaseURL).
	BaseURL string
	// HTTP is the client for ACTIV.8 (default: 20 s timeout).
	HTTP *http.Client
	// Store and Sealer keep the state and the encrypted key.
	Store  Store
	Sealer Sealer
	// InstallationID returns the stable ID this installation is bound to.
	InstallationID func(ctx context.Context) (string, error)
	// DeviceName is shown in the customer's device list (e.g. the host name).
	DeviceName string
	// JWKSCachePath keeps the JWKS on disk for the offline case.
	JWKSCachePath string
	// Now replaces the clock (tests).
	Now func() time.Time
	// Notify receives expiry and grace events.
	Notify func(ctx context.Context, e Event)
	Logger *slog.Logger
	// Override replaces the limits (tests and development).
	Override LicenseLimits
}

// persisted is stored as JSON under license.state.
type persisted struct {
	KeyMasked      string            `json:"keyMasked,omitempty"`
	Token          string            `json:"token,omitempty"`
	Offline        bool              `json:"offline,omitempty"`
	Info           *Info             `json:"info,omitempty"`
	ActivatedAt    time.Time         `json:"activatedAt,omitzero"`
	LastCheckAt    time.Time         `json:"lastCheckAt,omitzero"`
	LastCheckOK    time.Time         `json:"lastCheckOk,omitzero"`
	LastError      string            `json:"lastError,omitempty"`
	NextCheckAt    time.Time         `json:"nextCheckAt,omitzero"`
	Invalid        bool              `json:"invalid,omitempty"`
	InvalidAt      time.Time         `json:"invalidAt,omitzero"`
	InvalidMessage string            `json:"invalidMessage,omitempty"`
	Notified       map[string]string `json:"notified,omitempty"`
	// Plugins are the add-ons of the last successful validation.
	Plugins []pluginState `json:"plugins,omitempty"`
}

// filesState is stored as JSON under license.files.
type filesState struct {
	EOLToken       string    `json:"eolToken,omitempty"`
	EOLSource      string    `json:"eolSource,omitempty"` // online or upload
	EOLAt          time.Time `json:"eolAt,omitzero"`
	EOLLastFetch   time.Time `json:"eolLastFetch,omitzero"`
	EOLNextFetch   time.Time `json:"eolNextFetch,omitzero"`
	KeysUploadedAt time.Time `json:"keysUploadedAt,omitzero"`
}

// EOL sources.
const (
	EOLSourceOnline = "online"
	EOLSourceUpload = "upload"
)

// Manager keeps the licence of this installation.
type Manager struct {
	cfg    Config
	client *Client
	ver    *Verifier

	mu     sync.Mutex
	loaded bool
	st     persisted
	hasKey bool
	claims *Claims // authentic claims of st.Token (nil: none or not verified)
	// pluginClaims are the authentic claims of st.Plugins[i].Token.
	pluginClaims  map[int]*Claims
	pluginKeys    []string
	pluginKeysErr error
	files         filesState
	eol           *EOLClaims // verified claims of files.EOLToken
	checking      bool
}

// New returns a manager; Load reads the stored state.
func New(cfg Config) *Manager {
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	base := strings.TrimRight(cfg.BaseURL, "/")
	m := &Manager{cfg: cfg, client: &Client{BaseURL: base, HTTP: cfg.HTTP}}
	m.ver = &Verifier{JWKSURL: base + "/v/" + VendorSlug + "/keys", Issuer: Issuer, Product: ProductSlug, HTTP: cfg.HTTP,
		CachePath: cfg.JWKSCachePath, Now: cfg.Now}
	return m
}

func (m *Manager) now() time.Time {
	if m.cfg.Now != nil {
		return m.cfg.Now().UTC()
	}
	return time.Now().UTC()
}

// Fingerprint returns the installation ID the licence is bound to.
func (m *Manager) Fingerprint(ctx context.Context) (string, error) {
	if m.cfg.InstallationID == nil {
		return "", errors.New("keine Installations-ID")
	}
	return m.cfg.InstallationID(ctx)
}

// Load reads the stored state and verifies the stored token (JWKS from the
// disk cache or ACTIV.8). It is called lazily by everything else.
func (m *Manager) Load(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loadLocked(ctx)
}

func (m *Manager) loadLocked(ctx context.Context) error {
	if m.loaded {
		return nil
	}
	if m.cfg.Store == nil {
		m.loaded = true
		return nil
	}
	raw, ok, err := m.cfg.Store.LookupSetting(ctx, stateKey)
	if err != nil {
		return err
	}
	m.st = persisted{}
	if ok && raw != "" {
		_ = json.Unmarshal([]byte(raw), &m.st)
	}
	_, m.hasKey, _ = m.cfg.Store.LookupSetting(ctx, keyKey)
	m.pluginKeys, m.pluginKeysErr = m.readPluginKeysLocked(ctx)
	if m.pluginKeysErr != nil {
		m.cfg.Logger.Warn("stored add-on keys not readable", "error", m.pluginKeysErr)
	}
	m.files = filesState{}
	if raw, ok, err := m.cfg.Store.LookupSetting(ctx, filesKey); err == nil && ok && raw != "" {
		_ = json.Unmarshal([]byte(raw), &m.files)
	}
	m.loaded = true
	m.verifyStoredLocked(ctx)
	return nil
}

func (m *Manager) saveFilesLocked(ctx context.Context) error {
	if m.cfg.Store == nil {
		return nil
	}
	raw, err := json.Marshal(m.files)
	if err != nil {
		return err
	}
	return m.cfg.Store.SetSetting(context.WithoutCancel(ctx), filesKey, string(raw))
}

// verifyStoredLocked sets m.claims from the stored token.
func (m *Manager) verifyStoredLocked(ctx context.Context) {
	m.claims = nil
	m.pluginClaims = nil
	m.eol = nil
	if m.files.EOLToken != "" {
		if c, err := m.ver.VerifyEOL(ctx, m.files.EOLToken); err == nil {
			m.eol = c
		} else {
			m.cfg.Logger.Warn("stored EOL file not verified", "error", err)
		}
	}
	if m.st.Token == "" {
		return
	}
	fp, err := m.Fingerprint(ctx)
	if err != nil {
		return
	}
	c, err := m.ver.Verify(ctx, m.st.Token, fp)
	if authentic(err) {
		m.claims = c
	} else {
		m.cfg.Logger.Warn("stored licence token not verified", "error", err)
	}
	m.verifyPluginsLocked(ctx, fp)
}

// authentic reports whether a Verify error still means a genuine token of
// this installation (only its time ran out).
func authentic(err error) bool {
	return err == nil || errors.Is(err, ErrTokenExpired) || errors.Is(err, ErrLicenceExpired)
}

func (m *Manager) saveLocked(ctx context.Context) error {
	if m.cfg.Store == nil {
		return nil
	}
	raw, err := json.Marshal(m.st)
	if err != nil {
		return err
	}
	return m.cfg.Store.SetSetting(context.WithoutCancel(ctx), stateKey, string(raw))
}

func (m *Manager) keyLocked(ctx context.Context) (string, error) {
	if m.cfg.Store == nil || m.cfg.Sealer == nil {
		return "", errors.New("kein Schlüssel gespeichert")
	}
	raw, ok, err := m.cfg.Store.LookupSetting(ctx, keyKey)
	if err != nil {
		return "", err
	}
	if !ok || raw == "" {
		return "", errors.New("kein Schlüssel gespeichert")
	}
	sealed, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return "", err
	}
	b, err := m.cfg.Sealer.Open(sealed, keyAAD)
	if err != nil {
		return "", fmt.Errorf("der Lizenzschlüssel ist nicht lesbar: %w", err)
	}
	return string(b), nil
}

func (m *Manager) storeKeyLocked(ctx context.Context, key string) error {
	if m.cfg.Store == nil || m.cfg.Sealer == nil {
		return errors.New("der Lizenzschlüssel kann nicht verschlüsselt gespeichert werden")
	}
	sealed := m.cfg.Sealer.Seal([]byte(key), keyAAD)
	if err := m.cfg.Store.SetSetting(ctx, keyKey, base64.StdEncoding.EncodeToString(sealed)); err != nil {
		return err
	}
	m.hasKey = true
	return nil
}

// Key returns the stored licence key. The vendor's support API checks the
// licence with it (hand-overs of support requests, 0.6.0); it only travels
// over HTTPS to the shop.
func (m *Manager) Key(ctx context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return "", err
	}
	return m.keyLocked(ctx)
}

// Status describes the licence at a moment.
type Status struct {
	State string
	// Edition is the effective edition (Community once the licence is
	// locked); LicensedEdition the one of the stored licence.
	Edition         string
	LicensedEdition string
	Plan            string
	PlanType        string
	HasKey          bool
	KeyMasked       string
	Offline         bool
	ValidUntil      time.Time // licence end, zero: none
	TokenExpires    time.Time
	LastCheckAt     time.Time
	LastCheckOK     time.Time
	NextCheckAt     time.Time
	LastError       string
	GraceUntil      time.Time // set in StateGrace and StateExpired
	Reason          string
	Message         string // message of ACTIV.8 for license_invalid
	// Values are the effective values; Licensed those of the stored
	// licence (even when locked).
	Values            map[string]int
	Licensed          map[string]int
	MaxActivations    *int
	ActiveActivations *int
	// ActivatedAt is when the key or the offline file was stored.
	ActivatedAt time.Time
	// EOL: verified end-of-life notice of the vendor (nil: none).
	EOL *EOLStatus
	// Keys describes the public keys of ACTIV.8 in use.
	Keys KeyStatus
	// Plugins are the add-ons (scanner modules bought separately or
	// granted by the plan) and the stored add-on keys.
	Plugins []PluginStatus
}

// EOLStatus is a verified EOL notice.
type EOLStatus struct {
	Message map[string]string
	Source  string
	At      time.Time
	// Lifetime reports that this licence is a lifetime licence that keeps
	// running without ACTIV.8.
	Lifetime bool
}

// KeyStatus describes the public keys of ACTIV.8.
type KeyStatus struct {
	Source    string // none, fetched, uploaded
	Kids      []string
	UpdatedAt time.Time
}

// Status returns the current state.
func (m *Manager) Status(ctx context.Context) Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		m.cfg.Logger.Warn("loading licence state failed", "error", err)
	}
	return m.statusLocked()
}

func communityValues() map[string]int {
	out := map[string]int{}
	for _, k := range Keys {
		out[k] = CommunityValue(k)
	}
	return out
}

func (m *Manager) statusLocked() Status {
	now := m.now()
	s := Status{State: StateNone, Edition: EditionCommunity, LicensedEdition: EditionCommunity, HasKey: m.hasKey,
		KeyMasked: m.st.KeyMasked, Offline: m.st.Offline, LastCheckAt: m.st.LastCheckAt, LastCheckOK: m.st.LastCheckOK,
		NextCheckAt: m.st.NextCheckAt, LastError: m.st.LastError, Values: communityValues(), ActivatedAt: m.st.ActivatedAt}
	ki := m.ver.Info()
	s.Keys = KeyStatus{Source: KeySourceNone, Kids: ki.Kids}
	if len(ki.Kids) > 0 {
		// Uploaded keys count until ACTIV.8 answers again; keys from the
		// disk cache without upload were fetched.
		switch up := m.files.KeysUploadedAt; {
		case !up.IsZero() && ki.FetchedAt.Before(up):
			s.Keys.Source, s.Keys.UpdatedAt = KeySourceUploaded, up
		case !ki.FetchedAt.IsZero():
			s.Keys.Source, s.Keys.UpdatedAt = KeySourceFetched, ki.FetchedAt
		default:
			s.Keys.Source, s.Keys.UpdatedAt = KeySourceFetched, ki.FileAt
		}
	}
	if m.eol != nil {
		s.EOL = &EOLStatus{Message: m.eol.Message, Source: m.files.EOLSource, At: m.files.EOLAt}
	}
	if info := m.st.Info; info != nil {
		s.PlanType = info.PlanType
		s.MaxActivations, s.ActiveActivations = info.MaxActivations, info.ActiveActivation
	}
	if m.st.Token == "" && !m.hasKey {
		return s
	}
	c := m.claims
	if c == nil {
		s.State = StateUnverified
		s.Plugins, _ = m.pluginsLocked(s.Values, false)
		return s
	}
	s.Plan = c.PlanSlug()
	s.LicensedEdition = EditionOfPlan(s.Plan)
	if s.LicensedEdition == EditionCommunity && c.Edition != "" {
		s.LicensedEdition = strings.ToLower(c.Edition)
	}
	if s.PlanType == "" {
		switch {
		case c.Offline || c.Lat == 0:
			s.PlanType = "lifetime"
		default:
			s.PlanType = "subscription"
		}
	}
	s.ValidUntil, s.TokenExpires = c.LicenceEnd(), c.Expires()
	s.Licensed = map[string]int{}
	for _, k := range Keys {
		s.Licensed[k] = c.Value(k)
	}
	if m.st.Invalid {
		s.State, s.Message = StateInvalid, m.st.InvalidMessage
		s.Plugins, _ = m.pluginsLocked(s.Values, false)
		return s
	}
	licenceOver := !s.ValidUntil.IsZero() && !s.ValidUntil.After(now)
	// After a verified EOL a lifetime licence runs without ACTIV.8: no
	// online check is needed and a missing check never lets it lapse.
	eolLifetime := m.eol != nil && c.Lat == 0 && s.PlanType == "lifetime"
	if s.EOL != nil {
		s.EOL.Lifetime = eolLifetime
	}
	if !licenceOver && (s.TokenExpires.After(now) || eolLifetime) {
		s.State, s.Edition = StateValid, s.LicensedEdition
		s.Plugins, s.Values = m.pluginsLocked(s.Licensed, true)
		return s
	}
	// Lapsed: the features stay for GracePeriod after the licence was last
	// confirmed (online check, the end of an offline token, licence end).
	confirmed := m.st.LastCheckOK
	if m.st.Offline || confirmed.IsZero() {
		confirmed = s.TokenExpires
	}
	s.Reason = ReasonTokenExpired
	if licenceOver {
		s.Reason = ReasonLicenceExpired
		if s.ValidUntil.Before(confirmed) || m.st.Offline {
			confirmed = s.ValidUntil
		}
	}
	s.GraceUntil = confirmed.Add(GracePeriod)
	if now.Before(s.GraceUntil) {
		s.State, s.Edition = StateGrace, s.LicensedEdition
		s.Plugins, s.Values = m.pluginsLocked(s.Licensed, true)
		return s
	}
	s.State = StateExpired
	s.Plugins, _ = m.pluginsLocked(s.Values, false)
	return s
}

// Limit implements LicenseLimits.
func (m *Manager) Limit(key string) int {
	if m.cfg.Override != nil {
		return m.cfg.Override.Limit(key)
	}
	return m.Status(context.Background()).Values[key]
}

// Has implements LicenseLimits.
func (m *Manager) Has(key string) bool {
	if m.cfg.Override != nil {
		return m.cfg.Override.Has(key)
	}
	return m.Status(context.Background()).Values[key] != 0
}

// Edition returns the effective edition.
func (m *Manager) Edition() string {
	if m.cfg.Override != nil {
		return EditionOperator
	}
	return m.Status(context.Background()).Edition
}

var _ LicenseLimits = (*Manager)(nil)

// ActivationError says why a key or a file was not accepted.
type ActivationError struct {
	Code    string // license_invalid, unavailable, key_format, file_invalid, token_invalid
	Message string
}

func (e *ActivationError) Error() string { return e.Message }

func (m *Manager) device() string { return m.cfg.DeviceName }

// Activate validates key online, verifies the token and stores both. A
// different key stored before is released at ACTIV.8 afterwards.
func (m *Manager) Activate(ctx context.Context, key string) (Status, error) {
	k, ok := NormalizeKey(key)
	if !ok {
		return Status{}, &ActivationError{Code: "key_format", Message: "Der Schlüssel hat nicht die Form " + KeyPrefix + "-XXXX-XXXX-XXXX-XXXX"}
	}
	fp, err := m.Fingerprint(ctx)
	if err != nil {
		return Status{}, err
	}
	m.mu.Lock()
	_ = m.loadLocked(ctx)
	pluginKeys, _ := m.pluginKeysLocked(ctx)
	m.mu.Unlock()
	res, err := m.client.Validate(ctx, k, fp, m.device(), pluginKeys)
	if err != nil {
		var inv *ErrInvalid
		if errors.As(err, &inv) {
			msg := "ACTIV.8 kennt diesen Schlüssel für CON10ER nicht, er ist gesperrt, abgelaufen oder alle Installationen sind belegt"
			if inv.Message != "" {
				msg += " (" + inv.Message + ")"
			}
			return Status{}, &ActivationError{Code: "license_invalid", Message: msg}
		}
		return Status{}, &ActivationError{Code: "unavailable",
			Message: "ACTIV.8 ist nicht erreichbar (" + err.Error() + "). Ohne Internet: signierte Lizenzdatei hochladen."}
	}
	c, err := m.ver.Verify(ctx, res.Token, fp)
	if err != nil {
		return Status{}, &ActivationError{Code: "token_invalid", Message: "Das Lizenz-Token von ACTIV.8 ließ sich nicht prüfen: " + err.Error()}
	}
	plugins, pluginClaims := m.pluginStates(ctx, fp, res.Plugins)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return Status{}, err
	}
	old, _ := m.keyLocked(ctx)
	if err := m.storeKeyLocked(ctx, k); err != nil {
		return Status{}, err
	}
	now := m.now()
	info := res.License
	m.st = persisted{KeyMasked: MaskKey(k), Token: res.Token, Info: &info, ActivatedAt: now, LastCheckAt: now, LastCheckOK: now,
		Notified: map[string]string{}, Plugins: plugins}
	m.st.NextCheckAt = m.nextCheck(now, c)
	m.claims, m.pluginClaims = c, pluginClaims
	if err := m.saveLocked(ctx); err != nil {
		return Status{}, err
	}
	if old != "" && old != k {
		if err := m.client.Deactivate(ctx, old, fp); err != nil {
			m.cfg.Logger.Warn("releasing the previous licence key failed", "error", err)
		}
	}
	return m.statusLocked(), nil
}

// OfflineFile is the signed activation file of ACTIV.8.
type OfflineFile struct {
	Format           string `json:"format"`
	Version          int    `json:"version"`
	Product          string `json:"product"`
	LicenseKeyMasked string `json:"license_key_masked"`
	InstallationID   string `json:"installation_id"`
	IssuedAt         string `json:"issued_at"`
	ExpiresAt        string `json:"expires_at"`
	Kid              string `json:"kid"`
	JWKSURL          string `json:"jwks_url"`
	Token            string `json:"token"`
}

// ImportFile stores a signed offline activation file. Its token is
// verified like any token (with the cached JWKS when there is no internet).
func (m *Manager) ImportFile(ctx context.Context, raw []byte) (Status, error) {
	var f OfflineFile
	if err := json.Unmarshal(raw, &f); err != nil || f.Format != "callmetechie-license-file" || f.Version != 1 || f.Token == "" {
		return Status{}, &ActivationError{Code: "file_invalid", Message: "Das ist keine Lizenzdatei von ACTIV.8 (format callmetechie-license-file, Version 1)"}
	}
	if f.Product != ProductSlug {
		return Status{}, &ActivationError{Code: "file_invalid", Message: "Die Lizenzdatei gehört zum Produkt " + f.Product + ", nicht zu CON10ER"}
	}
	fp, err := m.Fingerprint(ctx)
	if err != nil {
		return Status{}, err
	}
	if f.InstallationID != fp {
		return Status{}, &ActivationError{Code: "file_invalid", Message: "Die Lizenzdatei ist für eine andere Installations-ID ausgestellt"}
	}
	c, err := m.ver.Verify(ctx, f.Token, fp)
	if err != nil || !c.Offline {
		msg := "Die Lizenzdatei ließ sich nicht prüfen"
		if err != nil {
			msg += ": " + err.Error()
		}
		return Status{}, &ActivationError{Code: "token_invalid", Message: msg}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return Status{}, err
	}
	old, _ := m.keyLocked(ctx)
	if m.hasKey && m.cfg.Store != nil {
		if err := m.cfg.Store.DeleteSetting(ctx, keyKey); err != nil {
			return Status{}, err
		}
		m.hasKey = false
	}
	now := m.now()
	m.st = persisted{KeyMasked: f.LicenseKeyMasked, Token: f.Token, Offline: true, ActivatedAt: now, Notified: map[string]string{}}
	m.claims, m.pluginClaims = c, nil
	if err := m.saveLocked(ctx); err != nil {
		return Status{}, err
	}
	if old != "" {
		if err := m.client.Deactivate(ctx, old, fp); err != nil {
			m.cfg.Logger.Warn("releasing the previous licence key failed", "error", err)
		}
	}
	return m.statusLocked(), nil
}

// Remove releases the installation at ACTIV.8 and deletes key and token
// locally; Community applies afterwards. A failed release is returned as
// warning, the key is removed anyway.
func (m *Manager) Remove(ctx context.Context) (warning string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return "", err
	}
	fp, fperr := m.Fingerprint(ctx)
	if key, kerr := m.keyLocked(ctx); kerr == nil && key != "" {
		ferr := fperr
		if ferr == nil {
			ferr = m.client.Deactivate(ctx, key, fp)
		}
		if ferr != nil {
			warning = "Die Installation ließ sich bei ACTIV.8 nicht freigeben (" + ferr.Error() +
				"). Gib sie im Kundenkonto frei, bevor du den Schlüssel woanders einträgst."
		}
	}
	// Add-on keys only count together with the licence: release them too.
	if w := m.releasePluginKeysLocked(ctx, fp); w != "" {
		warning = strings.TrimSpace(warning + " " + w)
	}
	if m.cfg.Store != nil {
		if err := m.cfg.Store.DeleteSetting(ctx, keyKey); err != nil {
			return warning, err
		}
		if err := m.cfg.Store.DeleteSetting(ctx, stateKey); err != nil {
			return warning, err
		}
	}
	m.st, m.claims, m.pluginClaims, m.hasKey = persisted{}, nil, nil, false
	return warning, nil
}

// nextCheck is the time of the next online check after a successful one:
// CheckInterval with jitter, earlier when the token expires before.
func (m *Manager) nextCheck(now time.Time, c *Claims) time.Time {
	jitter := time.Duration(rand.Int64N(int64(2*CheckJitter))) - CheckJitter //nolint:gosec // spreading, not security
	next := now.Add(CheckInterval + jitter)
	if c != nil {
		if exp := c.Expires(); !exp.IsZero() && exp.Add(-time.Hour).Before(next) {
			next = exp.Add(-time.Hour)
		}
	}
	if next.Before(now.Add(5 * time.Minute)) {
		next = now.Add(5 * time.Minute)
	}
	return next
}

// Check validates the stored key online now. Network errors, 429 and 5xx
// change nothing about the features (the stored token keeps working);
// license_invalid locks the Pro functions. Offline licences are not
// checked online.
func (m *Manager) Check(ctx context.Context) (Status, error) {
	m.mu.Lock()
	if err := m.loadLocked(ctx); err != nil {
		m.mu.Unlock()
		return Status{}, err
	}
	if m.checking {
		s := m.statusLocked()
		m.mu.Unlock()
		return s, nil
	}
	key, kerr := m.keyLocked(ctx)
	pluginKeys, _ := m.pluginKeysLocked(ctx)
	if kerr != nil || key == "" || m.st.Offline {
		s := m.statusLocked()
		offline := m.st.Offline
		m.mu.Unlock()
		if offline {
			return s, errors.New("Offline-Lizenz: CON10ER prüft sie nicht online")
		}
		return s, errors.New("kein Lizenzschlüssel eingetragen")
	}
	m.checking = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.checking = false
		m.mu.Unlock()
	}()

	fp, err := m.Fingerprint(ctx)
	if err != nil {
		return m.Status(ctx), err
	}
	res, verr := m.client.Validate(ctx, key, fp, m.device(), pluginKeys)
	var c *Claims
	var plugins []pluginState
	var pluginClaims map[int]*Claims
	if verr == nil {
		var cerr error
		c, cerr = m.ver.Verify(ctx, res.Token, fp)
		if cerr != nil {
			verr = &ErrUnavailable{Err: fmt.Errorf("das Token von ACTIV.8 ist nicht prüfbar: %w", cerr)}
		} else {
			plugins, pluginClaims = m.pluginStates(ctx, fp, res.Plugins)
		}
	} else if m.claims == nil {
		// Retry verifying the stored token (the JWKS may be reachable now).
		m.mu.Lock()
		m.verifyStoredLocked(ctx)
		m.mu.Unlock()
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	m.st.LastCheckAt = now
	var inv *ErrInvalid
	var un *ErrUnavailable
	switch {
	case verr == nil:
		info := res.License
		m.st.Token, m.st.Info, m.st.LastCheckOK, m.st.LastError = res.Token, &info, now, ""
		if m.st.Invalid {
			m.st.Invalid, m.st.InvalidMessage, m.st.InvalidAt = false, "", time.Time{}
			delete(m.st.Notified, EventInvalid)
		}
		m.claims = c
		m.st.Plugins, m.pluginClaims = plugins, pluginClaims
		m.st.NextCheckAt = m.nextCheck(now, c)
	case errors.As(verr, &inv):
		if !m.st.Invalid {
			m.st.InvalidAt = now
		}
		m.st.Invalid, m.st.InvalidMessage, m.st.LastError = true, inv.Message, inv.Error()
		m.st.NextCheckAt = now.Add(CheckInterval)
	default:
		m.st.LastError = verr.Error()
		wait := RetryInterval
		if errors.As(verr, &un) && un.RetryAfter > wait {
			wait = un.RetryAfter
		}
		m.st.NextCheckAt = now.Add(wait)
	}
	if err := m.saveLocked(ctx); err != nil {
		return m.statusLocked(), err
	}
	if verr != nil {
		return m.statusLocked(), verr
	}
	return m.statusLocked(), nil
}

// Due reports whether an online check is due.
func (m *Manager) Due(ctx context.Context) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return false
	}
	return m.hasKey && !m.st.Offline && !m.checking && !m.now().Before(m.st.NextCheckAt)
}

// Notifications sends the events of the current state once each (expiry
// soon, grace period, locked, invalid).
func (m *Manager) Notifications(ctx context.Context) {
	m.mu.Lock()
	if err := m.loadLocked(ctx); err != nil {
		m.mu.Unlock()
		return
	}
	s := m.statusLocked()
	now := m.now()
	var events []Event
	mark := func(name, marker string, e Event) {
		if m.st.Notified == nil {
			m.st.Notified = map[string]string{}
		}
		if m.st.Notified[name] == marker {
			return
		}
		m.st.Notified[name] = marker
		events = append(events, e)
	}
	day := func(t time.Time) string { return t.Format("02.01.2006") }
	switch s.State {
	case StateValid:
		if !s.ValidUntil.IsZero() {
			left := s.ValidUntil.Sub(now)
			if left <= 3*24*time.Hour {
				mark(EventExpiring, "3d:"+day(s.ValidUntil), Event{Name: EventExpiring, Severity: "warning",
					Title: "CON10ER-Lizenz läuft am " + day(s.ValidUntil) + " ab",
					Body:  "Die Lizenz (" + editionName(s.LicensedEdition) + ") endet in weniger als drei Tagen. Verlängere sie im Kundenkonto bei ACTIV.8; danach gelten 14 Tage Kulanz, dann nur noch Community."})
			} else if left <= 14*24*time.Hour {
				mark(EventExpiring, "14d:"+day(s.ValidUntil), Event{Name: EventExpiring, Severity: "info",
					Title: "CON10ER-Lizenz läuft am " + day(s.ValidUntil) + " ab",
					Body:  "Die Lizenz (" + editionName(s.LicensedEdition) + ") endet in weniger als 14 Tagen. Abos verlängern sich mit der nächsten Zahlung; sonst verlängere sie im Kundenkonto bei ACTIV.8."})
			}
		}
	case StateGrace:
		why := "CON10ER konnte die Lizenz seit " + day(s.LastCheckOK) + " nicht online prüfen"
		if s.Reason == ReasonLicenceExpired {
			why = "Die Lizenz ist am " + day(s.ValidUntil) + " abgelaufen"
		} else if s.LastCheckOK.IsZero() {
			why = "Die Lizenz ist nicht mehr bestätigt"
		}
		mark(EventGrace, day(s.GraceUntil), Event{Name: EventGrace, Severity: "warning",
			Title: "CON10ER-Lizenz in der Kulanzzeit bis " + day(s.GraceUntil),
			Body:  why + ". Die Pro-Funktionen bleiben bis " + day(s.GraceUntil) + " nutzbar, danach gilt Community. Container laufen weiter, Daten bleiben."})
	case StateExpired:
		mark(EventExpired, day(s.GraceUntil), Event{Name: EventExpired, Severity: "error",
			Title: "CON10ER-Lizenz abgelaufen: Pro-Funktionen gesperrt",
			Body:  "Die Kulanzzeit endete am " + day(s.GraceUntil) + ". CON10ER läuft als Community weiter; Container laufen weiter, keine Daten gehen verloren. Trag unter Einstellungen › Lizenz einen gültigen Schlüssel ein."})
	case StateInvalid:
		mark(EventInvalid, m.st.InvalidAt.Format(time.RFC3339), Event{Name: EventInvalid, Severity: "error",
			Title: "CON10ER-Lizenz ungültig: Pro-Funktionen gesperrt",
			Body:  "ACTIV.8 meldet die Lizenz als ungültig (gesperrt, abgelaufen, erstattet oder alle Installationen belegt). CON10ER läuft als Community weiter; Container laufen weiter, keine Daten gehen verloren. Sieh im Kundenkonto bei ACTIV.8 nach."})
	}
	if len(events) > 0 {
		if err := m.saveLocked(ctx); err != nil {
			m.cfg.Logger.Warn("storing licence state failed", "error", err)
		}
	}
	m.mu.Unlock()
	if m.cfg.Notify != nil {
		for _, e := range events {
			m.cfg.Notify(ctx, e)
		}
	}
}

func editionName(e string) string {
	switch e {
	case EditionPro:
		return "Pro"
	case EditionProvider:
		return "Provider"
	case EditionOperator:
		return "Betreiber"
	default:
		return "Community"
	}
}

// EditionName returns the display name of an edition.
func EditionName(e string) string { return editionName(e) }

// Run checks online when due and sends notifications until ctx ends.
func (m *Manager) Run(ctx context.Context, tick time.Duration) {
	if tick <= 0 {
		tick = time.Minute
	}
	// Fetch the JWKS at start-up when a token is stored.
	m.mu.Lock()
	_ = m.loadLocked(ctx)
	need := m.st.Token != "" || m.hasKey
	m.mu.Unlock()
	if need {
		if err := m.ver.Refresh(ctx); err != nil {
			m.cfg.Logger.Info("licence JWKS not refreshed", "error", err)
		}
		m.mu.Lock()
		if m.claims == nil {
			m.verifyStoredLocked(ctx)
		}
		m.mu.Unlock()
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		if m.Due(ctx) {
			if _, err := m.Check(ctx); err != nil {
				m.cfg.Logger.Info("licence check", "error", err)
			}
		}
		if m.eolDue(ctx) {
			if err := m.RefreshEOL(ctx); err != nil {
				m.cfg.Logger.Info("EOL check", "error", err)
			}
		}
		m.Notifications(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
