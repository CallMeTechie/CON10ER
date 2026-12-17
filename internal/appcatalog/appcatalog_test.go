package appcatalog

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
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

// TestOfficialCatalog: the embedded catalog is signed with an official
// key and every template reads.
func TestOfficialCatalog(t *testing.T) {
	files, err := ReadFS(catalog.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Load(files, Options{Keys: Official(), RequireSignature: true})
	if err != nil {
		t.Fatalf("official catalog: %v (after changes: scripts/sign-catalog sign)", err)
	}
	if len(c.Problems) > 0 {
		t.Fatalf("problems: %v", c.Problems)
	}
	if len(c.Apps) != 12 {
		t.Fatalf("%d apps", len(c.Apps))
	}
	for _, a := range c.Apps {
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
