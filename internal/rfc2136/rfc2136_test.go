package rfc2136

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/dnstest"
)

const secret = "c2VjcmV0LXNlY3JldC1zZWNyZXQtc2VjcmV0LTEyMzQ=" // base64

func TestUpdateWithTSIG(t *testing.T) {
	a := dnstest.NewAuthority("kunde.test")
	a.Keys["acme-con10er."] = secret
	addr := a.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c := Config{Server: addr, KeyName: "acme-con10er", Algorithm: "hmac-sha256", Secret: secret}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if z, err := c.FindZone(ctx, "_acme-challenge.shop.kunde.test"); err != nil || z != "kunde.test." {
		t.Fatalf("zone %q %v", z, err)
	}
	name := "_acme-challenge.kunde.test"
	for _, v := range []string{"wild", "apex"} {
		if err := c.Add(ctx, name, v, 60); err != nil {
			t.Fatalf("add %s: %v", v, err)
		}
	}
	if got := a.TXT(name); !slices.Equal(got, []string{"wild", "apex"}) {
		t.Fatalf("records %v", got)
	}
	if err := c.WaitVisible(ctx, name, "apex"); err != nil {
		t.Fatal(err)
	}
	if err := c.Remove(ctx, name, "wild"); err != nil {
		t.Fatal(err)
	}
	if got := a.TXT(name); !slices.Equal(got, []string{"apex"}) {
		t.Fatalf("after remove %v", got)
	}

	// A wrong secret, an unknown key and a foreign zone are refused with clear messages.
	bad := c
	bad.Secret = "d3Jvbmctd3Jvbmctd3Jvbmc="
	if err := bad.Add(ctx, name, "x", 60); err == nil || !strings.Contains(err.Error(), "TSIG") {
		t.Fatalf("wrong secret: %v", err)
	}
	bad = c
	bad.KeyName = "unbekannt"
	if err := bad.Add(ctx, name, "x", 60); err == nil || !strings.Contains(err.Error(), "TSIG") {
		t.Fatalf("unknown key: %v", err)
	}
	other := c
	other.Zone = "fremd.test"
	var re *Error
	if err := other.Add(ctx, "_acme-challenge.fremd.test", "x", 60); !errors.As(err, &re) {
		t.Fatalf("foreign zone: %v", err)
	}
	if err := c.Add(ctx, "_acme-challenge.fremd.test", "x", 60); err == nil || !strings.Contains(err.Error(), "nicht zuständig") {
		t.Fatalf("no SOA: %v", err)
	}
	if a.Updates != 3 {
		t.Fatalf("updates %d", a.Updates)
	}
}

func TestValidate(t *testing.T) {
	for _, c := range []Config{
		{},
		{Server: "ns1.kunde.test", Secret: "x"},
		{Server: "ns1.kunde.test", KeyName: "k", Algorithm: "hmac-md5", Secret: "x"},
		{Server: "ns1.kunde.test", KeyName: "k"},
	} {
		if c.Validate() == nil {
			t.Errorf("%+v valid", c)
		}
	}
	if (Config{Server: "ns1.kunde.test"}).Addr() != "ns1.kunde.test:53" || (Config{Server: "[2001:db8::1]:5353"}).Addr() != "[2001:db8::1]:5353" {
		t.Fatal("addr")
	}
	if a, _ := Algorithm(""); a != "hmac-sha256." {
		t.Fatal(a)
	}
}
