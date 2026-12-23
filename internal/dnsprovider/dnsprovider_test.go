package dnsprovider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

const goodToken = "secret-token"

// memDNS is the record store behind the fake APIs: key "fqdn type" -> values.
type memDNS struct {
	mu   sync.Mutex
	recs map[string][]string
	ids  map[string]string // id -> key|value
	n    int
}

func newMem() *memDNS { return &memDNS{recs: map[string][]string{}, ids: map[string]string{}} }

func (m *memDNS) add(key, v string) string {
	m.recs[key] = append(m.recs[key], v)
	m.n++
	id := fmt.Sprint(m.n)
	m.ids[id] = key + "|" + v
	return id
}

func (m *memDNS) del(id string) bool {
	kv, ok := m.ids[id]
	if !ok {
		return false
	}
	key, v, _ := strings.Cut(kv, "|")
	m.recs[key] = slices.DeleteFunc(m.recs[key], func(x string) bool { return x == v })
	delete(m.ids, id)
	return true
}

func (m *memDNS) idsOf(key string) map[string]string {
	out := map[string]string{}
	for id, kv := range m.ids {
		k, v, _ := strings.Cut(kv, "|")
		if k == key {
			out[id] = v
		}
	}
	return out
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func cloudflareFake(m *memDNS) http.Handler {
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+goodToken {
				writeJSON(w, 403, map[string]any{"errors": []map[string]any{{"message": "Invalid API Token"}}})
				return
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			h(w, r)
		}
	}
	mux.HandleFunc("GET /user/tokens/verify", auth(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]any{"result": map[string]any{"status": "active"}})
	}))
	mux.HandleFunc("GET /zones", auth(func(w http.ResponseWriter, r *http.Request) {
		var res []any
		if r.URL.Query().Get("name") == "example.de" {
			res = append(res, map[string]any{"id": "z1", "name": "example.de"})
		}
		writeJSON(w, 200, map[string]any{"result": res})
	}))
	mux.HandleFunc("GET /zones/z1/dns_records", auth(func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Query().Get("name") + " " + r.URL.Query().Get("type")
		res := []any{}
		for id, v := range m.idsOf(key) {
			res = append(res, map[string]any{"id": id, "content": v})
		}
		writeJSON(w, 200, map[string]any{"result": res})
	}))
	mux.HandleFunc("POST /zones/z1/dns_records", auth(func(w http.ResponseWriter, r *http.Request) {
		var rec cfRecord
		_ = json.NewDecoder(r.Body).Decode(&rec)
		if rec.Proxied != nil && *rec.Proxied {
			writeJSON(w, 400, map[string]any{"errors": []map[string]any{{"message": "proxied"}}})
			return
		}
		m.add(rec.Name+" "+rec.Type, rec.Content)
		writeJSON(w, 200, map[string]any{"result": rec})
	}))
	mux.HandleFunc("DELETE /zones/z1/dns_records/{id}", auth(func(w http.ResponseWriter, r *http.Request) {
		m.del(r.PathValue("id"))
		writeJSON(w, 200, map[string]any{})
	}))
	return mux
}

