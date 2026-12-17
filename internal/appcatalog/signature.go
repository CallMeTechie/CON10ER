package appcatalog

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Files of a catalog that carry the signature.
const (
	ManifestFile  = "MANIFEST"
	SignatureFile = "MANIFEST.sig"
	manifestHead  = "con10er-app-catalog 1"
)

// Signature states of a catalog.
const (
	// Signed: MANIFEST.sig is a valid signature of a trusted key and every
	// file matches MANIFEST.
	Signed = "signed"
	// Unsigned: there is no signature (or no key to check it with).
	Unsigned = "unsigned"
)

// Errors of the signature check.
var (
	ErrSignatureInvalid = errors.New("die Signatur des Katalogs ist ungültig")
	ErrUnknownKey       = errors.New("der Katalog ist mit einem unbekannten Schlüssel signiert")
	ErrManifest         = errors.New("die Dateien des Katalogs passen nicht zu MANIFEST")
	ErrSignatureMissing = errors.New("der Katalog ist nicht signiert")
)

// KeyID identifies a public key: the first 8 bytes of its SHA-256 in hex.
func KeyID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:8])
}

// ParsePublicKey reads a key as written in the code and in the catalog
// settings: "ed25519:<base64>" or plain base64 of the 32 bytes.
func ParsePublicKey(s string) (ed25519.PublicKey, error) {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "ed25519:"))
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("öffentlicher Schlüssel: ed25519:<Base64 von 32 Bytes> erwartet")
	}
	return ed25519.PublicKey(b), nil
}

// FormatPublicKey writes a key as "ed25519:<base64>".
func FormatPublicKey(pub ed25519.PublicKey) string {
	return "ed25519:" + base64.StdEncoding.EncodeToString(pub)
}

// BuildManifest lists the SHA-256 of every file (except MANIFEST and
// MANIFEST.sig), sorted by path.
func BuildManifest(files map[string][]byte) []byte {
	paths := make([]string, 0, len(files))
	for p := range files {
		if p == ManifestFile || p == SignatureFile {
			continue
		}
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var b bytes.Buffer
	b.WriteString(manifestHead + "\n")
	for _, p := range paths {
		sum := sha256.Sum256(files[p])
		fmt.Fprintf(&b, "sha256:%s  %s\n", hex.EncodeToString(sum[:]), p)
	}
	return b.Bytes()
}

// Sign returns the content of MANIFEST.sig for a manifest.
func Sign(priv ed25519.PrivateKey, manifest []byte) []byte {
	sig := ed25519.Sign(priv, manifest)
	pub, _ := priv.Public().(ed25519.PublicKey)
	return fmt.Appendf(nil, "ed25519 %s %s\n", KeyID(pub), base64.StdEncoding.EncodeToString(sig))
}

// Verification is the result of Verify.
type Verification struct {
	State string
	KeyID string
}

// Verify checks the signature of a catalog's files against the trusted
// keys. Without MANIFEST.sig the state is Unsigned (the caller decides
// whether that is acceptable); a signature that does not verify, a key
// that is not trusted or a file that differs from MANIFEST is an error.
// Without trusted keys a present signature cannot be checked: Unsigned.
func Verify(files map[string][]byte, keys []ed25519.PublicKey) (Verification, error) {
	sigRaw, hasSig := files[SignatureFile]
	manifest, hasManifest := files[ManifestFile]
	if !hasSig || len(keys) == 0 {
		return Verification{State: Unsigned}, nil
	}
	if !hasManifest {
		return Verification{}, ErrManifest
	}
	fields := strings.Fields(string(sigRaw))
	if len(fields) != 3 || fields[0] != "ed25519" {
		return Verification{}, ErrSignatureInvalid
	}
	sig, err := base64.StdEncoding.DecodeString(fields[2])
	if err != nil || len(sig) != ed25519.SignatureSize {
		return Verification{}, ErrSignatureInvalid
	}
	var key ed25519.PublicKey
	for _, k := range keys {
		if KeyID(k) == fields[1] {
			key = k
			break
		}
	}
	if key == nil {
		return Verification{}, ErrUnknownKey
	}
	if !ed25519.Verify(key, manifest, sig) {
		return Verification{}, ErrSignatureInvalid
	}
	if !bytes.Equal(BuildManifest(files), manifest) {
		return Verification{}, ErrManifest
	}
	return Verification{State: Signed, KeyID: fields[1]}, nil
}
