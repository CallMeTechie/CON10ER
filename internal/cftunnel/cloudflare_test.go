package cftunnel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeCloudflare implements the parts of the Cloudflare API the tunnel uses,
// in memory.
type fakeCloudflare struct {
	mu       sync.Mutex
	token    string
	accounts []Account
	tunnels  map[string]*RemoteTunnel
	ingress  map[string][]map[string]any
	zones    []Zone
	records  map[string]Record // id → record
	zoneOf   map[string]string // record id → zone id
	next     int
	calls    []string
}

func newFakeCloudflare() *fakeCloudflare {
	return &fakeCloudflare{token: "cf-api-token", accounts: []Account{{ID: "acc1", Name: "Heim"}}, tunnels: map[string]*RemoteTunnel{},
		ingress: map[string][]map[string]any{}, zones: []Zone{{ID: "z1", Name: "example.de"}}, records: map[string]Record{},
		zoneOf: map[string]string{}}
}

func (f *fakeCloudflare) id(prefix string) string {
	f.next++
	return fmt.Sprintf("%s-%04d", prefix, f.next)
}

func (f *fakeCloudflare) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	w.Header().Set("Content-Type", "application/json")
	reply := func(code int, result any) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": code < 300, "errors": []any{}, "result": result})
	}
	fail := func(code int, msg string) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "errors": []any{map[string]any{"code": 1000, "message": msg}}})
	}
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		fail(http.StatusUnauthorized, "Invalid API Token")
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	q := r.URL.Query()
	switch {
	case r.URL.Path == "/accounts":
		reply(200, f.accounts)
	case len(parts) >= 3 && parts[0] == "accounts" && parts[2] == "cfd_tunnel":
		switch {
		case len(parts) == 3 && r.Method == http.MethodGet:
			out := []RemoteTunnel{}
			for _, t := range f.tunnels {
				if t.Name == q.Get("name") {
					out = append(out, *t)
				}
			}
			reply(200, out)
		case len(parts) == 3 && r.Method == http.MethodPost:
			t := &RemoteTunnel{ID: f.id("tun"), Name: body["name"].(string)}
			f.tunnels[t.ID] = t
			reply(200, t)
		case len(parts) >= 4 && f.tunnels[parts[3]] == nil:
			fail(http.StatusNotFound, "Tunnel not found")
		case len(parts) == 4 && r.Method == http.MethodGet:
			reply(200, f.tunnels[parts[3]])
		case len(parts) == 4 && r.Method == http.MethodDelete:
			delete(f.tunnels, parts[3])
			reply(200, nil)
		case len(parts) == 5 && parts[4] == "token":
			reply(200, "eyJ-token-of-"+parts[3])
		case len(parts) == 5 && parts[4] == "connections":
			reply(200, nil)
		case len(parts) == 5 && parts[4] == "configurations" && r.Method == http.MethodPut:
			cfg := body["config"].(map[string]any)
			var ing []map[string]any
			for _, x := range cfg["ingress"].([]any) {
				ing = append(ing, x.(map[string]any))
			}
			f.ingress[parts[3]] = ing
			reply(200, nil)
		default:
			fail(http.StatusNotFound, "unknown")
		}
	case r.URL.Path == "/zones":
		out := []Zone{}
		for _, z := range f.zones {
			if z.Name == q.Get("name") {
				out = append(out, z)
			}
		}
		reply(200, out)
	case len(parts) >= 3 && parts[0] == "zones" && parts[2] == "dns_records":
		zone := parts[1]
		switch {
		case len(parts) == 3 && r.Method == http.MethodGet:
			out := []Record{}
			for id, rec := range f.records {
				if f.zoneOf[id] == zone && rec.Name == q.Get("name") {
					out = append(out, rec)
				}
			}
			reply(200, out)
		case len(parts) == 3 && r.Method == http.MethodPost:
			rec := Record{ID: f.id("rec"), Type: body["type"].(string), Name: body["name"].(string), Content: body["content"].(string),
				Proxied: body["proxied"].(bool)}
			f.records[rec.ID], f.zoneOf[rec.ID] = rec, zone
			reply(200, rec)
		case len(parts) == 4 && r.Method == http.MethodDelete:
			if _, ok := f.records[parts[3]]; !ok {
				fail(http.StatusNotFound, "Record not found")
				return
			}
			delete(f.records, parts[3])
			reply(200, map[string]string{"id": parts[3]})
		default:
			fail(http.StatusNotFound, "unknown")
		}
	default:
		fail(http.StatusNotFound, "unknown")
	}
}

