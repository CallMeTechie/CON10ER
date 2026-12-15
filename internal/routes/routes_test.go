package routes

import "testing"

func bp(b bool) *bool { return &b }
func ip(i int) *int   { return &i }

func httpRoute(id, host string) Route {
	return Route{ID: id, Kind: KindHTTP, Hostname: host, TargetKind: TargetService, Project: "shop", Service: "web", Port: 8080,
		TLS: TLSAuto, Enabled: true}
}

func TestValidate(t *testing.T) {
	ok := []Route{
		httpRoute("a", "shop.example.de"),
		{ID: "b", Kind: KindTCP, Hostname: "mqtt.example.de", EntryPort: 8883, TargetKind: TargetService, Project: "shop",
			Service: "mqtt", Port: 8883, TLS: TLSNone, Enabled: true},
		{ID: "c", Kind: KindHTTP, Hostname: "con10er.example.de", TargetKind: TargetUI, TLS: TLSAuto},
		{ID: "e", Kind: KindTCP, Hostname: "mqtt.example.de", EntryPort: 8883, TargetKind: TargetService, Project: "shop",
			Service: "mqtt", Port: 1883, TLS: TLSAuto, Enabled: true},
		func() Route {
			r := httpRoute("d", "api.shop.example.de")
			r.PathPrefix = "/v1"
			r.Options.IPAllow = []string{"10.0.0.0/8", "192.0.2.7"}
			r.Options.HSTS, r.Options.MaxUploadMB = bp(false), ip(10)
			r.RouteLogin = true
			r.StripPrefix = true
			return r
		}(),
	}
	for _, r := range ok {
		if err := r.Validate(); err != nil {
			t.Errorf("%s: %v", r.ID, err)
		}
	}
	bad := map[string]Route{
		"uppercase":        httpRoute("x", "Shop.example.de"),
		"single label":     httpRoute("x", "localhost"),
		"tcp without port": {ID: "x", Kind: KindTCP, Hostname: "a.example.de", TargetKind: TargetService, Project: "p", Service: "s", Port: 1, TLS: TLSNone},
		"tcp reserved":     {ID: "x", Kind: KindTCP, Hostname: "a.example.de", EntryPort: 443, TargetKind: TargetService, Project: "p", Service: "s", Port: 1, TLS: TLSNone},
		"tcp waf": {ID: "x", Kind: KindTCP, Hostname: "a.example.de", EntryPort: 2222, TargetKind: TargetService, Project: "p", Service: "s",
			Port: 22, TLS: TLSNone, Options: Options{WAF: bp(true)}},
		"tcp login": {ID: "x", Kind: KindTCP, Hostname: "a.example.de", EntryPort: 2222, TargetKind: TargetService, Project: "p", Service: "s",
			Port: 22, TLS: TLSNone, RouteLogin: true},
		"old tls mode":       func() Route { r := httpRoute("x", "a.example.de"); r.TLS = "dns01"; return r }(),
		"bad ip":             func() Route { r := httpRoute("x", "a.example.de"); r.Options.IPAllow = []string{"nope"}; return r }(),
		"dotdot path":        func() Route { r := httpRoute("x", "a.example.de"); r.PathPrefix = "/a/../b"; return r }(),
		"root path":          func() Route { r := httpRoute("x", "a.example.de"); r.PathPrefix = "/"; return r }(),
		"ui on tcp":          {ID: "x", Kind: KindTCP, Hostname: "a.example.de", EntryPort: 2222, TargetKind: TargetUI, TLS: TLSNone},
		"no target":          {ID: "x", Kind: KindHTTP, Hostname: "a.example.de", TargetKind: TargetService, TLS: TLSAuto},
		"strip without path": func() Route { r := httpRoute("x", "a.example.de"); r.StripPrefix = true; return r }(),
		"strip on tcp": {ID: "x", Kind: KindTCP, Hostname: "a.example.de", EntryPort: 2222, TargetKind: TargetService, Project: "p", Service: "s",
			Port: 22, TLS: TLSNone, StripPrefix: true},
	}
	for name, r := range bad {
		if err := r.Validate(); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestCertCovers(t *testing.T) {
	if !CertCovers("*.example.de", "a.example.de") || CertCovers("*.example.de", "a.b.example.de") || !CertCovers("x.de", "x.de") {
		t.Fatal("CertCovers")
	}
}

func TestParseCIDR(t *testing.T) {
	p, err := ParseCIDR("192.0.2.7")
	if err != nil || p.String() != "192.0.2.7/32" {
		t.Fatalf("%v %v", p, err)
	}
	if p, err := ParseCIDR("10.1.2.3/8"); err != nil || p.String() != "10.0.0.0/8" {
		t.Fatalf("%v %v", p, err)
	}
}
