// Package appcatalog reads, checks and renders app templates (M33).
//
// A catalog is a directory with catalog.yaml and one directory per app
// under apps/ (template.yaml and compose.yaml). MANIFEST lists the SHA-256
// of every file, MANIFEST.sig carries an ed25519 signature of MANIFEST.
// The official catalog lives in the repository (catalog/) and is embedded
// into the server; tenants can add catalogs from Git. docs/app-vorlagen.md
// describes the format.
//
// Rendering never writes a value into compose.yaml: parameters are Compose
// variables (${NAME}) whose values go into the .env file of the stack
// (single-quoted, so Compose takes them literally) or into its encrypted
// secrets. The only text operations on compose.yaml are the conditional
// blocks "# @if NAME" … "# @endif", which keep or drop whole lines of the
// template. A value therefore cannot change the structure of the file.
package appcatalog

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Parameter types.
const (
	TypeString   = "string"
	TypePassword = "password"
	TypeNumber   = "number"
	TypeBool     = "bool"
	TypeSelect   = "select"
	TypeVolume   = "volume"
	TypeHostPort = "hostport"
)

// Parameter groups in the install form.
const (
	GroupValues    = "values"
	GroupResources = "resources"
)

// Computed parameters: CON10ER fills them in, the form does not show them.
const (
	FromDomain = "domain" // the domain chosen at installation ("" without)
	FromURL    = "url"    // https://<domain> ("" without)
	FromStack  = "stack"  // the stack name
)

// Login recommendations of a domain hint.
const (
	LoginRecommended = "recommended"
	LoginOptional    = "optional"
	LoginNone        = "none"
)

// Categories in the order of the filter.
var Categories = []string{"productivity", "communication", "development", "databases", "media", "smarthome", "web", "security", "operations"}

// Colors are the icon colours a template may use (the web interface maps
// them to its palette).
var Colors = []string{"blue", "green", "royal", "forest", "indigo", "cyan", "steel", "red", "slate", "sky", "purple", "ocean", "orange", "gray"}

// Text is a text in German and English. In YAML it is either a plain
// string (used for both) or a map with de and en.
type Text struct {
	DE string `json:"de"`
	EN string `json:"en"`
}

// UnmarshalYAML accepts a string or {de, en}.
func (t *Text) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		t.DE, t.EN = n.Value, n.Value
		return nil
	}
	var m struct {
		DE string `yaml:"de"`
		EN string `yaml:"en"`
	}
	// Only de and en: a stray key is usually a comma in an unquoted flow
	// mapping ({de: a, b}), which would cut the text.
	if n.Kind == yaml.MappingNode {
		for i := 0; i < len(n.Content); i += 2 {
			if k := n.Content[i].Value; k != "de" && k != "en" {
				return fmt.Errorf("line %d: text with unknown key %q (quote texts with commas)", n.Content[i].Line, k)
			}
		}
	}
	if err := n.Decode(&m); err != nil {
		return err
	}
	t.DE, t.EN = m.DE, m.EN
	if t.EN == "" {
		t.EN = t.DE
	}
	if t.DE == "" {
		t.DE = t.EN
	}
	return nil
}

// In returns the text in a language ("en" or German).
func (t Text) In(lang string) string {
	if lang == "en" && t.EN != "" {
		return t.EN
	}
	return t.DE
}

// Icon is the tile icon: up to three letters on a coloured square, or the
// logo of the app. Text and colour stay the fallback when there is no
// logo or it does not pass CheckSVG.
type Icon struct {
	Text  string `yaml:"text" json:"text"`
	Color string `yaml:"color" json:"color"`
	// SVG names a logo file in the directory of the app (e.g. logo.svg).
	// It is part of the catalog and covered by MANIFEST.
	SVG string `yaml:"svg" json:"svg,omitempty"`
}

// Option is a choice of a select parameter.
type Option struct {
	Value string `yaml:"value" json:"value"`
	Label Text   `yaml:"label" json:"label"`
}

