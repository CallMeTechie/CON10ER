package scanassess

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// Limits of a model's answer.
const (
	maxAnswer      = 8 << 10
	maxWhy         = 360 // characters per sentence of why
	maxStep        = 240
	maxUncertainty = 300
)

// ErrAnswer marks an answer that is not shown; the rules stay.
var ErrAnswer = errors.New("unusable answer")

func bad(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrAnswer}, a...)...)
}

var (
	reVulnID = regexp.MustCompile(`(?i)\s*\(?\b(CVE-\d{4}-\d{3,}|GHSA(-[0-9a-z]{4}){3})\b\)?`)
	reLink   = regexp.MustCompile(`(?i)https?:|www\.|\]\(|<[a-z/!]`)
	// Something to type or paste; package names like curl or bash are fine.
	reShell = regexp.MustCompile(`(?i)[|{}\\]|\$\(|&&|\b(curl|wget)\s+-|\bsudo\s+(apt|docker|rm|bash|sh|su|curl|wget|systemctl)\b|` +
		`\brm\s+-|\bchmod\s+[0-7+]|\bdocker\s+(run|pull|exec|rm|compose)\b`)
	// Claims the data cannot support.
	reClaim = regexp.MustCompile(`(?i)(nicht|kaum|un)\s*ausnutzbar|nicht (aus|ge)nutzt werden können|(kann|können) nicht (ausgenutzt|angegriffen)|` +
		`(völlig|absolut|vollkommen|garantiert) sicher|(not|un)\s*exploitable|(cannot|can't|can not) be exploited|(completely|perfectly|absolutely) (safe|secure)`)
	reNothing = regexp.MustCompile(`(?i)(gibt es|es gibt|ist|hast du) (hier |heute |also )*nichts zu tun|du musst (hier |heute |also )*nichts tun|(there is|have) nothing to do|you do not need to do anything`)
)

// Parse checks the answer of a model against the fixed schema and the facts.
// It returns an error (ErrAnswer) for everything that must not be shown.
func Parse(text string, f Facts) (Assessment, error) {
	if len(text) > maxAnswer {
		return Assessment{}, bad("too long")
	}
	text = strings.TrimSpace(text)
	if rest, ok := strings.CutPrefix(text, "```"); ok {
		rest = strings.TrimPrefix(rest, "json")
		text = strings.TrimSuffix(strings.TrimSpace(rest), "```")
	}
	var a Assessment
	d := json.NewDecoder(bytes.NewReader([]byte(text)))
	d.DisallowUnknownFields()
	if err := d.Decode(&a); err != nil {
		return Assessment{}, bad("no valid JSON")
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return Assessment{}, bad("text after the JSON")
	}
	if a.Verdict.Rank() < 0 {
		return Assessment{}, bad("verdict")
	}
	if floor := Floor(f); a.Verdict.Rank() < floor.Rank() {
		return Assessment{}, bad("verdict %s is milder than the rules (%s)", a.Verdict, floor)
	}
	if len(a.Why) < 2 || len(a.Why) > 4 {
		return Assessment{}, bad("why: %d entries", len(a.Why))
	}
	if len(a.Steps) > 3 || a.Verdict != None && len(a.Steps) == 0 {
		return Assessment{}, bad("steps: %d entries", len(a.Steps))
	}
	if a.Steps == nil {
		a.Steps = []string{}
	}
	noMarks := strings.NewReplacer("`", "", "**", "")
	check := func(s *string, limit int, what string) error {
		*s = strings.TrimSpace(reVulnID.ReplaceAllString(noMarks.Replace(plain(*s)), ""))
		switch {
		case *s == "":
			return bad("%s: empty", what)
		case len([]rune(*s)) > limit:
			return bad("%s: too long", what)
		case reLink.MatchString(*s):
			return bad("%s: link", what)
		case reShell.MatchString(*s):
			return bad("%s: command", what)
		case reClaim.MatchString(*s):
			return bad("%s: unfounded claim", what)
		case a.Verdict != None && reNothing.MatchString(*s):
			return bad("%s: contradicts the verdict", what)
		}
		return nil
	}
	for i := range a.Why {
		if err := check(&a.Why[i], maxWhy, "why"); err != nil {
			return Assessment{}, err
		}
	}
	for i := range a.Steps {
		if err := check(&a.Steps[i], maxStep, "steps"); err != nil {
			return Assessment{}, err
		}
	}
	if a.Uncertainty != "" {
		if err := check(&a.Uncertainty, maxUncertainty, "uncertainty"); err != nil {
			return Assessment{}, err
		}
	}
	return a, nil
}
