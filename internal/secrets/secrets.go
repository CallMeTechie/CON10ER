// Package secrets encrypts values at rest with AES-256-GCM.
//
// The key comes from CON10ER_SECRET_KEY (base64, 32 bytes) or is generated
// once into <data>/secret.key. Losing the key makes stored secrets unreadable,
// so it belongs into every backup of the data directory.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Box encrypts and decrypts.
type Box struct {
	aead cipher.AEAD
	mac  []byte // key for Digest, derived from the secret key
}

// New creates a Box from a 32-byte key.
func New(key []byte) (*Box, error) {
	if len(key) != 32 {
		return nil, errors.New("secret key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	h := hmac.New(sha256.New, key)
	h.Write([]byte("con10er/digest/v1"))
	return &Box{aead: aead, mac: h.Sum(nil)}, nil
}

// LoadOrCreate uses envKey (base64) if set, otherwise <dir>/secret.key,
// creating it if missing.
func LoadOrCreate(envKey, dir string) (*Box, error) {
	if envKey = strings.TrimSpace(envKey); envKey != "" {
		k, err := base64.StdEncoding.DecodeString(envKey)
		if err != nil {
			return nil, fmt.Errorf("CON10ER_SECRET_KEY: %w", err)
		}
		return New(k)
	}
	path := filepath.Join(dir, "secret.key")
	raw, err := os.ReadFile(path) //nolint:gosec // data dir
	if errors.Is(err, os.ErrNotExist) {
		k := make([]byte, 32)
		if _, err := rand.Read(k); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		enc := base64.StdEncoding.EncodeToString(k)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // data dir
		if err != nil {
			return nil, err
		}
		if _, err := f.WriteString(enc + "\n"); err != nil {
			_ = f.Close()
			return nil, err
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
		return New(k)
	}
	if err != nil {
		return nil, err
	}
	k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return New(k)
}

// Seal encrypts plaintext; aad binds it to its context (e.g. stack + name).
func (b *Box) Seal(plaintext []byte, aad string) []byte {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	return b.aead.Seal(nonce, nonce, plaintext, []byte(aad))
}

// Open decrypts a value produced by Seal with the same aad.
func (b *Box) Open(sealed []byte, aad string) ([]byte, error) {
	n := b.aead.NonceSize()
	if len(sealed) < n {
		return nil, errors.New("ciphertext too short")
	}
	return b.aead.Open(nil, sealed[:n], sealed[n:], []byte(aad))
}

// Digest returns a keyed hash of a value (hex). It shows whether two
// places hold the same value without storing anything that could be
// checked against guesses without the secret key.
func (b *Box) Digest(value []byte) string {
	h := hmac.New(sha256.New, b.mac)
	h.Write(value)
	return hex.EncodeToString(h.Sum(nil))
}
