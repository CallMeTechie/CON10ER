// Package fullbackup reads and writes .c10backup files: a whole tenant, a
// part of it or the whole server in one encrypted file (Komplettsicherung,
// 0.7.0).
//
// A file has a readable head (format and CON10ER version, kind, schema
// versions of its parts, key slots, fingerprint; no names of tenants,
// stacks or users), an encrypted body of parts and a readable end with the
// SHA-256 of every part and of the whole file and an Ed25519 signature of
// the installation. The head and end can be checked without any key.
//
// Keys: every tenant and the server have a backup key, an X25519 key pair.
// Its private half is stored only wrapped: once with a key derived from the
// passphrase, once with a key derived from the one-time recovery code
// (Argon2id each). Every file gets a fresh random data key; it is wrapped
// for the public half (ephemeral X25519, HKDF-SHA256, AES-256-GCM), so the
// server can write files at night without knowing the passphrase. A file
// may instead be locked with an own one-off passphrase (direct Argon2id
// wrap, no recovery code), or, for the server's own checkpoints, with a
// key only this installation holds. Each part is encrypted with its own
// key derived from the data key (HKDF), in chunks of up to 4 MiB with
// AES-256-GCM; every chunk authenticates the head, its part, its position
// and whether it is the last one, so reordering, truncation and changes
// of the head are detected.
package fullbackup

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"
)

// KDFParams are the Argon2id parameters of a key slot.
type KDFParams struct {
	Alg     string `json:"alg"` // "argon2id"
	Memory  uint32 `json:"m"`   // KiB
	Time    uint32 `json:"t"`
	Threads uint8  `json:"p"`
	Salt    []byte `json:"salt"`
}

// DefaultKDF is used for new key slots: 256 MiB, 3 passes, 4 lanes. Tests
// lower it.
var DefaultKDF = KDFParams{Alg: "argon2id", Memory: 256 * 1024, Time: 3, Threads: 4}

// Limits accepted when reading a slot, so a crafted file cannot make the
// server allocate unbounded memory.
const (
	maxKDFMemory  = 256 * 1024 // 256 MiB, what CON10ER has always written
	maxKDFTime    = 4
	maxKDFThreads = 16
	maxSlots      = 4 // tried per key; CON10ER writes two
)

// kdfBusy lets one derivation run at a time: each takes much memory.
var kdfBusy sync.Mutex

func (p KDFParams) derive(secret []byte) ([]byte, error) {
	if p.Alg != "argon2id" {
		return nil, fmt.Errorf("unbekanntes Schlüsselverfahren %q", p.Alg)
	}
	if p.Memory == 0 || p.Memory > maxKDFMemory || p.Time == 0 || p.Time > maxKDFTime || p.Threads == 0 || p.Threads > maxKDFThreads || len(p.Salt) < 16 {
		return nil, errors.New("ungültige Argon2id-Parameter")
	}
	kdfBusy.Lock()
	defer kdfBusy.Unlock()
	return argon2.IDKey(secret, p.Salt, p.Time, p.Memory, p.Threads, 32), nil
}

func newKDF() KDFParams {
	p := DefaultKDF
	p.Salt = randomBytes(16)
	return p
}

// Slot kinds.
const (
	SlotPassphrase = "passphrase"
	SlotRecovery   = "recovery"
	// SlotLocal is opened by the installation itself (checkpoints).
	SlotLocal = "local"
)

// KeySlot holds a key wrapped with a key derived from a secret.
type KeySlot struct {
	Kind  string     `json:"kind"`
	KDF   *KDFParams `json:"kdf,omitempty"`
	Nonce []byte     `json:"nonce,omitempty"`
	CT    []byte     `json:"ct"`
}

// ErrWrongSecret means the passphrase or recovery code does not open the slot.
var ErrWrongSecret = errors.New("passphrase oder Wiederherstellungscode passt nicht")

func sealSlot(kind string, secret, plain []byte, aad string) (KeySlot, error) {
	kdf := newKDF()
	kek, err := kdf.derive(secret)
	if err != nil {
		return KeySlot{}, err
	}
	nonce, ct, err := gcmSeal(kek, plain, []byte(aad))
	if err != nil {
		return KeySlot{}, err
	}
	return KeySlot{Kind: kind, KDF: &kdf, Nonce: nonce, CT: ct}, nil
}

