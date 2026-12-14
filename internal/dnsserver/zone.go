// Package dnsserver is the authoritative DNS server of CON10ER (M28): it
// answers for delegated zones (e.g. apps.example.de) over UDP and TCP, hands
// out zone transfers to configured secondaries (IP allow list and TSIG),
// sends NOTIFY on changes and accepts RFC 2136 updates limited to
// _acme-challenge TXT records for DNS-01.
//
// It is never a resolver: questions outside its zones are refused,
// recursion is not offered, ANY gets the minimal RFC 8482 answer and UDP
// responses are capped and rate limited per client network.
package dnsserver

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/miekg/dns"
)

// Record is one resource record of a zone. Name is relative to the zone
// ("@" for the apex, "*" for a wildcard) or absolute with a trailing dot.
type Record struct {
	Name  string
	Type  string // A, AAAA, CNAME, TXT, CAA, NS
	TTL   uint32
	Value string // presentation format of the RDATA, e.g. 203.0.113.10 or "text"
}

// Zone is everything the server needs to answer for one zone.
type Zone struct {
	// Name of the zone, e.g. apps.example.de (with or without trailing dot).
	Name   string
	Serial uint32
	// NS are the name servers of the zone (first = primary, this server).
	NS []string
	// Glue are the addresses of name servers inside the zone, by FQDN.
	Glue map[string][]netip.Addr
	// TTL of generated records (NS, SOA, glue); 300 if 0.
	TTL     uint32
	Records []Record
	// TransferFrom lists the networks allowed to transfer the zone (AXFR).
	TransferFrom []netip.Prefix
	// TransferKey is the TSIG key a transfer must be signed with ("" = the IP
	// list alone decides).
	TransferKey string
	// UpdateKey is the TSIG key that may change _acme-challenge TXT records
	// via RFC 2136 ("" = no updates).
	UpdateKey string
	// Notify are the addresses (ip or ip:port) told about new serials.
	Notify []string
}

// Key is a TSIG key.
type Key struct {
	Name      string // e.g. con10er-axfr.apps.example.de.
	Algorithm string // hmac-sha256. etc.
	Secret    string // base64
}

// Allowed TSIG algorithms (no MD5, no SHA-1).
var allowedAlgorithms = map[string]bool{dns.HmacSHA256: true, dns.HmacSHA384: true, dns.HmacSHA512: true}

// SupportedTypes are the record types of manual records.
var SupportedTypes = []string{"A", "AAAA", "CNAME", "TXT", "CAA", "NS"}

// Fqdn returns the lower-case FQDN of a name.
func Fqdn(name string) string { return dns.CanonicalName(strings.TrimSpace(name)) }

// Absolute turns a record name relative to zone into an FQDN.
func Absolute(name, zone string) string {
	zone = Fqdn(zone)
	name = strings.TrimSpace(name)
	switch {
	case name == "" || name == "@":
		return zone
	case strings.HasSuffix(name, "."):
		return Fqdn(name)
	default:
		return Fqdn(name + "." + zone)
	}
}

// Relative turns an FQDN inside zone into the relative name ("@" for the apex).
func Relative(fqdn, zone string) string {
	fqdn, zone = Fqdn(fqdn), Fqdn(zone)
	if fqdn == zone {
		return "@"
	}
	return strings.TrimSuffix(fqdn, "."+zone)
}

// InZone reports whether name is zone or below it.
func InZone(name, zone string) bool {
	return dns.IsSubDomain(Fqdn(zone), Fqdn(name))
}

// ValidZoneName checks a zone name: at least two labels, letters, digits and hyphens.
func ValidZoneName(name string) error {
	n := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	if n == "" || len(n) > 200 {
		return errors.New("der Zonenname fehlt oder ist zu lang")
	}
	labels := strings.Split(n, ".")
	if len(labels) < 2 {
		return errors.New("die Zone braucht mindestens zwei Teile, z. B. apps.example.de")
	}
	for _, l := range labels {
		if !validLabel(l, false) {
			return fmt.Errorf("ungültiger Namensteil %q", l)
		}
	}
	return nil
}

func validLabel(l string, allowSpecial bool) bool {
	if l == "" || len(l) > 63 {
		return false
	}
	if allowSpecial && (l == "*") {
		return true
	}
	for i, r := range l {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case r == '-' && i > 0 && i < len(l)-1:
		case r == '_' && allowSpecial:
		default:
			return false
		}
	}
	return true
}

