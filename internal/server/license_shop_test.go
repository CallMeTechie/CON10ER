package server

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/callmetechie/con10er/internal/api"
)

func eolFileFor(priv ed25519.PrivateKey, typ string, claims map[string]any) string {
	h, _ := json.Marshal(map[string]any{"alg": "EdDSA", "kid": "k1", "typ": typ})
	p, _ := json.Marshal(claims)
	in := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(p)
	tok := in + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, []byte(in)))
	b, _ := json.Marshal(map[string]any{"format": "gatecontrol-eol", "v": 1, "product": "con10er", "token": tok})
	return string(b)
}

func TestLicenseShopLinksReturnAndFiles(t *testing.T) {
	fake, srv := newFakeLicenseServer(t)
	e := newEnvWith(t, func(o *Options) {
		o.PublicURL = "https://c10.example.org"
		o.License = LicenseOptions{BaseURL: srv.URL, ShopURL: "https://shop.example/", NoLoop: true}
	})
	admin := e.admin()

	// Shop links: plan preselected, return link to this page, never the internal plan.
	var st api.LicenseStatus
	if code := admin.do("GET", "/license", nil, &st); code != 200 {
		t.Fatal(code)
	}
	ret := "https://c10.example.org/settings/server/license?license=return"
	if st.ShopUrl != "https://shop.example" || st.CustomerUrl != "https://shop.example/konto?return="+url.QueryEscape(ret) {
		t.Fatalf("links: %s %s", st.ShopUrl, st.CustomerUrl)
	}
	want := map[string]bool{"pro/month": true, "pro/year": true, "pro/lifetime": true, "provider/year": true, "provider-unlimited/year": true}
	for _, o := range st.Offers {
		u, err := url.Parse(o.Url)
		if err != nil || u.Host != "shop.example" || u.Path != "/kaufen" || u.Query().Get("plan") != string(o.Plan) ||
			u.Query().Get("interval") != string(o.Interval) || u.Query().Get("return") != ret {
			t.Errorf("offer %+v", o)
		}
		if strings.Contains(o.Url, "operator") || strings.Contains(o.Url, "betreiber") {
			t.Errorf("internal plan offered: %s", o.Url)
		}
		delete(want, string(o.Plan)+"/"+string(o.Interval))
	}
	if len(want) != 0 || len(st.Offers) != 5 || strings.Contains(st.CustomerUrl, "operator") {
		t.Fatalf("offers missing %v: %+v", want, st.Offers)
	}

	// Coming back from the shop checks online at once and is audited as such.
	if code := admin.do("PUT", "/license/key", api.LicenseKeyRequest{Key: "CNTR-AAAA-BBBB-CCCC-DDDD"}, &st); code != 200 {
		t.Fatal(code)
	}
	fake.mu.Lock()
	fake.features["max_tenants"], fake.features["tenant_ips"] = 25, true
	fake.mu.Unlock()
	if code := admin.do("POST", "/license/check?trigger=return", nil, &st); code != 200 || st.State != api.LicenseStatusStateValid ||
		featureOf(st, "max_tenants").Value != 25 || featureOf(st, "tenant_ips").Value != 1 {
		t.Fatalf("return check: %d %+v", code, st)
	}
	var page api.AuditPage
	admin.do("GET", "/audit?resourceType=license", nil, &page)
	found := false
	for _, it := range page.Items {
		if it.Action == "license.check" && it.Details != nil && (*it.Details)["trigger"] == "shop_return" {
			found = true
		}
	}
	if !found {
		t.Fatal("return check not audited")
	}

	// Public keys as file: only EdDSA/Ed25519.
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	jwks := func(alg string) string {
		b, _ := json.Marshal(map[string]any{"keys": []map[string]any{{"kty": "OKP", "crv": "Ed25519", "kid": "up-1", "use": "sig",
			"alg": alg, "x": base64.RawURLEncoding.EncodeToString(pub)}}})
		return string(b)
	}
	if code, ecode := errCode(t, admin, "POST", "/license/keys-file", api.LicenseFileRequest{Content: jwks("RS256")}); code != 400 ||
		ecode != "file_invalid" {
		t.Fatalf("RS256 keys: %d %s", code, ecode)
	}
	if code := admin.do("POST", "/license/keys-file", api.LicenseFileRequest{Content: jwks("EdDSA")}, &st); code != 200 ||
		st.Keys.Source != api.LicenseKeysSourceUploaded {
		t.Fatalf("keys upload: %d %+v", code, st.Keys)
	}

	// EOL file: refused with a wrong type, shown once verified.
	claims := map[string]any{"iss": "callmetechie.de", "typ": "eol", "product": "con10er", "scope": "lifetime",
		"message": map[string]any{"de": "Ende der Unterstützung", "en": "End of support"}}
	if code, _ := errCode(t, admin, "POST", "/license/eol-file", api.LicenseFileRequest{Content: eolFileFor(fake.priv, "JWT", claims)}); code != 409 {
		t.Fatalf("wrong typ: %d", code)
	}
	if code := admin.do("POST", "/license/eol-file", api.LicenseFileRequest{Content: eolFileFor(fake.priv, "gc-eol+jwt", claims)}, &st); code != 200 ||
		st.Eol == nil || st.Eol.Message.En != "End of support" || st.Eol.Source != api.LicenseEOLSourceUpload || st.Eol.Lifetime {
		t.Fatalf("eol: %d %+v", code, st.Eol)
	}
	var sum api.LicenseSummary
	if code := admin.do("GET", "/license/summary", nil, &sum); code != 200 || sum.Eol == nil || sum.Eol.De != "Ende der Unterstützung" {
		t.Fatalf("summary eol: %+v", sum)
	}
	admin.do("GET", "/audit?resourceType=license", nil, &page)
	actions := map[string]int{}
	for _, it := range page.Items {
		actions[it.Action+"/"+string(it.Outcome)]++
	}
	if actions["license.keys_import/failure"] != 1 || actions["license.keys_import/success"] != 1 ||
		actions["license.eol_import/failure"] != 1 || actions["license.eol_import/success"] != 1 {
		t.Fatalf("audit: %v", actions)
	}
}
