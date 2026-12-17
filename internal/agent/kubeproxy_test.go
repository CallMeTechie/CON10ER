package agent

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/edgeproxy"
)

func TestKubeProxy(t *testing.T) {
	// The "Service" is an echo server on loopback; the lookup maps
	// dms.kanzlei.svc to it (the real guard refuses loopback, see below).
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				b, _ := io.ReadAll(c)
				_, _ = c.Write([]byte("svc:" + string(b)))
			}()
		}
	}()
	echo := l.Addr().(*net.TCPAddr)
	p := &KubeProxy{Token: "tok-1", Lookup: func(_ context.Context, ns, svc string) (netip.Addr, error) {
		if ns == "kanzlei" && svc == "dms" {
			return netip.MustParseAddr("127.0.0.1"), nil
		}
		return netip.Addr{}, errors.New("unknown service")
	}}
	srv := httptest.NewServer(p)
	defer srv.Close()
	open := func(req edgeproxy.Request) (net.Conn, error) {
		c, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return edgeproxy.Open(ctx, c, req)
	}
	req := edgeproxy.Request{Mode: edgeproxy.ModeKubernetes, Project: "kanzlei", Service: "dms", Port: echo.Port, Token: "tok-1"}
	conn, err := open(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = conn.Write([]byte("hallo"))
	_ = conn.(interface{ CloseWrite() error }).CloseWrite()
	b, _ := io.ReadAll(conn)
	if string(b) != "svc:hallo" {
		t.Fatalf("got %q", b)
	}
	_ = conn.Close()

	bad := req
	bad.Token = "wrong"
	if _, err := open(bad); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("wrong token: %v", err)
	}
	compose := req
	compose.Mode, compose.Network = edgeproxy.ModeCompose, "x_default"
	if _, err := open(compose); err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("compose mode: %v", err)
	}
	other := req
	other.Service = "other"
	if _, err := open(other); err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("unknown service: %v", err)
	}
}

func TestCheckClusterTarget(t *testing.T) {
	for ip, ok := range map[string]bool{"10.43.12.7": true, "127.0.0.1": false, "169.254.169.254": false, "fe80::1": false, "0.0.0.0": false} {
		if (edgeproxy.CheckClusterTarget(netip.MustParseAddr(ip)) == nil) != ok {
			t.Errorf("%s", ip)
		}
	}
	if _, err := edgeproxy.KubeServiceHost("Kanzlei", "dms"); err == nil {
		t.Error("upper case namespace accepted")
	}
	if h, _ := edgeproxy.KubeServiceHost("kanzlei", "dms"); h != "dms.kanzlei.svc" {
		t.Errorf("host %q", h)
	}
}