func hetznerFake(m *memDNS) http.Handler {
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+goodToken {
				writeJSON(w, 401, map[string]any{"error": map[string]any{"message": "unable to authenticate"}})
				return
			}
			if r.PathValue("zone") != "example.de" {
				writeJSON(w, 404, map[string]any{"error": map[string]any{"message": "zone not found"}})
				return
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			h(w, r)
		}
	}
	key := func(name, typ string) string {
		if name == "@" {
			return "example.de " + typ
		}
		return name + ".example.de " + typ
	}
	records := func(vals []string) []map[string]string {
		out := []map[string]string{}
		for _, v := range vals {
			out = append(out, map[string]string{"value": v})
		}
		return out
	}
	mux.HandleFunc("GET /zones/{zone}", auth(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]any{"zone": map[string]any{"name": "example.de"}})
	}))
	mux.HandleFunc("GET /zones/{zone}/rrsets/{name}/{type}", auth(func(w http.ResponseWriter, r *http.Request) {
		vals := m.recs[key(r.PathValue("name"), r.PathValue("type"))]
		if len(vals) == 0 {
			writeJSON(w, 404, map[string]any{"error": map[string]any{"message": "rrset not found"}})
			return
		}
		writeJSON(w, 200, map[string]any{"rrset": map[string]any{"records": records(vals)}})
	}))
	set := func(k string, recs []struct {
		Value string `json:"value"`
	}) {
		m.recs[k] = nil
		for _, x := range recs {
			if strings.HasSuffix(k, " TXT") && !strings.HasPrefix(x.Value, `"`) {
				panic("TXT not quoted")
			}
			m.recs[k] = append(m.recs[k], x.Value)
		}
	}
	mux.HandleFunc("POST /zones/{zone}/rrsets", auth(func(w http.ResponseWriter, r *http.Request) {
		var in hzRRSet
		_ = json.NewDecoder(r.Body).Decode(&in)
		set(key(in.Name, in.Type), in.Records)
		writeJSON(w, 201, map[string]any{})
	}))
	mux.HandleFunc("POST /zones/{zone}/rrsets/{name}/{type}/actions/set_records", auth(func(w http.ResponseWriter, r *http.Request) {
		var in hzRRSet
		_ = json.NewDecoder(r.Body).Decode(&in)
		set(key(r.PathValue("name"), r.PathValue("type")), in.Records)
		writeJSON(w, 201, map[string]any{})
	}))
	mux.HandleFunc("POST /zones/{zone}/rrsets/{name}/{type}/actions/add_records", auth(func(w http.ResponseWriter, r *http.Request) {
		var in hzRRSet
		_ = json.NewDecoder(r.Body).Decode(&in)
		k := key(r.PathValue("name"), r.PathValue("type"))
		if len(m.recs[k]) > 0 && in.TTL != nil {
			writeJSON(w, 422, map[string]any{"error": map[string]any{"message": "ttl differs from the RRset"}})
			return
		}
		for _, x := range in.Records {
			m.recs[k] = append(m.recs[k], x.Value)
		}
		writeJSON(w, 201, map[string]any{})
	}))
	mux.HandleFunc("POST /zones/{zone}/rrsets/{name}/{type}/actions/remove_records", auth(func(w http.ResponseWriter, r *http.Request) {
		var in hzRRSet
		_ = json.NewDecoder(r.Body).Decode(&in)
		k := key(r.PathValue("name"), r.PathValue("type"))
		for _, x := range in.Records {
			m.recs[k] = slices.DeleteFunc(m.recs[k], func(v string) bool { return v == x.Value })
		}
		writeJSON(w, 201, map[string]any{})
	}))
	mux.HandleFunc("DELETE /zones/{zone}/rrsets/{name}/{type}", auth(func(w http.ResponseWriter, r *http.Request) {
		delete(m.recs, key(r.PathValue("name"), r.PathValue("type")))
		writeJSON(w, 201, map[string]any{})
	}))
	return mux
}

func ionosFake(m *memDNS) http.Handler {
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-API-Key") != goodToken {
				writeJSON(w, 401, []map[string]any{{"code": "UNAUTHORIZED", "message": "The customer is not authorized"}})
				return
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			h(w, r)
		}
	}
	mux.HandleFunc("GET /zones", auth(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, []any{map[string]any{"id": "zid", "name": "example.de"}, map[string]any{"id": "o", "name": "other.de"}})
	}))
	mux.HandleFunc("GET /zones/zid", auth(func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Query().Get("recordName") + " " + r.URL.Query().Get("recordType")
		recs := []any{}
		for id, v := range m.idsOf(key) {
			n, t, _ := strings.Cut(key, " ")
			recs = append(recs, map[string]any{"id": id, "name": n, "type": t, "content": v})
		}
		writeJSON(w, 200, map[string]any{"records": recs})
	}))
	mux.HandleFunc("POST /zones/zid/records", auth(func(w http.ResponseWriter, r *http.Request) {
		var in []ionosRecord
		_ = json.NewDecoder(r.Body).Decode(&in)
		for _, rec := range in {
			m.add(rec.Name+" "+rec.Type, rec.Content)
		}
		writeJSON(w, 201, in)
	}))
	mux.HandleFunc("DELETE /zones/zid/records/{id}", auth(func(w http.ResponseWriter, r *http.Request) {
		m.del(r.PathValue("id"))
		w.WriteHeader(200)
	}))
	return mux
}

