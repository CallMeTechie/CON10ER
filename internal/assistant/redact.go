// Package assistant contains the parts of the KI-Assistent that do not
// depend on the HTTP server: the client for an Anthropic-compatible
// Messages API and the filter for known secret values.
package assistant

import (
	"encoding/json"
	"slices"
	"strings"
)

// Redacted replaces a known secret value in tool output.
const Redacted = "[REDACTED]"

// minSecretLen is the shortest value that is filtered; shorter values
// (e.g. "1" or "on") would garble every output without protecting much.
const minSecretLen = 4

// Redactor replaces known secret values in text given to the assistant.
type Redactor struct {
	r *strings.Replacer
}

// NewRedactor returns a redactor for the given secret values. Each value
// is also filtered in its JSON-escaped form, because tool output is JSON.
func NewRedactor(values []string) *Redactor {
	seen := map[string]bool{}
	var list []string
	add := func(v string) {
		if len(v) >= minSecretLen && !seen[v] {
			seen[v] = true
			list = append(list, v)
		}
	}
	for _, v := range values {
		add(v)
		if b, err := json.Marshal(v); err == nil {
			add(string(b[1 : len(b)-1]))
		}
		// Multi-line values (keys) are also filtered line by line.
		if strings.Contains(v, "\n") {
			for _, line := range strings.Split(v, "\n") {
				add(strings.TrimSpace(line))
			}
		}
	}
	// Longest first, so that a value containing another is replaced whole.
	slices.SortFunc(list, func(a, b string) int { return len(b) - len(a) })
	pairs := make([]string, 0, 2*len(list))
	for _, v := range list {
		pairs = append(pairs, v, Redacted)
	}
	return &Redactor{r: strings.NewReplacer(pairs...)}
}

// Redact returns s with every known secret value replaced.
func (r *Redactor) Redact(s string) string {
	if r == nil || r.r == nil {
		return s
	}
	return r.r.Replace(s)
}
