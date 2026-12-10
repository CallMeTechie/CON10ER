package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/callmetechie/con10er/internal/imageupdate"
)

// Registry is the part of the registry client the image check needs.
type Registry interface {
	Digest(ctx context.Context, ref string, creds *imageupdate.Credentials) (string, error)
	Fetch(ctx context.Context, r imageupdate.Reference, path string, accept []string, limit int64, creds *imageupdate.Credentials) ([]byte, string, error)
}

type ociDescriptor struct {
	MediaType    string            `json:"mediaType"`
	Digest       string            `json:"digest"`
	Size         int64             `json:"size"`
	ArtifactType string            `json:"artifactType"`
	Annotations  map[string]string `json:"annotations"`
}

type ociManifest struct {
	MediaType    string          `json:"mediaType"`
	ArtifactType string          `json:"artifactType"`
	Config       ociDescriptor   `json:"config"`
	Layers       []ociDescriptor `json:"layers"`
	Manifests    []ociDescriptor `json:"manifests"`
}

const ociIndex = "application/vnd.oci.image.index.v1+json"

// VerifyImage resolves ref (a tag of a release image) to its digest and
// checks that one of the Sigstore bundles attached to it (OCI referrers,
// cosign 3) is a cosign signature of the release workflow of version. It
// returns the verified digest, to be pulled as repository@digest.
func VerifyImage(ctx context.Context, reg Registry, v Verifier, ref, version string) (string, error) {
	r, err := imageupdate.ParseReference(ref)
	if err != nil {
		return "", err
	}
	digest, err := reg.Digest(ctx, ref, nil)
	if err != nil {
		return "", fmt.Errorf("das Image %s wurde nicht gefunden: %w", ref, err)
	}
	if _, insecure := v.(insecureVerifier); insecure {
		return digest, nil
	}
	hexDigest, ok := strings.CutPrefix(digest, "sha256:")
	if !ok {
		return "", fmt.Errorf("%w: unerwarteter Digest %s", ErrUnverified, digest)
	}
	refs, err := referrers(ctx, reg, r, digest)
	if err != nil {
		return "", err
	}
	var lastErr error
	tried := 0
	for _, d := range refs {
		if !strings.HasPrefix(d.ArtifactType, bundleMediaTypes) {
			continue
		}
		if pt := d.Annotations["dev.sigstore.bundle.predicateType"]; pt != "" && pt != CosignPredicate {
			continue
		}
		raw, _, err := reg.Fetch(ctx, r, "manifests/"+d.Digest, []string{d.MediaType, "application/vnd.oci.image.manifest.v1+json"}, 1<<20, nil)
		if err != nil {
			lastErr = err
			continue
		}
		var m ociManifest
		if err := json.Unmarshal(raw, &m); err != nil || len(m.Layers) == 0 {
			continue
		}
		layer := m.Layers[0]
		bundleJSON, _, err := reg.Fetch(ctx, r, "blobs/"+layer.Digest, []string{"*/*"}, 4<<20, nil)
		if err != nil {
			lastErr = err
			continue
		}
		tried++
		if err := v.VerifyDigest(ctx, bundleJSON, hexDigest, version, true); err != nil {
			lastErr = err
			continue
		}
		return digest, nil
	}
	if lastErr != nil {
		return "", lastErr
	}
	if tried == 0 {
		return "", fmt.Errorf("%w: keine Sigstore-Signatur am Image %s gefunden", ErrUnverified, ref)
	}
	return "", ErrUnverified
}

// referrers lists the artifacts referring to digest: through the OCI
// referrers API, or the fallback tag sha256-<hex> registries without that
// API (e.g. ghcr.io) carry.
func referrers(ctx context.Context, reg Registry, r imageupdate.Reference, digest string) ([]ociDescriptor, error) {
	raw, _, err := reg.Fetch(ctx, r, "referrers/"+digest, []string{ociIndex}, 4<<20, nil)
	if errors.Is(err, imageupdate.ErrNotFound) || (err == nil && len(raw) == 0) {
		raw, _, err = reg.Fetch(ctx, r, "manifests/"+strings.Replace(digest, ":", "-", 1), []string{ociIndex}, 4<<20, nil)
		if errors.Is(err, imageupdate.ErrNotFound) {
			return nil, fmt.Errorf("%w: keine Signatur am Image gefunden", ErrUnverified)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("die Signaturen sind nicht abrufbar: %w", err)
	}
	var idx ociManifest
	if err := json.Unmarshal(raw, &idx); err != nil {
		return nil, fmt.Errorf("die Signaturliste ist unlesbar: %w", err)
	}
	return idx.Manifests, nil
}
