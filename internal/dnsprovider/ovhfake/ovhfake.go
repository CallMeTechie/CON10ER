// Package ovhfake is a stand-in for the OVHcloud API for tests. It follows
// the published description of the API strictly (signature, clock, rights
// per path, record schema, refresh) and refuses everything else. What it
// serves as DNS are only the published records, as at OVH.
package ovhfake

import (
	"crypto/sha1" //nolint:gosec // the signature scheme of the OVH API
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Rule is one granted right, e.g. GET /domain/zone/example.de/record/*.
type Rule struct {
	Method string `json:"method"`
	Path   string `json:"path"`
}

// Record is domain.zone.Record.
type Record struct {
	ID        int64  `json:"id"`
	Zone      string `json:"zone"`
	FieldType string `json:"fieldType"`
	SubDomain string `json:"subDomain"`
	Target    string `json:"target"`
	TTL       int64  `json:"ttl"`
}

// API is the fake with one account.
type API struct {
	AppKey, AppSecret, ConsumerKey string
	Rules                          []Rule
	Zones                          []string
	// Skew is how far the clock of the API is ahead of ours.
	Skew time.Duration
	// Status of the consumer key: validated, expired, refused, pendingValidation.
	Status string
	// HideCredential refuses /auth/currentCredential.
	HideCredential bool
	// FailRefresh makes the next refreshes fail.
	FailRefresh int

	mu        sync.Mutex
	next      int64
	pending   []Record
	published []Record
	log       []string

	srv *httptest.Server
}

// ZoneRules are the rights CON10ER asks for on its token page.
func ZoneRules(zone string) []Rule {
	p := "/domain/zone/" + zone
	return []Rule{{"GET", p + "/record"}, {"GET", p + "/record/*"}, {"POST", p + "/record"}, {"DELETE", p + "/record/*"}, {"POST", p + "/refresh"}}
}

// New starts a fake for one zone with the rights CON10ER asks for.
func New(zone string) *API {
	a := &API{AppKey: "appkey0123456789", AppSecret: "appsecret0123456789abcdef01234567", ConsumerKey: "consumer0123456789abcdef012345678",
		Rules: ZoneRules(zone), Zones: []string{zone}, Status: "validated", Skew: 90 * time.Second, next: 1000}
	a.srv = httptest.NewServer(http.HandlerFunc(a.serve))
	return a
}

// Close stops the server.
func (a *API) Close() { a.srv.Close() }

// URL is the endpoint.
func (a *API) URL() string { return a.srv.URL + "/1.0" }

// Token is the access as CON10ER stores it.
func (a *API) Token() string {
	return "eu:" + a.AppKey + ":" + a.AppSecret + ":" + a.ConsumerKey
}

// Seed adds a published record of somebody else and returns its id.
func (a *API) Seed(zone, sub, typ, target string) int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.next++
	r := Record{ID: a.next, Zone: zone, FieldType: typ, SubDomain: sub, Target: target}
	a.pending = append(a.pending, r)
	a.published = append(a.published, r)
	return r.ID
}

// Published returns the values the name servers hand out.
func (a *API) Published(zone, sub, typ string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return values(a.published, zone, sub, typ)
}

// Stored returns the values of the zone, published or not.
func (a *API) Stored(zone, sub, typ string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return values(a.pending, zone, sub, typ)
}

// Log returns the accepted calls, "METHOD path".
func (a *API) Log() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.log)
}

func values(recs []Record, zone, sub, typ string) []string {
	var out []string
	for _, r := range recs {
		if r.Zone == zone && r.SubDomain == sub && r.FieldType == typ {
			out = append(out, strings.Trim(r.Target, `"`))
		}
	}
	slices.Sort(out)
	return out
}

func answer(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func refuse(w http.ResponseWriter, status int, class, code, msg string) {
	v := map[string]string{"class": class, "message": msg}
	if code != "" {
		v["errorCode"] = code
	}
	answer(w, status, v)
}

func (a *API) granted(method, path string) bool {
	for _, r := range a.Rules {
		if r.Method != method {
			continue
		}
		if pre, _, wild := strings.Cut(r.Path, "*"); r.Path == path || wild && strings.HasPrefix(path, pre) {
			return true
		}
	}
	return false
}

func (a *API) serve(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	path, ok := strings.CutPrefix(r.URL.Path, "/1.0")
	if !ok {
		refuse(w, 404, "Client::NotFound", "", "Got an invalid (or empty) URL")
		return
	}
	now := time.Now().Add(a.Skew).Unix()
	if r.Method == http.MethodGet && path == "/auth/time" {
		answer(w, 200, now)
		return
	}
	h := r.Header
	switch {
	case h.Get("X-Ovh-Application") != a.AppKey:
		refuse(w, 403, "Client::Forbidden", "INVALID_KEY", "This application key is invalid")
		return
	case h.Get("X-Ovh-Consumer") != a.ConsumerKey:
		refuse(w, 403, "Client::Forbidden", "INVALID_CREDENTIAL", "This credential does not exist")
		return
	case a.Status != "validated":
		refuse(w, 403, "Client::Forbidden", "NOT_CREDENTIAL", "This credential is not valid")
		return
	}
	ts, err := strconv.ParseInt(h.Get("X-Ovh-Timestamp"), 10, 64)
	if err != nil || ts < now-30 || ts > now+30 {
		refuse(w, 400, "Client::BadRequest", "QUERY_TIME_OUT", "Query out of time")
		return
	}
	full := "http://" + r.Host + r.RequestURI
	sum := sha1.Sum([]byte(a.AppSecret + "+" + a.ConsumerKey + "+" + r.Method + "+" + full + "+" + string(raw) + "+" + h.Get("X-Ovh-Timestamp"))) //nolint:gosec // see above
	if h.Get("X-Ovh-Signature") != "$1$"+hex.EncodeToString(sum[:]) {
		refuse(w, 400, "Client::BadRequest", "INVALID_SIGNATURE", "Invalid signature")
		return
	}
	if len(raw) > 0 && !strings.HasPrefix(h.Get("Content-Type"), "application/json") {
		refuse(w, 415, "Client::UnsupportedMediaType", "", "Unsupported media type")
		return
	}
	if path == "/auth/currentCredential" && r.Method == http.MethodGet {
		if a.HideCredential {
			refuse(w, 403, "Client::Forbidden", "NOT_GRANTED_CALL", "This call has not been granted")
			return
		}
		answer(w, 200, map[string]any{"credentialId": 1, "applicationId": 1, "ovhSupport": false, "status": a.Status, "rules": a.Rules,
			"creation": "2026-01-01T00:00:00+01:00", "expiration": "2027-12-24T00:00:00+01:00", "lastUse": nil, "allowedIPs": nil})
		return
	}
	if !a.granted(r.Method, path) {
		refuse(w, 403, "Client::Forbidden", "NOT_GRANTED_CALL", "This call has not been granted")
		return
	}
	a.log = append(a.log, r.Method+" "+path)
	a.zone(w, r, path, raw)
}

func (a *API) zone(w http.ResponseWriter, r *http.Request, path string, raw []byte) {
	parts := strings.Split(strings.TrimPrefix(path, "/domain/zone/"), "/")
	if !strings.HasPrefix(path, "/domain/zone/") || len(parts) < 2 {
		refuse(w, 404, "Client::NotFound", "", "Got an invalid (or empty) URL")
		return
	}
	zone := parts[0]
	if !slices.Contains(a.Zones, zone) {
		refuse(w, 404, "Client::NotFound", "", "This service does not exist")
		return
	}
	switch {
	case parts[1] == "refresh" && len(parts) == 2 && r.Method == http.MethodPost:
		if a.FailRefresh > 0 {
			a.FailRefresh--
			refuse(w, 500, "Server::InternalServerError", "", "Internal server error")
			return
		}
		a.published = slices.Clone(a.pending)
		answer(w, 200, nil)
	case parts[1] == "record" && len(parts) == 2 && r.Method == http.MethodGet:
		q := r.URL.Query()
		ids := []int64{}
		for _, rec := range a.pending {
			if rec.Zone != zone || q.Get("fieldType") != "" && rec.FieldType != q.Get("fieldType") ||
				q.Get("subDomain") != "" && !strings.Contains(rec.SubDomain, q.Get("subDomain")) {
				continue // like at OVH, an empty filter filters nothing
			}
			ids = append(ids, rec.ID)
		}
		answer(w, 200, ids)
	case parts[1] == "record" && len(parts) == 2 && r.Method == http.MethodPost:
		var in struct {
			FieldType string `json:"fieldType"`
			SubDomain string `json:"subDomain"`
			Target    string `json:"target"`
			TTL       int64  `json:"ttl"`
		}
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil || in.FieldType == "" || in.Target == "" {
			refuse(w, 400, "Client::BadRequest", "", "Missing or unknown parameter")
			return
		}
		a.next++
		rec := Record{ID: a.next, Zone: zone, FieldType: in.FieldType, SubDomain: in.SubDomain, Target: in.Target, TTL: in.TTL}
		if in.FieldType == "TXT" && !strings.HasPrefix(rec.Target, `"`) {
			rec.Target = `"` + rec.Target + `"`
		}
		a.pending = append(a.pending, rec)
		answer(w, 200, rec)
	case parts[1] == "record" && len(parts) == 3:
		id, _ := strconv.ParseInt(parts[2], 10, 64)
		i := slices.IndexFunc(a.pending, func(x Record) bool { return x.ID == id && x.Zone == zone })
		if i < 0 {
			refuse(w, 404, "Client::NotFound", "", "The requested object (id = "+parts[2]+") does not exist")
			return
		}
		switch r.Method {
		case http.MethodGet:
			answer(w, 200, a.pending[i])
		case http.MethodDelete:
			a.pending = slices.Delete(slices.Clone(a.pending), i, i+1)
			answer(w, 200, nil)
		default:
			refuse(w, 405, "Client::MethodNotAllowed", "", "Method not allowed")
		}
	default:
		refuse(w, 404, "Client::NotFound", "", "Got an invalid (or empty) URL")
	}
}
