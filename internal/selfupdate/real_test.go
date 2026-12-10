package selfupdate

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/imageupdate"
)

// TestRealSigstoreBundle verifies a real Sigstore bundle of the release
// workflow from ghcr.io (the build provenance of con10er:0.1.0, the first
// bundle in the new format) against the public-good trust root fetched with
// TUF. It needs the network and only runs with CON10ER_TEST_REAL_SIGSTORE=1.
func TestRealSigstoreBundle(t *testing.T) {
	if os.Getenv("CON10ER_TEST_REAL_SIGSTORE") == "" {
		t.Skip("set CON10ER_TEST_REAL_SIGSTORE=1 to verify against the real Sigstore and ghcr.io")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	reg := &imageupdate.Checker{Client: &http.Client{Timeout: 30 * time.Second}}
	ref := "ghcr.io/callmetechie/con10er:0.1.0"
	r, _ := imageupdate.ParseReference(ref)
	digest, err := reg.Digest(ctx, ref, nil)
	if err != nil {
		t.Fatal(err)
	}
	refs, err := referrers(ctx, reg, r, digest)
	if err != nil {
		t.Fatal(err)
	}
	v := &SigstoreVerifier{CacheDir: t.TempDir()}
	checked := 0
	for _, d := range refs {
		if d.ArtifactType != BundleMediaType {
			continue
		}
		raw, _, err := reg.Fetch(ctx, r, "manifests/"+d.Digest, []string{d.MediaType}, 1<<20, nil)
		if err != nil {
			t.Fatal(err)
		}
		var mf ociManifest
		if err := json.Unmarshal(raw, &mf); err != nil || len(mf.Layers) == 0 {
			t.Fatalf("manifest %s: %v", d.Digest, err)
		}
		b, _, err := reg.Fetch(ctx, r, "blobs/"+mf.Layers[0].Digest, []string{"*/*"}, 4<<20, nil)
		if err != nil {
			t.Fatal(err)
		}
		hexD := strings.TrimPrefix(digest, "sha256:")
		if err := v.VerifyDigest(ctx, b, hexD, "0.1.0", false); err != nil {
			t.Fatalf("real bundle rejected: %v", err)
		}
		if err := v.VerifyDigest(ctx, b, hexD, "0.1.1", false); err == nil {
			t.Fatal("bundle accepted for another tag")
		}
		// A provenance is no cosign image signature.
		if err := v.VerifyDigest(ctx, b, hexD, "0.1.0", true); err == nil {
			t.Fatal("provenance accepted as image signature")
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no Sigstore bundle found")
	}
}