func (s KeySlot) open(secret []byte, aad string) ([]byte, error) {
	if s.KDF == nil {
		return nil, errors.New("schlüsselfach ohne Parameter")
	}
	kek, err := s.KDF.derive(secret)
	if err != nil {
		return nil, err
	}
	out, err := gcmOpen(kek, s.Nonce, s.CT, []byte(aad))
	if err != nil {
		return nil, ErrWrongSecret
	}
	return out, nil
}

// BackupKey is the X25519 key pair of a tenant or the server. Only Public
// and the slots are stored; the private key exists in memory while it is
// unlocked.
type BackupKey struct {
	Public []byte    `json:"public"`
	Slots  []KeySlot `json:"slots"`
}

// Fingerprint identifies a public key, e.g. "c10k1-8f3a-91d0-27be".
func Fingerprint(pub []byte) string {
	sum := sha256.Sum256(append([]byte("con10er backup key v1\x00"), pub...))
	h := hex.EncodeToString(sum[:6])
	return "c10k1-" + h[0:4] + "-" + h[4:8] + "-" + h[8:12]
}

// Fingerprint of the key.
func (k BackupKey) Fingerprint() string { return Fingerprint(k.Public) }

func slotAAD(kind string, pub []byte) string {
	return "c10backup/v1/slot/" + kind + "/" + Fingerprint(pub)
}

// NewBackupKey creates a key pair and wraps the private half with the
// passphrase and a new recovery code, which it returns (shown once).
func NewBackupKey(passphrase string) (BackupKey, string, error) {
	if err := CheckPassphrase(passphrase); err != nil {
		return BackupKey{}, "", err
	}
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return BackupKey{}, "", err
	}
	code := NewRecoveryCode()
	k := BackupKey{Public: priv.PublicKey().Bytes()}
	for _, s := range []struct{ kind, secret string }{{SlotPassphrase, passphrase}, {SlotRecovery, NormalizeRecoveryCode(code)}} {
		slot, err := sealSlot(s.kind, []byte(s.secret), priv.Bytes(), slotAAD(s.kind, k.Public))
		if err != nil {
			return BackupKey{}, "", err
		}
		k.Slots = append(k.Slots, slot)
	}
	return k, code, nil
}

// Unlock returns the private key using the passphrase or the recovery
// code (whichever opens a slot).
func (k BackupKey) Unlock(secret string) (*ecdh.PrivateKey, error) {
	if len(k.Slots) > 2*maxSlots {
		return nil, errors.New("zu viele Schlüsselfächer")
	}
	for _, kind := range []string{SlotPassphrase, SlotRecovery} {
		for _, s := range k.Slots {
			if s.Kind != kind {
				continue
			}
			in := secret
			if kind == SlotRecovery {
				in = NormalizeRecoveryCode(secret)
				if in == "" {
					continue
				}
			}
			raw, err := s.open([]byte(in), slotAAD(kind, k.Public))
			if errors.Is(err, ErrWrongSecret) {
				continue
			}
			if err != nil {
				return nil, err
			}
			priv, err := ecdh.X25519().NewPrivateKey(raw)
			if err != nil {
				return nil, err
			}
			if subtle.ConstantTimeCompare(priv.PublicKey().Bytes(), k.Public) != 1 {
				return nil, errors.New("schlüsselfach gehört nicht zu diesem Schlüssel")
			}
			return priv, nil
		}
	}
	return nil, ErrWrongSecret
}

// Rewrap replaces the slot of kind with one for the new secret, after the
// private key was unlocked. For SlotRecovery a new code is generated and
// returned.
func (k BackupKey) Rewrap(priv *ecdh.PrivateKey, kind, newSecret string) (BackupKey, string, error) {
	if subtle.ConstantTimeCompare(priv.PublicKey().Bytes(), k.Public) != 1 {
		return k, "", errors.New("falscher Schlüssel")
	}
	code := ""
	switch kind {
	case SlotPassphrase:
		if err := CheckPassphrase(newSecret); err != nil {
			return k, "", err
		}
	case SlotRecovery:
		code = NewRecoveryCode()
		newSecret = NormalizeRecoveryCode(code)
	default:
		return k, "", fmt.Errorf("unbekanntes Schlüsselfach %q", kind)
	}
	slot, err := sealSlot(kind, []byte(newSecret), priv.Bytes(), slotAAD(kind, k.Public))
	if err != nil {
		return k, "", err
	}
	out := BackupKey{Public: k.Public}
	for _, s := range k.Slots {
		if s.Kind != kind {
			out.Slots = append(out.Slots, s)
		}
	}
	out.Slots = append(out.Slots, slot)
	return out, code, nil
}

