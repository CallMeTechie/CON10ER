// Package auth implements password hashing, login sessions and the built-in
// roles of CON10ER.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Argon2Params are the cost parameters of Argon2id.
type Argon2Params struct {
	Memory  uint32 // KiB
	Time    uint32
	Threads uint8
}

// DefaultArgon2 follows the OWASP recommendation (m=64 MiB is above the 19 MiB minimum).
var DefaultArgon2 = Argon2Params{Memory: 64 * 1024, Time: 2, Threads: 2}

// MinPasswordLength is the minimum number of characters of a new password.
const MinPasswordLength = 12

// MaxPasswordLength bounds hashing cost for very long inputs.
const MaxPasswordLength = 1024

// ErrWeakPassword is returned for passwords that do not meet the policy.
var ErrWeakPassword = fmt.Errorf("password must have at least %d characters", MinPasswordLength)

// PolicyError describes invalid input that can be shown to the user.
type PolicyError struct{ Msg string }

func (e *PolicyError) Error() string { return e.Msg }

// CheckPasswordPolicy validates a new password.
func CheckPasswordPolicy(pw string) error {
	n := utf8.RuneCountInString(pw)
	if n < MinPasswordLength {
		return ErrWeakPassword
	}
	if len(pw) > MaxPasswordLength {
		return &PolicyError{Msg: fmt.Sprintf("Das Passwort darf höchstens %d Bytes lang sein", MaxPasswordLength)}
	}
	return nil
}

// HashPassword returns a PHC-formatted Argon2id hash.
func HashPassword(pw string, p Argon2Params) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(pw), salt, p.Time, p.Memory, p.Threads, 32)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.Memory, p.Time, p.Threads, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// ValidPasswordHash reports whether encoded is a hash this server wrote or
// could have written: argon2id with bounded cost. Hashes from outside (an
// imported file) could otherwise make every sign-in use gigabytes of memory.
func ValidPasswordHash(encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return false
	}
	var p Argon2Params
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.Memory, &p.Time, &p.Threads); err != nil {
		return false
	}
	if p.Memory < 8 || p.Memory > 2*DefaultArgon2.Memory || p.Time < 1 || p.Time > 10 || p.Threads < 1 || p.Threads > 16 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return false
	}
	sum, err := base64.RawStdEncoding.DecodeString(parts[5])
	return err == nil && len(sum) >= 16 && len(sum) <= 64
}

// VerifyPassword checks pw against a PHC-formatted Argon2id hash in constant time.
func VerifyPassword(pw, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("unsupported password hash")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errors.New("unsupported argon2 version")
	}
	var p Argon2Params
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.Memory, &p.Time, &p.Threads); err != nil {
		return false, errors.New("invalid argon2 parameters")
	}
	enc := base64.RawStdEncoding
	salt, err := enc.DecodeString(parts[4])
	if err != nil {
		return false, err
	}
	want, err := enc.DecodeString(parts[5])
	if err != nil {
		return false, err
	}
	if len(pw) > MaxPasswordLength {
		return false, nil
	}
	got := argon2.IDKey([]byte(pw), salt, p.Time, p.Memory, p.Threads, uint32(len(want))) //nolint:gosec // G115: len of a 32-byte key
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
