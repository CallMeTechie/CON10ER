package compose

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestPlanServices(t *testing.T) {
	raw := func(s string) json.RawMessage { return json.RawMessage(s) }
	active := map[string]json.RawMessage{
		"db":    raw(`{"image":"postgres:16.2","volumes":["db:/data"]}`),
		"api":   raw(`{"image":"api:1","depends_on":{"db":{"condition":"service_started","restart":true}}}`),
		"web":   raw(`{"image":"nginx"}`),
		"cache": raw(`{"image":"redis"}`),
	}
	draft := map[string]json.RawMessage{
		"db":     raw(`{"image":"postgres:16.6","volumes":["db:/data"],"privileged":true}`),
		"api":    raw(`{"image":"api:1","depends_on":{"db":{"condition":"service_started","restart":true}}}`),
		"web":    raw(`{"image":"nginx"}`),
		"worker": raw(`{"image":"worker"}`),
	}
	dry := ` DRY-RUN MODE -  Container shop-web-1 Running
 Container shop-db-1 Recreate
 Container custom-api Restarting
 Container shop-worker-1 Creating
 Container shop-cache-1 Removing
 Network shop_default Created
`
	got := PlanServices("shop", dry, map[string]string{"custom-api": "api"}, active, draft)
	want := []ServicePlan{
		{Name: "api", Action: ActionRestart, Changes: []string{}, DependsOn: []string{"db"}},
		{Name: "cache", Action: ActionRemove, Changes: []string{}},
		{Name: "db", Action: ActionRecreate, Changes: []string{"image", "privileged"}, ImageFrom: "postgres:16.2", ImageTo: "postgres:16.6"},
		{Name: "web", Action: ActionUnchanged, Changes: []string{}},
		{Name: "worker", Action: ActionCreate, Changes: []string{}, ImageTo: "worker"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("plan:\n got %+v\nwant %+v", got, want)
	}

	// Without dry-run output the comparison alone decides; first deploy creates everything.
	got = PlanServices("shop", "", nil, nil, map[string]json.RawMessage{"web": raw(`{"image":"nginx"}`)})
	if len(got) != 1 || got[0].Action != ActionCreate || got[0].ImageTo != "nginx" {
		t.Fatalf("first deploy: %+v", got)
	}
}

func TestKeyLine(t *testing.T) {
	src := `services:
  web:
    image: nginx
  db:
    image: postgres
    # privileged: false
    privileged: true
  other:
    privileged: true
`
	if n := keyLine(src, "db", "privileged"); n != 7 {
		t.Fatalf("privileged of db: %d", n)
	}
	if n := keyLine(src, "web", "privileged"); n != 2 {
		t.Fatalf("missing key falls back to the service: %d", n)
	}
}

func TestServicesRedacts(t *testing.T) {
	r := runner(t)
	svcs, err := r.Services(context.Background(), Project{Name: "demo", Compose: "services:\n  app:\n    image: busybox\n    environment:\n      PW: ${PW}\n",
		Secrets: map[string]string{"PW": "topsecret"}})
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(svcs["app"]) || strings.Contains(string(svcs["app"]), "topsecret") {
		t.Fatalf("services: %s", svcs["app"])
	}
}