// ValidRecordName checks a relative record name ("@", "*", "www", "_acme-challenge.git", "*.shop").
func ValidRecordName(name string) error {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "@" {
		return nil
	}
	if n == "" || len(n) > 200 || strings.HasSuffix(n, ".") {
		return errors.New("name: relativ zur Zone angeben, z. B. www oder @ für die Zone selbst")
	}
	for i, l := range strings.Split(n, ".") {
		if l == "*" && i != 0 {
			return errors.New("name: * nur ganz vorne")
		}
		if !validLabel(l, true) {
			return fmt.Errorf("name: ungültiger Teil %q", l)
		}
	}
	return nil
}

// ParseRecord turns a record into a dns.RR owned by zone.
func ParseRecord(r Record, zone string, defTTL uint32) (dns.RR, error) {
	t := strings.ToUpper(strings.TrimSpace(r.Type))
	if !slices.Contains(SupportedTypes, t) {
		return nil, fmt.Errorf("der Typ %s wird nicht unterstützt", r.Type)
	}
	ttl := r.TTL
	if ttl == 0 {
		ttl = defTTL
	}
	owner := Absolute(r.Name, zone)
	v := strings.TrimSpace(r.Value)
	if v == "" || len(v) > 2000 || strings.ContainsAny(v, "\n\r;") && t != "TXT" {
		return nil, errors.New("der Wert fehlt oder ist ungültig")
	}
	hdr := dns.RR_Header{Name: owner, Class: dns.ClassINET, Ttl: ttl}
	switch t {
	case "A":
		ip, err := netip.ParseAddr(v)
		if err != nil || !ip.Is4() {
			return nil, errors.New("für A ist eine IPv4-Adresse nötig")
		}
		hdr.Rrtype = dns.TypeA
		return &dns.A{Hdr: hdr, A: ip.AsSlice()}, nil
	case "AAAA":
		ip, err := netip.ParseAddr(v)
		if err != nil || !ip.Is6() || ip.Is4In6() {
			return nil, errors.New("für AAAA ist eine IPv6-Adresse nötig")
		}
		hdr.Rrtype = dns.TypeAAAA
		return &dns.AAAA{Hdr: hdr, AAAA: ip.AsSlice()}, nil
	case "CNAME", "NS":
		target := v
		if !strings.HasSuffix(target, ".") {
			target = Absolute(target, zone)
		}
		if _, ok := dns.IsDomainName(target); !ok {
			return nil, errors.New("das Ziel ist kein gültiger Name")
		}
		if t == "CNAME" {
			hdr.Rrtype = dns.TypeCNAME
			return &dns.CNAME{Hdr: hdr, Target: Fqdn(target)}, nil
		}
		hdr.Rrtype = dns.TypeNS
		return &dns.NS{Hdr: hdr, Ns: Fqdn(target)}, nil
	case "TXT":
		txt := splitTXT(v)
		total := 0
		for _, s := range txt {
			total += len(s)
		}
		if total == 0 || total > 2000 {
			return nil, errors.New("ein TXT-Wert hat 1 bis 2000 Zeichen")
		}
		hdr.Rrtype = dns.TypeTXT
		return &dns.TXT{Hdr: hdr, Txt: txt}, nil
	case "CAA":
		rr, err := dns.NewRR(fmt.Sprintf("%s %d IN CAA %s", owner, ttl, v))
		if err != nil || rr == nil {
			return nil, errors.New(`CAA: z. B. 0 issue "letsencrypt.org"`)
		}
		return rr, nil
	}
	return nil, errors.New("unbekannter Typ")
}

// splitTXT accepts either quoted strings ("a" "b") or plain text, which is
// cut into strings of at most 255 bytes.
func splitTXT(v string) []string {
	v = strings.TrimSpace(v)
	if strings.HasPrefix(v, `"`) {
		var out []string
		rest := v
		for {
			rest = strings.TrimSpace(rest)
			if !strings.HasPrefix(rest, `"`) {
				break
			}
			end := strings.Index(rest[1:], `"`)
			if end < 0 {
				break
			}
			out = append(out, rest[1:end+1])
			rest = rest[end+2:]
		}
		if len(out) > 0 && strings.TrimSpace(rest) == "" {
			var cut []string
			for _, s := range out {
				cut = append(cut, chunk(s)...)
			}
			return cut
		}
	}
	return chunk(v)
}

func chunk(s string) []string {
	if s == "" {
		return []string{""}
	}
	var out []string
	for len(s) > 255 {
		out = append(out, s[:255])
		s = s[255:]
	}
	return append(out, s)
}

// zoneData is a zone ready to answer from.
type zoneData struct {
	Zone
	origin string
	soa    *dns.SOA
	// rrs by owner and type.
	rrs map[string]map[uint16][]dns.RR
	// names holds every owner and every empty non-terminal.
	names map[string]bool
	// order keeps the owners sorted for transfers.
	order []string
}

