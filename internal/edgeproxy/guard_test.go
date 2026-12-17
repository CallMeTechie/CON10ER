package edgeproxy

import (
	"net/netip"
	"testing"
)

func TestCheckTarget(t *testing.T) {
	sub := []netip.Prefix{netip.MustParsePrefix("172.20.0.0/16")}
	for ip, ok := range map[string]bool{"172.20.0.5": true, "172.21.0.5": false, "127.0.0.1": false, "169.254.169.254": false,
		"0.0.0.0": false, "::1": false} {
		err := CheckTarget(netip.MustParseAddr(ip), sub)
		if (err == nil) != ok {
			t.Errorf("%s: %v", ip, err)
		}
	}
	// Even a subnet that contains the metadata address does not allow it.
	if CheckTarget(netip.MustParseAddr("169.254.169.254"), []netip.Prefix{netip.MustParsePrefix("169.254.0.0/16")}) == nil {
		t.Error("metadata allowed")
	}
}