// MinPassphrase is the shortest accepted passphrase.
const MinPassphrase = 12

// CheckPassphrase enforces the minimum length.
func CheckPassphrase(p string) error {
	if len([]rune(strings.TrimSpace(p))) < MinPassphrase {
		return fmt.Errorf("die Passphrase braucht mindestens %d Zeichen", MinPassphrase)
	}
	return nil
}

// recoveryAlphabet is Crockford's base32 (no I, L, O, U).
const recoveryAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

var recoveryEnc = base32.NewEncoding(recoveryAlphabet).WithPadding(base32.NoPadding)

// NewRecoveryCode returns 100 random bits as five blocks of four
// characters, e.g. "KW7Q-3H9D-0PZ2-RT5M-M3XD".
func NewRecoveryCode() string {
	s := recoveryEnc.EncodeToString(randomBytes(13))[:20]
	return s[0:4] + "-" + s[4:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20]
}

// NormalizeRecoveryCode removes separators and maps look-alike characters;
// it returns "" for anything that is not a recovery code.
func NormalizeRecoveryCode(s string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		switch r {
		case '-', ' ', '\t', '\n', '\r':
			continue
		case 'O':
			r = '0'
		case 'I', 'L':
			r = '1'
		}
		if !strings.ContainsRune(recoveryAlphabet, r) {
			return ""
		}
		b.WriteRune(r)
	}
	if b.Len() != 20 {
		return ""
	}
	return b.String()
}

// MaskRecoveryCode shows the first and last block only.
func MaskRecoveryCode(code string) string {
	n := NormalizeRecoveryCode(code)
	if n == "" {
		return ""
	}
	return n[0:4] + "-••••-••••-••••-" + n[16:20]
}

// Wrap describes how the data key of a file is locked.
type Wrap struct {
	// Mode is "key" (for a backup key), "passphrase" (own one-off
	// passphrase) or "local" (this installation).
	Mode string `json:"mode"`
	// KeyID is the fingerprint of the backup key (mode key).
	KeyID string `json:"keyId,omitempty"`
	// Ephemeral is the ephemeral X25519 public key (mode key).
	Ephemeral []byte `json:"epk,omitempty"`
	Nonce     []byte `json:"nonce,omitempty"`
	CT        []byte `json:"ct,omitempty"`
	// Slot is the passphrase slot holding the data key (mode passphrase)
	// or the sealed data key (mode local).
	Slot *KeySlot `json:"slot,omitempty"`
	// KeySlots are the slots of the backup key, so the file can be opened
	// on a server that does not know the key (mode key).
	KeySlots []KeySlot `json:"keySlots,omitempty"`
	// KeyPublic is the public half of the backup key (mode key).
	KeyPublic []byte `json:"keyPublic,omitempty"`
}

// Wrap modes.
const (
	WrapKey        = "key"
	WrapPassphrase = "passphrase"
	WrapLocal      = "local"
)

func wrapKEK(shared, epk, pub []byte) ([]byte, error) {
	salt := append(append([]byte{}, epk...), pub...)
	return hkdf.Key(sha256.New, shared, salt, "c10backup/v1/data-key", 32)
}

// WrapForKey locks dataKey for the public half of k.
func WrapForKey(k BackupKey, dataKey []byte) (Wrap, error) {
	pub, err := ecdh.X25519().NewPublicKey(k.Public)
	if err != nil {
		return Wrap{}, err
	}
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return Wrap{}, err
	}
	shared, err := eph.ECDH(pub)
	if err != nil {
		return Wrap{}, err
	}
	kek, err := wrapKEK(shared, eph.PublicKey().Bytes(), k.Public)
	if err != nil {
		return Wrap{}, err
	}
	nonce, ct, err := gcmSeal(kek, dataKey, []byte("c10backup/v1/wrap"))
	if err != nil {
		return Wrap{}, err
	}
	return Wrap{Mode: WrapKey, KeyID: k.Fingerprint(), Ephemeral: eph.PublicKey().Bytes(), Nonce: nonce, CT: ct,
		KeySlots: k.Slots, KeyPublic: k.Public}, nil
}

