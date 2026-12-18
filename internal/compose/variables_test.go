package compose

import (
	"strings"
	"testing"
)

func TestVariables(t *testing.T) {
	src := `services:
  app:
    image: shop:${TAG:-latest}
    # ${COMMENTED}
    environment:
      STRIPE_WEBHOOK_SECRET: ${STRIPE_WEBHOOK_SECRET:?}
      DB_PASSWORD: ${DB_PASSWORD?set it}
      PRICE: "$$5"
      HOST: ${APP_HOST}
      MODE: $MODE
      BIND: ${BIND:+${BIND}:}${PORT:-8080}
      FALLBACK: ${A:-${B}}
      EMPTY_OK: ${EMPTY?}
      EMPTY_STRICT: ${STRICT:?missing}
      PROJECT: ${COMPOSE_PROJECT_NAME}
`
	env := "APP_HOST=example.org\nEMPTY=\nSTRICT=\n"
	got := Variables(src, env, []string{"DB_PASSWORD"})
	want := map[string]Variable{
		"A":                     {Status: VarDefault, HasDefault: true},
		"APP_HOST":              {Status: VarEnv},
		"B":                     {Status: VarDefault},
		"BIND":                  {Status: VarDefault},
		"COMPOSE_PROJECT_NAME":  {Status: VarEnv},
		"DB_PASSWORD":           {Status: VarSecret, Required: true, Suggest: "secret"},
		"EMPTY":                 {Status: VarEnv, Required: true},
		"MODE":                  {Status: VarMissing},
		"PORT":                  {Status: VarDefault, HasDefault: true},
		"STRICT":                {Status: VarMissing, Required: true},
		"STRIPE_WEBHOOK_SECRET": {Status: VarMissing, Required: true, Suggest: "secret"},
		"TAG":                   {Status: VarDefault, HasDefault: true},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d variables: %+v", len(got), got)
	}
	for _, v := range got {
		w, ok := want[v.Name]
		if !ok {
			t.Errorf("unexpected variable %s", v.Name)
			continue
		}
		if w.Suggest == "" {
			w.Suggest = "env"
		}
		if v.Status != w.Status || v.Required != w.Required || v.HasDefault != w.HasDefault || v.Suggest != w.Suggest {
			t.Errorf("%s = %+v, want %+v", v.Name, v, w)
		}
	}
	if got[0].Name != "A" || got[0].Line != 12 {
		t.Errorf("first = %+v", got[0])
	}
	for _, v := range got {
		if v.Name == "STRIPE_WEBHOOK_SECRET" && !v.MissingRequired() {
			t.Error("STRIPE_WEBHOOK_SECRET should be missing and required")
		}
	}
}

func TestVariablesNoneMissing(t *testing.T) {
	src := "services:\n  a:\n    image: x:${TAG:-1}\n    environment:\n      K: ${API_KEY:?}\n"
	for _, v := range Variables(src, "", []string{"API_KEY"}) {
		if v.Status == VarMissing {
			t.Errorf("%s missing", v.Name)
		}
	}
}

func TestSuggestSecret(t *testing.T) {
	all := []string{"STRIPE_CLIENT_ID", "STRIPE_CLIENT_SECRET", "GITHUB_CLIENT_ID", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY"}
	cases := map[string]bool{
		"STRIPE_WEBHOOK_SECRET": true,
		"DB_PASSWORD":           true,
		"POSTGRES_PASSWD":       true,
		"GITEA_TOKEN":           true,
		"LICENSE_KEY":           true,
		"API_KEY":               true,
		"OPENAI_APIKEY":         true,
		"JWT_PRIVATE_KEY":       true,
		"SMTP_CREDENTIALS":      true,
		"DATABASE_DSN":          true,
		"SENTRY_DSN":            true,
		"STRIPE_CLIENT_SECRET":  true,
		"STRIPE_CLIENT_ID":      true, // pair with STRIPE_CLIENT_SECRET
		"AWS_ACCESS_KEY_ID":     true, // pair with AWS_SECRET_ACCESS_KEY
		"GITHUB_CLIENT_ID":      false,
		"PASSWORD_FILE":         false,
		"SSH_KEY_PATH":          false,
		"JWT_PUBLIC_KEY":        false,
		"DB_USER":               false,
		"DB_HOST":               false,
		"APP_URL":               false,
		"TOKEN_TTL":             false,
		"MONKEY":                false,
		"TZ":                    false,
		"secret_key":            true,
	}
	for name, want := range cases {
		if got := SuggestSecret(name, all); got != want {
			t.Errorf("SuggestSecret(%s) = %v, want %v", name, got, want)
		}
	}
}

func TestServicesUsing(t *testing.T) {
	src := "services:\n  web:\n    image: shop\n    environment:\n      SMTP_PASSWORD: ${SMTP_PASSWORD}\n  worker:\n    image: shop\n    environment: [\"S=$SMTP_PASSWORD\"]\n  db:\n    image: postgres\n    environment:\n      PW: $${SMTP_PASSWORD}\n"
	if got := ServicesUsing(src, []string{"SMTP_PASSWORD"}); strings.Join(got, ",") != "web,worker" {
		t.Fatalf("ServicesUsing = %v", got)
	}
	if got := ServicesUsing("::bad", []string{"X"}); got != nil {
		t.Fatalf("bad file: %v", got)
	}
}
