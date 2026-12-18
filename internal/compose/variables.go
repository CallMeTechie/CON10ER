package compose

import (
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Variable status values reported by Variables.
const (
	VarEnv     = "env"     // set in the .env file
	VarSecret  = "secret"  // set as a secret of the stack
	VarDefault = "default" // not set, but every use has a default (or is optional with :+)
	VarMissing = "missing" // not set and at least one use has no default
)

// Variable is one variable the Compose file refers to by ${NAME} or $NAME.
type Variable struct {
	Name string
	// Status is one of VarEnv, VarSecret, VarDefault, VarMissing.
	Status string
	// Required: a use with ${NAME:?…} or ${NAME?…} lets "compose config"
	// fail while the variable has no value.
	Required bool
	// HasDefault: at least one use has a default (${NAME:-…}, ${NAME-…}).
	HasDefault bool
	// Suggest is where a value belongs: "secret" or "env" (see SuggestSecret).
	Suggest string
	// Line of the first use in the Compose file (1-based).
	Line int
}

// MissingRequired reports whether the variable stops "compose config".
func (v Variable) MissingRequired() bool { return v.Required && v.Status == VarMissing }

// varUse is one occurrence of a variable.
type varUse struct {
	name string
	op   string // "", "-", ":-", "?", ":?", "+", ":+"
	line int
	// nested uses inside the default or alternative of another variable
	// only take effect depending on that one: they are optional.
	nested bool
}

// Builtins are variables Compose sets itself (not from .env or secrets).
var builtins = map[string]bool{"COMPOSE_PROJECT_NAME": true}

// Variables analyses the interpolation of a Compose file: which variables it
// uses, whether they have a value in env (the .env text) or as a secret
// (secretNames), a default, or none, and whether "compose config" requires
// them (${NAME:?}, ${NAME?}). Values are never returned. Comment lines and
// escaped dollars ($$) are skipped. The result is sorted by name.
func Variables(composeSrc, env string, secretNames []string) []Variable {
	envVals := parseEnvFile(env)
	secrets := make(map[string]bool, len(secretNames))
	for _, n := range secretNames {
		secrets[n] = true
	}
	byName := map[string]*Variable{}
	// warns: a use without default or :+ that would be empty when unset.
	// strict: a ${NAME:?} use treats an empty value like an unset one.
	warns, strict := map[string]bool{}, map[string]bool{}
	for i, line := range strings.Split(composeSrc, "\n") {
		for _, u := range scanVars(stripComment(line), i+1, false) {
			v := byName[u.name]
			if v == nil {
				v = &Variable{Name: u.name, Line: u.line}
				byName[u.name] = v
			}
			switch {
			case u.nested:
				// Only used when the outer variable is (un)set: optional.
			case u.op == "-" || u.op == ":-":
				v.HasDefault = true
			case u.op == "?" || u.op == ":?":
				v.Required = true
				strict[u.name] = strict[u.name] || u.op == ":?"
				warns[u.name] = true
			case u.op == "+" || u.op == ":+":
			default:
				warns[u.name] = true
			}
		}
	}
	names := make([]string, 0, len(byName))
	for n := range byName {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]Variable, 0, len(names))
	for _, n := range names {
		v := byName[n]
		val, inEnv := envVals[n]
		switch {
		case secrets[n]:
			v.Status = VarSecret
		case inEnv && (val != "" || !strict[n]):
			v.Status = VarEnv
		case builtins[n]:
			v.Status = VarEnv
		case !warns[n]:
			v.Status = VarDefault
		default:
			v.Status = VarMissing
		}
		v.Suggest = "env"
		if SuggestSecret(n, names) {
			v.Suggest = "secret"
		}
		out = append(out, *v)
	}
	return out
}

// stripComment drops a YAML comment ("# …" at the start or after a blank).
func stripComment(line string) string {
	for i := 0; i < len(line); i++ {
		if line[i] == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
			return line[:i]
		}
	}
	return line
}

