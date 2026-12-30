package config

import (
	"os"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestComposePassesSettings checks that the Compose file of the release hands over the variables the
// documentation tells operators to put into .env. Without it a setting there has no effect.
func TestComposePassesSettings(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Services map[string]struct {
			Environment map[string]string `yaml:"environment"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	got := f.Services["con10er"].Environment
	for name, want := range map[string]string{
		"CON10ER_PUBLIC_URL": "${CON10ER_PUBLIC_URL:-}",
		"CON10ER_SECRET_KEY": "${CON10ER_SECRET_KEY:-}",
		"CON10ER_CLOUD":      "${CON10ER_CLOUD:-off}",
	} {
		if got[name] != want {
			t.Errorf("%s: got %q, want %q", name, got[name], want)
		}
	}
}
