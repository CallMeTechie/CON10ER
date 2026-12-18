package server

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// Weitergabe an den Hersteller (0.6.0): the operator (the licence holder)
// hands a request to the vendor's support at con10er.com through its
// support API (docs/support-api.md of the shop): POST
// /api/support/escalations with the licence key as bearer token and the
// installation ID, then every minute GET …/updates?since=<cursor> for the
// vendor's answers, which come back into the request here. Follow-ups go to
// POST …/messages. Temporary errors are retried with the same idempotency
// key; a refusal (Community licence, licence inactive) stops the hand-over
// and is shown. Offline installations and Community licences cannot hand
// over: they get the support page, the e-mail address and the support bundle.

// VendorSupportOptions configures hand-overs to the vendor.
type VendorSupportOptions struct {
	// URL is the shop (CON10ER_VENDOR_SUPPORT_URL, default https://con10er.com).
	URL string
	// HTTP replaces the client (tests).
	HTTP *http.Client
	// NoLoop disables sending and fetching in the background (tests).
	NoLoop bool
	// Tick is how often the background loop looks for due work (default 20 s).
	Tick time.Duration
	// Retry is the first wait of the quick retries while the operator waits (default 500 ms).
	Retry time.Duration
	// License replaces the licence of this installation (tests).
	License func(ctx context.Context) (VendorLicense, error)
}

// VendorLicense is what the support API needs of the licence.
type VendorLicense struct {
	Key, Installation          string
	Edition, Plan, State, Mask string
	Offline                    bool
}

// DefaultVendorSupportURL is the shop of CON10ER.
const DefaultVendorSupportURL = "https://con10er.com"

const (
	vendorSupportPage  = "https://con10er.com/de/support"
	vendorSupportMail  = "hello@con10er.com"
	vendorMaxBundle    = 25 << 20
	vendorMaxResponse  = 2 << 20
	vendorMaxDownload  = 30 << 20
	vendorPollDefault  = 60 * time.Second
	vendorClosedPoll   = time.Hour
	vendorRefusedRetry = 6 * time.Hour
)

// far is "never again on its own" for next_at.
var vendorFar = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

type vendorState struct {
	mu      sync.Mutex
	reachAt time.Time
	reachOK bool
	running sync.Mutex // one tick at a time
}

func (h *handlers) vendorOpts() VendorSupportOptions {
	o := h.opts.VendorSupport
	if o.URL == "" {
		o.URL = DefaultVendorSupportURL
	}
	o.URL = strings.TrimRight(o.URL, "/")
	if o.Tick <= 0 {
		o.Tick = 20 * time.Second
	}
	if o.Retry <= 0 {
		o.Retry = 500 * time.Millisecond
	}
	return o
}

func (h *handlers) vendorHost() string {
	if u, err := url.Parse(h.vendorOpts().URL); err == nil {
		return u.Host
	}
	return ""
}

func (h *handlers) vendorHTTP(timeout time.Duration) *http.Client {
	if c := h.vendorOpts().HTTP; c != nil {
		return c
	}
	return &http.Client{Timeout: timeout}
}

// vendorLicense reads the licence key, the installation ID and the edition.
func (h *handlers) vendorLicense(ctx context.Context) (VendorLicense, error) {
	if f := h.vendorOpts().License; f != nil {
		return f(ctx)
	}
	if h.lic == nil {
		return VendorLicense{Edition: license.EditionCommunity, State: license.StateNone}, nil
	}
	s := h.lic.Status(ctx)
	out := VendorLicense{Edition: s.Edition, Plan: s.Plan, State: s.State, Mask: s.KeyMasked, Offline: s.Offline}
	if !s.HasKey {
		return out, nil
	}
	key, err := h.lic.Key(ctx)
	if err != nil {
		return out, err
	}
	inst, err := h.lic.Fingerprint(ctx)
	if err != nil {
		return out, err
	}
	out.Key, out.Installation = key, inst
	return out, nil
}

// vendorEligible says whether the licence allows hand-overs, and why not.
func vendorEligible(l VendorLicense) (bool, string) {
	switch {
	case l.Offline:
		return false, "offline"
	case l.Edition == "" || l.Edition == license.EditionCommunity:
		if l.Key == "" {
			return false, "no_license"
		}
		return false, "community"
	case l.Key == "" || l.Installation == "":
		return false, "no_license"
	case l.State != license.StateValid && l.State != license.StateGrace && l.State != license.StateUnverified:
		return false, "inactive"
	}
	return true, ""
}

func responseHours(edition string) int {
	if edition == license.EditionPro {
		return 8
	}
	return 4
}

// vendorError is an answer of the shop that is not a success.
type vendorError struct {
	Status     int
	Code       string
	Message    string
	SupportURL string
	RetryAfter time.Duration
	Err        error // network
}

func (e *vendorError) Error() string {
	if e.Err != nil {
		return "Hersteller-Support nicht erreichbar: " + e.Err.Error()
	}
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("Hersteller-Support antwortet %d %s", e.Status, e.Code)
}

// temporary errors are retried with the same idempotency key.
func (e *vendorError) temporary() bool {
	return e.Err != nil || e.Status == http.StatusTooManyRequests || e.Status >= 500
}

// apiError turns a refusal into an answer for the operator.
func (e *vendorError) apiError() error {
	status := http.StatusBadGateway
	switch e.Status {
	case http.StatusUnauthorized, http.StatusForbidden:
		status = http.StatusForbidden
	case http.StatusRequestEntityTooLarge:
		status = http.StatusRequestEntityTooLarge
	case http.StatusUnprocessableEntity, http.StatusBadRequest:
		status = http.StatusUnprocessableEntity
	}
	code := e.Code
	if code == "" {
		code = "vendor_unavailable"
	}
	return errStatus(status, code, e.Error())
}