// UnwrapWithPrivate opens the data key of a file in mode key.
func (w Wrap) UnwrapWithPrivate(priv *ecdh.PrivateKey) ([]byte, error) {
	if w.Mode != WrapKey {
		return nil, errors.New("die Datei ist nicht mit einem Sicherungsschlüssel verschlüsselt")
	}
	epk, err := ecdh.X25519().NewPublicKey(w.Ephemeral)
	if err != nil {
		return nil, err
	}
	shared, err := priv.ECDH(epk)
	if err != nil {
		return nil, err
	}
	kek, err := wrapKEK(shared, w.Ephemeral, priv.PublicKey().Bytes())
	if err != nil {
		return nil, err
	}
	out, err := gcmOpen(kek, w.Nonce, w.CT, []byte("c10backup/v1/wrap"))
	if err != nil {
		return nil, ErrWrongSecret
	}
	return out, nil
}

// WrapWithPassphrase locks dataKey with an own passphrase (no recovery code).
func WrapWithPassphrase(passphrase string, dataKey []byte) (Wrap, error) {
	if err := CheckPassphrase(passphrase); err != nil {
		return Wrap{}, err
	}
	slot, err := sealSlot(SlotPassphrase, []byte(passphrase), dataKey, "c10backup/v1/direct")
	if err != nil {
		return Wrap{}, err
	}
	return Wrap{Mode: WrapPassphrase, Slot: &slot}, nil
}

// Sealer seals and opens with a key of this installation (secrets.Box).
type Sealer interface {
	Seal(plaintext []byte, aad string) []byte
	Open(sealed []byte, aad string) ([]byte, error)
}

// WrapLocally locks dataKey with the installation's own key (checkpoints).
func WrapLocally(s Sealer, fileID string, dataKey []byte) Wrap {
	return Wrap{Mode: WrapLocal, Slot: &KeySlot{Kind: SlotLocal, CT: s.Seal(dataKey, "c10backup/local/"+fileID)}}
}

// Unlock opens the data key with a secret: the passphrase or recovery code
// of the backup key, or the own passphrase of the file. extra are further
// slots of the same key known to the server (the current slots of the
// tenant's key, so a changed passphrase still opens older files).
func (w Wrap) Unlock(secret string, extra ...KeySlot) ([]byte, error) {
	switch w.Mode {
	case WrapPassphrase:
		if w.Slot == nil {
			return nil, errors.New("schlüsselfach fehlt")
		}
		return w.Slot.open([]byte(secret), "c10backup/v1/direct")
	case WrapKey:
		k := BackupKey{Public: w.KeyPublic, Slots: append(append([]KeySlot{}, w.KeySlots...), extra...)}
		if Fingerprint(k.Public) != w.KeyID {
			return nil, errors.New("fingerabdruck passt nicht zum Schlüssel")
		}
		priv, err := k.Unlock(secret)
		if err != nil {
			return nil, err
		}
		return w.UnwrapWithPrivate(priv)
	case WrapLocal:
		return nil, errors.New("diese Datei öffnet nur die Installation, die sie angelegt hat")
	}
	return nil, fmt.Errorf("unbekannte Verschlüsselung %q", w.Mode)
}

// UnlockLocally opens a file in mode local.
func (w Wrap) UnlockLocally(s Sealer, fileID string) ([]byte, error) {
	if w.Mode != WrapLocal || w.Slot == nil {
		return nil, errors.New("die Datei ist nicht lokal verschlüsselt")
	}
	return s.Open(w.Slot.CT, "c10backup/local/"+fileID)
}

// NewDataKey returns a random 256-bit key.
func NewDataKey() []byte { return randomBytes(32) }

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

func gcmSeal(key, plain, aad []byte) ([]byte, []byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	nonce := randomBytes(g.NonceSize())
	return nonce, g.Seal(nil, nonce, plain, aad), nil
}

func gcmOpen(key, nonce, ct, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(nonce) != g.NonceSize() {
		return nil, errors.New("ungültige Nonce")
	}
	return g.Open(nil, nonce, ct, aad)
}