func isNameStart(c byte) bool { return c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' }
func isNameChar(c byte) bool  { return isNameStart(c) || c >= '0' && c <= '9' }

// scanVars finds $NAME and ${NAME[op word]} in s, also nested in the word.
func scanVars(s string, line int, nested bool) []varUse {
	var out []varUse
	for i := 0; i < len(s); i++ {
		if s[i] != '$' || i+1 >= len(s) {
			continue
		}
		switch c := s[i+1]; {
		case c == '$':
			i++ // escaped dollar
		case isNameStart(c):
			j := i + 1
			for j < len(s) && isNameChar(s[j]) {
				j++
			}
			out = append(out, varUse{name: s[i+1 : j], line: line, nested: nested})
			i = j - 1
		case c == '{':
			j := i + 2
			if j >= len(s) || !isNameStart(s[j]) {
				continue
			}
			for j < len(s) && isNameChar(s[j]) {
				j++
			}
			name := s[i+2 : j]
			op := ""
			if j < len(s) && s[j] == ':' {
				op = ":"
				j++
			}
			if j < len(s) && (s[j] == '-' || s[j] == '?' || s[j] == '+') {
				op += string(s[j])
				j++
			} else if op == ":" {
				continue // not a valid expression
			}
			// Find the closing brace of this expression (nested ${…} allowed).
			depth, k := 1, j
			for ; k < len(s); k++ {
				if s[k] == '$' && k+1 < len(s) && s[k+1] == '{' {
					depth++
					k++
				} else if s[k] == '}' {
					depth--
					if depth == 0 {
						break
					}
				}
			}
			if k >= len(s) {
				continue // unterminated
			}
			out = append(out, varUse{name: name, op: op, line: line, nested: nested})
			if op == "-" || op == ":-" || op == "+" || op == ":+" {
				out = append(out, scanVars(s[j:k], line, true)...)
			}
			i = k
		}
	}
	return out
}

// parseEnvFile reads NAME=value lines of a .env text (quotes removed).
func parseEnvFile(src string) map[string]string {
	out := map[string]string{}
	for _, l := range strings.Split(src, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
		out[strings.TrimSpace(strings.TrimPrefix(k, "export "))] = v
	}
	return out
}

// Heuristic for SuggestSecret, on the parts of the name split at "_"
// (case-insensitive):
//
//  1. Not a secret when a part says the value is public (PUBLIC, PUB,
//     PUBKEY) or the last part names something that only points to or
//     describes a value: FILE, PATH, DIR, NAME, USER, USERNAME, HOST, PORT,
//     URL, PREFIX, SUFFIX, ALGORITHM, ALG, LENGTH, TTL, EXPIRY, EXPIRES,
//     ENABLED, ID (but see 3).
//  2. A secret when a part contains SECRET, PASSWORD, PASSWD, TOKEN or
//     CREDENTIAL, or is one of PASS, PWD, KEY, KEYS, APIKEY, ACCESSKEY,
//     SECRETKEY, PRIVATEKEY, PRIVATE, SALT, PEPPER, DSN.
//  3. Identifiers of a key pair (…CLIENT_ID, …ACCESS_KEY_ID, …APP_ID) are a
//     secret only together with their secret half: when another variable of
//     the file has the same prefix and is a secret by rule 2, e.g.
//     STRIPE_CLIENT_ID with STRIPE_CLIENT_SECRET or AWS_ACCESS_KEY_ID with
//     AWS_SECRET_ACCESS_KEY. A lone GITHUB_CLIENT_ID stays in .env.
//
// Everything else goes to .env. The user can switch every suggestion.

var (
	publicParts  = map[string]bool{"PUBLIC": true, "PUB": true, "PUBKEY": true}
	pointerParts = map[string]bool{"FILE": true, "PATH": true, "DIR": true, "NAME": true, "USER": true, "USERNAME": true,
		"HOST": true, "PORT": true, "URL": true, "PREFIX": true, "SUFFIX": true, "ALGORITHM": true, "ALG": true,
		"LENGTH": true, "TTL": true, "EXPIRY": true, "EXPIRES": true, "ENABLED": true, "ID": true}
	secretParts = map[string]bool{"PASS": true, "PWD": true, "KEY": true, "KEYS": true, "APIKEY": true,
		"ACCESSKEY": true, "SECRETKEY": true, "PRIVATEKEY": true, "PRIVATE": true, "SALT": true, "PEPPER": true, "DSN": true}
	secretWords = []string{"SECRET", "PASSWORD", "PASSWD", "TOKEN", "CREDENTIAL"}
	pairIDs     = []string{"CLIENT_ID", "ACCESS_KEY_ID", "APP_ID"}
)

// SuggestSecret reports whether the value of name is best kept as a secret.
// others are all variable names of the file (for the key pair rule).
func SuggestSecret(name string, others []string) bool {
	up := strings.ToUpper(name)
	for _, suf := range pairIDs {
		if up == suf || strings.HasSuffix(up, "_"+suf) {
			prefix := strings.TrimSuffix(up, suf)
			for _, o := range others {
				ou := strings.ToUpper(o)
				if ou != up && strings.HasPrefix(ou, prefix) && secretByName(ou) {
					return true
				}
			}
			return false
		}
	}
	return secretByName(up)
}

// secretByName applies rules 1 and 2 to an upper-case name.
func secretByName(up string) bool {
	parts := strings.FieldsFunc(up, func(r rune) bool { return r == '_' })
	if len(parts) == 0 {
		return false
	}
	if pointerParts[parts[len(parts)-1]] {
		return false
	}
	for _, p := range parts {
		if publicParts[p] {
			return false
		}
	}
	for _, p := range parts {
		if secretParts[p] {
			return true
		}
		for _, w := range secretWords {
			if strings.Contains(p, w) {
				return true
			}
		}
	}
	return false
}

// ServicesUsing returns the services of a Compose file whose definition
// refers to one of the variables (sorted; nil if the file does not parse).
func ServicesUsing(composeSrc string, names []string) []string {
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[n] = true
	}
	uses := func(s string) bool {
		for _, u := range scanVars(s, 0, false) {
			if want[u.name] {
				return true
			}
		}
		return false
	}
	var doc struct {
		Services map[string]yaml.Node `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(composeSrc), &doc); err != nil || len(doc.Services) == 0 {
		return nil
	}
	var out []string
	for name, node := range doc.Services {
		b, err := yaml.Marshal(&node)
		if err == nil && uses(string(b)) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}
