package edge

import (
	"net/http"
	"net/netip"
	"testing"
	"time"
)

// Visitors behind a shared address (the Docker gateway) are not limited like
// one visitor when they read, but guessing passwords is as slow as before.
func TestEdgeSharedAddress(t *testing.T) {
	web := backend(t, "web")
	e := startEdge(t, Config{Routes: []Route{
		{ID: "web", TenantID: "default", Kind: KindHTTP, Hostname: "shop.example.de", RateLimit: 5, Target: target("web", web.Listener.Addr().String())},
	}}, nil)
	go func() {
		for range e.logs { //nolint:revive // the log of the test edge blocks when it is full
		}
	}()
	c := e.client("127.0.0.1", false, nil)
	count := func(method string, hdr ...string) (ok int) {
		for range 80 {
			req, _ := http.NewRequest(method, "http://shop.example.de/seite", nil)
			for i := 0; i+1 < len(hdr); i += 2 {
				req.Header.Set(hdr[i], hdr[i+1])
			}
			res, err := c.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			if res.StatusCode == 200 {
				ok++
			}
		}
		return ok
	}
	if n, _ := e.s.SharedSeen(); n != 0 {
		t.Fatalf("seen before anything is shared: %d", n)
	}
	e.s.SetSharedAddrs([]netip.Addr{netip.MustParseAddr("127.0.0.1")})
	if n := count("GET", "User-Agent", uptimeAgent); n < 50 || n > 55 {
		t.Errorf("reading: %d of 80 requests answered, want ten times the limit", n)
	}
	if n, _ := e.s.SharedSeen(); n != 0 {
		t.Errorf("the own monitoring counts as a visitor: %d", n)
	}
	if n := count("POST"); n < 5 || n > 6 {
		t.Errorf("sending: %d of 80 requests answered, want the limit of one address", n)
	}
	if n := count("GET", "Authorization", "Basic eDp5"); n > 1 {
		t.Errorf("credentials: %d of 80 requests answered after the limit was used up", n)
	}
	if n, last := e.s.SharedSeen(); n != 160 || time.Since(last) > time.Minute {
		t.Errorf("seen: %d %s", n, last)
	}
	// An address of a single visitor keeps its limit.
	e.s.SetSharedAddrs(nil)
	if n := count("GET"); n > 1 {
		t.Errorf("not shared any more: %d", n)
	}
}
