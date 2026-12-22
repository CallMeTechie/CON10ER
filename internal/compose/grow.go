package compose

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"
)

// Variables that refer to others twice double with every line: a .env of
// 1 kB can become gigabytes. The guard works out the size beforehand.

// maxExpanded is how many bytes the variables and the Compose file may have
// once all variables are filled in.
const maxExpanded = 8 << 20

const errExpanded = "die Variablen verweisen so oft aufeinander, dass der Stack zu groß wird. Bitte Werte direkt eintragen"

var (
	varRefRE    = regexp.MustCompile(`(?i)\$\{?([_a-z][_a-z0-9]*)`)
	envEscapeRE = regexp.MustCompile(`\\0\d{0,3}`)
	envExportRE = regexp.MustCompile(`^export\s+`)
)

// varSizes are upper bounds for the lengths of variables.
type varSizes map[string]int

func (s varSizes) of(text string) int {
	n := len(text)
	for _, m := range varRefRE.FindAllStringSubmatch(text, -1) {
		n = addSize(n, s[m[1]])
	}
	return n
}

func addSize(a, b int) int {
	if a > math.MaxInt-b {
		return math.MaxInt
	}
	return a + b
}

// envSizes goes through a .env file the way compose-go does. A file that it
// refuses may give any result.
func envSizes(env string, secrets map[string]string) (varSizes, int) {
	s, total := varSizes{}, 0
	for k, v := range secrets {
		s[k] = len(v)
	}
	space := func(r rune) bool { return r != '\n' && unicode.IsSpace(r) }
	for rest := env; ; {
		rest = strings.TrimLeftFunc(rest, unicode.IsSpace)
		if rest == "" {
			return s, total
		}
		line, after, _ := strings.Cut(rest, "\n")
		i := strings.IndexAny(line, "=:")
		if line[0] == '#' || i < 0 {
			rest = after
			continue
		}
		name := strings.TrimSpace(envExportRE.ReplaceAllString(line[:i], ""))
		value := strings.TrimLeftFunc(rest[i+1:], space)
		size := 0
		if value != "" && (value[0] == '"' || value[0] == '\'') {
			text, left := cutQuoted(value)
			rest = left
			size = len(text)
			if value[0] == '"' {
				size = s.of(envEscapeRE.ReplaceAllStringFunc(text, func(e string) string {
					n, _ := strconv.ParseInt("0"+e[2:], 8, 32)
					return string(rune(n)) //nolint:gosec // three digits, may be a $
				}))
			}
		} else {
			value, rest, _ = strings.Cut(value, "\n")
			size = s.of(value)
		}
		s[name] = max(s[name], size) // also a secret with this name
		total = addSize(total, size)
	}
}

// cutQuoted returns the text between the quotes that s begins with.
func cutQuoted(s string) (text, rest string) {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case s[0]:
			return s[1:i], s[i+1:]
		}
	}
	return s[1:], ""
}

// expandedSize is an upper bound for the variables and the Compose file with
// everything filled in.
func expandedSize(root *yaml.Node, env string, secrets map[string]string) int {
	vars, total := envSizes(env, secrets)
	var weigh func(n *yaml.Node) int
	weigh = func(n *yaml.Node) int {
		// A name alone may stand for the value: "environment: [NAME]".
		size := addSize(vars.of(n.Value), vars[n.Value])
		for _, c := range n.Content {
			size = addSize(size, weigh(c))
		}
		return size
	}
	services := get(root, "services")
	own, base := map[string]int{}, map[string]string{}
	each(services, func(k, v *yaml.Node) {
		own[k.Value] = weigh(v)
		e := get(v, "extends")
		if e != nil && e.Kind == yaml.MappingNode {
			e = get(e, "service")
		}
		if e != nil {
			base[k.Value] = e.Value
		}
	})
	each(root, func(_, v *yaml.Node) {
		if v != services {
			total = addSize(total, weigh(v))
		}
	})
	for name := range own {
		// What a service extends becomes part of it. Compose refuses circles.
		for n, steps := name, 0; n != "" && steps <= len(own) && total <= maxExpanded; n, steps = base[n], steps+1 {
			total = addSize(total, own[n])
		}
	}
	return total
}