func (f *fakeCloudflare) recordFor(name string) (Record, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.records {
		if r.Name == name {
			return r, true
		}
	}
	return Record{}, false
}

func TestSync(t *testing.T) {
	f := newFakeCloudflare()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	ctx := context.Background()
	api := API{Token: "cf-api-token", BaseURL: srv.URL}

	// A foreign A record is left alone and reported.
	f.records["foreign"] = Record{ID: "foreign", Type: "A", Name: "blog.example.de", Content: "192.0.2.1"}
	f.zoneOf["foreign"] = "z1"

	in := SyncInput{TunnelName: "con10er-nas-keller", Service: OriginService(),
		Hostnames: []string{"shop.example.de", "api.shop.example.de", "blog.example.de", "app.other.org", "shop.example.de"}}
	res, err := api.Sync(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if res.AccountID != "acc1" || res.TunnelID == "" || !res.Created || res.Token != "eyJ-token-of-"+res.TunnelID {
		t.Fatalf("result %+v", res)
	}
	if len(res.Records) != 2 || len(res.Problems) != 2 || !strings.Contains(res.Problems["blog.example.de"], "überschreibt ihn nicht") ||
		!strings.Contains(res.Problems["app.other.org"], "nicht in diesem Cloudflare-Konto") {
		t.Fatalf("records %+v problems %+v", res.Records, res.Problems)
	}
	rec, ok := f.recordFor("api.shop.example.de")
	if !ok || rec.Type != "CNAME" || rec.Content != res.TunnelID+".cfargotunnel.com" || !rec.Proxied {
		t.Fatalf("record %+v", rec)
	}
	ing := f.ingress[res.TunnelID]
	if len(ing) != 5 || ing[0]["hostname"] != "api.shop.example.de" || ing[0]["service"] != "http://con10er-proxy:8880" ||
		ing[4]["service"] != "http_status:404" {
		t.Fatalf("ingress %+v", ing)
	}

	// Second run: same tunnel, nothing new; a removed hostname loses its record.
	in.AccountID, in.TunnelID, in.Records = res.AccountID, res.TunnelID, res.Records
	in.Hostnames = []string{"shop.example.de"}
	res2, err := api.Sync(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if res2.Created || res2.TunnelID != res.TunnelID || len(res2.Records) != 1 || res2.Records[0].Hostname != "shop.example.de" {
		t.Fatalf("second %+v", res2)
	}
	if _, ok := f.recordFor("api.shop.example.de"); ok {
		t.Fatal("record of removed hostname still there")
	}
	if _, ok := f.recordFor("blog.example.de"); !ok {
		t.Fatal("foreign record removed")
	}

	// A tunnel deleted in the dashboard is found again by name or created.
	delete(f.tunnels, res.TunnelID)
	in.Records = res2.Records
	res3, err := api.Sync(ctx, in)
	if err != nil || !res3.Created || res3.TunnelID == res.TunnelID {
		t.Fatalf("recreated %+v %v", res3, err)
	}

	// Cleanup removes our records and the tunnel.
	left, err := api.Cleanup(ctx, res3.AccountID, res3.TunnelID, res3.Records, true)
	if err != nil || len(left) != 0 || len(f.tunnels) != 0 {
		t.Fatalf("cleanup %v %v %d", left, err, len(f.tunnels))
	}
	if _, ok := f.recordFor("shop.example.de"); ok {
		t.Fatal("record left after cleanup")
	}

	// A wrong token gives a plain message.
	_, err = API{Token: "falsch", BaseURL: srv.URL}.Sync(ctx, SyncInput{TunnelName: "x", Service: OriginService()})
	if err == nil || !strings.Contains(err.Error(), "lehnt das API-Token ab") {
		t.Fatalf("bad token: %v", err)
	}
	// Several accounts need an account ID.
	f.accounts = append(f.accounts, Account{ID: "acc2"})
	if _, err := api.Sync(ctx, SyncInput{TunnelName: "x", Service: OriginService()}); err == nil || !strings.Contains(err.Error(), "Konto-ID") {
		t.Fatalf("accounts: %v", err)
	}
}
