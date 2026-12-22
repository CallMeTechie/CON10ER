package compose

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runner(t *testing.T) *Runner {
	bin, err := Find("")
	if err != nil {
		t.Skip(err)
	}
	return &Runner{Binary: bin, WorkDir: t.TempDir()}
}

func TestValidate(t *testing.T) {
	r := runner(t)
	ctx := context.Background()
	v, err := r.Validate(ctx, Project{Name: "demo", Compose: `services:
  web:
    image: nginx:${TAG}
    privileged: true
    ports:
      - "8080:80"
    environment:
      PASSWORD: ${DB_PASSWORD}
  safe:
    image: busybox
    ports:
      - "127.0.0.1:9000:9000"
`, Env: "", Secrets: map[string]string{"DB_PASSWORD": "s3cret!"}})
	if err != nil {
		t.Fatal(err)
	}
	if !v.Valid || len(v.Services) != 2 {
		t.Fatalf("validation: %+v", v)
	}
	if len(v.MissingVariables) != 1 || v.MissingVariables[0] != "TAG" {
		t.Fatalf("missing: %+v", v.MissingVariables)
	}
	var priv, port bool
	for _, is := range v.Issues {
		if is.Service == "web" && strings.Contains(is.Message, "privileged") && is.Line == 4 {
			priv = true
		}
		if is.Service == "web" && strings.Contains(is.Message, "8080") {
			port = true
		}
		if is.Service == "safe" {
			t.Fatalf("safe service flagged: %+v", is)
		}
	}
	if !priv || !port {
		t.Fatalf("issues: %+v", v.Issues)
	}

	v, err = r.Validate(ctx, Project{Name: "demo", Compose: "services:\n  web:\n    image: [\n"})
	if err != nil || v.Valid || len(v.Issues) == 0 {
		t.Fatalf("broken yaml: %+v %v", v, err)
	}
	if strings.Contains(v.Issues[0].Message, r.WorkDir) {
		t.Fatalf("temp path leaked: %s", v.Issues[0].Message)
	}
}

func TestRunRedacts(t *testing.T) {
	r := runner(t)
	var out bytes.Buffer
	err := r.Run(context.Background(), "unix:///nonexistent.sock", Project{Name: "demo",
		Compose: "services:\n  a:\n    image: busybox\n    command: echo ${S}\n", Secrets: map[string]string{"S": "topsecret"}},
		&out, "config")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "topsecret") || !strings.Contains(out.String(), "********") {
		t.Fatalf("not redacted: %s", out.String())
	}
}

func TestPrepareWritesDockerConfig(t *testing.T) {
	r := &Runner{Binary: "/bin/false", WorkDir: t.TempDir()}
	dir, _, err := r.prepare(Project{Name: "demo", Compose: "services: {}\n", DockerConfig: []byte(`{"auths":{}}`)}, true)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, ".docker", "config.json"))
	if err != nil || string(b) != `{"auths":{}}` {
		t.Fatalf("config.json: %q, %v", b, err)
	}
	if st, _ := os.Stat(filepath.Join(dir, ".docker", "config.json")); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
}