// vendorCall makes one call to the support API.
func (h *handlers) vendorCall(ctx context.Context, lic VendorLicense, method, path string, body []byte, ctype, idem string,
	out any) error {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, method, h.vendorOpts().URL+path, r)
	if err != nil {
		return &vendorError{Err: err}
	}
	req.Header.Set("Authorization", "Bearer "+lic.Key)
	req.Header.Set("X-CON10ER-Installation", lic.Installation)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "CON10ER/"+version.Version)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem)
	}
	res, err := h.vendorHTTP(90 * time.Second).Do(req)
	if err != nil {
		h.vendorReached(false)
		return &vendorError{Err: err}
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, vendorMaxResponse))
	if err != nil {
		h.vendorReached(false)
		return &vendorError{Err: err}
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		h.vendorReached(true)
		if out != nil {
			if err := json.Unmarshal(data, out); err != nil {
				return &vendorError{Status: res.StatusCode, Code: "bad_answer", Message: "Unerwartete Antwort des Hersteller-Supports"}
			}
		}
		return nil
	}
	h.vendorReached(res.StatusCode < 500)
	ve := &vendorError{Status: res.StatusCode}
	var e struct {
		Error      string `json:"error"`
		Message    string `json:"message"`
		SupportURL string `json:"support_url"`
	}
	if json.Unmarshal(data, &e) == nil {
		ve.Code, ve.Message, ve.SupportURL = e.Error, e.Message, e.SupportURL
	}
	if s, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && s > 0 {
		ve.RetryAfter = time.Duration(min(s, 3600)) * time.Second
	}
	return ve
}

func (h *handlers) vendorReached(ok bool) {
	if h.vs == nil {
		return
	}
	h.vs.mu.Lock()
	h.vs.reachOK, h.vs.reachAt = ok, time.Now()
	h.vs.mu.Unlock()
}

// vendorReachable is the state for "Hersteller-Support erreichbar": the
// last call to the shop, or a look at its health check (at most every 5 min).
func (h *handlers) vendorReachable(ctx context.Context) api.VendorSupportReachable {
	if h.vs == nil {
		return api.VendorSupportReachableUnknown
	}
	h.vs.mu.Lock()
	fresh := time.Since(h.vs.reachAt) < 5*time.Minute
	ok := h.vs.reachOK
	h.vs.mu.Unlock()
	if !fresh {
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		ok = false
		if req, err := http.NewRequestWithContext(cctx, http.MethodGet, h.vendorOpts().URL+"/healthz", nil); err == nil {
			if res, err := h.vendorHTTP(5 * time.Second).Do(req); err == nil {
				_ = res.Body.Close()
				ok = res.StatusCode == http.StatusOK
			}
		}
		h.vendorReached(ok)
	}
	if ok {
		return api.VendorSupportReachableOk
	}
	return api.VendorSupportReachableError
}

// ---- payload ----

type escPerson struct {
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
	Org   string `json:"org,omitempty"`
	Role  string `json:"role,omitempty"`
}

type escMessage struct {
	Author escPerson  `json:"author"`
	At     *time.Time `json:"at,omitempty"`
	Text   string     `json:"text"`
}

type escPayload struct {
	Subject            string         `json:"subject"`
	Priority           string         `json:"priority"`
	Topic              string         `json:"topic"`
	Lang               string         `json:"lang"`
	InstallationTicket string         `json:"installation_ticket"`
	Reporter           *escPerson     `json:"reporter,omitempty"`
	Path               []escPerson    `json:"path"`
	Messages           []escMessage   `json:"messages"`
	BundleSummary      map[string]any `json:"bundle_summary,omitempty"`
}

type escCreated struct {
	ID            int64      `json:"id"`
	Number        string     `json:"number"`
	Status        string     `json:"status"`
	ResponseDueAt *time.Time `json:"response_due_at"`
	Duplicate     bool       `json:"duplicate"`
}

type escUpdate struct {
	ID        int64      `json:"id"`
	Type      string     `json:"type"`
	Author    *escPerson `json:"author"`
	Text      string     `json:"text"`
	Status    string     `json:"status"`
	CreatedAt time.Time  `json:"created_at"`
	// RemoteSupport is the vendor's suggestion of a remote_support_request.
	RemoteSupport *struct {
		Mode     string   `json:"mode"`
		Tenants  []string `json:"tenants"`
		Duration string   `json:"duration"`
	} `json:"remote_support"`
	Attachments []struct {
		ID          int64  `json:"id"`
		Filename    string `json:"filename"`
		ContentType string `json:"content_type"`
		Size        int64  `json:"size"`
	} `json:"attachments"`
}

type escUpdates struct {
	ID        int64       `json:"id"`
	Number    string      `json:"number"`
	Status    string      `json:"status"`
	Updates   []escUpdate `json:"updates"`
	Cursor    string      `json:"cursor"`
	PollAfter int         `json:"poll_after_seconds"`
}

var shopRole = map[string]string{store.TicketLevelUser: "user", store.TicketLevelTenant: "tenant_admin",
	store.TicketLevelProvider: "provider", store.TicketLevelServer: "operator"}

// pseudonyms replaces names of people and tenants when they must not go along.
type pseudonyms struct {
	on      bool
	tenants map[string]string
	people  map[string]string
}

func (ps *pseudonyms) tenant(name string) string {
	if !ps.on || name == "" {
		return name
	}
	if v, ok := ps.tenants[name]; ok {
		return v
	}
	v := "Mandant " + string(rune('A'+len(ps.tenants)%26))
	ps.tenants[name] = v
	return v
}

func (ps *pseudonyms) person(name, level, org string) string {
	if !ps.on || name == "" {
		return name
	}
	if v, ok := ps.people[name]; ok {
		return v
	}
	var v string
	switch level {
	case store.TicketLevelUser:
		v = "Benutzer von " + ps.tenant(org)
	case store.TicketLevelTenant:
		v = "Admin von " + ps.tenant(org)
	default:
		v = "Person " + strconv.Itoa(len(ps.people)+1)
	}
	if n := countValues(ps.people, v); n > 0 {
		v += " (" + strconv.Itoa(n+1) + ")"
	}
	ps.people[name] = v
	return v
}

