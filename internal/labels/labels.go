// Package labels validates host labels and matches label selectors.
//
// A label is either "key=value" or a plain tag such as "gpu". Keys, values
// and tags consist of letters, digits and "-", "_", "." and are at most 63
// characters long; a host carries at most MaxPerHost labels.
//
// A selector is a list of terms that must all match (AND). A term "key=value"
// matches the same label, a term "word" matches the tag "word" as well as any
// label with the key "word". Comparisons ignore case. Other features (backup
// targets, maintenance windows, registry credentials, scan policies) use
// selectors to scope themselves to hosts.
package labels

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxPerHost is the maximum number of labels of one host.
const MaxPerHost = 20

// maxPart is the maximum length of a key, value or tag.
const maxPart = 63

// Label is one parsed label.
type Label struct {
	Key   string
	Value string
	// HasValue distinguishes "key=" (invalid) and "tag" from "key=value".
	HasValue bool
}

// String returns the canonical form.
func (l Label) String() string {
	if l.HasValue {
		return l.Key + "=" + l.Value
	}
	return l.Key
}

func validPart(s string) bool {
	if s == "" || utf8.RuneCountInString(s) > maxPart {
		return false
	}
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' && r != '.' {
			return false
		}
	}
	return true
}

// Parse parses and validates one label.
func Parse(s string) (Label, error) {
	s = strings.TrimSpace(s)
	k, v, ok := strings.Cut(s, "=")
	if !validPart(k) || (ok && !validPart(v)) {
		return Label{}, fmt.Errorf("ungültiges Label %q: erlaubt sind schlüssel=wert oder ein Tag aus Buchstaben, Ziffern, - _ . (höchstens %d Zeichen je Teil)", s, maxPart)
	}
	return Label{Key: k, Value: v, HasValue: ok}, nil
}

// Normalize validates a list of labels, removes duplicates (ignoring case)
// and keeps the order. A key may appear only once with a value.
func Normalize(list []string) ([]string, error) {
	out := make([]string, 0, len(list))
	seen := map[string]bool{}
	keys := map[string]bool{}
	for _, s := range list {
		l, err := Parse(s)
		if err != nil {
			return nil, err
		}
		id := strings.ToLower(l.String())
		if seen[id] {
			continue
		}
		if l.HasValue {
			k := strings.ToLower(l.Key)
			if keys[k] {
				return nil, fmt.Errorf("der Schlüssel %q kommt mehrfach vor", l.Key)
			}
			keys[k] = true
		}
		seen[id] = true
		out = append(out, l.String())
	}
	if len(out) > MaxPerHost {
		return nil, fmt.Errorf("höchstens %d Labels pro Host", MaxPerHost)
	}
	return out, nil
}

// Selector is a list of terms that must all match.
type Selector []Label

// ErrEmptySelector is returned by ParseSelector for an empty term list when
// a selector is required.
var ErrEmptySelector = errors.New("mindestens ein Label angeben")

// ParseSelector parses selector terms. An empty list gives an empty selector,
// which matches every host.
func ParseSelector(terms []string) (Selector, error) {
	out := make(Selector, 0, len(terms))
	for _, t := range terms {
		if strings.TrimSpace(t) == "" {
			continue
		}
		l, err := Parse(t)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(out, func(o Label) bool { return strings.EqualFold(o.String(), l.String()) }) {
			out = append(out, l)
		}
	}
	return out, nil
}

// MustSelector is ParseSelector that requires at least one term.
func MustSelector(terms []string) (Selector, error) {
	s, err := ParseSelector(terms)
	if err != nil {
		return nil, err
	}
	if len(s) == 0 {
		return nil, ErrEmptySelector
	}
	return s, nil
}

// Strings returns the canonical terms.
func (s Selector) Strings() []string {
	out := make([]string, len(s))
	for i, l := range s {
		out[i] = l.String()
	}
	return out
}

// String joins the terms with ", ".
func (s Selector) String() string { return strings.Join(s.Strings(), ", ") }

// Empty reports whether the selector has no terms (matches everything).
func (s Selector) Empty() bool { return len(s) == 0 }

// Specificity orders selectors: more terms and more key=value terms are more
// specific. Callers use it to pick the most specific of several matches.
func (s Selector) Specificity() int {
	n := 0
	for _, l := range s {
		n += 2
		if l.HasValue {
			n++
		}
	}
	return n
}

// Matches reports whether a host with these labels matches every term.
func (s Selector) Matches(hostLabels []string) bool {
	for _, term := range s {
		if !termMatches(term, hostLabels) {
			return false
		}
	}
	return true
}

func termMatches(term Label, hostLabels []string) bool {
	for _, raw := range hostLabels {
		k, v, ok := strings.Cut(raw, "=")
		if !strings.EqualFold(k, term.Key) {
			continue
		}
		if !term.HasValue || (ok && strings.EqualFold(v, term.Value)) {
			return true
		}
	}
	return false
}