// Generate says how a password parameter is generated.
type Generate struct {
	Length int `yaml:"length" json:"length"`
	// Charset is alnum (default), hex or base64url.
	Charset string `yaml:"charset" json:"charset"`
}

// Parameter is one input of the template. Its name is the Compose
// variable compose.yaml uses (${NAME}).
type Parameter struct {
	Name        string   `yaml:"name"`
	Type        string   `yaml:"type"`
	Label       Text     `yaml:"label"`
	Description Text     `yaml:"description"`
	Group       string   `yaml:"group"`
	Default     string   `yaml:"default"`
	Required    bool     `yaml:"required"`
	Pattern     string   `yaml:"pattern"`
	Min         *int     `yaml:"min"`
	Max         *int     `yaml:"max"`
	Options     []Option `yaml:"options"`
	Generate    Generate `yaml:"generate"`
	// Optional passwords come from elsewhere (e.g. a code of another
	// product): the form asks for them, empty ones are not generated.
	Optional bool `yaml:"optional"`
	// ShowOnce: the generated value is shown once after the installation
	// (e.g. the first admin password).
	ShowOnce bool `yaml:"showOnce"`
	// From marks a computed parameter (domain, url, stack).
	From string `yaml:"from"`
	// Service is the service a host port or volume belongs to (display).
	Service string `yaml:"service"`
	// Port is the container port of a host port parameter (display).
	Port int `yaml:"port"`
	// Protocol of a host port parameter: tcp (default), udp or tcp+udp.
	// Together with type hostport it marks the ports a host must have free
	// (port check at installation).
	Protocol string `yaml:"protocol"`

	pattern *regexp.Regexp
	// cloudVolume is the named volume a host folder becomes in the CON10ER
	// Cloud; cloudOff marks a switch that does not exist there, cloudUnused a
	// text that only belongs to such a switch.
	cloudVolume string
	cloudOff    bool
	cloudUnused bool
}

// Secret reports whether the value goes into the encrypted secrets.
func (p Parameter) Secret() bool { return p.Type == TypePassword }

// Visible reports whether the install form shows the parameter.
func (p Parameter) Visible() bool { return p.From == "" }

// DomainRoute is a hint for the domain proposal: which service answers on
// which port and path, and whether a login in front is recommended.
type DomainRoute struct {
	Service string `yaml:"service" json:"service"`
	Port    int    `yaml:"port" json:"port"`
	Path    string `yaml:"path" json:"path"`
	Login   string `yaml:"login" json:"login"`
	Note    Text   `yaml:"note" json:"note"`
}

// Protocols of host port parameters.
const (
	ProtoTCP    = "tcp"
	ProtoUDP    = "udp"
	ProtoTCPUDP = "tcp+udp"
)

// Note levels.
const (
	NoteInfo    = "info"
	NoteWarning = "warning"
)

// Note is a hint the install form shows above the parameters, e.g. that
// an app needs port 53 or a USB device; Handbook links the article that
// explains it (chapter/article#anchor of the integrated handbook).
type Note struct {
	Level    string `yaml:"level" json:"level"`
	Text     Text   `yaml:"text" json:"text"`
	Handbook string `yaml:"handbook" json:"handbook,omitempty"`
}

// Domain holds the domain hints.
type Domain struct {
	Routes []DomainRoute `yaml:"routes"`
	// Internal are services that must never be published.
	Internal []string `yaml:"internal"`
	// TCP are services that are reached over a plain TCP port (e.g. MQTT).
	TCP []string `yaml:"tcp"`
}

// Hook is a command run in a container of the app around a backup (e.g.
// a database dump).
type Hook struct {
	Service string   `yaml:"service" json:"service"`
	When    string   `yaml:"when" json:"when"`
	Command []string `yaml:"command" json:"command"`
	Timeout int      `yaml:"timeout" json:"timeout"`
	Note    Text     `yaml:"note" json:"note"`
}