func countValues(m map[string]string, prefix string) int {
	n := 0
	for _, v := range m {
		if strings.HasPrefix(v, prefix) {
			n++
		}
	}
	return n
}

// text replaces every known name in a text.
func (ps *pseudonyms) text(s string) string {
	if !ps.on {
		return s
	}
	keys := make([]string, 0, len(ps.people)+len(ps.tenants))
	for k := range ps.people {
		keys = append(keys, k)
	}
	for k := range ps.tenants {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int { return len(b) - len(a) })
	for _, k := range keys {
		v, ok := ps.people[k]
		if !ok {
			v = ps.tenants[k]
		}
		s = strings.ReplaceAll(s, k, v)
	}
	return s
}

// operatorOrg names the organisation of the operator for the vendor and for lower levels.
func (h *handlers) operatorOrg(ctx context.Context, a *ticketAccess) string {
	if a.lv.provider != nil && slices.Contains(a.lv.levelsOf(a.p.User.ID), store.TicketLevelProvider) {
		return a.lv.provider.Name
	}
	if t, err := h.opts.Store.GetTenant(store.Unscoped(ctx), homeTenant(a.p.User)); err == nil && t.ID != store.DefaultTenantID {
		return t.Name
	}
	if u, err := url.Parse(h.publicURL(ctx)); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return "Betreiber"
}

// bundleSummary is the short version of the support bundle for the vendor's admin.
func (h *handlers) bundleSummary(ctx context.Context) map[string]any {
	s := h.supportStatus(ctx)
	checks := []map[string]string{{"name": "CON10ER-Server", "state": "ok", "detail": s.Version}}
	db := map[string]string{"name": "Datenbank", "state": "ok", "detail": s.Database.Driver}
	if !s.Database.Ok {
		db["state"] = "error"
	}
	checks = append(checks, db)
	if envs, err := h.opts.Store.ListEnvironments(store.Unscoped(ctx)); err == nil && len(envs) > 0 {
		online := 0
		for _, e := range envs {
			if h.describeEnvironment(ctx, e).Status == api.EnvironmentStatusOnline {
				online++
			}
		}
		st := "ok"
		if online < len(envs) {
			st = "warn"
		}
		if online == 0 {
			st = "error"
		}
		checks = append(checks, map[string]string{"name": "Hosts", "state": st, "detail": fmt.Sprintf("%d von %d online", online, len(envs))})
	}
	lic := map[string]string{"name": "Lizenzserver", "state": "ok", "detail": ""}
	switch s.License.Reachable {
	case api.SupportStatusLicenseReachableError:
		lic["state"] = "warn"
	case api.SupportStatusLicenseReachableUnknown:
		lic["state"] = "warn"
		lic["detail"] = "nicht geprüft"
	}
	if s.License.LastCheckOk != nil {
		lic["detail"] = s.License.LastCheckOk.UTC().Format("2006-01-02 15:04 UTC")
	}
	checks = append(checks, lic)
	if s.Disk != nil {
		st := "ok"
		if s.Disk.UsedPercent >= 95 {
			st = "error"
		} else if s.Disk.UsedPercent >= 85 {
			st = "warn"
		}
		checks = append(checks, map[string]string{"name": "Speicher", "state": st, "detail": fmt.Sprintf("%.0f %% belegt", s.Disk.UsedPercent)})
	}
	out := map[string]any{"version": s.Version, "uptime_days": int(time.Since(s.StartedAt).Hours() / 24), "checks": checks}
	var errs []string
	for _, l := range h.recentLogs(24 * time.Hour) {
		if strings.Contains(l, `"level":"ERROR"`) {
			errs = append(errs, l)
		}
	}
	if len(errs) > 5 {
		errs = errs[len(errs)-5:]
	}
	if len(errs) > 0 {
		out["log_excerpt"] = truncate(redactSupport(strings.Join(errs, "\n")), 4000)
	}
	return out
}

// buildBundle packs the support bundle and chosen attachments into one ZIP.
func (h *handlers) buildBundle(ctx context.Context, withBundle bool, files []store.TicketFile) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, data []byte) error {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now()})
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	if withBundle {
		for _, f := range h.supportFiles(ctx, api.SupportBundleRequest{Logs: true, Status: true, Settings: true, Inventory: true}) {
			if err := add(f.name, f.data); err != nil {
				return nil, err
			}
		}
	}
	for _, f := range files {
		data, err := h.openTicketFile(f)
		if err != nil {
			return nil, err
		}
		if err := add("anhaenge/"+f.Name, data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	if buf.Len() > vendorMaxBundle {
		return nil, errStatus(http.StatusRequestEntityTooLarge, "too_large", "Das Support-Paket wäre größer als 25 MB")
	}
	return buf.Bytes(), nil
}

// sendEscalation posts the hand-over (multipart with the bundle).
func (h *handlers) sendEscalation(ctx context.Context, lic VendorLicense, payload []byte, bundle []byte, bundleName, idem string) (escCreated, error) {
	var out escCreated
	body, ctype := payload, "application/json"
	if bundle != nil {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		hdr := textproto.MIMEHeader{}
		hdr.Set("Content-Disposition", `form-data; name="escalation"`)
		hdr.Set("Content-Type", "application/json")
		pw, err := mw.CreatePart(hdr)
		if err != nil {
			return out, err
		}
		_, _ = pw.Write(payload)
		fw, err := mw.CreateFormFile("bundle", bundleName)
		if err != nil {
			return out, err
		}
		_, _ = fw.Write(bundle)
		if err := mw.Close(); err != nil {
			return out, err
		}
		body, ctype = buf.Bytes(), mw.FormDataContentType()
	}
	err := h.vendorCall(ctx, lic, http.MethodPost, "/api/support/escalations", body, ctype, idem, &out)
	return out, err
}

// retryQuick runs fn up to three times while temporary errors occur.
func (h *handlers) retryQuick(ctx context.Context, fn func() error) error {
	var err error
	wait := h.vendorOpts().Retry
	for i := range 3 {
		if err = fn(); err == nil {
			return nil
		}
		var ve *vendorError
		if !errors.As(err, &ve) || !ve.temporary() || i == 2 {
			return err
		}
		d := wait << i
		if ve.RetryAfter > 0 && ve.RetryAfter < 5*time.Second {
			d = max(d, ve.RetryAfter)
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(d):
		}
	}
	return err
}

func idemKey(number int64) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return fmt.Sprintf("inst-%d-%s", number, hex.EncodeToString(b))
}