func (z *zoneData) add(rr dns.RR) {
	h := rr.Header()
	h.Name = Fqdn(h.Name)
	if z.rrs[h.Name] == nil {
		z.rrs[h.Name] = map[uint16][]dns.RR{}
		z.order = append(z.order, h.Name)
	}
	for _, have := range z.rrs[h.Name][h.Rrtype] {
		if dns.IsDuplicate(have, rr) {
			return
		}
	}
	z.rrs[h.Name][h.Rrtype] = append(z.rrs[h.Name][h.Rrtype], rr)
	// Every name between the owner and the origin exists (ENT).
	for n := h.Name; n != z.origin && dns.IsSubDomain(z.origin, n); {
		z.names[n] = true
		i, end := dns.NextLabel(n, 0)
		if end {
			break
		}
		n = n[i:]
	}
}

// Problem is a record that could not be served.
type Problem struct {
	Record Record
	Err    error
}

// build prepares a zone for answering. Invalid records are left out and
// reported.
func build(z Zone) (*zoneData, []Problem) {
	origin := Fqdn(z.Name)
	ttl := z.TTL
	if ttl == 0 {
		ttl = 300
	}
	d := &zoneData{Zone: z, origin: origin, rrs: map[string]map[uint16][]dns.RR{}, names: map[string]bool{origin: true}}
	mname := origin
	if len(z.NS) > 0 {
		mname = Fqdn(z.NS[0])
	}
	d.soa = &dns.SOA{Hdr: dns.RR_Header{Name: origin, Rrtype: dns.TypeSOA, Class: dns.ClassINET, Ttl: ttl},
		Ns: mname, Mbox: "hostmaster." + origin, Serial: z.Serial, Refresh: 3600, Retry: 600, Expire: 1209600, Minttl: 60}
	d.add(d.soa)
	for _, ns := range z.NS {
		d.add(&dns.NS{Hdr: dns.RR_Header{Name: origin, Rrtype: dns.TypeNS, Class: dns.ClassINET, Ttl: ttl}, Ns: Fqdn(ns)})
	}
	for name, ips := range z.Glue {
		if !InZone(name, origin) {
			continue
		}
		for _, ip := range ips {
			if ip.Is4() {
				d.add(&dns.A{Hdr: dns.RR_Header{Name: Fqdn(name), Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: ttl}, A: ip.AsSlice()})
			} else {
				d.add(&dns.AAAA{Hdr: dns.RR_Header{Name: Fqdn(name), Rrtype: dns.TypeAAAA, Class: dns.ClassINET, Ttl: ttl}, AAAA: ip.AsSlice()})
			}
		}
	}
	var problems []Problem
	for _, r := range z.Records {
		rr, err := ParseRecord(r, origin, ttl)
		if err == nil && !InZone(rr.Header().Name, origin) {
			err = errors.New("der Name liegt außerhalb der Zone")
		}
		if err == nil && rr.Header().Rrtype == dns.TypeNS && rr.Header().Name == origin {
			err = errors.New("die NS der Zone selbst kommen aus den Einstellungen")
		}
		if err == nil {
			// CNAME cannot live next to other data (RFC 1034 3.6.2).
			own := d.rrs[rr.Header().Name]
			isCNAME := rr.Header().Rrtype == dns.TypeCNAME
			if own != nil && ((isCNAME && len(own) > 0) || (!isCNAME && len(own[dns.TypeCNAME]) > 0)) {
				err = errors.New("ein CNAME und andere Einträge mit demselben Namen schließen sich aus")
			}
		}
		if err != nil {
			problems = append(problems, Problem{Record: r, Err: err})
			continue
		}
		d.add(rr)
	}
	slices.Sort(d.order)
	return d, problems
}

// ContentHash fingerprints the data of a zone without its serial, so the
// caller can raise the serial only when something changed.
func ContentHash(z Zone) string {
	z.Serial = 0
	d, _ := build(z)
	var lines []string
	for _, n := range d.order {
		for _, list := range d.rrs[n] {
			for _, rr := range list {
				lines = append(lines, rr.String())
			}
		}
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

// Validate reports the records of z that would be left out.
func Validate(z Zone) []Problem {
	_, p := build(z)
	return p
}

// NextSerial returns the serial after cur in the YYYYMMDDnn scheme: today's
// first serial, or cur+1 when that is not larger.
func NextSerial(cur uint32, today string) uint32 {
	var base uint32
	_, _ = fmt.Sscanf(today+"00", "%d", &base)
	if base > cur {
		return base
	}
	return cur + 1
}
