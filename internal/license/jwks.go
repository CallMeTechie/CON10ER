package license

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// KeySource says where the public keys of ACTIV.8 come from.
const (
	KeySourceNone     = "none"     // no keys yet
	KeySourceFetched  = "fetched"  // fetched from ACTIV.8
	KeySourceUploaded = "uploaded" // uploaded as file (server without internet)
)

// KeyInfo describes the public keys the verifier uses.
type KeyInfo struct {
	Kids []string
	// FetchedAt is the last successful fetch since the start (zero: none);
	// FileAt when the disk cache was last written.
	FetchedAt time.Time
	FileAt    time.Time
}

// Info returns the key IDs and when the keys were last stored.
func (v *Verifier) Info() KeyInfo {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.loadCache()
	out := KeyInfo{FetchedAt: v.fetchedOK}
	for kid := range v.keys {
		out.Kids = append(out.Kids, kid)
	}
	slices.Sort(out.Kids)
	if v.CachePath != "" {
		if st, err := os.Stat(v.CachePath); err == nil {
			out.FileAt = st.ModTime().UTC()
		}
	}
	return out
}

// ParseUploadedJWKS reads a JWKS file of ACTIV.8 strictly: every key must be
// an Ed25519 signing key for EdDSA (kty OKP, crv Ed25519, alg EdDSA, use sig
// if given) with a key ID. Anything else rejects the whole file, so a wrong
// file never weakens the check.
func ParseUploadedJWKS(raw []byte) (map[string][]byte, error) {
	var set struct {
		Keys []map[string]any `json:"keys"`
	}
	if err := json.Unmarshal(raw, &set); err != nil || set.Keys == nil {
		return nil, errors.New("das ist keine JWKS-Datei (JSON mit \"keys\")")
	}
	if len(set.Keys) == 0 {
		return nil, errors.New("die Datei enthält keine Schlüssel")
	}
	out := map[string][]byte{}
	for i, k := range set.Keys {
		str := func(name string) string { s, _ := k[name].(string); return s }
		kid := str("kid")
		switch {
		case kid == "":
			return nil, fmt.Errorf("der %d. Schlüssel hat keine Key-ID (kid)", i+1)
		case str("alg") != "EdDSA":
			return nil, fmt.Errorf("der Schlüssel %s ist für %q statt EdDSA", kid, str("alg"))
		case str("kty") != "OKP" || str("crv") != "Ed25519":
			return nil, fmt.Errorf("der Schlüssel %s ist kein Ed25519-Schlüssel", kid)
		case k["use"] != nil && str("use") != "sig":
			return nil, fmt.Errorf("der Schlüssel %s ist nicht zum Signieren (use %q)", kid, str("use"))
		case k["d"] != nil:
			return nil, fmt.Errorf("der Schlüssel %s enthält einen privaten Anteil; lade nur die öffentlichen Schlüssel hoch", kid)
		}
		x, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(str("x"), "="))
		if err != nil || len(x) != 32 {
			return nil, fmt.Errorf("der Schlüssel %s hat keinen gültigen öffentlichen Teil (x)", kid)
		}
		out[kid] = x
	}
	return out, nil
}

// ImportKeys adds uploaded public keys to the cache (a key ID already known
// is replaced) and stores the merged set on disk. It returns the key IDs
// that were added or replaced.
func (v *Verifier) ImportKeys(raw []byte) ([]string, error) {
	keys, err := ParseUploadedJWKS(raw)
	if err != nil {
		return nil, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.loadCache()
	if v.keys == nil {
		v.keys = map[string]ed25519.PublicKey{}
	}
	var kids []string
	for kid, x := range keys {
		v.keys[kid] = x
		kids = append(kids, kid)
	}
	slices.Sort(kids)
	if v.CachePath != "" {
		set := jwkSet{}
		for kid, x := range v.keys {
			set.Keys = append(set.Keys, jwk{Kty: "OKP", Crv: "Ed25519", Kid: kid, Alg: "EdDSA", Use: "sig",
				X: base64.RawURLEncoding.EncodeToString(x)})
		}
		slices.SortFunc(set.Keys, func(a, b jwk) int { return strings.Compare(a.Kid, b.Kid) })
		data, err := json.Marshal(set)
		if err != nil {
			return nil, err
		}
		if err := writeFileAtomic(v.CachePath, data); err != nil {
			return nil, fmt.Errorf("die Schlüssel ließen sich nicht speichern: %w", err)
		}
	}
	return kids, nil
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
