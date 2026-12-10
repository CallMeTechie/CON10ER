package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/sigstore/sigstore-go/pkg/testing/ca"

	"github.com/callmetechie/con10er/internal/imageupdate"
)

func TestVersionCompare(t *testing.T) {
	order := []string{"0.1.0", "0.2.0-dev", "0.2.0-rc.1", "0.2.0-rc.2", "0.2.0-rc.10", "0.2.0", "0.2.1", "0.10.0", "1.0.0"}
	for i := range order {
		for j := range order {
			a, ok1 := ParseVersion(order[i])
			b, ok2 := ParseVersion(order[j])
			if !ok1 || !ok2 {
				t.Fatalf("parse %s/%s", order[i], order[j])
			}
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got := a.Compare(b); got != want {
				t.Errorf("%s vs %s: got %d, want %d", order[i], order[j], got, want)
			}
		}
	}
	for _, bad := range []string{"", "dev", "1.2", "1.2.3.4", "01.2.3", "1.2.3-", "1.2.3-a..b"} {
		if _, ok := ParseVersion(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
	if !Newer("v0.2.1", "0.2.0") || Newer("0.2.0", "0.2.0") || Newer("0.3.0", "dev") {
		t.Error("Newer")
	}
}

const changelog = `# Changelog

## [Unreleased]

- nothing yet

## [0.2.1] – 2026-12-08

### Behoben

- SFTP-Ziele mit Port ≠ 22 im **known_hosts**-Abgleich
- Kubernetes-Logs brechen nach 10 min ab,
  jetzt nicht mehr

### Sicherheit

- **Assistent:** Wartungsfenster über Mitternacht
- Go 1.26.1, [golang.org/x/net](https://pkg.go.dev/golang.org/x/net) 0.33

## [0.2.0] – 2026-12-01

- older
`

// fakeGitHub serves the releases API and raw files.
func fakeGitHub(t *testing.T, releases []Release) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/CallMeTechie/CON10ER/releases", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Error("no user agent")
		}
		_ = json.NewEncoder(w).Encode(releases)
	})
	mux.HandleFunc("GET /raw/CallMeTechie/CON10ER/{tag}/CHANGELOG.md", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("tag") != "v0.2.1" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(changelog))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestGitHubReleasesAndChangelog(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	srv := fakeGitHub(t, []Release{
		{Tag: "v0.2.0", PublishedAt: now.Add(-48 * time.Hour)},
		{Tag: "v0.3.0-rc.1", Prerelease: true, PublishedAt: now},
		{Tag: "v0.2.1", PublishedAt: now.Add(-time.Hour)},
		{Tag: "v9.9.9", Draft: true},
		{Tag: "nightly"},
	})
	g := &GitHub{APIURL: srv.URL, RawURL: srv.URL + "/raw"}
	rels, err := g.Releases(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rels) != 4 {
		t.Fatalf("drafts not filtered: %d", len(rels))
	}
	if r, ok := Latest(rels, ChannelStable); !ok || r.Version() != "0.2.1" {
		t.Fatalf("stable: %v %v", r.Tag, ok)
	}
	if r, ok := Latest(rels, ChannelPrerelease); !ok || r.Version() != "0.3.0-rc.1" {
		t.Fatalf("prerelease: %v %v", r.Tag, ok)
	}
	notes, err := g.Changelog(context.Background(), "v0.2.1", "0.2.1", 6)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"Behoben: SFTP-Ziele mit Port ≠ 22 im known_hosts-Abgleich",
		"Behoben: Kubernetes-Logs brechen nach 10 min ab, jetzt nicht mehr",
		"Assistent: Wartungsfenster über Mitternacht",
		"Sicherheit: Go 1.26.1, golang.org/x/net 0.33",
	}
	if strings.Join(notes, "\n") != strings.Join(want, "\n") {
		t.Fatalf("notes:\n%s", strings.Join(notes, "\n"))
	}
	if _, err := g.Changelog(context.Background(), "v0.0.1", "0.0.1", 6); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing changelog: %v", err)
	}
}

// virtual returns a fake Sigstore instance (Fulcio, Rekor, CT log) and the
// verifier trusting it.
func virtual(t *testing.T) (*ca.VirtualSigstore, *SigstoreVerifier) {
	t.Helper()
	vs, err := ca.NewVirtualSigstore()
	if err != nil {
		t.Fatal(err)
	}
	return vs, &SigstoreVerifier{Trusted: vs}
}

