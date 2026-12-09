package ldapauth

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"

	ber "github.com/go-asn1-ber/asn1-ber"
	"github.com/go-ldap/ldap/v3"
)

// wireServer is a tiny LDAPv3 server (bind, search, unbind) speaking the
// real protocol, so the default dialer and go-ldap encoding are exercised
// end to end. Searches are answered from a map keyed by "base filter".
type wireServer struct {
	ln        net.Listener
	passwords map[string]string
	results   map[string][]*ldap.Entry
	mu        sync.Mutex
	log       []string
}

func startWireServer(t *testing.T) *wireServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &wireServer{ln: ln, passwords: map[string]string{}, results: map[string][]*ldap.Entry{}}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	return s
}

func (s *wireServer) record(l string) {
	s.mu.Lock()
	s.log = append(s.log, l)
	s.mu.Unlock()
}

func (s *wireServer) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	for {
		p, err := ber.ReadPacket(c)
		if err != nil || len(p.Children) < 2 {
			return
		}
		id := p.Children[0].Value
		op := p.Children[1]
		switch op.Tag {
		case ldap.ApplicationBindRequest:
			dn := op.Children[1].Data.String()
			pw := op.Children[2].Data.String()
			s.record("bind " + dn)
			code := ldap.LDAPResultInvalidCredentials
			if want, ok := s.passwords[dn]; ok && pw != "" && pw == want {
				code = ldap.LDAPResultSuccess
			}
			s.write(c, id, result(ldap.ApplicationBindResponse, code))
		case ldap.ApplicationSearchRequest:
			base := op.Children[0].Data.String()
			filter, _ := ldap.DecompileFilter(op.Children[6])
			s.record("search " + base + " " + filter)
			for _, e := range s.results[base+" "+filter] {
				s.write(c, id, entryPacket(e))
			}
			s.write(c, id, result(ldap.ApplicationSearchResultDone, ldap.LDAPResultSuccess))
		case ldap.ApplicationUnbindRequest:
			return
		default:
			return
		}
	}
}

func (s *wireServer) write(c net.Conn, id any, op *ber.Packet) {
	msg := ber.NewSequence("LDAPMessage")
	msg.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagInteger, id, "id"))
	msg.AppendChild(op)
	_, _ = c.Write(msg.Bytes())
}

func result(app ber.Tag, code int) *ber.Packet {
	p := ber.Encode(ber.ClassApplication, ber.TypeConstructed, app, nil, "result")
	p.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagEnumerated, int64(code), "code"))
	p.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "", "matchedDN"))
	p.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "", "message"))
	return p
}

func entryPacket(e *ldap.Entry) *ber.Packet {
	p := ber.Encode(ber.ClassApplication, ber.TypeConstructed, ldap.ApplicationSearchResultEntry, nil, "entry")
	p.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, e.DN, "dn"))
	attrs := ber.NewSequence("attributes")
	for _, a := range e.Attributes {
		ap := ber.NewSequence("attribute")
		ap.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, a.Name, "type"))
		vals := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSet, nil, "vals")
		for _, v := range a.Values {
			vals.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, v, "val"))
		}
		ap.AppendChild(vals)
		attrs.AppendChild(ap)
	}
	p.AppendChild(attrs)
	return p
}

func TestWireProtocol(t *testing.T) {
	s := startWireServer(t)
	s.passwords[svcDN] = "svcpw"
	s.passwords[aliceDN] = "alicepw"
	s.results["ou=people,dc=example,dc=org (&(objectClass=person)(uid=alice))"] = []*ldap.Entry{
		ldap.NewEntry(aliceDN, map[string][]string{"uid": {"alice"}, "mail": {"alice@example.org"}, "cn": {"Alice"}}),
	}
	s.results["ou=groups,dc=example,dc=org (&(objectClass=groupOfNames)(member=uid=alice,ou=people,dc=example,dc=org))"] = []*ldap.Entry{
		ldap.NewEntry("cn=devs,ou=groups,dc=example,dc=org", map[string][]string{"cn": {"devs"}}),
	}
	cfg := baseConfig()
	cfg.URL, cfg.AllowPlaintext = "ldap://"+s.ln.Addr().String(), true
	a, err := New(cfg, WithNetDialer(&net.Dialer{}))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := a.TestConnection(ctx); err != nil {
		t.Fatal(err)
	}
	id, err := a.Authenticate(ctx, "alice", "alicepw")
	if err != nil {
		t.Fatal(err)
	}
	if id.DN != aliceDN || id.Email != "alice@example.org" || !slices.Equal(id.Groups, []string{"devs"}) {
		t.Fatalf("identity %+v", id)
	}
	if _, err := a.Authenticate(ctx, "alice", "wrong"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password: %v", err)
	}
	if _, err := a.Authenticate(ctx, "bob", "x"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !strings.Contains(strings.Join(s.log, "\n"), "bind "+aliceDN) {
		t.Fatalf("log: %v", s.log)
	}
}