func (h *handlers) EscalateSupportRequest(ctx context.Context, req api.EscalateSupportRequestRequestObject) (api.EscalateSupportRequestResponseObject, error) {
	p, err := ticketWriter(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, badRequest("body required")
	}
	a, err := h.ticketFor(ctx, p, req.Number)
	if err != nil {
		return nil, err
	}
	if !a.platform() {
		return nil, errStatus(http.StatusForbidden, "forbidden", "An den Hersteller gibt nur der Betreiber (Lizenzinhaber) weiter")
	}
	t := a.t
	uctx := store.Unscoped(ctx)
	if t.Status == store.TicketDone {
		return nil, errStatus(http.StatusConflict, "done", "Die Anfrage ist erledigt")
	}
	if e, err := h.opts.Store.GetEscalation(uctx, t.ID); err == nil && e.State != store.EscalationFailed {
		return nil, errStatus(http.StatusConflict, "already_escalated", "Die Anfrage liegt schon beim Hersteller")
	}
	lic, err := h.vendorLicense(ctx)
	if err != nil {
		return nil, err
	}
	if ok, reason := vendorEligible(lic); !ok {
		msg := "Weitergaben an den Hersteller gibt es mit Pro-, Provider- und Betreiber-Lizenzen. Hilfe gibt es auf " + vendorSupportPage +
			" oder per E-Mail an " + vendorSupportMail + "."
		if reason == "offline" {
			msg = "Diese Installation läuft offline und erreicht den Hersteller nicht. Lade das Support-Paket herunter und schick es an " +
				vendorSupportMail + "."
		}
		return nil, errStatus(http.StatusForbidden, reason, msg)
	}
	text := cleanText(req.Body.Text)
	if text == "" || len(text) > 20000 {
		return nil, badRequest("Die Nachricht an den Hersteller fehlt oder ist zu lang")
	}
	names := req.Body.Names != nil && *req.Body.Names
	ps := &pseudonyms{on: !names, tenants: map[string]string{}, people: map[string]string{}}
	tenantName, providerName := h.ticketNames(ctx, t)
	org := h.operatorOrg(ctx, a)

	// The way of the request.
	path := []escPerson{{Name: ps.person(t.RequesterName, store.TicketLevelUser, tenantName), Org: ps.tenant(tenantName), Role: "user"}}
	for _, s := range a.lv.steps {
		switch s.level {
		case store.TicketLevelTenant:
			path = append(path, escPerson{Name: ps.tenant(s.name), Role: "tenant_admin"})
		case store.TicketLevelProvider:
			path = append(path, escPerson{Name: s.name, Role: "provider"})
		case store.TicketLevelServer:
			path = append(path, escPerson{Name: org, Role: "operator"})
		}
	}
	if path[len(path)-1].Role != "operator" {
		path = append(path, escPerson{Name: org, Role: "operator"})
	}

	// What goes along: messages the operator may read and chose, oldest first.
	visible, err := h.visibleMessages(ctx, a)
	if err != nil {
		return nil, err
	}
	chosen := map[string]bool{}
	if req.Body.MessageIds != nil {
		for _, id := range *req.Body.MessageIds {
			chosen[id] = true
		}
	}
	var msgs []escMessage
	for _, m := range visible {
		if !chosen[m.ID] {
			continue
		}
		delete(chosen, m.ID)
		if m.Kind != store.MsgMessage && m.Kind != store.MsgNote {
			continue
		}
		at := m.CreatedAt
		org := tenantName
		if m.Level == store.TicketLevelProvider {
			org = providerName
		}
		msgs = append(msgs, escMessage{Author: escPerson{Name: ps.person(m.AuthorName, m.Level, org), Org: ps.tenant(org),
			Role: shopRole[m.Level]}, At: &at, Text: truncate(m.Body, 20000)})
	}
	if len(chosen) > 0 {
		return nil, badRequest("Nachrichten, die du nicht siehst, können nicht mitgehen")
	}
	for i := range msgs {
		msgs[i].Text = ps.text(msgs[i].Text)
	}
	reporter := escPerson{Name: displayName(p.User), Email: p.User.Email, Org: org, Role: "operator"}
	msgs = append(msgs, escMessage{Author: escPerson{Name: reporter.Name, Org: org, Role: "operator"}, Text: ps.text(text)})

	priority := "normal"
	if req.Body.Priority != nil && *req.Body.Priority == api.SupportRequestEscalationPriorityHigh {
		priority = "high"
	}
	topic := "tech"
	payload := escPayload{Subject: truncate(ps.text(t.Subject), 200), Priority: priority, Topic: topic, Lang: mailLang(p.User.Locale),
		InstallationTicket: strconv.FormatInt(t.Number, 10), Reporter: &reporter, Path: path, Messages: msgs}

	// Support bundle and attachments.
	withBundle := req.Body.Bundle != nil && *req.Body.Bundle
	var files []store.TicketFile
	if req.Body.FileIds != nil {
		for _, id := range *req.Body.FileIds {
			f, err := h.opts.Store.GetTicketFile(uctx, id)
			if err != nil || f.TicketID != t.ID || !h.fileReadable(ctx, a, f) || f.Kind != store.TicketFileUpload {
				return nil, badRequest("Anhang nicht gefunden")
			}
			files = append(files, f)
		}
	}
	var bundle []byte
	bundleName := fmt.Sprintf("support-%s-%s.zip", slugName(org), time.Now().UTC().Format("2006-01-02"))
	if withBundle || len(files) > 0 {
		if bundle, err = h.buildBundle(ctx, withBundle, files); err != nil {
			return nil, err
		}
		if withBundle {
			payload.BundleSummary = h.bundleSummary(ctx)
		}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	// Send while the operator waits; temporary errors are retried later with the same key.
	now := time.Now().UTC()
	e := store.Escalation{TicketID: t.ID, State: store.EscalationPending, IdemKey: idemKey(t.Number), Payload: string(raw),
		Priority: priority, EscalatedBy: p.User.ID, EscalatedName: displayName(p.User), EscalatedAt: now, NextAt: now}
	var created escCreated
	err = h.retryQuick(ctx, func() error {
		var err error
		created, err = h.sendEscalation(ctx, lic, raw, bundle, bundleName, e.IdemKey)
		return err
	})
	var ve *vendorError
	switch {
	case err == nil:
		h.escalationSent(&e, created, now)
	case errors.As(err, &ve) && ve.temporary():
		e.Attempts, e.NextAt = 1, now.Add(vendorBackoff(1, ve.RetryAfter))
		e.ErrorCode, e.LastError = ve.Code, ve.Error()
	case errors.As(err, &ve):
		h.audit(ctx, auditEntry{Action: "support.ticket.escalate", ResourceType: "support_request", ResourceID: t.ID,
			ResourceName: ticketRef(t), Outcome: outcomeFailure, TenantID: t.TenantID,
			Details: map[string]any{"number": t.Number, "status": ve.Status, "error": ve.Code}})
		return nil, ve.apiError()
	default:
		return nil, err
	}

	// The operator's message (with the bundle) stays with the operator; lower levels see the event.
	toVendor := store.TicketMessage{ID: uuid.NewString(), TicketID: t.ID, Kind: store.MsgToVendor, Level: store.TicketLevelServer,
		Audience: store.AudienceUp, AuthorID: p.User.ID, AuthorName: displayName(p.User), Body: text, CreatedAt: now.Add(time.Microsecond)}
	ev := store.TicketMessage{ID: uuid.NewString(), TicketID: t.ID, Kind: store.MsgEvent, Level: store.TicketLevelServer,
		Audience: store.AudienceAll, AuthorID: p.User.ID, AuthorName: displayName(p.User), CreatedAt: now,
		Data: ticketData{Event: "escalated", Target: "CON10ER", TargetLevel: store.TicketLevelVendor, Org: org, Messages: len(msgs) - 1,
			Bundle: withBundle}.String()}
	if err := h.opts.Store.AddTicketMessage(uctx, ev); err != nil {
		return nil, err
	}
	if err := h.opts.Store.AddTicketMessage(uctx, toVendor); err != nil {
		return nil, err
	}
	if bundle != nil {
		f := store.TicketFile{ID: uuid.NewString(), TicketID: t.ID, MessageID: toVendor.ID, Kind: store.TicketFileBundle, Name: bundleName,
			ContentType: "application/zip", CreatedBy: p.User.ID, CreatedAt: now}
		if err := h.sealTicketFile(&f, bundle); err != nil {
			return nil, err
		}
		if err := h.opts.Store.AddTicketFile(uctx, f); err != nil {
			return nil, err
		}
		e.BundleFileID = f.ID
	}
	if err := h.opts.Store.SaveEscalation(uctx, e); err != nil {
		return nil, err
	}
	if err := h.opts.Store.UpdateTicketState(uctx, t.ID, store.TicketLevelVendor, store.TicketVendor, now); err != nil {
		return nil, err
	}
	h.ticketAudit(ctx, t, "support.ticket.escalate", map[string]any{"vendor": e.VendorNumber, "state": e.State, "priority": priority,
		"messages": len(msgs) - 1, "bundle": withBundle, "files": len(files), "names": names})
	h.ticketNotify(ctx, t, a.lv, ticketEvent{kind: "escalated", actor: p.User, level: store.TicketLevelServer, org: org,
		notifyRequester: req.Body.Notify != nil && *req.Body.Notify})
	d, err := h.detailResponse(ctx, a)
	if err != nil {
		return nil, err
	}
	return api.EscalateSupportRequest200JSONResponse(d), nil
}

func slugName(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "con10er"
	}
	return truncate(out, 40)
}