func TestVerifyEntityBlob(t *testing.T) {
	vs, v := virtual(t)
	artifact := []byte("con10er-server binary")
	sum := sha256.Sum256(artifact)
	digest := hex.EncodeToString(sum[:])

	good, err := vs.Sign(Identity("0.2.1"), Issuer, artifact)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyEntity(v.Trusted, good, digest, "0.2.1", false); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	// Signed for another tag: the identity is bound to the version.
	if err := verifyEntity(v.Trusted, good, digest, "0.2.2", false); !errors.Is(err, ErrUnverified) {
		t.Fatalf("other version accepted: %v", err)
	}
	other := sha256.Sum256([]byte("tampered"))
	if err := verifyEntity(v.Trusted, good, hex.EncodeToString(other[:]), "0.2.1", false); !errors.Is(err, ErrUnverified) {
		t.Fatalf("other artifact accepted: %v", err)
	}
	// Another workflow of the repository.
	wrongWF, _ := vs.Sign("https://github.com/CallMeTechie/CON10ER/.github/workflows/ci.yml@refs/tags/v0.2.1", Issuer, artifact)
	if err := verifyEntity(v.Trusted, wrongWF, digest, "0.2.1", false); !errors.Is(err, ErrUnverified) {
		t.Fatalf("other workflow accepted: %v", err)
	}
	wrongIssuer, _ := vs.Sign(Identity("0.2.1"), "https://accounts.example.com", artifact)
	if err := verifyEntity(v.Trusted, wrongIssuer, digest, "0.2.1", false); !errors.Is(err, ErrUnverified) {
		t.Fatalf("other issuer accepted: %v", err)
	}
	// A signature from an untrusted Sigstore instance.
	foreign, _ := ca.NewVirtualSigstore()
	forged, _ := foreign.Sign(Identity("0.2.1"), Issuer, artifact)
	if err := verifyEntity(v.Trusted, forged, digest, "0.2.1", false); !errors.Is(err, ErrUnverified) {
		t.Fatalf("untrusted CA accepted: %v", err)
	}
	// Blob signatures are no image signatures.
	if err := verifyEntity(v.Trusted, good, digest, "0.2.1", true); !errors.Is(err, ErrUnverified) {
		t.Fatalf("blob signature accepted for image: %v", err)
	}
}

func statement(digest, predicate string) []byte {
	b, _ := json.Marshal(map[string]any{
		"_type":         "https://in-toto.io/Statement/v1",
		"subject":       []map[string]any{{"name": "ghcr.io/callmetechie/con10er", "digest": map[string]string{"sha256": digest}}},
		"predicateType": predicate,
		"predicate":     map[string]any{},
	})
	return b
}

func TestVerifyEntityImage(t *testing.T) {
	vs, v := virtual(t)
	digest := strings.Repeat("ab", 32)
	good, err := vs.Attest(Identity("0.2.1"), Issuer, statement(digest, CosignPredicate))
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyEntity(v.Trusted, good, digest, "0.2.1", true); err != nil {
		t.Fatalf("image signature rejected: %v", err)
	}
	if err := verifyEntity(v.Trusted, good, strings.Repeat("cd", 32), "0.2.1", true); !errors.Is(err, ErrUnverified) {
		t.Fatalf("other digest accepted: %v", err)
	}
	prov, _ := vs.Attest(Identity("0.2.1"), Issuer, statement(digest, "https://slsa.dev/provenance/v1"))
	if err := verifyEntity(v.Trusted, prov, digest, "0.2.1", true); !errors.Is(err, ErrUnverified) {
		t.Fatalf("provenance accepted as image signature: %v", err)
	}
}

// fakeVerifier accepts bundles whose content is "good:<digest>:<version>".
type fakeVerifier struct{}

func (fakeVerifier) VerifyDigest(_ context.Context, b []byte, digest, version string, image bool) error {
	want := fmt.Sprintf("good:%s:%s:%v", digest, version, image)
	if string(b) != want {
		return fmt.Errorf("%w: fake bundle %q", ErrUnverified, b)
	}
	return nil
}

func goodBundle(data []byte, version string, image bool) []byte {
	s := sha256.Sum256(data)
	return []byte(fmt.Sprintf("good:%s:%s:%v", hex.EncodeToString(s[:]), version, image))
}

