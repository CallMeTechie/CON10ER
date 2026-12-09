// Package fakeldap is a tiny LDAPv3 server for tests. It speaks the real
// protocol for bind, search and unbind, so clients are exercised end to end.
// Binds succeed when the DN has the given password; searches are answered
// from a map keyed by "<base DN> <filter>" (filter as decompiled by go-ldap).
package fakeldap

import (
	"context"
	"net"
	"sync"

	ber "github.com/go-asn1-ber/asn1-ber"
	"github.com/go-ldap/ldap/v3"
)

// Server is a running fake directory.
type Server struct {
	ln net.Listener

	mu        sync.Mutex
	passwords map[string]string
	results   map[string][]*ldap.Entry
	log       []string
}

// Start listens on 127.0.0.1 with a random port. Close stops it.
func Start() (*Server, error) {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &Server{ln: ln, passwords: map[string]string{}, results: map[string][]*ldap.Entry{}}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	return s, nil
}

// Addr is the listen address (host:port).
func (s *Server) Addr() string { return s.ln.Addr().String() }

// URL is the ldap:// URL of the server.
func (s *Server) URL() string { return "ldap://" + s.Addr() }

// Close stops accepting connections.
func (s *Server) Close() error { return s.ln.Close() }

// SetPassword lets dn bind with password.
func (s *Server) SetPassword(dn, password string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.passwords[dn] = password
}

// SetResult answers searches with base and filter with entries.
func (s *Server) SetResult(base, filter string, entries ...*ldap.Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.results[base+" "+filter] = entries
}

// Log returns the operations seen so far ("bind <dn>", "search <base> <filter>").
func (s *Server) Log() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.log...)
}

func (s *Server) record(l string) {
	s.mu.Lock()
	s.log = append(s.log, l)
	s.mu.Unlock()
}

func (s *Server) serve(c net.Conn) {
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
			if len(op.Children) < 3 {
				return
			}
			dn := op.Children[1].Data.String()
			pw := op.Children[2].Data.String()
			s.record("bind " + dn)
			code := ldap.LDAPResultInvalidCredentials
			s.mu.Lock()
			want, ok := s.passwords[dn]
			s.mu.Unlock()
			if ok && pw != "" && pw == want {
				code = ldap.LDAPResultSuccess
			}
			write(c, id, result(ldap.ApplicationBindResponse, code))
		case ldap.ApplicationSearchRequest:
			if len(op.Children) < 7 {
				return
			}
			base := op.Children[0].Data.String()
			filter, _ := ldap.DecompileFilter(op.Children[6])
			s.record("search " + base + " " + filter)
			s.mu.Lock()
			entries := s.results[base+" "+filter]
			s.mu.Unlock()
			for _, e := range entries {
				write(c, id, entryPacket(e))
			}
			write(c, id, result(ldap.ApplicationSearchResultDone, ldap.LDAPResultSuccess))
		default:
			return
		}
	}
}

func write(c net.Conn, id any, op *ber.Packet) {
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