func (h *handlers) escalationSent(e *store.Escalation, c escCreated, now time.Time) {
	e.State, e.VendorID, e.VendorNumber, e.VendorStatus = store.EscalationSent, c.ID, c.Number, c.Status
	if e.VendorNumber == "" {
		e.VendorNumber = "#" + strconv.FormatInt(c.ID, 10)
	}
	e.ResponseDueAt, e.Attempts, e.ErrorCode, e.LastError = c.ResponseDueAt, 0, "", ""
	e.NextAt = now.Add(vendorPollDefault)
	e.Payload = "" // sent: the shop has it
}

// vendorBackoff is the wait after n failed attempts (1, 2, 4 … 30 minutes) or what the shop asked for.
func vendorBackoff(n int, retryAfter time.Duration) time.Duration {
	d := time.Minute << min(max(n-1, 0), 5)
	d = min(d, 30*time.Minute)
	return max(d, retryAfter)
}

// vendorFollowUp sends a message of the operator to the vendor.
func (h *handlers) vendorFollowUp(ctx context.Context, a *ticketAccess, m store.TicketMessage) error {
	uctx := store.Unscoped(ctx)
	e, err := h.opts.Store.GetEscalation(uctx, a.t.ID)
	if err != nil || e.State != store.EscalationSent || e.VendorID == 0 {
		return errStatus(http.StatusConflict, "not_escalated", "Die Anfrage liegt nicht beim Hersteller")
	}
	lic, err := h.vendorLicense(ctx)
	if err != nil {
		return err
	}
	if ok, reason := vendorEligible(lic); !ok {
		return errStatus(http.StatusForbidden, reason, "Mit dieser Lizenz gehen keine Nachrichten an den Hersteller")
	}
	body, _ := json.Marshal(map[string]any{"author": escPerson{Name: displayName(a.p.User), Org: h.operatorOrg(ctx, a), Role: "operator"},
		"text": m.Body})
	err = h.retryQuick(ctx, func() error {
		return h.vendorCall(ctx, lic, http.MethodPost, fmt.Sprintf("/api/support/escalations/%d/messages", e.VendorID), body,
			"application/json", "", nil)
	})
	if err != nil {
		var ve *vendorError
		if errors.As(err, &ve) {
			return ve.apiError()
		}
		return err
	}
	now := time.Now().UTC()
	m.Kind, m.Level, m.Audience = store.MsgToVendor, store.TicketLevelServer, store.AudienceUp
	if err := h.opts.Store.AddTicketMessage(uctx, m); err != nil {
		return err
	}
	// The vendor's request is open again: fetch answers soon.
	e.VendorStatus, e.NextAt = "open", now.Add(vendorPollDefault)
	if err := h.opts.Store.SaveEscalation(uctx, e); err != nil {
		return err
	}
	if err := h.opts.Store.UpdateTicketState(uctx, a.t.ID, store.TicketLevelVendor, store.TicketVendor, now); err != nil {
		return err
	}
	h.ticketAudit(ctx, a.t, "support.ticket.followup", map[string]any{"vendor": e.VendorNumber})
	return nil
}

