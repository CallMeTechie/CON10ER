package appcatalog

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Volume value forms: a named volume or an absolute host path.
var (
	volumeNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	hostPathRe   = regexp.MustCompile(`^/[A-Za-z0-9._/@+-]{0,255}$`)
)

// localtimeRe finds the line that mounts the time zone files of the host.
var localtimeRe = regexp.MustCompile(`(?m)^[ \t]*-[ \t]*["']?/etc/(?:localtime|timezone):[^\n]*\n`)

// Host paths a volume parameter may not use.
var deniedPaths = []string{"/", "/etc", "/proc", "/sys", "/dev", "/boot", "/root", "/var/run", "/run", "/var/lib/docker", "/usr", "/bin",
	"/sbin", "/lib"}

// IsHostPath reports whether a volume value is a bind mount.
func IsHostPath(v string) bool { return strings.HasPrefix(v, "/") }

// checkValue refuses what the .env file cannot carry literally: control
// characters (a line break would start a new variable) and single quotes
// (the value is written in single quotes).
func checkValue(v string) error {
	if len(v) > maxValueLen {
		return fmt.Errorf("höchstens %d Zeichen", maxValueLen)
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return errors.New("keine Steuerzeichen oder Zeilenumbrüche erlaubt")
		}
		if r == '\'' {
			return errors.New("einfache Anführungszeichen sind nicht erlaubt")
		}
	}
	return nil
}

// Validate checks a value of the parameter and returns it normalised.
func (p Parameter) Validate(v string) (string, error) {
	if p.Type != TypePassword {
		v = strings.TrimSpace(v)
	}
	if v == "" {
		switch {
		case p.Type == TypePassword, p.Type == TypeHostPort:
			return "", nil
		case (p.Type == TypeString || p.Type == TypeNumber) && !p.Required:
			return "", nil
		}
		return "", errors.New("ein Wert fehlt")
	}
	if err := checkValue(v); err != nil {
		return "", err
	}
	switch p.Type {
	case TypeNumber:
		n, err := strconv.Atoi(v)
		if err != nil {
			return "", errors.New("keine ganze Zahl")
		}
		if p.Min != nil && n < *p.Min {
			return "", fmt.Errorf("mindestens %d", *p.Min)
		}
		if p.Max != nil && n > *p.Max {
			return "", fmt.Errorf("höchstens %d", *p.Max)
		}
		return strconv.Itoa(n), nil
	case TypeBool:
		switch strings.ToLower(v) {
		case "true", "1", "yes", "ja", "on":
			return "true", nil
		case "false", "0", "no", "nein", "off":
			return "false", nil
		}
		return "", errors.New("true oder false")
	case TypeSelect:
		for _, o := range p.Options {
			if o.Value == v {
				return v, nil
			}
		}
		return "", errors.New("keine der Auswahlmöglichkeiten")
	case TypeHostPort:
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 65535 {
			return "", errors.New("erwartet: Port 1 bis 65535 oder leer (nicht veröffentlichen)")
		}
		return strconv.Itoa(n), nil
	case TypeVolume:
		if IsHostPath(v) {
			clean := path.Clean(v)
			if clean != v || !hostPathRe.MatchString(v) || strings.Contains(v, "..") {
				return "", errors.New("absoluter Pfad ohne .. und ohne Sonderzeichen")
			}
			for _, d := range deniedPaths {
				if v == d || (d != "/" && strings.HasPrefix(v, d+"/")) {
					return "", errors.New("dieser Host-Pfad ist nicht erlaubt: " + v)
				}
			}
			if strings.HasSuffix(v, ".sock") {
				return "", errors.New("einen Socket einzubinden ist nicht erlaubt")
			}
			return v, nil
		}
		// compose.yaml declares the named volume of the template; another
		// name would refer to an undeclared volume.
		if !volumeNameRe.MatchString(v) || (p.Default != "" && v != p.Default) {
			if IsHostPath(p.Default) {
				return "", errors.New("absoluter Pfad auf dem Host erwartet")
			}
			return "", fmt.Errorf("das Volume %s der Vorlage oder ein absoluter Pfad auf dem Host", p.Default)
		}
		return v, nil
	case TypePassword:
		if len(v) < 12 {
			return "", errors.New("mindestens 12 Zeichen")
		}
		if len(v) > maxSecretLen {
			return "", fmt.Errorf("höchstens %d Zeichen", maxSecretLen)
		}
	}
	if p.pattern != nil && !p.pattern.MatchString(v) {
		return "", errors.New("das Format passt nicht")
	}
	return v, nil
}

// Input is what the installation provides.
type Input struct {
	// Values by parameter name; missing ones take the default. Passwords
	// left empty are generated.
	Values map[string]string
	// Keep are secrets that already exist (an update keeps them).
	Keep map[string]bool
	// Domain is the domain chosen for the app ("" without).
	Domain string
	// Stack is the stack name.
	Stack string
	// NoHost renders for CON10ER Cloud, where a stack sees nothing of its
	// host: folders of the host become named volumes, and the host's
	// /etc/localtime is left out.
	NoHost bool
}

// Rendered is a template ready to become a stack.
type Rendered struct {
	Compose string
	// Env is the .env file with the values of all non-secret parameters.
	Env string
	// Values are the non-secret values (stored with the installation).
	Values map[string]string
	// Secrets are new secret values (generated or entered).
	Secrets map[string]string
	// ShowOnce names the secrets to show once after the installation.
	ShowOnce []string
}

// FieldError is a problem with one parameter.
type FieldError struct {
	Param   string
	Message string
}

func (e *FieldError) Error() string { return e.Param + ": " + e.Message }

