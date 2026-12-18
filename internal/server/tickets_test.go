package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/store"
)

// fakeShop is the vendor's support API as docs/support-api.md of the shop describes it.
type fakeShop struct {
	t   *testing.T
	srv *httptest.Server

	mu          sync.Mutex
	failCreate  int    // answer 503 this many times
	refuse      string // answer 403 with this error code
	keys        []string
	created     []map[string]any
	bundles     [][]byte
	followUps   []map[string]any
	sinces      []string
	updates     []map[string]any
	nextID      int64
	byKey       map[string]int64
	badAuth     int
	installHdrs []string
}

const (
	shopKey  = "CNTR-9QW2-H4MZ-B7TK-K2Q9"
	shopInst = "inst_5d20c0ffee00b8e1"
)

func newFakeShop(t *testing.T) *fakeShop {
	s := &fakeShop{t: t, nextID: 1046, byKey: map[string]int64{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
	mux.HandleFunc("POST /api/support/escalations", s.create)
	mux.HandleFunc("GET /api/support/escalations/{id}/updates", s.poll)
	mux.HandleFunc("POST /api/support/escalations/{id}/messages", s.message)
	mux.HandleFunc("GET /api/support/escalations/{id}/attachments/{aid}", func(w http.ResponseWriter, r *http.Request) {
		if !s.auth(w, r) {
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="anleitung.txt"`)
		_, _ = w.Write([]byte("Teilgröße auf 8 MB setzen"))
	})
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	return s
}

func (s *fakeShop) auth(w http.ResponseWriter, r *http.Request) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.installHdrs = append(s.installHdrs, r.Header.Get("X-CON10ER-Installation"))
	if r.Header.Get("Authorization") != "Bearer "+shopKey || r.Header.Get("X-CON10ER-Installation") != shopInst {
		s.badAuth++
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeJSONT(w, 401, map[string]any{"error": "invalid_license", "message": "Lizenz unbekannt"})
		return false
	}
	if s.refuse != "" {
		writeJSONT(w, 403, map[string]any{"error": s.refuse, "message": "Weitergaben an den Hersteller gibt es mit Pro-, Provider- und Betreiber-Lizenzen.",
			"support_url": "https://con10er.com/de/support"})
		return false
	}
	return true
}

func writeJSONT(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *fakeShop) create(w http.ResponseWriter, r *http.Request) {
	if !s.auth(w, r) {
		return
	}
	key := r.Header.Get("Idempotency-Key")
	s.mu.Lock()
	s.keys = append(s.keys, key)
	if s.failCreate > 0 {
		s.failCreate--
		s.mu.Unlock()
		w.Header().Set("Retry-After", "1")
		writeJSONT(w, 503, map[string]any{"error": "escalations_off", "message": "gerade abgeschaltet"})
		return
	}
	s.mu.Unlock()
	var body map[string]any
	var bundle []byte
	ct, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct == "multipart/form-data" {
		mr := multipart.NewReader(r.Body, params["boundary"])
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			data, _ := io.ReadAll(p)
			switch p.FormName() {
			case "escalation":
				_ = json.Unmarshal(data, &body)
			case "bundle":
				bundle = data
			}
		}
	} else {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if id, ok := s.byKey[key]; ok {
		writeJSONT(w, 200, map[string]any{"id": id, "number": fmt.Sprintf("#%d", id), "status": "new", "duplicate": true})
		return
	}
	id := s.nextID
	s.nextID++
	s.byKey[key] = id
	s.created = append(s.created, body)
	s.bundles = append(s.bundles, bundle)
	writeJSONT(w, 201, map[string]any{"id": id, "number": fmt.Sprintf("#%d", id), "status": "new",
		"created_at": time.Now().UTC(), "response_due_at": time.Now().Add(4 * time.Hour).UTC(),
		"updates_url": fmt.Sprintf("/api/support/escalations/%d/updates", id)})
}

func (s *fakeShop) poll(w http.ResponseWriter, r *http.Request) {
	if !s.auth(w, r) {
		return
	}
	since := r.URL.Query().Get("since")
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sinces = append(s.sinces, since)
	var out []map[string]any
	cursor := since
	for _, u := range s.updates {
		id := fmt.Sprint(u["id"])
		if since == "" || id > since {
			out = append(out, u)
			cursor = id
		}
	}
	if out == nil {
		out = []map[string]any{}
	}
	status := "open"
	if len(s.updates) == 0 {
		status = "new"
	}
	w.Header().Set("Retry-After", "60")
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	writeJSONT(w, 200, map[string]any{"id": id, "number": "#" + r.PathValue("id"), "status": status, "priority": "high",
		"updates": out, "cursor": cursor, "poll_after_seconds": 60})
}

func (s *fakeShop) message(w http.ResponseWriter, r *http.Request) {
	if !s.auth(w, r) {
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	s.mu.Lock()
	s.followUps = append(s.followUps, body)
	s.mu.Unlock()
	writeJSONT(w, 201, map[string]any{"id": 3072, "ticket": r.PathValue("id")})
}

// ticketFixture: tenant B is the provider NetHost (tobias) with the
// sub-tenant "Kanzlei Weber KG" (tom administers, lena asks); admin is the
// operator.
type ticketFixture struct {
	*viewFixture
	shop      *fakeShop
	edition   string
	offline   bool
	sub       api.Tenant
	tom, lena *cl
	lenaID    string
}

func newTicketFixture(t *testing.T) *ticketFixture {
	t.Helper()
	f := &ticketFixture{shop: newFakeShop(t), edition: license.EditionProvider}
	tf := newTenantFixtureWith(t, func(o *Options) {
		o.VendorSupport = VendorSupportOptions{URL: f.shop.srv.URL, NoLoop: true, Retry: time.Millisecond,
			License: func(context.Context) (VendorLicense, error) {
				return VendorLicense{Key: shopKey, Installation: shopInst, Edition: f.edition, Plan: "Provider jährlich",
					State: license.StateValid, Mask: license.MaskKey(shopKey), Offline: f.offline}, nil
			}}
	})
	f.viewFixture = &viewFixture{tenantFixture: tf}
	if code := f.admin.do("PATCH", "/tenants/"+f.b.Id, api.TenantPatch{Provider: ptr(true),
		Quota: &api.TenantQuota{Hosts: 5, Tenants: ptr(3)}}, nil); code != 200 {
		t.Fatalf("make provider: %d", code)
	}
	if code := f.adminB.do("POST", "/provider/sub-tenants", api.TenantInput{Name: "Kanzlei Weber KG", Quota: &api.TenantQuota{Hosts: 1}}, &f.sub); code != 201 {
		t.Fatalf("sub-tenant: %d", code)
	}
	login := func(name, role string) (*cl, string) {
		var u api.User
		if code := f.adminB.do("POST", "/provider/sub-tenants/"+f.sub.Id+"/users", api.CreateUserRequest{Username: name,
			DisplayName: ptr(strings.ToUpper(name[:1]) + name[1:] + " Muster"), Password: "user password 12", Role: role}, &u); code != 201 {
			t.Fatalf("create %s: %d", name, code)
		}
		c := f.e.client()
		if code := c.do("POST", "/auth/login", api.LoginRequest{Username: name, Password: "user password 12"}, nil); code != 200 {
			t.Fatalf("login %s: %d", name, code)
		}
		return c, u.Id
	}
	f.tom, _ = login("tom", auth.RoleAdministrator)
	f.lena, f.lenaID = login("lena", auth.RoleViewer)
	return f
}

func (f *ticketFixture) create(t *testing.T, c *cl, subject string) api.SupportRequest {
	t.Helper()
	var r api.SupportRequest
	body := api.SupportRequestInput{Subject: subject, Text: "Hallo, in Backups steht bei dms seit heute „fehlgeschlagen“.",
		Topic: ptr(api.SupportRequestInputTopicBackups), Urgency: ptr(api.SupportRequestInputUrgencyNormal),
		Refs:    &[]api.SupportRequestRef{{Type: api.SupportRequestRefTypeStack, Name: "dms"}},
		Context: &api.SupportRequestContext{Page: ptr("/backups"), Errors: &[]string{"upload failed password=geheim123"}}}
	if code := c.do("POST", "/support/requests", body, &r); code != 201 {
		t.Fatalf("create request: %d", code)
	}
	return r
}

func (f *ticketFixture) get(t *testing.T, c *cl, n int64) (api.SupportRequest, int) {
	t.Helper()
	var r api.SupportRequest
	code := c.do("GET", fmt.Sprintf("/support/requests/%d", n), nil, &r)
	return r, code
}

func texts(r api.SupportRequest) []string {
	var out []string
	for _, m := range r.Messages {
		out = append(out, string(m.Kind)+":"+m.Text)
	}
	return out
}

func hasText(r api.SupportRequest, s string) bool {
	return slices.ContainsFunc(r.Messages, func(m api.SupportRequestMessage) bool { return strings.Contains(m.Text, s) })
}

func post(t *testing.T, c *cl, path string, body any, want int) api.SupportRequest {
	t.Helper()
	var r api.SupportRequest
	if code := c.do("POST", path, body, &r); code != want {
		t.Fatalf("POST %s: %d, want %d", path, code, want)
	}
	return r
}

// TestSupportRequestLevels: a request goes up level by level (tenant,
// provider, operator); levels skip when nobody new is there; internal notes
// never leak; lower levels see only that it was handed on and the answers.
func TestSupportRequestLevels(t *testing.T) {
	f := newTicketFixture(t)
	var route api.SupportRoute
	if code := f.lena.do("GET", "/support/requests/route", nil, &route); code != 200 {
		t.Fatalf("route: %d", code)
	}
	var levels []string
	for _, l := range route.Levels {
		levels = append(levels, string(l.Level))
	}
	if !slices.Equal(levels, []string{"user", "tenant", "provider", "server", "vendor"}) || route.Levels[1].People[0] != "Tom Muster" ||
		route.Levels[2].Name != "Bäckerei Lutz" {
		t.Fatalf("route: %v %+v", levels, route.Levels)
	}

	r := f.create(t, f.lena, "Backups vom Stack dms schlagen fehl")
	n := r.Number
	if n != 1 || r.Level != api.SupportRequestLevelTenant || r.Status != api.SupportRequestStatusNew || !r.Mine {
		t.Fatalf("created: %+v", r)
	}
	if r.Context == nil || r.Context.Errors == nil || strings.Contains((*r.Context.Errors)[0], "geheim123") {
		t.Fatalf("context not redacted: %+v", r.Context)
	}
	// Who sees it: Lena, tom (tenant), tobias (provider subtree), the operator; not the admin of another tenant.
	for name, c := range map[string]*cl{"tom": f.tom, "tobias": f.adminB, "admin": f.admin} {
		if _, code := f.get(t, c, n); code != 200 {
			t.Fatalf("%s: %d", name, code)
		}
	}
	if _, code := f.get(t, f.adminA, n); code != 404 {
		t.Fatalf("other tenant's admin: %d", code)
	}
	// The inbox holds what reached the caller's level.
	var inbox []api.SupportRequestSummary
	f.tom.do("GET", "/support/requests?scope=inbox", nil, &inbox)
	if len(inbox) != 1 || inbox[0].Number != n {
		t.Fatalf("tom's inbox: %+v", inbox)
	}
	f.adminB.do("GET", "/support/requests?scope=inbox", nil, &inbox)
	if len(inbox) != 0 {
		t.Fatalf("provider's inbox before the hand-over: %+v", inbox)
	}
	var mine []api.SupportRequestSummary
	f.tom.do("GET", "/support/requests", nil, &mine)
	if len(mine) != 0 {
		t.Fatalf("tom's own requests: %+v", mine)
	}
	// A person cannot forward or write notes.
	if code := f.lena.do("POST", fmt.Sprintf("/support/requests/%d/messages", n), api.SupportRequestMessageInput{Kind: "note", Text: "x"}, nil); code != 403 {
		t.Fatalf("note by the person: %d", code)
	}

	base := fmt.Sprintf("/support/requests/%d", n)
	d := post(t, f.tom, base+"/messages", api.SupportRequestMessageInput{Kind: "note", Text: "Tom intern A"}, 200)
	post(t, f.tom, base+"/messages", api.SupportRequestMessageInput{Kind: "note", Text: "Tom intern B"}, 200)
	noteA := d.Messages[len(d.Messages)-1].Id
	if d.Status != api.SupportRequestStatusOpen {
		t.Fatalf("status after the note: %s", d.Status)
	}
	if lr, _ := f.get(t, f.lena, n); hasText(lr, "Tom intern") {
		t.Fatalf("Lena sees a note: %v", texts(lr))
	}
	d = post(t, f.tom, base+"/forward", api.SupportRequestForward{Direction: "up", Text: "Backup-Ziel gehört NetHost", NoteIds: &[]string{noteA},
		Notify: ptr(true)}, 200)
	if d.Level != api.SupportRequestLevelProvider || d.Status != api.SupportRequestStatusNew {
		t.Fatalf("after the forward: %s %s", d.Level, d.Status)
	}
	post(t, f.tom, base+"/forward", api.SupportRequestForward{Direction: "up", Text: "nochmal"}, 409)

	// The provider: the forward text and the shared note, not the other note.
	pr, _ := f.get(t, f.adminB, n)
	if !hasText(pr, "Backup-Ziel gehört NetHost") || !hasText(pr, "Tom intern A") || hasText(pr, "Tom intern B") {
		t.Fatalf("provider sees: %v", texts(pr))
	}
	if pr.Actions.ForwardTo == nil || pr.Actions.ForwardTo.Level != api.SupportRequestLevelServer || pr.Actions.ReturnTo == nil ||
		pr.Actions.Escalate || pr.Actions.TakeOver == nil || pr.Actions.TakeOver.UserId != f.lenaID {
		t.Fatalf("provider actions: %+v", pr.Actions)
	}
	// Lena: that it was handed on, nothing of what went along.
	lr, _ := f.get(t, f.lena, n)
	if hasText(lr, "Backup-Ziel") || hasText(lr, "Tom intern") ||
		!slices.ContainsFunc(lr.Messages, func(m api.SupportRequestMessage) bool { return m.Event != nil && *m.Event == "forwarded" }) {
		t.Fatalf("Lena sees: %v", texts(lr))
	}
	var notices []api.UserNotice
	f.adminB.do("GET", "/auth/me/notices", nil, &notices)
	if !slices.ContainsFunc(notices, func(x api.UserNotice) bool {
		return x.Kind == "support_request" && x.Data["event"] == "forwarded"
	}) {
		t.Fatalf("provider notices: %+v", notices)
	}
	f.lena.do("GET", "/auth/me/notices", nil, &notices)
	if !slices.ContainsFunc(notices, func(x api.UserNotice) bool { return x.Data["event"] == "forwarded" && x.Data["role"] == "requester" }) {
		t.Fatalf("Lena's notices: %+v", notices)
	}

	// The provider answers Lena (everyone reads it) and writes a note (only the provider).
	d = post(t, f.adminB, base+"/messages", api.SupportRequestMessageInput{Kind: "reply", Text: "Kurzes Update: läuft wieder"}, 200)
	if d.Status != api.SupportRequestStatusWaiting {
		t.Fatalf("after the answer: %s", d.Status)
	}
	post(t, f.adminB, base+"/messages", api.SupportRequestMessageInput{Kind: "note", Text: "Provider intern"}, 200)
	for name, c := range map[string]*cl{"lena": f.lena, "tom": f.tom} {
		r, _ := f.get(t, c, n)
		if !hasText(r, "Kurzes Update") || hasText(r, "Provider intern") {
			t.Fatalf("%s sees: %v", name, texts(r))
		}
	}
	// Notes never go up either: the operator does not read the provider's note.
	post(t, f.adminB, base+"/forward", api.SupportRequestForward{Direction: "up", Text: "an den Betreiber"}, 200)
	ar, _ := f.get(t, f.admin, n)
	if hasText(ar, "Provider intern") || hasText(ar, "Tom intern B") || !hasText(ar, "Tom intern A") || !hasText(ar, "an den Betreiber") {
		t.Fatalf("operator sees: %v", texts(ar))
	}
	if ar.Level != api.SupportRequestLevelServer || !ar.Actions.Escalate || ar.Actions.ReturnTo == nil || ar.Actions.ReturnTo.Level != "provider" {
		t.Fatalf("operator: %s %+v", ar.Level, ar.Actions)
	}
	// Back to the provider.
	post(t, f.admin, base+"/forward", api.SupportRequestForward{Direction: "down", Text: "Bitte Ziel prüfen"}, 200)
	pr, _ = f.get(t, f.adminB, n)
	if pr.Level != api.SupportRequestLevelProvider || !hasText(pr, "Bitte Ziel prüfen") {
		t.Fatalf("returned: %s %v", pr.Level, texts(pr))
	}
	if lr, _ := f.get(t, f.lena, n); hasText(lr, "Bitte Ziel prüfen") {
		t.Fatalf("Lena sees the hand-back: %v", texts(lr))
	}
	// "Hat sich erledigt".
	var sum api.SupportRequestSummary
	if code := f.lena.do("POST", base+"/status", api.SupportRequestStatusInput{Status: "done"}, &sum); code != 200 || sum.Status != "done" {
		t.Fatalf("done: %d %+v", code, sum)
	}
	if code := f.lena.do("GET", "/support/requests", nil, &mine); code != 200 || len(mine) != 1 || mine[0].LastAnswerBy == nil {
		t.Fatalf("Lena's list: %d %+v", code, mine)
	}

	// Audit entries in the tenant's log.
	if a := hasAction(auditActions(t, f.admin, "&scope=server"), "support.ticket.forward"); a == nil || a.ResourceName == nil || *a.ResourceName != "#1" {
		t.Fatalf("audit: %+v", a)
	}
}

// TestSupportRequestSkippedLevels: missing levels are skipped.
func TestSupportRequestSkippedLevels(t *testing.T) {
	f := newTicketFixture(t)
	// Tenant A has no provider: Lena → anna → operator.
	var u api.User
	if code := f.admin.do("POST", "/tenants/"+f.a.Id+"/users", api.CreateUserRequest{Username: "eva", Password: "user password 12",
		Role: auth.RoleViewer}, &u); code != 201 {
		t.Fatalf("eva: %d", code)
	}
	eva := f.e.client()
	eva.do("POST", "/auth/login", api.LoginRequest{Username: "eva", Password: "user password 12"}, nil)
	r := f.create(t, eva, "Ohne Provider")
	var lv []string
	for _, p := range r.Path {
		lv = append(lv, string(p.Level))
	}
	if !slices.Equal(lv, []string{"user", "tenant", "server", "vendor"}) {
		t.Fatalf("path without provider: %v", lv)
	}
	// A tenant administrator's own request goes straight to the next level.
	r = f.create(t, f.tom, "Tom fragt selbst")
	if r.Level != api.SupportRequestLevelProvider {
		t.Fatalf("tom's request: %s", r.Level)
	}
	// The operator is also the only admin of the default tenant: the server level is skipped there.
	viewer := f.e.userWithRole(f.admin, "max", auth.RoleViewer)
	r = f.create(t, viewer, "Standard")
	lv = nil
	for _, p := range r.Path {
		lv = append(lv, string(p.Level))
	}
	if !slices.Equal(lv, []string{"user", "tenant", "vendor"}) || r.Level != "tenant" {
		t.Fatalf("default tenant path: %v %s", lv, r.Level)
	}
	ar, _ := f.get(t, f.admin, r.Number)
	if !ar.Actions.Escalate || ar.Actions.ForwardTo != nil {
		t.Fatalf("operator as tenant admin: %+v", ar.Actions)
	}
}

// TestSupportRequestFiles: attachments are encrypted, readable with their message, deleted after 90 days.
func TestSupportRequestFiles(t *testing.T) {
	f := newTicketFixture(t)
	r := f.create(t, f.lena, "Mit Bild")
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1}, 2000)...)
	path := fmt.Sprintf("/support/requests/%d/files?name=backups-fehler.png&messageId=%s", r.Number, r.Messages[0].Id)
	code, _, body := f.lena.raw("POST", path, "application/octet-stream", bytes.NewReader(png), nil)
	if code != 201 {
		t.Fatalf("upload: %d %s", code, body)
	}
	var file api.SupportRequestFile
	_ = json.Unmarshal(body, &file)
	if file.Name != "backups-fehler.png" || file.Size != int64(len(png)) || file.ContentType == nil || *file.ContentType != "image/png" {
		t.Fatalf("file: %+v", file)
	}
	raw, err := f.e.db.GetTicketFile(context.Background(), file.Id)
	if err != nil || bytes.Contains(raw.Data, []byte("PNG")) {
		t.Fatalf("stored in the clear: %v", err)
	}
	big := bytes.Repeat([]byte("x"), ticketMaxFile+1)
	if code, _, _ := f.lena.raw("POST", path, "application/octet-stream", bytes.NewReader(big), nil); code != 413 {
		t.Fatalf("11 MB: %d", code)
	}
	dl := fmt.Sprintf("/support/requests/%d/files/%s", r.Number, file.Id)
	code, hdr, data := f.tom.raw("GET", dl, "", nil, nil)
	if code != 200 || !bytes.Equal(data, png) || !strings.Contains(hdr.Get("Content-Disposition"), "backups-fehler.png") {
		t.Fatalf("download: %d %s", code, hdr)
	}
	if code, _, _ := f.adminA.raw("GET", dl, "", nil, nil); code != 404 {
		t.Fatalf("other tenant: %d", code)
	}
	// Retention: content after 90 days, requests after two years.
	f.e.h.cleanupTickets(context.Background(), time.Now().Add(91*24*time.Hour))
	if code, _, _ := f.tom.raw("GET", dl, "", nil, nil); code != 410 {
		t.Fatalf("after 90 days: %d", code)
	}
	d, _ := f.get(t, f.lena, r.Number)
	if len(d.Messages[0].Files) != 1 || !d.Messages[0].Files[0].Purged {
		t.Fatalf("purged file: %+v", d.Messages[0].Files)
	}
	f.e.h.cleanupTickets(context.Background(), time.Now().Add(2*366*24*time.Hour))
	if _, code := f.get(t, f.lena, r.Number); code != 404 {
		t.Fatalf("after two years: %d", code)
	}
}

// escalate brings a request to the operator and hands it to the vendor.
func (f *ticketFixture) toOperator(t *testing.T) api.SupportRequest {
	t.Helper()
	r := f.create(t, f.lena, "Backups vom Stack dms schlagen fehl")
	base := fmt.Sprintf("/support/requests/%d", r.Number)
	post(t, f.tom, base+"/messages", api.SupportRequestMessageInput{Kind: "note", Text: "Tom intern"}, 200)
	post(t, f.tom, base+"/forward", api.SupportRequestForward{Direction: "up", Text: "Kann ich nicht beheben, Ziel gehört NetHost"}, 200)
	post(t, f.adminB, base+"/forward", api.SupportRequestForward{Direction: "up", Text: "Bitte an den Hersteller"}, 200)
	d, _ := f.get(t, f.admin, r.Number)
	return d
}

func msgIDs(r api.SupportRequest, kinds ...string) []string {
	var out []string
	for _, m := range r.Messages {
		if slices.Contains(kinds, string(m.Kind)) {
			out = append(out, m.Id)
		}
	}
	return out
}

// TestSupportRequestEscalation: the operator hands over to the vendor with
// the licence key and installation ID, retries with the same idempotency
// key, fetches answers with the cursor, and the answers come back.
func TestSupportRequestEscalation(t *testing.T) {
	f := newTicketFixture(t)
	d := f.toOperator(t)
	base := fmt.Sprintf("/support/requests/%d", d.Number)
	// Only the operator.
	post(t, f.adminB, base+"/escalate", api.SupportRequestEscalation{Text: "x"}, 403)

	var vs api.VendorSupport
	if code := f.admin.do("GET", "/support/vendor", nil, &vs); code != 200 || !vs.Available || !vs.Eligible || vs.ResponseHours == nil ||
		*vs.ResponseHours != 4 || vs.KeyMasked == nil || strings.Contains(*vs.KeyMasked, "H4MZ") || vs.Reachable != "ok" {
		t.Fatalf("vendor support: %d %+v", code, vs)
	}
	f.adminB.do("GET", "/support/vendor", nil, &vs)
	if vs.Available {
		t.Fatalf("provider without the server: %+v", vs)
	}

	// Two temporary errors: the same idempotency key three times, one request at the shop.
	f.shop.failCreate = 2
	body := api.SupportRequestEscalation{Text: "Bei unserem Unter-Mandanten brechen seit Montag alle Backups ab",
		MessageIds: ptr(msgIDs(d, "message")), Bundle: ptr(true), Names: ptr(false), Priority: ptr(api.SupportRequestEscalationPriorityHigh),
		Notify: ptr(true)}
	e := post(t, f.admin, base+"/escalate", body, 200)
	if len(f.shop.keys) != 3 || f.shop.keys[0] != f.shop.keys[2] || len(f.shop.keys[0]) < 16 || len(f.shop.created) != 1 {
		t.Fatalf("keys %v, created %d", f.shop.keys, len(f.shop.created))
	}
	if e.Level != api.SupportRequestLevelVendor || e.Status != api.SupportRequestStatusVendor || e.Escalation == nil ||
		e.Escalation.State != "sent" || e.Escalation.VendorNumber == nil || *e.Escalation.VendorNumber != "#1046" {
		t.Fatalf("escalated: %s %s %+v", e.Level, e.Status, e.Escalation)
	}
	payload := f.shop.created[0]
	raw, _ := json.Marshal(payload)
	if payload["priority"] != "high" || payload["installation_ticket"] != fmt.Sprint(d.Number) ||
		strings.Contains(string(raw), "Lena Muster") || strings.Contains(string(raw), "Tom Muster") || strings.Contains(string(raw), "Kanzlei Weber KG") ||
		!strings.Contains(string(raw), "Benutzer von Mandant A") || strings.Contains(string(raw), "Tom intern") {
		t.Fatalf("payload: %s", raw)
	}
	msgs, _ := payload["messages"].([]any)
	if last, _ := msgs[len(msgs)-1].(map[string]any); last == nil || !strings.Contains(fmt.Sprint(last["text"]), "brechen seit Montag") {
		t.Fatalf("last message: %v", msgs)
	}
	if payload["bundle_summary"] == nil || len(f.shop.bundles[0]) == 0 {
		t.Fatalf("no bundle")
	}
	zr, err := zip.NewReader(bytes.NewReader(f.shop.bundles[0]), int64(len(f.shop.bundles[0])))
	if err != nil || !slices.ContainsFunc(zr.File, func(z *zip.File) bool { return z.Name == "status.json" }) {
		t.Fatalf("bundle: %v", err)
	}
	// Lower levels: that the vendor was called in, by the organisation, nothing of the text.
	lr, _ := f.get(t, f.lena, d.Number)
	if lr.Status != "vendor" || hasText(lr, "brechen seit Montag") || lr.EscalatedBy == nil {
		t.Fatalf("Lena after the hand-over: %s %v", lr.Status, texts(lr))
	}
	post(t, f.admin, base+"/escalate", body, 409)

	// Answers come back with the cursor; a remote support request shows the grant button.
	f.shop.mu.Lock()
	f.shop.updates = []map[string]any{
		{"id": 3051, "type": "reply", "author": map[string]any{"name": "Marc Backes", "org": "CON10ER", "role": "manufacturer"},
			"text": "Danke für das Paket! Teilgröße auf 8 MB setzen.", "created_at": time.Now().UTC(),
			"attachments": []map[string]any{{"id": 77, "filename": "anleitung.txt", "content_type": "text/plain", "size": 25}}},
		{"id": 3052, "type": "remote_support_request", "author": map[string]any{"name": "Marc Backes"}, "text": "Bitte 1 Stunde nur ansehen",
			"remote_support": map[string]any{"mode": "read", "tenants": []string{"Kanzlei Weber KG"}, "duration": "1h"}, "created_at": time.Now().UTC()},
	}
	f.shop.mu.Unlock()
	now := time.Now().UTC()
	f.e.h.vendorTick(context.Background(), now.Add(2*time.Minute))
	f.e.h.vendorTick(context.Background(), now.Add(2*time.Minute)) // not due again
	ar, _ := f.get(t, f.admin, d.Number)
	var reply, remote *api.SupportRequestMessage
	for i := range ar.Messages {
		switch ar.Messages[i].Kind {
		case "vendor":
			reply = &ar.Messages[i]
		case "remote_request":
			remote = &ar.Messages[i]
		}
	}
	if reply == nil || reply.AuthorName != "Marc Backes" || reply.VendorFiles == nil || len(*reply.VendorFiles) != 1 ||
		remote == nil || remote.Remote == nil || remote.Remote.Minutes != 60 || remote.Remote.Mode != "read" ||
		!slices.Equal(remote.Remote.TenantIds, []string{f.sub.Id}) {
		t.Fatalf("answers: %v %v", texts(ar), f.shop.sinces)
	}
	if len(f.shop.sinces) != 1 || f.shop.sinces[0] != "" {
		t.Fatalf("polls: %v", f.shop.sinces)
	}
	f.e.h.vendorTick(context.Background(), now.Add(5*time.Minute))
	if len(f.shop.sinces) != 2 || f.shop.sinces[1] != "3052" {
		t.Fatalf("cursor: %v", f.shop.sinces)
	}
	ar, _ = f.get(t, f.admin, d.Number)
	if n := len(msgIDs(ar, "vendor", "remote_request")); n != 2 {
		t.Fatalf("answers twice: %d", n)
	}
	var notices []api.UserNotice
	f.admin.do("GET", "/auth/me/notices", nil, &notices)
	if !slices.ContainsFunc(notices, func(x api.UserNotice) bool { return x.Data["event"] == "vendor_reply" }) ||
		!slices.ContainsFunc(notices, func(x api.UserNotice) bool { return x.Data["event"] == "remote_request" }) {
		t.Fatalf("operator notices: %+v", notices)
	}
	// The vendor's file through the server.
	code, _, data := f.admin.raw("GET", fmt.Sprintf("%s/vendor-files/77", base), "", nil, nil)
	if code != 200 || !strings.Contains(string(data), "8 MB") {
		t.Fatalf("vendor file: %d %s", code, data)
	}

	// Lena sees the answer only once it is released.
	if lr, _ := f.get(t, f.lena, d.Number); hasText(lr, "Teilgröße") || hasText(lr, "1 Stunde") {
		t.Fatalf("Lena before the release: %v", texts(lr))
	}
	post(t, f.adminB, base+"/messages/"+reply.Id+"/release", nil, 403)
	post(t, f.admin, base+"/messages/"+reply.Id+"/release", nil, 200)
	if lr, _ := f.get(t, f.lena, d.Number); !hasText(lr, "Teilgröße") || hasText(lr, "1 Stunde") {
		t.Fatalf("Lena after the release: %v", texts(lr))
	}

	// Follow-up to the vendor.
	if ar.Actions.FollowUp == nil || !*ar.Actions.FollowUp {
		t.Fatalf("follow-up: %+v", ar.Actions)
	}
	post(t, f.admin, base+"/messages", api.SupportRequestMessageInput{Kind: "vendor", Text: "Teilgröße ist auf 8 MB"}, 200)
	if len(f.shop.followUps) != 1 || f.shop.followUps[0]["text"] != "Teilgröße ist auf 8 MB" {
		t.Fatalf("follow-ups: %v", f.shop.followUps)
	}
	if f.shop.badAuth != 0 || slices.ContainsFunc(f.shop.installHdrs, func(s string) bool { return s != shopInst }) {
		t.Fatalf("auth: %d %v", f.shop.badAuth, f.shop.installHdrs)
	}
}

// TestSupportRequestEscalationRefused: Community and offline installations
// do not hand over; a refusal of the shop stores nothing; a hand-over the
// shop cannot take now is sent later with the same key.
func TestSupportRequestEscalationRefused(t *testing.T) {
	f := newTicketFixture(t)
	d := f.toOperator(t)
	base := fmt.Sprintf("/support/requests/%d", d.Number)
	body := api.SupportRequestEscalation{Text: "Bitte helfen"}

	f.edition = license.EditionCommunity
	if st, code := errCode(t, f.admin, "POST", base+"/escalate", body); st != 403 || code != "community" {
		t.Fatalf("community: %d %s", st, code)
	}
	var vs api.VendorSupport
	f.admin.do("GET", "/support/vendor", nil, &vs)
	if vs.Eligible || vs.Reason == nil || *vs.Reason != "community" || vs.SupportUrl == "" || vs.SupportEmail != "hello@con10er.com" {
		t.Fatalf("community vendor support: %+v", vs)
	}
	f.edition, f.offline = license.EditionPro, true
	if st, code := errCode(t, f.admin, "POST", base+"/escalate", body); st != 403 || code != "offline" {
		t.Fatalf("offline: %d %s", st, code)
	}
	f.offline = false
	// The shop refuses (e.g. the licence is Community there): 403 with its message, nothing stored.
	f.shop.refuse = "community_not_eligible"
	if st, code := errCode(t, f.admin, "POST", base+"/escalate", body); st != 403 || code != "community_not_eligible" {
		t.Fatalf("shop refusal: %d %s", st, code)
	}
	if ar, _ := f.get(t, f.admin, d.Number); ar.Escalation != nil || ar.Status == "vendor" {
		t.Fatalf("stored after a refusal: %+v", ar.Escalation)
	}
	f.shop.refuse = ""

	// The shop is down: pending, sent later with the same key.
	f.shop.failCreate = 100
	e := post(t, f.admin, base+"/escalate", body, 200)
	if e.Escalation == nil || e.Escalation.State != "pending" || len(f.shop.keys) != 3 {
		t.Fatalf("pending: %+v %v", e.Escalation, f.shop.keys)
	}
	key := f.shop.keys[0]
	f.shop.failCreate = 0
	f.e.h.vendorTick(context.Background(), time.Now().Add(10*time.Minute))
	ar, _ := f.get(t, f.admin, d.Number)
	if ar.Escalation == nil || ar.Escalation.State != "sent" || f.shop.keys[len(f.shop.keys)-1] != key || len(f.shop.created) != 1 {
		t.Fatalf("after the retry: %+v %v", ar.Escalation, f.shop.keys)
	}
	// Polls with a refusal stop and show the message.
	f.shop.refuse = "license_inactive"
	f.e.h.vendorTick(context.Background(), time.Now().Add(20*time.Minute))
	ar, _ = f.get(t, f.admin, d.Number)
	if ar.Escalation.ErrorCode == nil || *ar.Escalation.ErrorCode != "license_inactive" {
		t.Fatalf("refused poll: %+v", ar.Escalation)
	}
	f.admin.do("GET", "/support/vendor", nil, &vs)
	if vs.Reason == nil || *vs.Reason != "refused" || vs.Message == nil {
		t.Fatalf("refusal shown: %+v", vs)
	}
}

// TestSupportRequestStore: numbers count up, the thread keeps its order.
func TestSupportRequestStore(t *testing.T) {
	f := newTicketFixture(t)
	a := f.create(t, f.lena, "Eins")
	b := f.create(t, f.lena, "Zwei")
	if b.Number != a.Number+1 {
		t.Fatalf("numbers: %d %d", a.Number, b.Number)
	}
	got, err := f.e.db.GetTicket(context.Background(), "#2")
	if err != nil || got.Subject != "Zwei" || got.TenantID != f.sub.Id || got.ProviderID != f.b.Id {
		t.Fatalf("by number: %+v %v", got, err)
	}
	if _, err := f.e.db.GetTicket(context.Background(), "99"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}

// TestSupportRequestMail: the mail to the person carries the provider's
// name, the answer and the note that it does not come from con10er.com.
func TestSupportRequestMail(t *testing.T) {
	prov := store.Tenant{ID: "p", Name: "NetHost GmbH", Provider: true}
	lv := &ticketLevels{tenant: store.Tenant{ID: "t", Name: "Kanzlei Weber"}, provider: &prov}
	tk := store.Ticket{Number: 88, Subject: "Backups vom Stack dms schlagen fehl", RequesterName: "Lena Fischer"}
	c := ticketMail("de", "Lena Fischer", noticeForRequester, tk, ticketEvent{kind: "reply", actor: store.User{DisplayName: "Sven Hartmann"},
		text: "Kurzes Update: Der Hersteller hat die Ursache gefunden.", level: store.TicketLevelProvider}, lv, prov.Name, "https://c10.example/help/requests/88")
	m := c.render("lena@example.org")
	if m.Subject != "Neue Antwort auf deine Anfrage #88" || !strings.Contains(m.HTML, "NetHost GmbH") || !strings.Contains(m.HTML, "Kurzes Update") ||
		!strings.Contains(m.Text, "nicht von con10er.com") || !strings.Contains(m.Text, "Sven Hartmann hat auf deine Anfrage #88") {
		t.Fatalf("mail: %s\n%s", m.Subject, m.Text)
	}
	c = ticketMail("en", "Tom", noticeForAdmin, tk, ticketEvent{kind: "created", actor: store.User{DisplayName: "Lena Fischer"}, text: "Hallo",
		level: store.TicketLevelTenant}, lv, "", "https://c10.example/help/inbox/88")
	if m := c.render("tom@example.org"); !strings.HasPrefix(m.Subject, "New request #88 from Lena Fischer") || strings.Contains(m.HTML, "NetHost") {
		t.Fatalf("admin mail: %s", m.Subject)
	}
}