// Retention of the proposed backup policy.
type Retention struct {
	Daily   int `yaml:"daily" json:"daily"`
	Weekly  int `yaml:"weekly" json:"weekly"`
	Monthly int `yaml:"monthly" json:"monthly"`
}

// Backup holds the backup hints.
type Backup struct {
	// Volumes are the volume parameters (or named volumes) worth backing up.
	Volumes   []string  `yaml:"volumes"`
	Hooks     []Hook    `yaml:"hooks"`
	Retention Retention `yaml:"retention"`
	// Schedule is a cron expression (default daily 02:00).
	Schedule string `yaml:"schedule"`
	Note     Text   `yaml:"note"`
}

// Resources are recommendations for the host.
type Resources struct {
	// MemoryMB is the memory the app needs as a whole.
	MemoryMB int `yaml:"memoryMB" json:"memoryMB"`
	CPUs     int `yaml:"cpus" json:"cpus"`
	// DiskGB is the space it needs at the start.
	DiskGB int  `yaml:"diskGB" json:"diskGB"`
	Note   Text `yaml:"note" json:"note"`
}

// Template is one app of a catalog.
type Template struct {
	ID          string `yaml:"id"`
	Name        string `yaml:"name"`
	Description Text   `yaml:"description"`
	Details     Text   `yaml:"details"`
	Category    string `yaml:"category"`
	Icon        Icon   `yaml:"icon"`
	Homepage    string `yaml:"homepage"`
	License     string `yaml:"license"`
	// Keywords are extra search terms (e.g. "chat", "s3").
	Keywords   []string    `yaml:"keywords"`
	Version    int         `yaml:"version"`
	AppVersion string      `yaml:"appVersion"`
	MinCon10er string      `yaml:"minCon10er"`
	StackName  string      `yaml:"stackName"`
	Parameters []Parameter `yaml:"parameters"`
	// Notes are shown above the install form (special requirements).
	Notes     []Note    `yaml:"notes"`
	Domain    Domain    `yaml:"domain"`
	Backup    Backup    `yaml:"backup"`
	Resources Resources `yaml:"resources"`

	// Compose is compose.yaml of the template.
	Compose string `yaml:"-"`
	// Logo is the checked logo (Icon.SVG), nil without one. Load fills it.
	Logo []byte `yaml:"-"`

	cloudReason Text
}

// Param returns a parameter by name.
func (t *Template) Param(name string) (Parameter, bool) {
	i := slices.IndexFunc(t.Parameters, func(p Parameter) bool { return p.Name == name })
	if i < 0 {
		return Parameter{}, false
	}
	return t.Parameters[i], true
}

var (
	idRe        = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	varNameRe   = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
	versionRe   = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	serviceRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,62}$`)
	iconRe      = regexp.MustCompile(`^[A-Z0-9]{1,3}$`)
	handbookRe  = regexp.MustCompile(`^[a-z0-9-]+/[a-z0-9-]+(#[a-z0-9-]+)?$`)
	logoNameRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}\.svg$`)
	keywordRe   = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} .+-]{0,39}$`)
	stackNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	// varRefRe finds ${NAME}, ${NAME:-x}, ${NAME-x}, ${NAME:?x} and $NAME
	// (not $$, which is a literal dollar).
	varRefRe = regexp.MustCompile(`\$\$|\$\{([A-Za-z_][A-Za-z0-9_]*)[^}]*\}|\$([A-Za-z_][A-Za-z0-9_]*)`)
)

// Limits of a template.
const (
	maxParams    = 60
	maxCompose   = 64 << 10
	maxTemplate  = 64 << 10
	maxOptions   = 50
	maxValueLen  = 512
	maxSecretLen = 256
	maxKeywords  = 20
)