func desecFake(m *memDNS) http.Handler {
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Token "+goodToken {
				writeJSON(w, 401, map[string]any{"detail": "Invalid token."})
				return
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			h(w, r)
		}
	}
	key := func(sub, typ string) string {
		if sub == "" || sub == "@" {
			return "example.de " + typ
		}
		return sub + ".example.de " + typ
	}
	mux.HandleFunc("GET /domains/example.de/", auth(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]any{"name": "example.de"})
	}))
	mux.HandleFunc("GET /domains/example.de/rrsets/{sub}/{type}/", auth(func(w http.ResponseWriter, r *http.Request) {
		vals := m.recs[key(r.PathValue("sub"), r.PathValue("type"))]
		if len(vals) == 0 {
			writeJSON(w, 404, map[string]any{"detail": "Not found."})
			return
		}
		writeJSON(w, 200, map[string]any{"records": vals})
	}))
	mux.HandleFunc("PATCH /domains/example.de/rrsets/", auth(func(w http.ResponseWriter, r *http.Request) {
		var in []struct {
			Subname string   `json:"subname"`
			Type    string   `json:"type"`
			TTL     int      `json:"ttl"`
			Records []string `json:"records"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		for _, s := range in {
			if s.TTL < 3600 {
				writeJSON(w, 400, map[string]any{"detail": "ttl too low"})
				return
			}
			m.recs[key(s.Subname, s.Type)] = s.Records
		}
		writeJSON(w, 200, in)
	}))
	return mux
}

func inwxFake(m *memDNS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		m.mu.Lock()
		defer m.mu.Unlock()
		if req.Method == "account.login" {
			if req.Params["user"] != "api-user" || req.Params["pass"] != goodToken {
				writeJSON(w, 200, map[string]any{"code": 2200, "msg": "Authentication error"})
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "domrobot", Value: "sess"})
			writeJSON(w, 200, map[string]any{"code": 1000, "resData": map[string]any{"tfa": "0"}})
			return
		}
		if c, err := r.Cookie("domrobot"); err != nil || c.Value != "sess" {
			writeJSON(w, 200, map[string]any{"code": 2200, "msg": "not logged in"})
			return
		}
		switch req.Method {
		case "nameserver.info":
			if req.Params["domain"] != "example.de" {
				writeJSON(w, 200, map[string]any{"code": 2303, "msg": "Object does not exist"})
				return
			}
			key := fmt.Sprint(req.Params["name"], " ", req.Params["type"])
			recs := []any{}
			for id, v := range m.idsOf(key) {
				var n int
				_, _ = fmt.Sscan(id, &n)
				recs = append(recs, map[string]any{"id": n, "content": v})
			}
			writeJSON(w, 200, map[string]any{"code": 1000, "resData": map[string]any{"record": recs}})
		case "nameserver.createRecord":
			m.add(fmt.Sprint(req.Params["name"], " ", req.Params["type"]), fmt.Sprint(req.Params["content"]))
			writeJSON(w, 200, map[string]any{"code": 1000})
		case "nameserver.deleteRecord":
			m.del(fmt.Sprint(req.Params["id"]))
			writeJSON(w, 200, map[string]any{"code": 1000})
		default:
			writeJSON(w, 200, map[string]any{"code": 2000, "msg": "unknown"})
		}
	})
}

func TestProviders(t *testing.T) {
	cases := []struct {
		kind  string
		token string
		fake  func(*memDNS) http.Handler
	}{
		{Cloudflare, goodToken, cloudflareFake},
		{Hetzner, goodToken, hetznerFake},
		{IONOS, goodToken, ionosFake},
		{DeSEC, goodToken, desecFake},
		{INWX, "api-user:" + goodToken, inwxFake},
	}
	ctx := context.Background()
	for _, c := range cases {
		t.Run(c.kind, func(t *testing.T) {
			mem := newMem()
			srv := httptest.NewServer(c.fake(mem))
			defer srv.Close()
			p, err := New(c.kind, c.token, "example.de", Options{BaseURL: srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			if desc, err := p.Verify(ctx); err != nil || !strings.Contains(desc, "example.de") {
				t.Fatalf("verify: %q %v", desc, err)
			}
			if vals, err := p.Get(ctx, "*", "A"); err != nil || len(vals) != 0 {
				t.Fatalf("empty get: %v %v", vals, err)
			}
			if err := p.Set(ctx, "*", "A", []string{"203.0.113.10"}, 300); err != nil {
				t.Fatal(err)
			}
			if err := p.Set(ctx, "*", "AAAA", []string{"2001:db8:10::10"}, 300); err != nil {
				t.Fatal(err)
			}
			if vals, _ := p.Get(ctx, "*", "A"); !slices.Equal(vals, []string{"203.0.113.10"}) {
				t.Fatalf("after set: %v", vals)
			}
			// DynDNS: the address changes.
			if err := p.Set(ctx, "*", "A", []string{"203.0.113.11"}, 300); err != nil {
				t.Fatal(err)
			}
			if vals, _ := p.Get(ctx, "*", "A"); !slices.Equal(vals, []string{"203.0.113.11"}) {
				t.Fatalf("after change: %v", vals)
			}
			// Delegation: NS with and without trailing dot.
			if err := p.Set(ctx, "apps", "NS", []string{"ns1.apps.example.de."}, 300); err != nil {
				t.Fatal(err)
			}
			if vals, _ := p.Get(ctx, "apps", "NS"); !slices.Equal(vals, []string{"ns1.apps.example.de"}) {
				t.Fatalf("ns: %v", vals)
			}
			// ACME TXT round trip.
			if err := p.Set(ctx, "_acme-challenge", "TXT", []string{"kX9q2"}, 60); err != nil {
				t.Fatal(err)
			}
			if vals, _ := p.Get(ctx, "_acme-challenge", "TXT"); !slices.Equal(vals, []string{"kX9q2"}) {
				t.Fatalf("txt: %v", vals)
			}
			if err := p.Delete(ctx, "_acme-challenge", "TXT"); err != nil {
				t.Fatal(err)
			}
			if vals, _ := p.Get(ctx, "_acme-challenge", "TXT"); len(vals) != 0 {
				t.Fatalf("after delete: %v", vals)
			}
			testChallenges(t, p)
			// A wrong token is reported as such.
			bad, _ := New(c.kind, strings.Replace(c.token, goodToken, "wrong", 1), "example.de", Options{BaseURL: srv.URL})
			if _, err := bad.Verify(ctx); err == nil {
				t.Fatal("wrong token verified")
			}
			// A zone the token cannot see.
			other, _ := New(c.kind, c.token, "unknown.de", Options{BaseURL: srv.URL})
			if _, err := other.Verify(ctx); err == nil {
				t.Fatal("unknown zone verified")
			}
		})
	}
}

// testChallenges: two challenges at once beside a TXT record of somebody
// else; adding and removing touches only the own value.
func testChallenges(t *testing.T, p Provider) {
	t.Helper()
	ctx := context.Background()
	const name = "_acme-challenge.shop"
	want := func(vals ...string) {
		t.Helper()
		got, err := p.Get(ctx, name, "TXT")
		if err != nil || !slices.Equal(got, vals) {
			t.Fatalf("got %v (%v), want %v", got, err, vals)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(p.Add(ctx, name, "TXT", "a-foreign", 300))
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, v := range []string{"b-domain", "c-wildcard"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = p.Add(ctx, name, "TXT", v, 60)
		}()
	}
	wg.Wait()
	must(errors.Join(errs...))
	want("a-foreign", "b-domain", "c-wildcard")
	must(p.Add(ctx, name, "TXT", "b-domain", 60)) // again: no duplicate
	want("a-foreign", "b-domain", "c-wildcard")
	must(p.Remove(ctx, name, "TXT", "b-domain"))
	want("a-foreign", "c-wildcard")
	must(p.Remove(ctx, name, "TXT", "b-domain")) // already gone
	must(p.Remove(ctx, name, "TXT", "c-wildcard"))
	want("a-foreign")
}

func TestNoAPI(t *testing.T) {
	if _, err := New(Strato, "x", "example.de", Options{}); !errors.Is(err, ErrNoAPI) {
		t.Errorf("strato: %v", err)
	}
	if _, err := New(INWX, "nocolon", "example.de", Options{}); err == nil {
		t.Error("inwx without password accepted")
	}
	if HasAPI(Other) || !HasAPI(Hetzner) {
		t.Error("HasAPI")
	}
}
