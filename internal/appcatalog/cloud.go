package appcatalog

import (
	"errors"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/callmetechie/con10er/internal/compose"
)

// Templates in the CON10ER Cloud. The host is shared there: no folders of the
// host, no host ports, no access to Docker or devices; an app is reached
// through its web address. The format has no field for this, so that older
// versions of CON10ER keep reading the catalog (they refuse unknown fields).
// It follows from the template:
//
//   - A volume parameter with a host folder as default becomes a named volume
//     when compose.yaml declares one that is called like its label.
//   - An app that needs more than that stays on hosts of one's own.

var (
	cloudNeedsPort = Text{DE: "Die App braucht einen eigenen Port auf dem Host. In der CON10ER Cloud sind Apps nur über ihre Webadresse erreichbar.",
		EN: "The app needs a port of its own on the host. In CON10ER Cloud apps are only reached through their web address."}
	cloudNoAddress = Text{DE: "Die App hat keine Weboberfläche und wäre in der CON10ER Cloud von außen und für andere Stacks nicht erreichbar. Nimm sie dort als Dienst in die Compose-Datei deiner Anwendung auf.",
		EN: "The app has no web interface and could not be reached from outside or by other stacks in CON10ER Cloud. Add it as a service to the Compose file of your application there."}
	cloudNeedsFolder = Text{DE: "Die App liest Dateien aus einem Ordner auf dem Host. Den gibt es in der CON10ER Cloud nicht.",
		EN: "The app reads files from a folder on the host. CON10ER Cloud has none."}
	cloudNeedsHost = Text{DE: "Die App braucht direkten Zugriff auf den Host (z. B. Docker, Geräte oder Systemdateien). Den gibt es in der CON10ER Cloud nicht.",
		EN: "The app needs direct access to the host (e.g. Docker, devices or system files). CON10ER Cloud does not offer that."}
)

// CloudReason says why the app does not run in the CON10ER Cloud; false when
// it does.
func (t *Template) CloudReason() (Text, bool) { return t.cloudReason, t.cloudReason.DE != "" }

// CloudHidden reports whether the install form leaves the parameter out for
// the CON10ER Cloud: volumes and ports are settled there.
func (p Parameter) CloudHidden() bool {
	return !p.Visible() || p.Type == TypeVolume || p.Type == TypeHostPort || p.Group == GroupResources || p.cloudOff || p.cloudUnused
}

// checkCloud works out how the template behaves in the CON10ER Cloud.
func (t *Template) checkCloud() {
	var doc struct {
		Volumes map[string]yaml.Node `yaml:"volumes"`
	}
	_ = yaml.Unmarshal([]byte(stripMarkers(t.Compose)), &doc)
	active := map[string]bool{}
	folder, port := false, len(t.Domain.TCP) > 0
	for i := range t.Parameters {
		p := &t.Parameters[i]
		// Values the user has to enter and what CON10ER fills in are there.
		active[p.Name] = p.Type != TypeHostPort && (p.Default != "" || p.Required || p.From != "" || p.Secret() && !p.Optional) && p.Default != "false" && p.Default != "0"
		switch p.Type {
		case TypeVolume:
			if !IsHostPath(p.Default) {
				continue
			}
			if _, ok := doc.Volumes[p.Label.DE]; ok && p.Label.DE == p.Label.EN && len(p.Label.DE) > 1 && volumeNameRe.MatchString(p.Label.DE) {
				p.cloudVolume = p.Label.DE
			} else {
				folder = true
			}
		case TypeHostPort:
			port = port || p.Protocol != ProtoTCP
		}
	}
	fits := func() bool {
		c, err := applyConditions(t.Compose, active)
		return err == nil && len(compose.CloudObstacles(c)) == 0
	}
	// Host ports that no parameter controls (e.g. a relay with fixed UDP
	// ports): the cloud leaves them out, the service would run in vain.
	fixedPorts := func() bool {
		c, _ := applyConditions(t.Compose, active)
		return strings.Contains(c, "\n    ports:")
	}
	// A switch that only adds access to the host or fixed host ports stays off. An optional text
	// that does names a device or the like, which is what the app is for.
	device := false
	for i := range t.Parameters {
		p := &t.Parameters[i]
		was := active[p.Name]
		if p.Type != TypeBool && (p.Type != TypeString || was) {
			continue
		}
		active[p.Name] = true
		on, ports := fits(), p.Type == TypeBool && fixedPorts()
		active[p.Name] = false
		adds := (!on || ports && !fixedPorts()) && fits()
		p.cloudOff, device = adds && p.Type == TypeBool, device || adds && p.Type == TypeString
		active[p.Name] = was && !p.cloudOff
	}
	// Texts that only belong to a switch that stays off have no effect.
	for i := range t.Parameters {
		p := &t.Parameters[i]
		active[p.Name] = p.Type != TypeHostPort && !p.cloudOff
	}
	c, _ := applyConditions(t.Compose, active)
	for i := range t.Parameters {
		p := &t.Parameters[i]
		p.cloudUnused = p.Type == TypeString && p.Visible() && !strings.Contains(c, "${"+p.Name)
	}
	switch {
	case port:
		t.cloudReason = cloudNeedsPort
	case device, !fits():
		t.cloudReason = cloudNeedsHost
	case folder:
		t.cloudReason = cloudNeedsFolder
	case len(t.Domain.Routes) == 0:
		t.cloudReason = cloudNoAddress
	}
}

// cloudValue is the value of a parameter in the CON10ER Cloud.
func (p Parameter) cloudValue(v string) (string, error) {
	v = strings.TrimSpace(v)
	switch {
	case p.Type == TypeHostPort:
		return "", nil
	case p.Type == TypeVolume:
		if own := p.cloudName(); v == "" || v == p.Default || v == own {
			return own, nil
		}
		return "", errors.New("in der CON10ER Cloud gibt es keine Ordner des Hosts, die Daten liegen in einem Volume")
	case p.cloudOff:
		if v == "" || slices.Contains([]string{"false", "0", "no", "nein", "off"}, strings.ToLower(v)) {
			return "false", nil
		}
		return "", errors.New("das gibt es in der CON10ER Cloud nicht")
	}
	return v, nil
}

func (p Parameter) cloudName() string {
	if p.cloudVolume != "" {
		return p.cloudVolume
	}
	return p.Default
}
