package appcatalog

import (
	"context"
	"testing"

	"github.com/callmetechie/con10er/catalog"
	"github.com/callmetechie/con10er/internal/compose"
)

// TestOfficialTemplatesValidate renders every template of the official
// catalog (defaults, and with domain and every host port) and checks the
// result with the Compose validation the stack editor uses.
func TestOfficialTemplatesValidate(t *testing.T) {
	bin, err := compose.Find("")
	if err != nil {
		t.Skip(err)
	}
	r := &compose.Runner{Binary: bin, WorkDir: t.TempDir()}
	files, err := ReadFS(catalog.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Load(files, Options{Keys: Official(), RequireSignature: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range c.Apps {
		full := map[string]string{}
		port := 18000
		for _, p := range a.Parameters {
			if p.Type == TypeHostPort {
				port++
				full[p.Name] = itoa(port)
			}
		}
		for name, in := range map[string]Input{
			"defaults": {Stack: a.StackName},
			"full":     {Stack: a.StackName, Domain: a.ID + ".example.de", Values: full},
		} {
			out, err := a.Render(in)
			if err != nil {
				t.Errorf("%s/%s: %v", a.ID, name, err)
				continue
			}
			v, err := r.Validate(context.Background(), compose.Project{Name: a.StackName, Compose: out.Compose, Env: out.Env, Secrets: out.Secrets})
			if err != nil {
				t.Fatalf("%s/%s: %v", a.ID, name, err)
			}
			if !v.Valid || len(v.MissingVariables) > 0 {
				t.Errorf("%s/%s: invalid %+v\n%s\n%s", a.ID, name, v, out.Compose, out.Env)
			}
			for _, is := range v.Issues {
				if is.Severity == "error" {
					t.Errorf("%s/%s: %s", a.ID, name, is.Message)
				}
			}
		}
	}
}

func itoa(n int) string {
	b := []byte{}
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