func TestFetchVerifiedBinary(t *testing.T) {
	bin := []byte("#!new binary")
	name := BinaryName("con10er-server", "0.2.1")
	sums := []byte(fmt.Sprintf("%x  %s\n%x  other\n", sha256.Sum256(bin), name, sha256.Sum256([]byte("x"))))
	files := map[string][]byte{
		name: bin, name + ".sigstore.json": goodBundle(bin, "0.2.1", false),
		"SHA256SUMS": sums, "SHA256SUMS.sigstore.json": goodBundle(sums, "0.2.1", false),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	defer srv.Close()
	rel := Release{Tag: "v0.2.1"}
	for n := range files {
		rel.Assets = append(rel.Assets, Asset{Name: n, URL: srv.URL + "/" + n})
	}
	got, err := FetchVerifiedBinary(context.Background(), srv.Client(), fakeVerifier{}, rel, "con10er-server")
	if err != nil || string(got) != string(bin) {
		t.Fatalf("got %q, %v", got, err)
	}

	// A binary that does not match SHA256SUMS is refused even with a bundle.
	files[name] = []byte("#!evil")
	files[name+".sigstore.json"] = goodBundle(files[name], "0.2.1", false)
	if _, err := FetchVerifiedBinary(context.Background(), srv.Client(), fakeVerifier{}, rel, "con10er-server"); !errors.Is(err, ErrUnverified) {
		t.Fatalf("tampered binary: %v", err)
	}
	// A forged checksum list is refused.
	files[name] = bin
	files[name+".sigstore.json"] = goodBundle(bin, "0.2.1", false)
	files["SHA256SUMS.sigstore.json"] = []byte("forged")
	if _, err := FetchVerifiedBinary(context.Background(), srv.Client(), fakeVerifier{}, rel, "con10er-server"); !errors.Is(err, ErrUnverified) {
		t.Fatalf("forged sums: %v", err)
	}
	// Missing assets.
	if _, err := FetchVerifiedBinary(context.Background(), srv.Client(), fakeVerifier{}, Release{Tag: "v0.2.1"}, "con10er-server"); err == nil {
		t.Fatal("release without assets accepted")
	}
}

func TestReplaceExecutable(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "con10er-server")
	if err := os.WriteFile(p, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceExecutable(p, []byte("new")); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	old, _ := os.ReadFile(p + ".old")
	fi, _ := os.Stat(p)
	if string(b) != "new" || string(old) != "old" || fi.Mode().Perm()&0o100 == 0 {
		t.Fatalf("new %q old %q mode %v", b, old, fi.Mode())
	}
}

// fakeRegistry serves an image with signature referrers.
type fakeRegistry struct {
	digest    string
	referrers bool // OCI referrers API, else the sha256-<hex> tag
	blobs     map[string][]byte
	index     []byte
}

func (f *fakeRegistry) Digest(_ context.Context, ref string, _ *imageupdate.Credentials) (string, error) {
	if !strings.HasSuffix(ref, ":0.2.1") {
		return "", imageupdate.ErrNotFound
	}
	return f.digest, nil
}

func (f *fakeRegistry) Fetch(_ context.Context, _ imageupdate.Reference, path string, _ []string, _ int64, _ *imageupdate.Credentials) ([]byte, string, error) {
	switch {
	case path == "referrers/"+f.digest:
		if !f.referrers {
			return nil, "", imageupdate.ErrNotFound
		}
		return f.index, ociIndex, nil
	case path == "manifests/"+strings.Replace(f.digest, ":", "-", 1):
		if f.referrers {
			return nil, "", imageupdate.ErrNotFound
		}
		return f.index, ociIndex, nil
	}
	for _, p := range []string{"manifests/", "blobs/"} {
		if d, ok := strings.CutPrefix(path, p); ok {
			if b, ok := f.blobs[d]; ok {
				return b, "", nil
			}
		}
	}
	return nil, "", imageupdate.ErrNotFound
}

func digestOf(b []byte) string {
	s := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(s[:])
}

func newFakeRegistry(t *testing.T, bundles ...[]byte) *fakeRegistry {
	t.Helper()
	f := &fakeRegistry{digest: "sha256:" + strings.Repeat("ab", 32), blobs: map[string][]byte{}}
	var manifests []ociDescriptor
	for i, b := range bundles {
		bd := digestOf(b)
		f.blobs[bd] = b
		m, _ := json.Marshal(ociManifest{MediaType: "application/vnd.oci.image.manifest.v1+json", ArtifactType: BundleMediaType,
			Layers: []ociDescriptor{{MediaType: BundleMediaType, Digest: bd, Size: int64(len(b))}}})
		md := digestOf(m)
		f.blobs[md] = m
		pt := CosignPredicate
		if i > 0 {
			pt = "https://slsa.dev/provenance/v1"
		}
		manifests = append(manifests, ociDescriptor{MediaType: "application/vnd.oci.image.manifest.v1+json", Digest: md,
			ArtifactType: BundleMediaType, Annotations: map[string]string{"dev.sigstore.bundle.predicateType": pt}})
	}
	f.index, _ = json.Marshal(ociManifest{MediaType: ociIndex, Manifests: manifests})
	return f
}

func TestVerifyImage(t *testing.T) {
	hexD := strings.Repeat("ab", 32)
	good := []byte(fmt.Sprintf("good:%s:0.2.1:true", hexD))
	for _, api := range []bool{false, true} {
		f := newFakeRegistry(t, good)
		f.referrers = api
		d, err := VerifyImage(context.Background(), f, fakeVerifier{}, "ghcr.io/callmetechie/con10er:0.2.1", "0.2.1")
		if err != nil || d != f.digest {
			t.Fatalf("referrers API %v: %s %v", api, d, err)
		}
	}
	// Only a provenance bundle (skipped) and a forged signature.
	f := newFakeRegistry(t, []byte("forged"), good)
	if _, err := VerifyImage(context.Background(), f, fakeVerifier{}, "ghcr.io/callmetechie/con10er:0.2.1", "0.2.1"); !errors.Is(err, ErrUnverified) {
		t.Fatalf("forged: %v", err)
	}
	// No signatures at all.
	f = newFakeRegistry(t)
	if _, err := VerifyImage(context.Background(), f, fakeVerifier{}, "ghcr.io/callmetechie/con10er:0.2.1", "0.2.1"); !errors.Is(err, ErrUnverified) {
		t.Fatalf("unsigned: %v", err)
	}
	if InsecureAllowed {
		t.Fatal("regular test builds must not allow skipping the signature check")
	}
	if _, err := InsecureVerifier(); err == nil {
		t.Fatal("insecure verifier available in a regular build")
	}
}

func TestNewContainerConfig(t *testing.T) {
	old := container.InspectResponse{
		ID:   "0123456789abcdef0123456789abcdef",
		Name: "/con10er",
		Config: &container.Config{Image: "ghcr.io/callmetechie/con10er:0.2.0", Hostname: "0123456789ab",
			Env: []string{"CON10ER_PUBLIC_URL=https://c.example"}, Labels: map[string]string{"com.docker.compose.service": "con10er"}},
		HostConfig: &container.HostConfig{Binds: []string{"/var/run/docker.sock:/var/run/docker.sock"},
			RestartPolicy: container.RestartPolicy{Name: "unless-stopped"}, NetworkMode: "proj_default"},
		Mounts: []container.MountPoint{
			{Type: mount.TypeBind, Source: "/var/run/docker.sock", Destination: "/var/run/docker.sock", RW: true},
			{Type: mount.TypeVolume, Name: "3f2a…anon", Destination: "/data", RW: true},
		},
		NetworkSettings: &container.NetworkSettings{Networks: map[string]*network.EndpointSettings{
			"proj_default": {Aliases: []string{"con10er", "0123456789ab"}, NetworkID: "n1", EndpointID: "e1"},
		}},
	}
	got := NewContainerConfig(old, "ghcr.io/callmetechie/con10er@sha256:"+strings.Repeat("ab", 32))
	if got.Config.Image == old.Config.Image || got.Config.Hostname != "" || got.Config.Env[0] != "CON10ER_PUBLIC_URL=https://c.example" {
		t.Fatalf("config: %+v", got.Config)
	}
	if len(got.HostConfig.Mounts) != 1 || got.HostConfig.Mounts[0].Source != "3f2a…anon" || got.HostConfig.Mounts[0].Target != "/data" {
		t.Fatalf("anonymous volume not kept: %+v", got.HostConfig.Mounts)
	}
	ep := got.NetworkingConfig.EndpointsConfig["proj_default"]
	if ep == nil || len(ep.Aliases) != 1 || ep.Aliases[0] != "con10er" || ep.EndpointID != "" {
		t.Fatalf("network: %+v", ep)
	}
	if got.HostConfig.RestartPolicy.Name != "unless-stopped" {
		t.Fatal("restart policy lost")
	}
	// The old labels map is not shared.
	got.Config.Labels["x"] = "y"
	if _, ok := old.Config.Labels["x"]; ok {
		t.Fatal("labels shared")
	}
}

func TestHelperError(t *testing.T) {
	logs := []string{`{"level":"INFO","msg":"stopping"}`, `{"level":"WARN","error":"first | with bar"}`,
		`{"level":"ERROR","msg":"update failed","error":"neuer Container läuft nicht: a | b (zurückgerollt)"}`}
	if got := helperError(logs); got != "neuer Container läuft nicht: a | b (zurückgerollt)" {
		t.Fatalf("got %q", got)
	}
	if got := helperError([]string{"plain text"}); got != "plain text" {
		t.Fatalf("got %q", got)
	}
}
