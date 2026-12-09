package restic

import (
	"regexp"
	"sort"
	"strings"
)

// Redacted replaces every secret in text redacted by a Redactor.
const Redacted = "***"

// urlPassword matches the password part of user:password@ in URLs.
var urlPassword = regexp.MustCompile(`(://[^:/@\s]*:)[^@\s]+@`)

// Redactor removes known secrets from text.
type Redactor struct {
	secrets []string
}

// NewRedactor creates a redactor for the given secrets. Empty strings are
// ignored.
func NewRedactor(secrets ...string) *Redactor {
	r := &Redactor{}
	for _, s := range secrets {
		if s != "" {
			r.secrets = append(r.secrets, s)
		}
	}
	// Longest first, so a secret containing another is replaced as a whole.
	sort.Slice(r.secrets, func(i, j int) bool { return len(r.secrets[i]) > len(r.secrets[j]) })
	return r
}

// Redact returns text with all secrets and URL passwords replaced.
func (r *Redactor) Redact(text string) string {
	if r != nil {
		for _, s := range r.secrets {
			text = strings.ReplaceAll(text, s, Redacted)
		}
	}
	return urlPassword.ReplaceAllString(text, "${1}"+Redacted+"@")
}
