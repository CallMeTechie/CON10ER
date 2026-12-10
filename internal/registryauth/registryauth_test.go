package registryauth

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestNormalizeHost(t *testing.T) {
	ok := map[string]string{
		"https://GHCR.io/":     "ghcr.io",
		"ghcr.io/acme":         "ghcr.io/acme",
		"registry.local:5000":  "registry.local:5000",
		"index.docker.io":      "docker.io",
		" harbor.example.de  ": "harbor.example.de",
	}
	for in, want := range ok {
		got, err := NormalizeHost(in)
		if err != nil || got != want {
			t.Errorf("NormalizeHost(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "ftp://x", "a b", "host:abc", "-x.io"} {
		if _, err := NormalizeHost(bad); err == nil {
			t.Errorf("NormalizeHost(%q) accepted", bad)
		}
	}
}

func TestMatch(t *testing.T) {
	creds := []Credential{
		{ID: "ghcr", Host: "ghcr.io", UsePulls: true, UseScans: true},
		{ID: "acme", Host: "ghcr.io/acme", UsePulls: true},
		{ID: "hub", Host: "docker.io", UsePulls: true},
		{ID: "lab", Host: "harbor.example.de", UsePulls: true, UseScans: true, Label: []string{"env=lab"}},
	}
	cases := []struct {
		ref, purpose string
		labels       []string
		want         string
	}{
		{"ghcr.io/acme/shop-api:2.15", ForPulls, nil, "acme"},
		{"ghcr.io/acme/shop-api:2.15", ForScans, nil, "ghcr"},
		{"ghcr.io/other/x", ForPulls, nil, "ghcr"},
		{"nginx:1.27", ForPulls, nil, "hub"},
		{"harbor.example.de/p/app:1", ForPulls, []string{"env=lab"}, "lab"},
		{"harbor.example.de/p/app:1", ForPulls, []string{"env=prod"}, ""},
		{"quay.io/x/y", ForPulls, nil, ""},
	}
	for _, c := range cases {
		got, ok := Match(creds, c.ref, c.labels, c.purpose)
		if (c.want == "" && ok) || (c.want != "" && got.ID != c.want) {
			t.Errorf("Match(%s, %s, %v) = %q, %v; want %q", c.ref, c.purpose, c.labels, got.ID, ok, c.want)
		}
	}
}

func TestDockerConfigAndPullAuth(t *testing.T) {
	cfg := DockerConfig(map[string]Credential{
		"docker.io": {Host: "docker.io", Username: "u", Password: "p"},
		"ghcr.io":   {Host: "ghcr.io/acme", Username: "bot", Password: "tok"},
	})
	var parsed struct {
		Auths map[string]struct{ Auth string } `json:"auths"`
	}
	if err := json.Unmarshal(cfg, &parsed); err != nil {
		t.Fatal(err)
	}
	if a := parsed.Auths["https://index.docker.io/v1/"].Auth; a != base64.StdEncoding.EncodeToString([]byte("u:p")) {
		t.Fatalf("docker hub auth %q", a)
	}
	if _, ok := parsed.Auths["ghcr.io"]; !ok {
		t.Fatal("ghcr.io missing")
	}
	raw, _ := base64.URLEncoding.DecodeString(PullAuth(Credential{Host: "ghcr.io/acme", Username: "bot", Password: "tok"}))
	if !strings.Contains(string(raw), `"serveraddress":"ghcr.io"`) {
		t.Fatalf("pull auth %s", raw)
	}
}