// ParseTemplate reads template.yaml and compose.yaml of one app and checks
// them.
func ParseTemplate(templateYAML, composeYAML []byte) (*Template, error) {
	if len(templateYAML) > maxTemplate {
		return nil, errors.New("template.yaml is too large")
	}
	if len(composeYAML) > maxCompose {
		return nil, errors.New("compose.yaml is too large")
	}
	var t Template
	dec := yaml.NewDecoder(strings.NewReader(string(templateYAML)))
	dec.KnownFields(true)
	if err := dec.Decode(&t); err != nil {
		return nil, fmt.Errorf("template.yaml: %w", err)
	}
	t.Compose = string(composeYAML)
	if err := t.check(); err != nil {
		return nil, fmt.Errorf("%s: %w", t.ID, err)
	}
	t.checkCloud()
	return &t, nil
}

func (t *Template) check() error {
	if !idRe.MatchString(t.ID) {
		return fmt.Errorf("invalid id %q", t.ID)
	}
	if strings.TrimSpace(t.Name) == "" || len(t.Name) > 60 {
		return errors.New("name missing or too long")
	}
	if t.Description.DE == "" {
		return errors.New("description missing")
	}
	if !slices.Contains(Categories, t.Category) {
		return fmt.Errorf("unknown category %q", t.Category)
	}
	if !iconRe.MatchString(t.Icon.Text) || !slices.Contains(Colors, t.Icon.Color) {
		return fmt.Errorf("icon: 1-3 capital letters and one of the colours %v", Colors)
	}
	if t.Icon.SVG != "" && !logoNameRe.MatchString(t.Icon.SVG) {
		return errors.New("icon.svg: name of an .svg file in the directory of the app (e.g. logo.svg)")
	}
	if len(t.Keywords) > maxKeywords {
		return fmt.Errorf("at most %d keywords", maxKeywords)
	}
	for _, k := range t.Keywords {
		if !keywordRe.MatchString(k) {
			return fmt.Errorf("invalid keyword %q", k)
		}
	}
	if t.Homepage != "" && !strings.HasPrefix(t.Homepage, "https://") {
		return errors.New("homepage must be an https URL")
	}
	if t.Version < 1 {
		return errors.New("version must be 1 or higher")
	}
	if t.AppVersion == "" {
		return errors.New("appVersion missing")
	}
	if t.MinCon10er != "" && !versionRe.MatchString(t.MinCon10er) {
		return errors.New("minCon10er must look like 0.4.0")
	}
	if t.StackName == "" {
		t.StackName = t.ID
	}
	if !stackNameRe.MatchString(t.StackName) {
		return fmt.Errorf("invalid stackName %q", t.StackName)
	}
	if len(t.Notes) > 10 {
		return errors.New("at most 10 notes")
	}
	for _, n := range t.Notes {
		if n.Level != NoteInfo && n.Level != NoteWarning {
			return fmt.Errorf("note: level must be info or warning, got %q", n.Level)
		}
		if n.Text.DE == "" || len(n.Text.DE) > 600 || len(n.Text.EN) > 600 {
			return errors.New("note: text missing or longer than 600 characters")
		}
		if n.Handbook != "" && !handbookRe.MatchString(n.Handbook) {
			return fmt.Errorf("note: handbook must look like chapter/article#anchor, got %q", n.Handbook)
		}
	}
	if len(t.Parameters) > maxParams {
		return errors.New("too many parameters")
	}
	seen := map[string]bool{}
	for i := range t.Parameters {
		p := &t.Parameters[i]
		if !varNameRe.MatchString(p.Name) {
			return fmt.Errorf("parameter %q: name must be an upper-case variable name", p.Name)
		}
		if seen[p.Name] {
			return fmt.Errorf("parameter %s defined twice", p.Name)
		}
		seen[p.Name] = true
		if err := p.check(); err != nil {
			return fmt.Errorf("parameter %s: %w", p.Name, err)
		}
	}
	if err := t.checkCompose(); err != nil {
		return err
	}
	services, err := composeServices(t.Compose)
	if err != nil {
		return err
	}
	for _, r := range t.Domain.Routes {
		if !slices.Contains(services, r.Service) {
			return fmt.Errorf("domain: unknown service %q", r.Service)
		}
		if r.Port < 1 || r.Port > 65535 {
			return fmt.Errorf("domain: invalid port for %s", r.Service)
		}
		if r.Path != "" && !strings.HasPrefix(r.Path, "/") {
			return fmt.Errorf("domain: path of %s must start with /", r.Service)
		}
		switch r.Login {
		case "", LoginRecommended, LoginOptional, LoginNone:
		default:
			return fmt.Errorf("domain: unknown login %q", r.Login)
		}
	}
	for _, s := range append(slices.Clone(t.Domain.Internal), t.Domain.TCP...) {
		if !slices.Contains(services, s) {
			return fmt.Errorf("domain: unknown service %q", s)
		}
	}
	for _, h := range t.Backup.Hooks {
		if !slices.Contains(services, h.Service) {
			return fmt.Errorf("backup hook: unknown service %q", h.Service)
		}
		if h.When != "before" && h.When != "after" {
			return fmt.Errorf("backup hook: when must be before or after")
		}
		if len(h.Command) == 0 || len(h.Command) > 64 {
			return fmt.Errorf("backup hook of %s: command missing", h.Service)
		}
		if h.Timeout < 0 || h.Timeout > 3600 {
			return errors.New("backup hook: timeout 0 to 3600 seconds")
		}
	}
	for _, v := range t.Backup.Volumes {
		if p, ok := t.Param(v); ok && p.Type != TypeVolume {
			return fmt.Errorf("backup: %s is not a volume parameter", v)
		}
	}
	return nil
}

