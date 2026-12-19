package scanmods

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// Secret scan of stacks: compose.yaml (environment of the services and
// well-known token formats anywhere) and the .env file. Images are scanned
// by Trivy (ParseTrivySecrets). Found values are never stored or returned:
// a finding keeps the start, the end and the length of the value only.

// Secret rule IDs (names of rules, not credentials).
//
//nolint:gosec // rule names
const (
	RulePrivateKey     = "private-key"
	RulePasswordInEnv  = "password-in-env"
	RuleSecretInEnv    = "secret-in-env"
	RuleTokenInEnv     = "token-in-env"
	RulePasswordInURL  = "password-in-url"
	RuleCloudKey       = "cloud-access-key"
	RulePlatformToken  = "platform-token"
	RulePaymentKey     = "payment-key"
	maskDots           = "••••••••"
	maskShort          = "••••"
	secretMinValueSize = 6
)

type tokenPattern struct {
	rule, kind, sev string
	re              *regexp.Regexp
}

var tokenPatterns = []tokenPattern{
	{RulePrivateKey, "Privater Schlüssel", SevCritical,
		regexp.MustCompile(`-----BEGIN ((?:RSA|EC|DSA|OPENSSH|PGP|ENCRYPTED) )?PRIVATE KEY(?: BLOCK)?-----`)},
	{RuleCloudKey, "Cloud-Zugangsschlüssel (AWS)", SevHigh, regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{RuleCloudKey, "API-Schlüssel (Google)", SevHigh, regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`)},
	{RulePlatformToken, "Zugriffs-Token (GitHub)", SevHigh, regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{60,})\b`)},
	{RulePlatformToken, "Zugriffs-Token (GitLab)", SevHigh, regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}\b`)},
	{RulePlatformToken, "Token (Slack)", SevHigh, regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`)},
	{RulePaymentKey, "Zahlungs-Schlüssel (Stripe, live)", SevCritical, regexp.MustCompile(`\b(?:sk|rk)_live_[A-Za-z0-9]{20,}\b`)},
}

