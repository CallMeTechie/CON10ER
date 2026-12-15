package gatecontrol

import "net/netip"

// Connection modes of a gateway (transport in GateControl).
const (
	ModeTunnel = "tunnel"
	ModeDirect = "direct"
	ModeLocal  = "local"
)

// ValidMode reports whether m is a connection mode.
func ValidMode(m string) bool { return m == ModeTunnel || m == ModeDirect || m == ModeLocal }

// Reasons of a mode suggestion (codes for translations).
const (
	ReasonSameHost   = "same_host"      // the host's public IP is the one of GateControl
	ReasonNoPublicV4 = "no_public_ipv4" // no public IPv4 known for the host
	ReasonPublicV4   = "public_ipv4"    // the host has a public IPv4 of its own
)

// Suggestion is the proposed mode of a host.
type Suggestion struct {
	Mode   string
	Reason string
	// LocalPossible: GateControl runs on the same machine (same public IP).
	LocalPossible bool
}

// SuggestMode proposes how GateControl reaches a host: local when the
// host's public IP is the one of GateControl, tunnel when the host has no
// public IPv4 (home network, DS-Lite, CGNAT, or not known), else direct.
func SuggestMode(hostV4, hostV6, gcV4, gcV6 string) Suggestion {
	same := func(a, b string) bool {
		x, err1 := netip.ParseAddr(a)
		y, err2 := netip.ParseAddr(b)
		return err1 == nil && err2 == nil && x.Unmap() == y.Unmap()
	}
	switch {
	case same(hostV4, gcV4) || same(hostV6, gcV6):
		return Suggestion{Mode: ModeLocal, Reason: ReasonSameHost, LocalPossible: true}
	case !publicV4(hostV4):
		return Suggestion{Mode: ModeTunnel, Reason: ReasonNoPublicV4}
	}
	return Suggestion{Mode: ModeDirect, Reason: ReasonPublicV4}
}

func publicV4(s string) bool {
	a, err := netip.ParseAddr(s)
	if err != nil {
		return false
	}
	a = a.Unmap()
	return a.Is4() && a.IsGlobalUnicast() && !a.IsPrivate() && !netip.MustParsePrefix("100.64.0.0/10").Contains(a)
}