// Render fills the parameters and builds compose.yaml and .env.
func (t *Template) Render(in Input) (Rendered, error) {
	out := Rendered{Values: map[string]string{}, Secrets: map[string]string{}}
	known := map[string]bool{}
	for _, p := range t.Parameters {
		known[p.Name] = true
	}
	for k := range in.Values {
		if !known[k] {
			return out, &FieldError{Param: k, Message: "unbekannter Parameter"}
		}
	}
	active := map[string]bool{}
	var declare []string
	for _, p := range t.Parameters {
		raw, given := in.Values[p.Name]
		// The value is stored with the installation, so an update finds the
		// volume again without the option.
		if v := p.namedVolume(); v != "" && (in.NoHost || strings.TrimSpace(raw) == v) {
			out.Values[p.Name], active[p.Name] = v, true
			declare = append(declare, v)
			continue
		}
		switch p.From {
		case FromDomain:
			raw, given = in.Domain, true
		case FromURL:
			raw, given = "", true
			if in.Domain != "" {
				raw = "https://" + in.Domain
			}
		case FromStack:
			raw, given = in.Stack, true
		}
		if p.Type == TypePassword {
			if in.Keep[p.Name] && (!given || raw == "") {
				active[p.Name] = true
				continue
			}
			v := raw
			if v == "" {
				g, err := generate(p.Generate)
				if err != nil {
					return out, err
				}
				v = g
			} else if _, err := p.Validate(v); err != nil {
				return out, &FieldError{Param: p.Name, Message: err.Error()}
			}
			out.Secrets[p.Name] = v
			active[p.Name] = true
			if p.ShowOnce {
				out.ShowOnce = append(out.ShowOnce, p.Name)
			}
			continue
		}
		if !given && p.From == "" {
			raw = p.Default
		}
		v, err := p.Validate(raw)
		if err != nil && p.From == "" {
			return out, &FieldError{Param: p.Name, Message: err.Error()}
		}
		if err != nil { // computed values come from CON10ER; refuse odd ones
			return out, &FieldError{Param: p.Name, Message: err.Error()}
		}
		out.Values[p.Name] = v
		active[p.Name] = v != "" && v != "false" && v != "0"
	}
	c, err := applyConditions(t.Compose, active)
	if err != nil {
		return out, err
	}
	if in.NoHost {
		c = localtimeRe.ReplaceAllString(c, "")
	}
	out.Compose = declareVolumes(c, declare)
	out.Env = renderEnv(t, out.Values)
	return out, nil
}

// namedVolume is the volume that replaces the host folder of the parameter
// ("" when the template does not ask for one): "/srv/media" becomes "media".
func (p Parameter) namedVolume() string {
	if p.Type != TypeVolume || !IsHostPath(p.Default) {
		return ""
	}
	if v := path.Base(p.Default); volumeNameRe.MatchString(v) {
		return v
	}
	return ""
}

// declareVolumes adds names to the top-level volumes of a compose.yaml.
func declareVolumes(src string, names []string) string {
	if len(names) == 0 {
		return src
	}
	add := ""
	for _, n := range names {
		add += "  " + n + ":\n"
	}
	lines := strings.SplitAfter(src, "\n")
	for i, l := range lines {
		if strings.TrimRight(l, " \r\n") == "volumes:" {
			return strings.Join(lines[:i], "") + "volumes:\n" + add + strings.Join(lines[i+1:], "")
		}
	}
	return strings.TrimRight(src, "\n") + "\n\nvolumes:\n" + add
}

// applyConditions keeps the lines of "# @if NAME" blocks whose parameter
// is set (true, non-empty) and drops the marker lines.
func applyConditions(src string, active map[string]bool) (string, error) {
	var b strings.Builder
	var stack []bool
	keep := func() bool {
		for _, k := range stack {
			if !k {
				return false
			}
		}
		return true
	}
	lines := strings.Split(src, "\n")
	for i, l := range lines {
		if name, neg, ok := ifLine(l); ok {
			stack = append(stack, active[name] != neg)
			continue
		}
		if endLine(l) {
			if len(stack) == 0 {
				return "", errors.New("@endif without @if")
			}
			stack = stack[:len(stack)-1]
			continue
		}
		if !keep() {
			continue
		}
		b.WriteString(l)
		if i < len(lines)-1 {
			b.WriteByte('\n')
		}
	}
	if len(stack) != 0 {
		return "", errors.New("@if without @endif")
	}
	return b.String(), nil
}

// renderEnv writes the values in single quotes: Compose takes them
// literally (no interpolation, no escapes). Validate refused quotes and
// line breaks.
func renderEnv(t *Template, values map[string]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# App-Vorlage %s, Version %d (%s). Geheimnisse stehen unter Secrets.\n", t.ID, t.Version, t.AppVersion)
	names := make([]string, 0, len(values))
	for k := range values {
		names = append(names, k)
	}
	order := map[string]int{}
	for i, p := range t.Parameters {
		order[p.Name] = i
	}
	sort.Slice(names, func(i, j int) bool { return order[names[i]] < order[names[j]] })
	for _, k := range names {
		fmt.Fprintf(&b, "%s='%s'\n", k, values[k])
	}
	return b.String()
}

const alnum = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// generate makes a random secret.
func generate(g Generate) (string, error) {
	n := g.Length
	switch g.Charset {
	case "hex":
		buf := make([]byte, (n+1)/2)
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		return hex.EncodeToString(buf)[:n], nil
	case "base64url":
		buf := make([]byte, n)
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		return base64.RawURLEncoding.EncodeToString(buf)[:n], nil
	}
	var b strings.Builder
	limit := big.NewInt(int64(len(alnum)))
	for range n {
		i, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", err
		}
		b.WriteByte(alnum[i.Int64()])
	}
	return b.String(), nil
}