// ---- background: sending, fetching, retention ----

func (h *handlers) startVendorSupport() {
	h.vs = &vendorState{}
	o := h.vendorOpts()
	if h.opts.Store == nil || o.NoLoop {
		return
	}
	h.loops.Add(1)
	go func() {
		defer h.loops.Done()
		ctx := withActor(h.bg, actor{Type: "system", Name: "support"})
		t := time.NewTicker(o.Tick)
		defer t.Stop()
		var cleaned time.Time
		for {
			now := time.Now().UTC()
			if now.Sub(cleaned) > 6*time.Hour {
				h.cleanupTickets(ctx, now)
				cleaned = now
			}
			h.vendorTick(ctx, now)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// vendorTick sends pending hand-overs and fetches answers that are due.
func (h *handlers) vendorTick(ctx context.Context, now time.Time) {
	if h.vs == nil {
		h.vs = &vendorState{}
	}
	if !h.vs.running.TryLock() {
		return
	}
	defer h.vs.running.Unlock()
	uctx := store.Unscoped(ctx)
	list, err := h.opts.Store.Escalations(uctx)
	if err != nil {
		h.log.WarnContext(ctx, "loading escalations failed", "error", err)
		return
	}
	var lic *VendorLicense
	for _, e := range list {
		if e.NextAt.After(now) || e.State == store.EscalationFailed {
			continue
		}
		if lic == nil {
			l, err := h.vendorLicense(ctx)
			if err != nil {
				h.log.WarnContext(ctx, "reading the licence for the vendor support failed", "error", err)
				return
			}
			lic = &l
		}
		if ok, _ := vendorEligible(*lic); !ok {
			e.NextAt, e.ErrorCode, e.LastError = now.Add(vendorRefusedRetry), "license", "Die Lizenz erlaubt keine Weitergabe an den Hersteller"
			_ = h.opts.Store.SaveEscalation(uctx, e)
			continue
		}
		switch e.State {
		case store.EscalationPending:
			h.resendEscalation(ctx, *lic, e, now)
		case store.EscalationSent:
			h.pollEscalation(ctx, *lic, e, now)
		}
	}
}

func (h *handlers) resendEscalation(ctx context.Context, lic VendorLicense, e store.Escalation, now time.Time) {
	uctx := store.Unscoped(ctx)
	var bundle []byte
	name := "support.zip"
	if e.BundleFileID != "" {
		f, err := h.opts.Store.GetTicketFile(uctx, e.BundleFileID)
		if err == nil {
			bundle, err = h.openTicketFile(f)
			name = f.Name
		}
		if err != nil {
			bundle = nil
		}
	}
	created, err := h.sendEscalation(ctx, lic, []byte(e.Payload), bundle, name, e.IdemKey)
	var ve *vendorError
	switch {
	case err == nil:
		h.escalationSent(&e, created, now)
		if err := h.opts.Store.SaveEscalation(uctx, e); err != nil {
			h.log.WarnContext(ctx, "saving an escalation failed", "error", err)
		}
		if t, err := h.opts.Store.GetTicket(uctx, e.TicketID); err == nil {
			h.audit(ctx, auditEntry{Action: "support.ticket.escalate", ResourceType: "support_request", ResourceID: t.ID,
				ResourceName: ticketRef(t), Outcome: outcomeSuccess, TenantID: t.TenantID,
				Details: map[string]any{"number": t.Number, "vendor": e.VendorNumber, "retry": true}})
		}
	case errors.As(err, &ve) && ve.temporary():
		e.Attempts++
		e.NextAt, e.ErrorCode, e.LastError = now.Add(vendorBackoff(e.Attempts, ve.RetryAfter)), ve.Code, ve.Error()
		_ = h.opts.Store.SaveEscalation(uctx, e)
	default:
		msg := err.Error()
		code := "error"
		if ve != nil {
			code = ve.Code
		}
		e.State, e.NextAt, e.ErrorCode, e.LastError = store.EscalationFailed, vendorFar, code, msg
		_ = h.opts.Store.SaveEscalation(uctx, e)
		h.vendorEvent(ctx, e, "vendor_failed", msg)
	}
}

// vendorEvent records an event of the vendor side (operator levels only) and tells the operator.
func (h *handlers) vendorEvent(ctx context.Context, e store.Escalation, event, text string) {
	uctx := store.Unscoped(ctx)
	t, err := h.opts.Store.GetTicket(uctx, e.TicketID)
	if err != nil {
		return
	}
	m := store.TicketMessage{ID: uuid.NewString(), TicketID: t.ID, Kind: store.MsgEvent, Level: store.TicketLevelServer,
		Audience: store.AudienceUp, AuthorName: "CON10ER", Body: text, CreatedAt: time.Now().UTC(), Data: ticketData{Event: event}.String()}
	if err := h.opts.Store.AddTicketMessage(uctx, m); err != nil {
		return
	}
	if event == "vendor_failed" {
		// Back with the operator, who can try again.
		_ = h.opts.Store.UpdateTicketState(uctx, t.ID, store.TicketLevelServer, store.TicketOpen, time.Now().UTC())
	}
	if lv, err := h.ticketLevelsFor(ctx, t.TenantID); err == nil {
		h.ticketNotify(ctx, t, lv, ticketEvent{kind: event, actor: store.User{DisplayName: "CON10ER"}, text: text,
			level: store.TicketLevelServer})
	}
}

func (h *handlers) pollEscalation(ctx context.Context, lic VendorLicense, e store.Escalation, now time.Time) {
	uctx := store.Unscoped(ctx)
	path := fmt.Sprintf("/api/support/escalations/%d/updates", e.VendorID)
	if e.Cursor != "" {
		path += "?since=" + url.QueryEscape(e.Cursor)
	}
	var res escUpdates
	err := h.vendorCall(ctx, lic, http.MethodGet, path, nil, "", "", &res)
	e.LastPollAt = &now
	var ve *vendorError
	switch {
	case err == nil:
	case errors.As(err, &ve) && ve.temporary():
		e.Attempts++
		e.NextAt, e.ErrorCode, e.LastError = now.Add(vendorBackoff(e.Attempts, ve.RetryAfter)), ve.Code, ve.Error()
		_ = h.opts.Store.SaveEscalation(uctx, e)
		return
	default:
		// Refused (licence, installation, gone): try again much later, show the message.
		e.Attempts++
		e.NextAt, e.LastError = now.Add(vendorRefusedRetry), err.Error()
		if ve != nil {
			e.ErrorCode = ve.Code
		}
		_ = h.opts.Store.SaveEscalation(uctx, e)
		return
	}
	t, err := h.opts.Store.GetTicket(uctx, e.TicketID)
	if err != nil {
		return
	}
	existing, err := h.opts.Store.TicketMessages(uctx, t.ID)
	if err != nil {
		return
	}
	known := map[int64]bool{}
	for _, m := range existing {
		if d := parseTicketData(m.Data); d.VendorID != 0 {
			known[d.VendorID] = true
		}
	}
	lv, _ := h.ticketLevelsFor(ctx, t.TenantID)
	for _, u := range res.Updates {
		if known[u.ID] {
			continue
		}
		at := u.CreatedAt.UTC()
		if at.IsZero() {
			at = now
		}
		author := "CON10ER"
		if u.Author != nil && u.Author.Name != "" {
			author = u.Author.Name
		}
		m := store.TicketMessage{ID: uuid.NewString(), TicketID: t.ID, Level: store.TicketLevelServer, Audience: store.AudienceUp,
			AuthorName: author, Body: u.Text, CreatedAt: at}
		d := ticketData{VendorID: u.ID}
		event := ""
		files := func() {
			for _, f := range u.Attachments {
				d.Files = append(d.Files, vendorFileInfo{ID: f.ID, Name: cleanFileName(f.Filename), ContentType: f.ContentType, Size: f.Size})
			}
		}
		switch u.Type {
		case "status":
			m.Kind = store.MsgEvent
			d.Event = "vendor_reopened"
			if u.Status == "closed" {
				d.Event = "vendor_closed"
			}
		case "remote_support_request":
			m.Kind, event = store.MsgRemoteRequest, "remote_request"
			files()
			d.Mode, d.Minutes = "read", 60
			if rs := u.RemoteSupport; rs != nil {
				if rs.Mode == "write" {
					d.Mode = "write"
				}
				switch rs.Duration {
				case "24h":
					d.Minutes = 1440
				case "7d":
					d.Minutes = 10080
				}
				d.Tenants = h.tenantIDsByName(ctx, rs.Tenants)
			}
		default:
			// Answers, and types this version does not know, show as an answer with their text.
			if strings.TrimSpace(u.Text) == "" {
				continue
			}
			m.Kind, event = store.MsgVendor, "vendor_reply"
			files()
		}
		m.Data = d.String()
		if err := h.opts.Store.AddTicketMessage(uctx, m); err != nil {
			h.log.WarnContext(ctx, "storing a vendor answer failed", "error", err)
			return
		}
		known[u.ID] = true
		if event != "" {
			h.audit(ctx, auditEntry{Action: "support.ticket.vendor", ResourceType: "support_request", ResourceID: t.ID,
				ResourceName: ticketRef(t), Outcome: outcomeSuccess, TenantID: t.TenantID,
				Details: map[string]any{"number": t.Number, "vendor": e.VendorNumber, "type": u.Type}})
			h.ticketNotify(ctx, t, lv, ticketEvent{kind: event, actor: store.User{DisplayName: author}, text: u.Text,
				level: store.TicketLevelServer})
		}
	}
	if res.Cursor != "" {
		e.Cursor = res.Cursor
	}
	if res.Status != "" {
		e.VendorStatus = res.Status
	}
	e.Attempts, e.ErrorCode, e.LastError = 0, "", ""
	wait := time.Duration(res.PollAfter) * time.Second
	if wait <= 0 {
		wait = vendorPollDefault
	}
	if e.VendorStatus == "closed" {
		wait = vendorClosedPoll
	}
	e.NextAt = now.Add(wait)
	if err := h.opts.Store.SaveEscalation(uctx, e); err != nil {
		h.log.WarnContext(ctx, "saving the cursor failed", "error", err)
	}
}

// ---- reading ----

func (h *handlers) GetVendorSupport(ctx context.Context, _ api.GetVendorSupportRequestObject) (api.GetVendorSupportResponseObject, error) {
	p, err := ticketPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	out := api.VendorSupport{SupportUrl: vendorSupportPage, SupportEmail: vendorSupportMail, Host: h.vendorHost(),
		Reachable: api.VendorSupportReachableUnknown}
	if p.View != nil || !p.Grants.PlatformAdmin() {
		return api.GetVendorSupport200JSONResponse(out), nil
	}
	out.Available = true
	lic, err := h.vendorLicense(ctx)
	if err != nil {
		return nil, err
	}
	out.Edition, out.Offline = lic.Edition, lic.Offline
	out.Plan, out.KeyMasked, out.LicenseState = nonEmpty(lic.Plan), nonEmpty(lic.Mask), nonEmpty(lic.State)
	ok, reason := vendorEligible(lic)
	out.Eligible = ok
	if !ok {
		out.Reason = ptr(api.VendorSupportReason(reason))
	} else {
		out.ResponseHours = ptr(responseHours(lic.Edition))
		out.Reachable = h.vendorReachable(ctx)
	}
	if list, err := h.opts.Store.Escalations(store.Unscoped(ctx)); err == nil {
		for _, e := range list {
			if e.State != store.EscalationFailed && e.VendorStatus != "closed" {
				out.OpenEscalations++
			}
			if e.ErrorCode == "community_not_eligible" || e.ErrorCode == "license_inactive" || e.ErrorCode == "installation_unknown" {
				out.Reason, out.Message = ptr(api.VendorSupportReasonRefused), nonEmpty(e.LastError)
			}
		}
	}
	return api.GetVendorSupport200JSONResponse(out), nil
}

// vendorStatus is the row "Hersteller-Support erreichbar" of Status & Diagnose.
func (h *handlers) vendorStatus(ctx context.Context) *vendorStatusRow {
	lic, err := h.vendorLicense(ctx)
	if err != nil {
		return nil
	}
	ok, _ := vendorEligible(lic)
	out := &vendorStatusRow{Configured: ok, Host: h.vendorHost(), Reachable: api.SupportStatusVendorSupportReachableUnknown}
	if !ok {
		return out
	}
	out.Reachable = api.SupportStatusVendorSupportReachable(h.vendorReachable(ctx))
	if list, err := h.opts.Store.Escalations(store.Unscoped(ctx)); err == nil {
		for _, e := range list {
			if e.State != store.EscalationFailed && e.VendorStatus != "closed" {
				out.OpenEscalations++
			}
		}
	}
	return out
}

func (h *handlers) DownloadSupportVendorFile(ctx context.Context, req api.DownloadSupportVendorFileRequestObject) (api.DownloadSupportVendorFileResponseObject, error) {
	p, err := ticketPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	a, err := h.ticketFor(ctx, p, req.Number)
	if err != nil {
		return nil, err
	}
	if !a.platform() {
		return nil, errForbidden
	}
	msgs, err := h.visibleMessages(ctx, a)
	if err != nil {
		return nil, err
	}
	var file *vendorFileInfo
	for _, m := range msgs {
		for _, f := range parseTicketData(m.Data).Files {
			if f.ID == req.AttachmentId {
				file = &f
			}
		}
	}
	e, err := h.opts.Store.GetEscalation(store.Unscoped(ctx), a.t.ID)
	if file == nil || err != nil || e.VendorID == 0 {
		return nil, errStatus(http.StatusNotFound, "not_found", "Anhang nicht gefunden")
	}
	lic, err := h.vendorLicense(ctx)
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(cctx, http.MethodGet,
		fmt.Sprintf("%s/api/support/escalations/%d/attachments/%d", h.vendorOpts().URL, e.VendorID, file.ID), nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Authorization", "Bearer "+lic.Key)
	r.Header.Set("X-CON10ER-Installation", lic.Installation)
	r.Header.Set("User-Agent", "CON10ER/"+version.Version)
	res, err := h.vendorHTTP(90 * time.Second).Do(r)
	if err != nil {
		return nil, errStatus(http.StatusBadGateway, "vendor_unavailable", "Hersteller-Support nicht erreichbar")
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusGone {
		return nil, errStatus(http.StatusGone, "gone", "Der Hersteller hat den Anhang nach 90 Tagen gelöscht")
	}
	if res.StatusCode != http.StatusOK {
		return nil, errStatus(http.StatusBadGateway, "vendor_unavailable", fmt.Sprintf("Hersteller-Support antwortet %d", res.StatusCode))
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, vendorMaxDownload))
	if err != nil {
		return nil, err
	}
	h.ticketAudit(ctx, a.t, "support.ticket.download", map[string]any{"file": file.Name, "kind": "vendor"})
	return api.DownloadSupportVendorFile200ApplicationoctetStreamResponse{Body: bytes.NewReader(data), ContentLength: int64(len(data)),
		Headers: api.DownloadSupportVendorFile200ResponseHeaders{ContentDisposition: ptr(attachmentHeader(file.Name))}}, nil
}

type vendorStatusRow = struct {
	Configured      bool                                    `json:"configured"`
	Host            string                                  `json:"host"`
	OpenEscalations int                                     `json:"openEscalations"`
	Reachable       api.SupportStatusVendorSupportReachable `json:"reachable"`
}

// tenantIDsByName finds the tenants the vendor named (exact names only).
func (h *handlers) tenantIDsByName(ctx context.Context, names []string) []string {
	if len(names) == 0 {
		return nil
	}
	ts, err := h.opts.Store.ListTenants(store.Unscoped(ctx))
	if err != nil {
		return nil
	}
	var out []string
	for _, t := range ts {
		if slices.Contains(names, t.Name) {
			out = append(out, t.ID)
		}
	}
	return out
}
