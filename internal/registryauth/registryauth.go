// Package registryauth picks registry credentials for images and renders
// them for Docker: as a client config (DOCKER_CONFIG/config.json for
// docker compose), as X-Registry-Auth header value for an image pull and as
// environment variables of the scanner containers.
//
// A credential belongs to a registry host that may carry a path prefix
// ("ghcr.io/acme"). For an image the longest matching prefix wins. A
// credential can be limited to hosts with certain labels.
package registryauth

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"

	"github.com/callmetechie/con10er/internal/imageupdate"
	"github.com/callmetechie/con10er/internal/labels"
)

// Purposes of a credential.
const (
	ForPulls = "pulls"
	ForScans = "scans"
)

// Credential is a decrypted credential with its scope.
type Credential struct {
	ID       string
	Host     string // registry host with optional path prefix
	Username string
	Password string
	UsePulls bool
	UseScans bool
	Label    []string // selector terms; empty = every host
}

var hostRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?(/[a-z0-9._-]+)*$`)

// NormalizeHost cleans a registry host as entered: no scheme, no trailing
// slash, lower case. It rejects anything that is not host[:port][/path].
func NormalizeHost(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://")
	s = strings.TrimRight(s, "/")
	if s == "index.docker.io" || s == "registry-1.docker.io" {
		s = "docker.io"
	}
	if len(s) > 253 || !hostRE.MatchString(s) {
		return "", errors.New("Registry-Host: nur Host, optional mit Port und Pfad (z. B. ghcr.io/acme), ohne https://")
	}
	return s, nil
}

// Registry returns the registry part of a credential host (without path).
func Registry(host string) string {
	r, _, _ := strings.Cut(host, "/")
	return r
}

// imageName returns registry/repository of an image reference.
func imageName(ref string) (string, bool) {
	r, err := imageupdate.ParseReference(ref)
	if err != nil {
		return "", false
	}
	return strings.ToLower(r.Name()), true
}

// Match returns the credential for an image on a host with hostLabels, for
// a purpose (ForPulls or ForScans).
func Match(creds []Credential, ref string, hostLabels []string, purpose string) (Credential, bool) {
	name, ok := imageName(ref)
	if !ok {
		return Credential{}, false
	}
	var (
		best Credential
		n    = -1
	)
	for _, c := range creds {
		if (purpose == ForPulls && !c.UsePulls) || (purpose == ForScans && !c.UseScans) {
			continue
		}
		if name != c.Host && !strings.HasPrefix(name, c.Host+"/") {
			continue
		}
		if sel, err := labels.ParseSelector(c.Label); err != nil || !sel.Matches(hostLabels) {
			continue
		}
		if len(c.Host) > n {
			best, n = c, len(c.Host)
		}
	}
	return best, n >= 0
}

// ForImages returns one credential per registry for a set of images (the
// first image of a registry decides when prefixes differ).
func ForImages(creds []Credential, refs []string, hostLabels []string, purpose string) map[string]Credential {
	out := map[string]Credential{}
	for _, ref := range refs {
		c, ok := Match(creds, ref, hostLabels, purpose)
		if !ok {
			continue
		}
		reg := Registry(c.Host)
		if _, dup := out[reg]; !dup {
			out[reg] = c
		}
	}
	return out
}

// configKey is the key of a registry in config.json; Docker Hub uses the
// legacy index URL.
func configKey(registry string) string {
	if registry == "docker.io" {
		return "https://index.docker.io/v1/"
	}
	return registry
}

// DockerConfig renders a config.json with an "auths" entry per registry.
func DockerConfig(byRegistry map[string]Credential) []byte {
	type entry struct {
		Auth string `json:"auth"`
	}
	auths := map[string]entry{}
	keys := make([]string, 0, len(byRegistry))
	for k := range byRegistry {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, reg := range keys {
		c := byRegistry[reg]
		auths[configKey(reg)] = entry{Auth: base64.StdEncoding.EncodeToString([]byte(c.Username + ":" + c.Password))}
	}
	b, _ := json.Marshal(map[string]any{"auths": auths})
	return b
}

// PullAuth returns the X-Registry-Auth value for an image pull.
func PullAuth(c Credential) string {
	b, _ := json.Marshal(map[string]string{"username": c.Username, "password": c.Password, "serveraddress": configKey(Registry(c.Host))})
	return base64.URLEncoding.EncodeToString(b)
}

// ScannerEnv returns environment variables that let grype or trivy pull
// from the registry of c.
func ScannerEnv(scanner string, c Credential) []string {
	switch scanner {
	case "grype":
		return []string{
			"GRYPE_REGISTRY_AUTH_AUTHORITY=" + Registry(c.Host),
			"GRYPE_REGISTRY_AUTH_USERNAME=" + c.Username,
			"GRYPE_REGISTRY_AUTH_PASSWORD=" + c.Password,
		}
	case "trivy":
		return []string{"TRIVY_USERNAME=" + c.Username, "TRIVY_PASSWORD=" + c.Password}
	}
	return nil
}
