package compose

import (
	"context"
	"slices"
	"testing"
)

func TestObjects(t *testing.T) {
	r := runner(t)
	o, err := r.Objects(context.Background(), Project{Name: "blog", Env: "N=fremd\n", Compose: `services:
  web:
    image: alpine
    volumes: ["eigen:/a", "geteilt:/b"]
    networks: [default, laden]
volumes:
  eigen: {}
  geteilt: {external: true, name: "${N}_data"}
networks:
  laden: {external: true}
`})
	if err != nil {
		t.Fatal(err)
	}
	for what, x := range map[string][2][]string{"volumes": {o.Volumes, {"blog_eigen", "fremd_data"}}, "networks": {o.Networks, {"blog_default", "laden"}},
		"external volumes": {o.ExternalVolumes, {"fremd_data"}}, "external networks": {o.ExternalNetworks, {"laden"}}} {
		if !slices.Equal(x[0], x[1]) {
			t.Errorf("%s: %v, want %v", what, x[0], x[1])
		}
	}
}
