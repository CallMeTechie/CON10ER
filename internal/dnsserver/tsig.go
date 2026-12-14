package dnsserver

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"hash"
	"sync"

	"github.com/miekg/dns"
)

// keyring holds the TSIG keys by FQDN.
type keyring struct {
	mu   sync.RWMutex
	keys map[string]Key
}

func (k *keyring) set(keys []Key) {
	m := map[string]Key{}
	for _, key := range keys {
		key.Name = Fqdn(key.Name)
		key.Algorithm = Fqdn(key.Algorithm)
		if allowedAlgorithms[key.Algorithm] && key.Secret != "" {
			m[key.Name] = key
		}
	}
	k.mu.Lock()
	k.keys = m
	k.mu.Unlock()
}

func (k *keyring) get(name string) (Key, bool) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	key, ok := k.keys[Fqdn(name)]
	return key, ok
}

// tsigProvider signs and verifies with the keyring; only HMAC-SHA-256/384/512
// are accepted, and the algorithm must be the one of the key.
type tsigProvider struct{ keys *keyring }

func (p *tsigProvider) mac(t *dns.TSIG) (hash.Hash, error) {
	key, ok := p.keys.get(t.Hdr.Name)
	if !ok {
		return nil, dns.ErrSecret
	}
	if Fqdn(t.Algorithm) != key.Algorithm {
		return nil, dns.ErrKeyAlg
	}
	secret, err := base64.StdEncoding.DecodeString(key.Secret)
	if err != nil {
		return nil, dns.ErrSecret
	}
	switch key.Algorithm {
	case dns.HmacSHA256:
		return hmac.New(sha256.New, secret), nil
	case dns.HmacSHA384:
		return hmac.New(sha512.New384, secret), nil
	case dns.HmacSHA512:
		return hmac.New(sha512.New, secret), nil
	}
	return nil, dns.ErrKeyAlg
}

func (p *tsigProvider) Generate(msg []byte, t *dns.TSIG) ([]byte, error) {
	h, err := p.mac(t)
	if err != nil {
		return nil, err
	}
	h.Write(msg)
	return h.Sum(nil), nil
}

func (p *tsigProvider) Verify(msg []byte, t *dns.TSIG) error {
	b, err := p.Generate(msg, t)
	if err != nil {
		return err
	}
	mac, err := hex.DecodeString(t.MAC)
	if err != nil {
		return err
	}
	if !hmac.Equal(b, mac) {
		return dns.ErrSig
	}
	return nil
}

// NewSecret returns a random 256-bit TSIG secret (base64).
func NewSecret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

// KeyProvider returns a dns.TsigProvider for one key (for clients, e.g. tests
// and the transfer check).
func KeyProvider(keys ...Key) dns.TsigProvider {
	k := &keyring{}
	k.set(keys)
	return &tsigProvider{keys: k}
}