func (p *Parameter) check() error {
	if p.Group == "" {
		p.Group = GroupValues
	}
	if p.Group != GroupValues && p.Group != GroupResources {
		return fmt.Errorf("unknown group %q", p.Group)
	}
	if p.Label.DE == "" {
		p.Label = Text{DE: p.Name, EN: p.Name}
	}
	switch p.From {
	case "", FromDomain, FromURL, FromStack:
	default:
		return fmt.Errorf("unknown from %q", p.From)
	}
	if p.From != "" && p.Type != TypeString {
		return errors.New("computed parameters are strings")
	}
	if p.Pattern != "" {
		re, err := regexp.Compile("^(?:" + p.Pattern + ")$")
		if err != nil {
			return fmt.Errorf("pattern: %w", err)
		}
		p.pattern = re
	}
	if p.Optional && (p.Type != TypePassword || p.ShowOnce || p.Generate != (Generate{})) {
		return errors.New("optional is only for passwords that are entered, not generated")
	}
	switch p.Type {
	case TypeString:
	case TypePassword:
		if p.Generate.Length == 0 {
			p.Generate.Length = 32
		}
		if p.Generate.Length < 12 || p.Generate.Length > maxSecretLen {
			return errors.New("generate.length 12 to 256")
		}
		switch p.Generate.Charset {
		case "":
			p.Generate.Charset = "alnum"
		case "alnum", "hex", "base64url":
		default:
			return fmt.Errorf("unknown charset %q", p.Generate.Charset)
		}
		if p.Default != "" {
			return errors.New("passwords have no default")
		}
	case TypeNumber:
		if p.Default != "" {
			if _, err := strconv.Atoi(p.Default); err != nil {
				return errors.New("default is not a number")
			}
		}
	case TypeBool:
		if p.Default == "" {
			p.Default = "false"
		}
		if p.Default != "true" && p.Default != "false" {
			return errors.New("default must be true or false")
		}
	case TypeSelect:
		if len(p.Options) == 0 || len(p.Options) > maxOptions {
			return errors.New("select needs 1 to 50 options")
		}
		if p.Default == "" {
			p.Default = p.Options[0].Value
		}
		if !slices.ContainsFunc(p.Options, func(o Option) bool { return o.Value == p.Default }) {
			return errors.New("default is not an option")
		}
		for _, o := range p.Options {
			if err := checkValue(o.Value); err != nil {
				return fmt.Errorf("option %q: %w", o.Value, err)
			}
		}
	case TypeVolume:
		if p.Default == "" {
			return errors.New("volumes need a default (volume name or absolute path)")
		}
	case TypeHostPort:
		if p.Port < 1 || p.Port > 65535 {
			return errors.New("host ports need the container port (port)")
		}
		switch p.Protocol {
		case "":
			p.Protocol = ProtoTCP
		case ProtoTCP, ProtoUDP, ProtoTCPUDP:
		default:
			return fmt.Errorf("protocol must be tcp, udp or tcp+udp, got %q", p.Protocol)
		}
	default:
		return fmt.Errorf("unknown type %q", p.Type)
	}
	if p.Protocol != "" && p.Type != TypeHostPort {
		return errors.New("protocol is only for host ports")
	}
	if p.Default != "" && p.Type != TypeSelect && p.Type != TypeBool {
		if _, err := p.Validate(p.Default); err != nil {
			return fmt.Errorf("default: %w", err)
		}
	}
	return nil
}

