package appcatalog

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/callmetechie/con10er/catalog"
)

// testKey is the key of testdata/test-catalog.key: it only signs test
// catalogs and is never trusted by the server.
func testKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	raw, err := os.ReadFile("testdata/test-catalog.key")
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(raw)
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return k.(ed25519.PrivateKey)
}

const demoTemplate = `id: demo
name: Demo
description: {de: Eine Demo, en: A demo}
category: web
icon: {text: DE, color: blue}
version: 2
appVersion: 1.2.3
parameters:
  - name: GREETING
    type: string
    default: hallo
  - name: SECRET
    type: password
    showOnce: true
  - name: DATA
    type: volume
    default: data
  - name: PORT
    type: hostport
    port: 80
  - name: SIZE
    type: number
    default: "3"
    min: 1
    max: 9
  - name: MODE
    type: select
    options: [{value: a}, {value: b}]
  - name: FEATURE
    type: bool
  - name: SITE
    type: string
    from: domain
domain:
  routes: [{service: web, port: 80, login: recommended}]
`

const demoCompose = `services:
  web:
    image: nginx:1.27.3-alpine
# @if PORT
    ports:
      - "${PORT}:80"
# @endif
    volumes:
      - ${DATA}:/data
    environment:
      GREETING: ${GREETING}
      SECRET: ${SECRET}
      SIZE: ${SIZE}
      MODE: ${MODE}
# @if FEATURE
      FEATURE: "on"
# @endif
# @if !FEATURE
      FEATURE: "off"
# @endif
# @if SITE
      SITE: ${SITE}
# @endif
volumes:
  data:
`

func demoFiles() map[string][]byte {
	return map[string][]byte{
		"catalog.yaml":            []byte("name: Test\nversion: '1'\n"),
		"apps/demo/template.yaml": []byte(demoTemplate),
		"apps/demo/compose.yaml":  []byte(demoCompose),
	}
}

func signFiles(t *testing.T, files map[string][]byte, priv ed25519.PrivateKey) {
	t.Helper()
	m := BuildManifest(files)
	files[ManifestFile] = m
	files[SignatureFile] = Sign(priv, m)
}

func TestSignature(t *testing.T) {
	priv := testKey(t)
	pub := priv.Public().(ed25519.PublicKey)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	otherPub := other.Public().(ed25519.PublicKey)

	t.Run("valid", func(t *testing.T) {
		files := demoFiles()
		signFiles(t, files, priv)
		c, err := Load(files, Options{Keys: []ed25519.PublicKey{otherPub, pub}, RequireSignature: true})
		if err != nil {
			t.Fatal(err)
		}
		if c.Verification.State != Signed || c.Verification.KeyID != KeyID(pub) || len(c.Apps) != 1 {
			t.Fatalf("got %+v", c.Verification)
		}
	})
	t.Run("changed file", func(t *testing.T) {
		files := demoFiles()
		signFiles(t, files, priv)
		files["apps/demo/compose.yaml"] = []byte(strings.Replace(demoCompose, "nginx", "evil", 1))
		if _, err := Load(files, Options{Keys: []ed25519.PublicKey{pub}}); !errors.Is(err, ErrManifest) {
			t.Fatalf("want ErrManifest, got %v", err)
		}
	})
	t.Run("added file", func(t *testing.T) {
		files := demoFiles()
		signFiles(t, files, priv)
		files["apps/evil/template.yaml"] = []byte("x")
		if _, err := Load(files, Options{Keys: []ed25519.PublicKey{pub}}); !errors.Is(err, ErrManifest) {
			t.Fatalf("want ErrManifest, got %v", err)
		}
	})
	t.Run("forged manifest", func(t *testing.T) {
		files := demoFiles()
		signFiles(t, files, priv)
		files["apps/demo/compose.yaml"] = []byte("services: {x: {image: evil}}\n")
		files[ManifestFile] = BuildManifest(files)
		if _, err := Load(files, Options{Keys: []ed25519.PublicKey{pub}}); !errors.Is(err, ErrSignatureInvalid) {
			t.Fatalf("want ErrSignatureInvalid, got %v", err)
		}
	})
	t.Run("unknown key", func(t *testing.T) {
		files := demoFiles()
		signFiles(t, files, other)
		if _, err := Load(files, Options{Keys: []ed25519.PublicKey{pub}}); !errors.Is(err, ErrUnknownKey) {
			t.Fatalf("want ErrUnknownKey, got %v", err)
		}
	})
	t.Run("missing", func(t *testing.T) {
		files := demoFiles()
		if _, err := Load(files, Options{Keys: []ed25519.PublicKey{pub}, RequireSignature: true}); !errors.Is(err, ErrSignatureMissing) {
			t.Fatalf("want ErrSignatureMissing, got %v", err)
		}
		c, err := Load(files, Options{Keys: []ed25519.PublicKey{pub}})
		if err != nil || c.Verification.State != Unsigned {
			t.Fatalf("unsigned catalog: %v %+v", err, c)
		}
	})
	t.Run("garbage signature", func(t *testing.T) {
		files := demoFiles()
		signFiles(t, files, priv)
		files[SignatureFile] = []byte("ed25519 " + KeyID(pub) + " AAAA\n")
		if _, err := Load(files, Options{Keys: []ed25519.PublicKey{pub}}); !errors.Is(err, ErrSignatureInvalid) {
			t.Fatalf("want ErrSignatureInvalid, got %v", err)
		}
	})
}

