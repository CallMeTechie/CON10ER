package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/docker"
)

func TestStackVariables(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	viewer := e.userWithRole(admin, "novars", auth.RoleViewer)
	src := "services:\n  shop:\n    image: shop:${TAG:-1}\n    environment:\n" +
		"      STRIPE_WEBHOOK_SECRET: ${STRIPE_WEBHOOK_SECRET:?}\n      SHOP_URL: ${SHOP_URL:?}\n      DB_PASSWORD: ${DB_PASSWORD:?}\n"
	envText := "SHOP_URL=https://shop.example\n"
	var st api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: "vars", Compose: src, Env: &envText}, &st); code != 201 {
		t.Fatalf("create: %d", code)
	}
	id := *st.Id
	if code := admin.do("PUT", "/stacks/"+id+"/secrets/DB_PASSWORD", api.SetSecretRequest{Value: ptr("geheim-4711")}, nil); code != 200 {
		t.Fatalf("secret: %d", code)
	}
	var vars []api.StackVariable
	if code := admin.do("GET", "/stacks/"+id+"/variables", nil, &vars); code != 200 {
		t.Fatalf("variables: %d", code)
	}
	got := map[string]api.StackVariable{}
	for _, v := range vars {
		got[v.Name] = v
	}
	if len(got) != 4 ||
		got["STRIPE_WEBHOOK_SECRET"].Status != api.StackVariableStatusMissing || !got["STRIPE_WEBHOOK_SECRET"].Required ||
		got["STRIPE_WEBHOOK_SECRET"].Suggest != api.StackVariableSuggestSecret ||
		got["DB_PASSWORD"].Status != api.StackVariableStatusSecret ||
		got["SHOP_URL"].Status != api.StackVariableStatusEnv || got["SHOP_URL"].Suggest != api.StackVariableSuggestEnv ||
		got["TAG"].Status != api.StackVariableStatusDefault || got["TAG"].Line != 3 {
		t.Fatalf("variables: %+v", vars)
	}
	raw, _ := json.Marshal(vars)
	if strings.Contains(string(raw), "geheim-4711") || strings.Contains(string(raw), "shop.example") {
		t.Fatal("values leaked")
	}
	// Reading needs only stack:read.
	if code := viewer.do("GET", "/stacks/"+id+"/variables", nil, &vars); code != 200 {
		t.Fatalf("viewer variables: %d", code)
	}
}

func TestSelfProject(t *testing.T) {
	own := []container.Summary{{ID: "abc", Labels: map[string]string{docker.ProtectedLabel: "server"}}}
	other := []container.Summary{{ID: "def", Labels: map[string]string{"com.docker.compose.project": "shop"}}}
	if !selfProject(own) || selfProject(other) || selfProject(nil) {
		t.Fatal("selfProject")
	}
}