// checkCompose checks the conditional blocks and that every variable of
// compose.yaml is a parameter.
func (t *Template) checkCompose() error {
	depth := 0
	for i, l := range strings.Split(t.Compose, "\n") {
		if name, neg, ok := ifLine(l); ok {
			_ = neg
			if _, known := t.Param(name); !known {
				return fmt.Errorf("compose.yaml line %d: @if of unknown parameter %s", i+1, name)
			}
			depth++
			continue
		}
		if endLine(l) {
			if depth == 0 {
				return fmt.Errorf("compose.yaml line %d: @endif without @if", i+1)
			}
			depth--
		}
	}
	if depth != 0 {
		return errors.New("compose.yaml: @if without @endif")
	}
	for _, m := range varRefRe.FindAllStringSubmatch(t.Compose, -1) {
		name := m[1]
		if name == "" {
			name = m[2]
		}
		if name == "" {
			continue // $$
		}
		if _, ok := t.Param(name); !ok {
			return fmt.Errorf("compose.yaml uses ${%s}, which is no parameter", name)
		}
	}
	return nil
}

// composeServices returns the service names of compose.yaml (all blocks
// kept, so every service is seen).
func composeServices(src string) ([]string, error) {
	var doc struct {
		Services map[string]yaml.Node `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(stripMarkers(src)), &doc); err != nil {
		return nil, fmt.Errorf("compose.yaml: %w", err)
	}
	if len(doc.Services) == 0 {
		return nil, errors.New("compose.yaml has no services")
	}
	out := make([]string, 0, len(doc.Services))
	for name := range doc.Services {
		if !serviceRe.MatchString(name) {
			return nil, fmt.Errorf("compose.yaml: invalid service name %q", name)
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return out, nil
}

// Services returns the service names of the template.
func (t *Template) Services() []string {
	s, _ := composeServices(t.Compose)
	return s
}

func ifLine(l string) (name string, neg, ok bool) {
	t := strings.TrimSpace(l)
	rest, found := strings.CutPrefix(t, "# @if ")
	if !found {
		return "", false, false
	}
	rest = strings.TrimSpace(rest)
	if strings.HasPrefix(rest, "!") {
		neg, rest = true, strings.TrimSpace(rest[1:])
	}
	return rest, neg, true
}

func endLine(l string) bool { return strings.TrimSpace(l) == "# @endif" }

func stripMarkers(src string) string {
	var b strings.Builder
	for _, l := range strings.Split(src, "\n") {
		if _, _, ok := ifLine(l); ok || endLine(l) {
			continue
		}
		b.WriteString(l)
		b.WriteByte('\n')
	}
	return b.String()
}

// CompareVersions compares dotted versions numerically (1.10 > 1.9);
// non-numeric parts compare as text.
func CompareVersions(a, b string) int {
	pa, pb := strings.Split(strings.TrimPrefix(a, "v"), "."), strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y string
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		nx, ex := strconv.Atoi(x)
		ny, ey := strconv.Atoi(y)
		switch {
		case ex == nil && ey == nil:
			if nx != ny {
				if nx < ny {
					return -1
				}
				return 1
			}
		case x != y:
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}