func TestKeyFormat(t *testing.T) {
	pub := testKey(t).Public().(ed25519.PublicKey)
	got, err := ParsePublicKey(FormatPublicKey(pub))
	if err != nil || !got.Equal(pub) {
		t.Fatalf("round trip: %v", err)
	}
	if _, err := ParsePublicKey("ed25519:abc"); err == nil {
		t.Fatal("short key accepted")
	}
}

func demo(t *testing.T) *Template {
	t.Helper()
	tpl, err := ParseTemplate([]byte(demoTemplate), []byte(demoCompose))
	if err != nil {
		t.Fatal(err)
	}
	return tpl
}

func TestRender(t *testing.T) {
	tpl := demo(t)
	r, err := tpl.Render(Input{Values: map[string]string{"PORT": "8080", "FEATURE": "true"}, Domain: "demo.example.de", Stack: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.Compose, `- "${PORT}:80"`) || !strings.Contains(r.Compose, `FEATURE: "on"`) ||
		strings.Contains(r.Compose, `FEATURE: "off"`) || strings.Contains(r.Compose, "@if") {
		t.Fatalf("compose:\n%s", r.Compose)
	}
	for _, want := range []string{"GREETING='hallo'", "PORT='8080'", "SIZE='3'", "MODE='a'", "DATA='data'", "SITE='demo.example.de'"} {
		if !strings.Contains(r.Env, want+"\n") {
			t.Errorf(".env lacks %s:\n%s", want, r.Env)
		}
	}
	if strings.Contains(r.Env, "SECRET") || len(r.Secrets["SECRET"]) != 32 || len(r.ShowOnce) != 1 {
		t.Fatalf("secret: %q %v", r.Env, r.Secrets)
	}

	r, err = tpl.Render(Input{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(r.Compose, "ports:") || !strings.Contains(r.Compose, `FEATURE: "off"`) || strings.Contains(r.Compose, "SITE:") {
		t.Fatalf("defaults:\n%s", r.Compose)
	}

	// An update keeps existing secrets.
	r, err = tpl.Render(Input{Keep: map[string]bool{"SECRET": true}})
	if err != nil || len(r.Secrets) != 0 {
		t.Fatalf("keep: %v %v", err, r.Secrets)
	}
}

// TestOptionalPassword: a password that comes from elsewhere is never made
// up; its block is only there when it was entered.
func TestOptionalPassword(t *testing.T) {
	param := func(more string) string {
		return strings.Replace(demoTemplate, "domain:\n", "  - {name: CODE, type: password, optional: true"+more+"}\ndomain:\n", 1)
	}
	block := strings.Replace(demoCompose, "volumes:\n  data:", "# @if CODE\n      CODE: ${CODE}\n# @endif\nvolumes:\n  data:", 1)
	tpl, err := ParseTemplate([]byte(param(`, pattern: "[0-9]{4}"`)), []byte(block))
	if err != nil {
		t.Fatal(err)
	}
	r, err := tpl.Render(Input{})
	if _, ok := r.Secrets["CODE"]; err != nil || ok || strings.Contains(r.Compose, "CODE") {
		t.Fatalf("empty: %v %v\n%s", err, r.Secrets, r.Compose)
	}
	r, err = tpl.Render(Input{Values: map[string]string{"CODE": "4711"}})
	if err != nil || r.Secrets["CODE"] != "4711" || !strings.Contains(r.Compose, "CODE: ${CODE}") || strings.Contains(r.Env, "4711") {
		t.Fatalf("entered: %v %v\n%s\n%s", err, r.Secrets, r.Compose, r.Env)
	}
	if _, err := tpl.Render(Input{Values: map[string]string{"CODE": "x"}}); err == nil {
		t.Error("the pattern does not count")
	}
	r, err = tpl.Render(Input{Keep: map[string]bool{"CODE": true}})
	if err != nil || r.Secrets["CODE"] != "" || !strings.Contains(r.Compose, "CODE: ${CODE}") {
		t.Fatalf("update: %v\n%s", err, r.Compose)
	}
	for _, more := range []string{", showOnce: true", ", generate: {length: 20}"} {
		if _, err := ParseTemplate([]byte(param(more)), []byte(block)); err == nil {
			t.Errorf("optional%s accepted", more)
		}
	}
}

// TestDevBox: the image of the Dev-Box is built by the release of CON10ER
// with the same version, so the template must not reach older ones. The
// container only manages its network when it connects to GateControl.
func TestDevBox(t *testing.T) {
	a, ok := officialCatalog(t).App("dev-box")
	if !ok {
		t.Fatal("not in the catalog")
	}
	if !strings.Contains(a.Compose, "image: ghcr.io/callmetechie/con10er-dev-box:"+a.MinCon10er+"\n") || a.AppVersion != a.MinCon10er {
		t.Errorf("image tag, appVersion %s and minCon10er %s differ", a.AppVersion, a.MinCon10er)
	}
	for url, want := range map[string]bool{"": false, "https://gate.example.net": true} {
		r, err := a.Render(Input{Stack: "x", Values: map[string]string{"GATECONTROL_URL": url}})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(r.Compose, "- NET_ADMIN") != want || strings.Contains(r.Compose, "ports:") || len(r.Secrets) != 0 {
			t.Errorf("GateControl %q: %v\n%s", url, r.Secrets, r.Compose)
		}
	}
	for code, want := range map[string]bool{"7F3A-91C2-0B5D-E448": true, "7f3a91c20b5de448": true, "123456": false} {
		_, err := a.Render(Input{Stack: "x", Values: map[string]string{"GATECONTROL_URL": "gate.example.net", "GATECONTROL_CODE": code}})
		if (err == nil) != want {
			t.Errorf("code %q: %v", code, err)
		}
	}
}

// TestRenderInjection: no value can change the structure of compose.yaml
// or add variables to .env.
func TestRenderInjection(t *testing.T) {
	tpl := demo(t)
	bad := map[string]string{
		"GREETING": "x'\nEVIL='1",
		"MODE":     "c",
		"SIZE":     "12",
		"PORT":     "80:80\n    privileged: true",
		"DATA":     "/:/host",
		"FEATURE":  "maybe",
	}
	for k, v := range bad {
		if _, err := tpl.Render(Input{Values: map[string]string{k: v}}); err == nil {
			t.Errorf("%s=%q accepted", k, v)
		}
	}
	for _, v := range []string{"/", "/etc", "/etc/ssl", "/var/run/docker.sock", "/srv/../etc", "other-volume", "/proc/1"} {
		if _, err := tpl.Render(Input{Values: map[string]string{"DATA": v}}); err == nil {
			t.Errorf("DATA=%q accepted", v)
		}
	}
	if _, err := tpl.Render(Input{Values: map[string]string{"UNKNOWN": "x"}}); err == nil {
		t.Error("unknown parameter accepted")
	}
	// Everything else stays literal: YAML and Compose syntax in a value is
	// only text in a single-quoted .env value, compose.yaml is untouched.
	tricky := "${SECRET} $(id) \"; services: {evil: {image: x}} # #"
	r, err := tpl.Render(Input{Values: map[string]string{"GREETING": tricky, "DATA": "/srv/app-data"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.Env, "GREETING='"+tricky+"'\n") {
		t.Fatalf(".env:\n%s", r.Env)
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(r.Compose), &doc); err != nil {
		t.Fatal(err)
	}
	if svcs := doc["services"].(map[string]any); len(svcs) != 1 {
		t.Fatalf("services: %v", svcs)
	}
	if strings.Contains(r.Compose, "evil") || strings.Contains(r.Compose, "/srv/app-data") {
		t.Fatalf("value reached compose.yaml:\n%s", r.Compose)
	}
	// A domain from CON10ER is checked as well.
	if _, err := tpl.Render(Input{Domain: "x'\nY=1"}); err == nil {
		t.Error("odd domain accepted")
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string][2]string{
		"unknown variable": {demoTemplate, strings.Replace(demoCompose, "${GREETING}", "${HOME}", 1)},
		"unclosed if":      {demoTemplate, demoCompose + "# @if PORT\n"},
		"unknown field":    {demoTemplate + "evil: true\n", demoCompose},
		"bad category":     {strings.Replace(demoTemplate, "category: web", "category: games", 1), demoCompose},
		"unknown service":  {strings.Replace(demoTemplate, "service: web", "service: api", 1), demoCompose},
		"no services":      {demoTemplate, "volumes: {}\n"},
		"bad keyword":      {demoTemplate + "keywords: [\"<b>\"]\n", demoCompose},
	}
	for name, c := range cases {
		if _, err := ParseTemplate([]byte(c[0]), []byte(c[1])); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"1.10.0", "1.9.9", 1}, {"30.0.4", "30.0.5", -1}, {"v3.4.3", "3.4.3", 0}, {"2026.12", "2026.12.0", -1}} {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("%s vs %s: %d", c.a, c.b, got)
		}
	}
}

// officialApps is the number of apps of the official catalog.
const officialApps = 42

// TestOfficialCatalog: every template of the embedded catalog reads, its
// logo passes CheckSVG, images have fixed tags and MANIFEST lists exactly
// the files (scripts/sign-catalog manifest). The signature itself is
// TestOfficialCatalogSignature.
func TestOfficialCatalog(t *testing.T) {
	files, err := ReadFS(catalog.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Load(files, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Problems) > 0 {
		t.Fatalf("problems: %v", c.Problems)
	}
	if len(c.Apps) != officialApps {
		t.Fatalf("%d apps", len(c.Apps))
	}
	if len(c.Order) != officialApps {
		t.Errorf("catalog.yaml: order lists %d apps", len(c.Order))
	}
	if !bytes.Equal(BuildManifest(files), files[ManifestFile]) {
		t.Error("MANIFEST does not match the files: scripts/sign-catalog manifest (or sign)")
	}
	for _, a := range c.Apps {
		if !slices.Contains(c.Order, a.ID) {
			t.Errorf("%s: missing in order of catalog.yaml", a.ID)
		}
		if a.Description.EN == a.Description.DE && a.Details.DE == a.Details.EN {
			t.Errorf("%s: texts only in one language", a.ID)
		}
		for _, line := range strings.Split(a.Compose, "\n") {
			if img, ok := strings.CutPrefix(strings.TrimSpace(line), "image: "); ok {
				if strings.HasSuffix(img, ":latest") || !strings.Contains(img[strings.LastIndex(img, "/")+1:], ":") {
					t.Errorf("%s: image %s has no fixed tag", a.ID, img)
				}
			}
		}
		if _, err := a.Render(Input{Stack: a.StackName, Domain: a.ID + ".example.de"}); err != nil {
			t.Errorf("%s: %v", a.ID, err)
		}
	}
}

// TestOfficialCatalogSignature: the embedded catalog is signed with an
// official key. It fails after every change to catalog/ until a maintainer
// signs again (scripts/sign-catalog sign -key …); the key is not in the
// repository.
func TestOfficialCatalogSignature(t *testing.T) {
	files, err := ReadFS(catalog.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Load(files, Options{Keys: Official(), RequireSignature: true}); err != nil {
		t.Fatalf("official catalog: %v (catalog changed, signature pending: scripts/sign-catalog sign -key <catalog key>)", err)
	}
}

const testLogo = `<?xml version="1.0" encoding="UTF-8"?>
<!-- logo -->
<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 24 24">
  <title>Demo</title>
  <defs><linearGradient id="a" x1="0" x2="1"><stop offset="0" stop-color="#0082c9"/><stop offset="1" stop-color="rgb(0,0,0)"/></linearGradient>
  <path id="p" d="M0 0h24v24H0z"/></defs>
  <g fill="url(#a)" transform="translate(1 2) scale(.5)"><use xlink:href="#p"/><circle cx="12" cy="12" r="4e-1" fill-rule="evenodd"/></g>
</svg>`

func TestCheckSVG(t *testing.T) {
	if err := CheckSVG([]byte(testLogo)); err != nil {
		t.Fatalf("valid logo refused: %v", err)
	}
	bad := map[string]string{
		"script":        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><script>alert(1)</script></svg>`,
		"onload":        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1" onload="alert(1)"/>`,
		"style element": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><style>*{fill:red}</style></svg>`,
		"style attr":    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><path style="fill:red" d="M0 0"/></svg>`,
		"class":         `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><path class="a" d="M0 0"/></svg>`,
		"external href": `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 1 1"><use xlink:href="https://x.example/a.svg#a"/></svg>`,
		"js href":       `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><use href="javascript:alert(1)"/></svg>`,
		"image":         `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><image href="#a"/></svg>`,
		"foreignObject": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><foreignObject/></svg>`,
		"anchor":        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><a href="#x"><path d="M0 0"/></a></svg>`,
		"animate":       `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><set attributeName="fill" to="red"/></svg>`,
		"external url":  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><path fill="url(https://x.example/#a)" d="M0 0"/></svg>`,
		"doctype":       `<!DOCTYPE svg [<!ENTITY x "y">]><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"/>`,
		"no viewBox":    `<svg xmlns="http://www.w3.org/2000/svg"/>`,
		"html root":     `<html xmlns="http://www.w3.org/1999/xhtml"><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"/></html>`,
		"no namespace":  `<svg viewBox="0 0 1 1"/>`,
		"foreign ns":    `<svg xmlns="http://www.w3.org/2000/svg" xmlns:i="http://www.inkscape.org/namespaces/inkscape" viewBox="0 0 1 1"/>`,
		"text":          `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1">hello</svg>`,
		"two roots":     `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"/><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"/>`,
		"css function":  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><path fill="expression(alert(1))" d="M0 0"/></svg>`,
		"pi":            `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><?xml-stylesheet href="x.css"?></svg>`,
		"broken":        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><path>`,
		"empty":         ``,
		"too large":     `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><!--` + strings.Repeat("x", MaxLogo) + `--></svg>`,
	}
	for name, src := range bad {
		if err := CheckSVG([]byte(src)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestLoadLogo: a template's logo is loaded and checked; a missing or
// refused logo is a problem but leaves the app with its text icon.
func TestLoadLogo(t *testing.T) {
	withLogo := strings.Replace(demoTemplate, "icon: {text: DE, color: blue}", "icon: {svg: logo.svg, text: DE, color: blue}", 1)
	files := demoFiles()
	files["apps/demo/template.yaml"] = []byte(withLogo)
	files["apps/demo/logo.svg"] = []byte(testLogo)
	c, err := Load(files, Options{})
	if err != nil || len(c.Problems) > 0 || len(c.Apps) != 1 || string(c.Apps[0].Logo) != testLogo {
		t.Fatalf("logo: %v %v", err, c)
	}
	files["apps/demo/logo.svg"] = []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1" onload="alert(1)"/>`)
	c, err = Load(files, Options{})
	if err != nil || len(c.Problems) != 1 || len(c.Apps) != 1 || c.Apps[0].Logo != nil {
		t.Fatalf("bad logo: %v %+v", err, c)
	}
	delete(files, "apps/demo/logo.svg")
	c, err = Load(files, Options{})
	if err != nil || len(c.Problems) != 1 || len(c.Apps) != 1 || c.Apps[0].Logo != nil {
		t.Fatalf("missing logo: %v %+v", err, c)
	}
	for _, name := range []string{"../x.svg", "logo.png", "a/logo.svg", "Logo.svg"} {
		tpl := strings.Replace(demoTemplate, "icon: {text: DE, color: blue}", "icon: {svg: "+name+", text: DE, color: blue}", 1)
		if _, err := ParseTemplate([]byte(tpl), []byte(demoCompose)); err == nil {
			t.Errorf("logo name %s accepted", name)
		}
	}
}
