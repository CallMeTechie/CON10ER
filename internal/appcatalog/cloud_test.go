package appcatalog

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/callmetechie/con10er/catalog"
	"github.com/callmetechie/con10er/internal/compose"
)

// ownHostsOnly are the apps of the official catalog that do not run in the
// CON10ER Cloud, everything else does.
var ownHostsOnly = map[string]Text{
	"adguard-home": cloudNeedsPort, "mosquitto": cloudNeedsPort, "pihole": cloudNeedsPort, "wg-easy": cloudNeedsPort,
	"dev-box": cloudNeedsHost, "dozzle": cloudNeedsHost, "home-assistant": cloudNeedsHost, "woodpecker": cloudNeedsHost, "zigbee2mqtt": cloudNeedsHost,
	"jellyfin": cloudNeedsFolder, "navidrome": cloudNeedsFolder,
	"mariadb": cloudNoAddress, "postgresql": cloudNoAddress, "redis": cloudNoAddress,
}

// aboveCloudLimit are the memory limits above the standard limit of a
// container in the CON10ER Cloud (2048 MB); the filter lowers them.
var aboveCloudLimit = map[string]bool{"immich/SERVER_MEMORY": true, "immich/ML_MEMORY": true}

func officialCatalog(t *testing.T) *Catalog {
	t.Helper()
	files, err := ReadFS(catalog.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Load(files, Options{})
	if err != nil || len(c.Problems) > 0 {
		t.Fatal(err, c.Problems)
	}
	return c
}

// TestOfficialCatalogCloud sends every app through the check a stack in the
// CON10ER Cloud goes through before it runs.
func TestOfficialCatalogCloud(t *testing.T) {
	bin, err := compose.Find("")
	if err != nil {
		t.Skip(err)
	}
	r := &compose.Runner{Binary: bin, WorkDir: t.TempDir()}
	// check returns what the cloud refuses.
	check := func(a *Template, in Input) []string {
		t.Helper()
		in.Stack = a.StackName
		out, err := a.Render(in)
		if err != nil {
			t.Fatalf("%s: %v", a.ID, err)
		}
		v, err := r.Validate(context.Background(), compose.Project{Name: a.StackName, Compose: out.Compose, Env: out.Env, Secrets: out.Secrets,
			Guard: compose.GuardCloud, Prefix: "cabcdefghij-", MaxContainers: 10})
		if err != nil {
			t.Fatalf("%s: %v", a.ID, err)
		}
		bad := []string{}
		for _, is := range v.Issues {
			if in.Cloud || is.Severity == "error" { // ready means: not even a warning
				bad = append(bad, is.Text())
			}
		}
		if !v.Valid && len(bad) == 0 {
			bad = append(bad, "invalid")
		}
		return bad
	}
	c := officialCatalog(t)
	supported := 0
	for _, a := range c.Apps {
		reason, no := a.CloudReason()
		if want := ownHostsOnly[a.ID]; reason != want {
			t.Errorf("%s: %q, expected %q", a.ID, reason.DE, want.DE)
		}
		values := map[string]string{}
		if a.ID == "zigbee2mqtt" {
			values["ZIGBEE_DEVICE"] = "/dev/ttyUSB0"
		}
		if a.ID == "dev-box" { // NET_ADMIN
			values["GATECONTROL_URL"] = "https://gate.example.net"
		}
		for i, p := range a.Parameters {
			switch {
			case p.Type == TypeHostPort:
				values[p.Name] = itoa(18000 + i)
			case p.Type == TypeBool && !p.cloudOff:
				values[p.Name] = "true"
			case p.Required && p.Default == "" && p.Visible():
				values[p.Name] = "wert"
			}
			if m, ok := strings.CutSuffix(p.Default, "g"); ok && p.Group == GroupResources {
				if n, _ := strconv.Atoi(m); (n > 2) != aboveCloudLimit[a.ID+"/"+p.Name] {
					t.Errorf("%s: %s = %s", a.ID, p.Name, p.Default)
				}
			}
		}
		if no {
			// Without the changes for the cloud the check refuses what
			// touches the host; ports and addresses it cannot judge.
			if bad := check(a, Input{Values: values}); (reason == cloudNeedsHost || reason == cloudNeedsFolder) && len(bad) == 0 {
				t.Errorf("%s: the check lets it through", a.ID)
			}
			continue
		}
		supported++
		for name, in := range map[string]Input{"defaults": {Cloud: true}, "full": {Cloud: true, Domain: "app.example.net", Values: values}} {
			if name == "defaults" {
				in.Values = map[string]string{}
				for _, p := range a.Parameters {
					if p.Required && p.Default == "" && p.Visible() {
						in.Values[p.Name] = "wert"
					}
				}
			}
			if bad := check(a, in); len(bad) > 0 {
				t.Errorf("%s/%s: %s", a.ID, name, strings.Join(bad, "; "))
			}
		}
	}
	if supported != 28 || len(c.Apps) != supported+len(ownHostsOnly) {
		t.Errorf("%d of %d apps run in the cloud", supported, len(c.Apps))
	}
}

// TestRenderCloud: folders become volumes in the cloud only.
func TestRenderCloud(t *testing.T) {
	c := officialCatalog(t)
	render := func(id string, cloud bool, values map[string]string) (Rendered, error) {
		a, _ := c.App(id)
		return a.Render(Input{Stack: "x", Cloud: cloud, Values: values})
	}
	for _, x := range []struct {
		app, param, value string
		cloud             bool
		want              string // "" = refused
	}{
		{"paperless-ngx", "PAPERLESS_CONSUME", "", true, "consume"},
		{"paperless-ngx", "PAPERLESS_CONSUME", "/srv/scan-eingang", true, "consume"},
		{"paperless-ngx", "PAPERLESS_CONSUME", "consume", true, "consume"},
		{"paperless-ngx", "PAPERLESS_CONSUME", "/srv/other", true, ""},
		{"paperless-ngx", "PAPERLESS_CONSUME", "/srv/other", false, "/srv/other"},
		{"paperless-ngx", "PAPERLESS_CONSUME", "consume", false, "consume"}, // moved out of the cloud
		{"paperless-ngx", "PAPERLESS_CONSUME", "other", false, ""},
		{"audiobookshelf", "ABS_AUDIOBOOKS", "", true, "audiobooks"},
		{"immich", "UPLOAD_LOCATION", "/mnt/photos", true, ""},
		{"immich", "UPLOAD_LOCATION", "/mnt/photos", false, "/mnt/photos"},
		{"homepage", "DOCKER_SOCKET", "true", true, ""},
		{"homepage", "DOCKER_SOCKET", "true", false, "true"},
	} {
		out, err := render(x.app, x.cloud, map[string]string{x.param: x.value})
		if x.want == "" {
			if err == nil {
				t.Errorf("%+v: accepted", x)
			}
		} else if err != nil || out.Values[x.param] != x.want {
			t.Errorf("%+v: %q %v", x, out.Values[x.param], err)
		}
	}
	// On one's own hosts the default stays the folder.
	if out, err := render("paperless-ngx", false, nil); err != nil || out.Values["PAPERLESS_CONSUME"] != "/srv/scan-eingang" {
		t.Errorf("own host: %v %v", out.Values, err)
	}
	if out, err := render("gitea", true, map[string]string{"SSH_PORT": "2222"}); err != nil || strings.Contains(out.Compose, "ports:") {
		t.Errorf("host port in the cloud: %v\n%s", err, out.Compose)
	}
}

// TestCloudFixedPorts: DispliX runs in the cloud without its relay, which
// needs fixed host ports, and the form does not ask for the relay.
func TestCloudFixedPorts(t *testing.T) {
	a, _ := officialCatalog(t).App("displix")
	for name, hidden := range map[string]bool{"SHARE": true, "SHARE_PUBLIC_IP": true, "SHARE_RELAY_HOST": true, "SHARE_DOMAIN": true} {
		if p, _ := a.Param(name); p.CloudHidden() != hidden {
			t.Errorf("%s: hidden = %v", name, p.CloudHidden())
		}
	}
	if _, err := a.Render(Input{Stack: "x", Cloud: true, Values: map[string]string{"SHARE": "true"}}); err == nil {
		t.Error("the relay can be switched on in the cloud")
	}
}

// TestDispliXShare: with the relay the ports are only bound to the address
// entered; without an address Compose refuses the stack.
func TestDispliXShare(t *testing.T) {
	bin, err := compose.Find("")
	if err != nil {
		t.Skip(err)
	}
	r := &compose.Runner{Binary: bin, WorkDir: t.TempDir()}
	a, _ := officialCatalog(t).App("displix")
	for _, x := range []struct {
		values map[string]string
		valid  bool
	}{
		{map[string]string{"SHARE": "true"}, false},
		{map[string]string{"SHARE": "true", "SHARE_PUBLIC_IP": "203.0.113.7"}, true},
	} {
		out, err := a.Render(Input{Stack: "x", Domain: "displix.example.net", Values: x.values})
		if err != nil {
			t.Fatal(err)
		}
		v, err := r.Validate(context.Background(), compose.Project{Name: "x", Compose: out.Compose, Env: out.Env, Secrets: out.Secrets})
		if err != nil {
			t.Fatal(err)
		}
		if v.Valid != x.valid {
			t.Errorf("%v: valid = %v %+v", x.values, v.Valid, v.Issues)
		}
	}
}
