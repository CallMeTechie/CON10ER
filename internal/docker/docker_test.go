package docker

import "testing"

func TestLooksSecret(t *testing.T) {
	for _, n := range []string{"POSTGRES_PASSWORD", "api_key", "GITHUB_TOKEN", "DATABASE_DSN", "SSH_PRIVATE_KEY"} {
		if !LooksSecret(n) {
			t.Errorf("%s should be secret", n)
		}
	}
	for _, n := range []string{"PATH", "TZ", "LANG", "NODE_ENV"} {
		if LooksSecret(n) {
			t.Errorf("%s should not be secret", n)
		}
	}
	if n, v := SplitEnv("A=b=c"); n != "A" || v != "b=c" {
		t.Errorf("split: %q %q", n, v)
	}
	if ContainerName([]string{"/web"}) != "web" || ContainerName(nil) != "" {
		t.Error("ContainerName")
	}
}
