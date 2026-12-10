package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/tuf"
	"github.com/sigstore/sigstore-go/pkg/verify"
)

// Signing identity of the release workflow (keyless cosign, GitHub OIDC).
const (
	Issuer           = "https://token.actions.githubusercontent.com"
	identityPrefix   = "https://github.com/" + Repository + "/.github/workflows/release.yml@refs/tags/v"
	CosignPredicate  = "https://sigstore.dev/cosign/sign/v1"
	BundleMediaType  = "application/vnd.dev.sigstore.bundle.v0.3+json"
	bundleMediaTypes = "application/vnd.dev.sigstore.bundle"
)

// Identity returns the certificate identity (SAN) the release of version
// must be signed with.
func Identity(version string) string { return identityPrefix + strings.TrimPrefix(version, "v") }

// ErrUnverified wraps every reason a signature is not accepted.
var ErrUnverified = errors.New("die Signatur ist nicht gültig")

// Verifier checks Sigstore bundles of releases.
type Verifier interface {
	// VerifyDigest checks that bundleJSON is a valid signature of the
	// release workflow of version over the SHA-256 digest (hex). For images
	// the bundle must carry the cosign signing statement.
	VerifyDigest(ctx context.Context, bundleJSON []byte, sha256Hex, version string, image bool) error
}

// SigstoreVerifier verifies keyless signatures against the public-good
// Sigstore instance (Fulcio, Rekor, CT log). The trusted root is fetched
// with TUF and cached in CacheDir.
type SigstoreVerifier struct {
	// CacheDir caches the TUF metadata (e.g. <data>/sigstore).
	CacheDir string
	// Trusted replaces the TUF trusted root (tests use a virtual Sigstore).
	Trusted root.TrustedMaterial

	mu      sync.Mutex
	trusted root.TrustedMaterial
	fetched time.Time
}

func (v *SigstoreVerifier) material() (root.TrustedMaterial, error) {
	if v.Trusted != nil {
		return v.Trusted, nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.trusted != nil && time.Since(v.fetched) < 24*time.Hour {
		return v.trusted, nil
	}
	opts := tuf.DefaultOptions()
	if v.CacheDir != "" {
		opts = opts.WithCachePath(v.CacheDir)
	}
	tr, err := root.FetchTrustedRootWithOptions(opts)
	if err != nil {
		if v.trusted != nil {
			return v.trusted, nil
		}
		return nil, fmt.Errorf("der Sigstore-Vertrauensanker ist nicht ladbar: %w", err)
	}
	v.trusted, v.fetched = tr, time.Now()
	return tr, nil
}

// VerifyDigest implements Verifier.
func (v *SigstoreVerifier) VerifyDigest(_ context.Context, bundleJSON []byte, sha256Hex, version string, image bool) error {
	var b bundle.Bundle
	if err := b.UnmarshalJSON(bundleJSON); err != nil {
		return fmt.Errorf("%w: Bundle unlesbar: %w", ErrUnverified, err)
	}
	tm, err := v.material()
	if err != nil {
		return err
	}
	return verifyEntity(tm, &b, sha256Hex, version, image)
}

// verifyEntity checks one signed entity against trusted material.
func verifyEntity(tm root.TrustedMaterial, entity verify.SignedEntity, sha256Hex, version string, image bool) error {
	digest, err := hex.DecodeString(sha256Hex)
	if err != nil || len(digest) != sha256.Size {
		return fmt.Errorf("%w: ungültiger Digest", ErrUnverified)
	}
	verifier, err := verify.NewVerifier(tm, verify.WithTransparencyLog(1), verify.WithObserverTimestamps(1))
	if err != nil {
		return err
	}
	id, err := verify.NewShortCertificateIdentity(Issuer, "", Identity(version), "")
	if err != nil {
		return err
	}
	res, err := verifier.Verify(entity, verify.NewPolicy(verify.WithArtifactDigest("sha256", digest), verify.WithCertificateIdentity(id)))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnverified, err)
	}
	if image {
		if res.Statement == nil || res.Statement.GetPredicateType() != CosignPredicate {
			return fmt.Errorf("%w: keine cosign-Signatur des Images", ErrUnverified)
		}
	}
	return nil
}

// insecureVerifier accepts everything. It only exists in builds with the
// test tag (see insecure_on.go).
type insecureVerifier struct{}

func (insecureVerifier) VerifyDigest(context.Context, []byte, string, string, bool) error { return nil }

// Skipped reports whether v does not check signatures (test builds).
func Skipped(v Verifier) bool {
	_, ok := v.(insecureVerifier)
	return ok
}

// InsecureVerifier returns a verifier that skips the signature check, or an
// error in production builds, where it cannot be enabled.
func InsecureVerifier() (Verifier, error) {
	if !InsecureAllowed {
		return nil, errors.New("die Signaturprüfung lässt sich in dieser Version nicht abschalten")
	}
	return insecureVerifier{}, nil
}