var (
	passwordName = regexp.MustCompile(`(?i)(PASSWORD|PASSWD|PASSPHRASE|(^|_)PWD($|_)|(^|_)PASS($|_))`)
	secretName   = regexp.MustCompile(`(?i)(SECRET|PRIVATE_?KEY|API_?KEY|ACCESS_?KEY|CLIENT_?SECRET|ENCRYPTION_?KEY|SIGNING_?KEY|MASTER_?KEY|CREDENTIAL)`)
	tokenName    = regexp.MustCompile(`(?i)(TOKEN|AUTH_?KEY|(^|_)KEY$)`)
	// Variables that only name a secret elsewhere.
	referenceName = regexp.MustCompile(`(?i)(_FILE|_PATH|_DIR|_URL_FILE|_LENGTH|_LEN|_TTL|_EXPIRY|_EXPIRES|_ALGORITHM|_ALG|_TYPE|_NAME|_USER|_USERNAME|_HEADER|_ENABLED|_REQUIRED|_POLICY|_MIN|_MAX)$`)
	urlCreds      = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^:/\s@]+:([^@/\s]+)@`)
)

// Mask shows a secret value as start, dots and end (or only dots for short
// values); the value itself is not kept.
func Mask(v string) (masked string, length int) {
	n := utf8.RuneCountInString(v)
	if n < 10 {
		return maskShort, n
	}
	r := []rune(v)
	return string(r[:3]) + maskDots + string(r[n-2:]), n
}

// literalValue reports whether an environment value is a literal (not a
// reference to a variable, not empty, not masked by compose).
func literalValue(v string) bool {
	v = strings.TrimSpace(v)
	if len(v) < secretMinValueSize || v == "***" || strings.HasPrefix(v, "$") || strings.HasPrefix(v, "/run/secrets/") {
		return false
	}
	if _, err := strconv.ParseFloat(v, 64); err == nil {
		return false
	}
	switch strings.ToLower(v) {
	case "true", "false", "yes", "no", "null", "none", "disabled", "enabled":
		return false
	}
	return true
}

// envSecretRule classifies an environment variable that holds a literal value.
func envSecretRule(name string) (rule, kind, sev string, ok bool) {
	if referenceName.MatchString(name) {
		return "", "", "", false
	}
	switch {
	case passwordName.MatchString(name):
		return RulePasswordInEnv, "Passwort", SevHigh, true
	case secretName.MatchString(name):
		return RuleSecretInEnv, "Geheimer Schlüssel", SevHigh, true
	case tokenName.MatchString(name):
		return RuleTokenInEnv, "Token", SevMedium, true
	}
	return "", "", "", false
}

// envValueRule classifies a variable by a well-known token format of its
// value first, then by its name.
func envValueRule(name, value string) (rule, kind, sev string, ok bool) {
	for _, p := range tokenPatterns {
		if p.rule != RulePrivateKey && p.re.MatchString(value) {
			return p.rule, p.kind, p.sev, true
		}
	}
	return envSecretRule(name)
}

// SecretFingerprint identifies a secret finding without its value.
func SecretFingerprint(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:12])
}

func secretTitle(kind, file string) string {
	switch kind {
	case "Passwort":
		return "Passwort im Klartext in " + file
	case "Geheimer Schlüssel":
		return "Geheimer Schlüssel im Klartext in " + file
	case "Token":
		return "Token im Klartext in " + file
	}
	if strings.Contains(kind, "Token") || strings.Contains(kind, "Schlüssel") {
		return kind + " im Klartext in " + file
	}
	return kind + " in " + file
}

//nolint:gosec // an explanation, not a credential
const secretWhy = "Jeder mit Leserecht auf den Stack sieht den Wert – auch in allen alten Revisionen und in Backups."

// envFinding builds the finding of a literal secret in an environment variable.
func envFinding(stack, file, service, name, value string, line int, rule, kind, sev string) Finding {
	masked, n := Mask(value)
	f := Finding{RuleID: rule, Severity: sev, Title: secretTitle(kind, file), Service: service, Location: file, Line: line,
		Fingerprint: SecretFingerprint(stack, file, service, name, rule),
		Detail: Detail{Variable: name, Masked: masked, Length: n, Kind: kind, Why: secretWhy,
			Fix: "In den Tresor verschieben: CON10ER legt ein Secret des Stacks an und ersetzt den Wert durch ${" + name + "}. " +
				"Danach den Wert beim Anbieter ändern – er stand im Klartext."}}
	if file == ".env" {
		f.Detail.Before = []string{name + "=" + masked}
		f.Detail.After = []string{"# " + name + " liegt als Secret des Stacks im Tresor"}
	} else {
		f.Detail.Before = []string{name + ": \"" + masked + "\""}
		f.Detail.After = []string{name + ": ${" + name + "}"}
	}
	return f
}

// patternFindings finds well-known token formats and URLs with passwords in text.
func patternFindings(stack, file, text string, seen map[int]bool) []Finding {
	var out []Finding
	for i, line := range strings.Split(text, "\n") {
		n := i + 1
		if seen[n] {
			continue
		}
		for _, p := range tokenPatterns {
			loc := p.re.FindStringIndex(line)
			if loc == nil {
				continue
			}
			m := line[loc[0]:loc[1]]
			masked, length := Mask(m)
			if p.rule == RulePrivateKey {
				masked = strings.Trim(m, "- ") + " " + maskShort
				length = 0
			}
			out = append(out, Finding{RuleID: p.rule, Severity: p.sev, Title: p.kind + " in " + file, Location: file, Line: n,
				Fingerprint: SecretFingerprint(stack, file, strconv.Itoa(n), p.rule),
				Detail: Detail{Kind: p.kind, Masked: masked, Length: length, Why: secretWhy,
					Fix: "Den Wert aus der Datei nehmen, als Secret des Stacks im Tresor ablegen und beim Anbieter erneuern."}})
			seen[n] = true
			break
		}
		if seen[n] {
			continue
		}
		if m := urlCreds.FindStringSubmatch(line); m != nil && literalValue(m[1]) {
			masked, length := Mask(m[1])
			out = append(out, Finding{RuleID: RulePasswordInURL, Severity: SevHigh, Title: "Passwort in einer Adresse in " + file,
				Location: file, Line: n, Fingerprint: SecretFingerprint(stack, file, strconv.Itoa(n), RulePasswordInURL),
				Detail: Detail{Kind: "Passwort", Masked: masked, Length: length, Why: secretWhy,
					Fix: "Das Passwort als eigenes Secret ablegen und die Adresse daraus zusammensetzen (z. B. ${DB_PASSWORD})."}})
			seen[n] = true
		}
	}
	return out
}

// ScanStackFiles scans the compose file and the .env file of a stack.
func ScanStackFiles(stack, composeText, envText string) []Finding {
	var out []Finding
	seenCompose := map[int]bool{}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(composeText), &doc); err == nil && len(doc.Content) > 0 {
		services := mapValue(doc.Content[0], "services")
		if services != nil && services.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(services.Content); i += 2 {
				svc := services.Content[i].Value
				env := mapValue(services.Content[i+1], "environment")
				for _, kv := range envPairs(env) {
					if !literalValue(kv.value) {
						continue
					}
					if rule, kind, sev, ok := envValueRule(kv.name, kv.value); ok {
						out = append(out, envFinding(stack, "compose.yaml", svc, kv.name, kv.value, kv.line, rule, kind, sev))
						seenCompose[kv.line] = true
					}
				}
			}
		}
	}
	out = append(out, patternFindings(stack, "compose.yaml", composeText, seenCompose)...)
	seenEnv := map[int]bool{}
	for i, line := range strings.Split(envText, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		t = strings.TrimPrefix(t, "export ")
		name, value, ok := strings.Cut(t, "=")
		if !ok {
			continue
		}
		name, value = strings.TrimSpace(name), unquote(strings.TrimSpace(value))
		if !literalValue(value) {
			continue
		}
		if rule, kind, sev, ok := envValueRule(name, value); ok {
			out = append(out, envFinding(stack, ".env", "", name, value, i+1, rule, kind, sev))
			seenEnv[i+1] = true
		}
	}
	out = append(out, patternFindings(stack, ".env", envText, seenEnv)...)
	SortFindings(out)
	return out
}

func unquote(v string) string {
	if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
		return v[1 : len(v)-1]
	}
	return v
}

// mapValue returns the value node of key in a mapping node.
func mapValue(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

type envPair struct {
	name, value string
	line        int
}

// envPairs reads an environment section (mapping or list of KEY=VALUE).
func envPairs(n *yaml.Node) []envPair {
	if n == nil {
		return nil
	}
	var out []envPair
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			out = append(out, envPair{name: n.Content[i].Value, value: n.Content[i+1].Value, line: n.Content[i].Line})
		}
	case yaml.SequenceNode:
		for _, c := range n.Content {
			name, value, ok := strings.Cut(c.Value, "=")
			if ok {
				out = append(out, envPair{name: strings.TrimSpace(name), value: value, line: c.Line})
			}
		}
	}
	return out
}

// SortFindings orders findings by severity, then location and line.
func SortFindings(fs []Finding) {
	slices.SortStableFunc(fs, func(a, b Finding) int {
		if d := Rank(b.Severity) - Rank(a.Severity); d != 0 {
			return d
		}
		if c := strings.Compare(a.Location, b.Location); c != 0 {
			return c
		}
		return a.Line - b.Line
	})
}

// TrivySecretArgs are the arguments of the Trivy secret scan of an image.
func TrivySecretArgs(image string) []string {
	return []string{"image", "--format", "json", "--quiet", "--scanners", "secret", "--image-src", "docker", "--cache-dir", "/cache", image}
}

// ParseTrivySecrets reads the JSON report of a Trivy secret scan.
func ParseTrivySecrets(image string, data []byte) (findings []Finding, version string, err error) {
	var rep struct {
		Trivy struct {
			Version string `json:"Version"`
		} `json:"Trivy"`
		Results []struct {
			Target  string `json:"Target"`
			Secrets []struct {
				RuleID    string `json:"RuleID"`
				Category  string `json:"Category"`
				Severity  string `json:"Severity"`
				Title     string `json:"Title"`
				StartLine int    `json:"StartLine"`
				Match     string `json:"Match"`
				Layer     struct {
					CreatedBy string `json:"CreatedBy"`
				} `json:"Layer"`
			} `json:"Secrets"`
		} `json:"Results"`
	}
	if err := json.Unmarshal(data, &rep); err != nil {
		return nil, "", fmt.Errorf("trivy secret report: %w", err)
	}
	for _, r := range rep.Results {
		for _, s := range r.Secrets {
			sev := strings.ToLower(s.Severity)
			if Rank(sev) == 0 {
				sev = SevMedium
			}
			masked, length := maskTrivyMatch(s.Match)
			kind := s.Title
			rule := s.RuleID
			if strings.Contains(strings.ToLower(s.RuleID), "private-key") {
				kind, sev = "Privater Schlüssel", SevCritical
				if !strings.Contains(masked, "PRIVATE KEY") {
					masked = "PRIVATE KEY " + maskShort
				}
			}
			path := "/" + strings.TrimPrefix(r.Target, "/")
			out := Finding{RuleID: rule, Severity: sev, Title: kind + " im Image", Service: image, Location: path, Line: s.StartLine,
				Fingerprint: SecretFingerprint(image, path, rule, strconv.Itoa(s.StartLine)),
				Detail: Detail{Kind: kind, Masked: masked, Length: length, Layer: truncate(s.Layer.CreatedBy, 200),
					Why: "Wer das Image hat, hat auch dieses Geheimnis – jede Kopie in einer Registry und auf jedem Host.",
					Fix: "Die Datei nicht ins Image kopieren (z. B. .dockerignore), sondern zur Laufzeit als Secret einbinden, " +
						"das Image neu bauen und den Schlüssel erneuern."}}
			if s.Category != "" && s.Category != kind {
				out.Detail.Kind = kind
			}
			findings = append(findings, out)
		}
	}
	SortFindings(findings)
	return findings, rep.Trivy.Version, nil
}

var stars = regexp.MustCompile(`\*{3,}`)

// maskTrivyMatch turns Trivy's masked match (secret replaced by '*') into
// our mask and counts the hidden characters.
func maskTrivyMatch(m string) (string, int) {
	m = strings.TrimSpace(m)
	n := 0
	for _, s := range stars.FindAllString(m, -1) {
		n += len(s)
	}
	m = stars.ReplaceAllString(m, maskShort)
	if b, rest, ok := strings.Cut(m, "PRIVATE KEY"); ok {
		_ = rest
		m = strings.Trim(b, "- ") + " PRIVATE KEY " + maskShort
		m = strings.TrimPrefix(m, " ")
	}
	return truncate(m, 120), n
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut] + "…"
}
