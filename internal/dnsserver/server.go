package dnsserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/miekg/dns"
)

// Limits that keep the server from being useful for amplification.
const (
	// maxUDPSize caps UDP responses (DNS flag day 2020); larger answers are
	// truncated so the client asks again over TCP.
	maxUDPSize = 1232
	// maxTCPConns bounds simultaneous TCP connections.
	maxTCPConns = 256
	// maxUpdateRRs bounds the update section of one RFC 2136 message.
	maxUpdateRRs = 10
	// MaxACMERecords bounds the _acme-challenge TXT records per zone.
	MaxACMERecords = 50
)

// UpdateOp is one change of an RFC 2136 update, limited to TXT records of
// _acme-challenge names.
type UpdateOp struct {
	Name   string // FQDN
	Delete bool
	// Value is the TXT value to add or delete; "" with Delete removes all
	// TXT records of Name.
	Value string
	TTL   uint32
}

// TransferEvent describes a zone transfer that was served or refused.
type TransferEvent struct {
	Zone    string
	Client  netip.Addr
	Serial  uint32
	Allowed bool
	Reason  string
}

// Options configure the server.
type Options struct {
	// Addr is the listen address, e.g. ":53".
	Addr string
	Log  *slog.Logger
	// Update stores accepted RFC 2136 changes; nil refuses updates.
	Update func(ctx context.Context, zone string, ops []UpdateOp) error
	// OnTransfer is told about transfers (optional).
	OnTransfer func(TransferEvent)
	// RateLimit is the number of UDP responses per second per client
	// network (/24 for IPv4, /56 for IPv6); 0 means 50.
	RateLimit int
}

// Server answers authoritatively for its zones.
type Server struct {
	opts  Options
	log   *slog.Logger
	data  atomic.Pointer[snapshot]
	keys  *keyring
	rl    *rateLimiter
	extra sync.Map // FQDN -> ephemeral

	mu      sync.Mutex
	running bool
	lastErr error
	udp     *dns.Server
	tcp     *dns.Server
	addrs   []net.Addr
}

type snapshot struct {
	zones map[string]*zoneData
}

type ephemeral struct {
	txt     []string
	expires time.Time
}

// New returns a server without zones; call SetZones and Start.
func New(o Options) *Server {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.RateLimit <= 0 {
		o.RateLimit = 50
	}
	s := &Server{opts: o, log: o.Log, keys: &keyring{}, rl: newRateLimiter(o.RateLimit)}
	s.data.Store(&snapshot{zones: map[string]*zoneData{}})
	return s
}

// SetZones replaces the served zones and TSIG keys. Records that cannot be
// served are left out and returned per zone.
func (s *Server) SetZones(zones []Zone, keys []Key) map[string][]Problem {
	snap := &snapshot{zones: map[string]*zoneData{}}
	problems := map[string][]Problem{}
	for _, z := range zones {
		d, p := build(z)
		snap.zones[d.origin] = d
		if len(p) > 0 {
			problems[d.origin] = p
		}
	}
	s.keys.set(keys)
	s.data.Store(snap)
	return problems
}

// SOA returns the current SOA of zone (nil if not served).
func (s *Server) SOA(zone string) *dns.SOA {
	if d := s.data.Load().zones[Fqdn(zone)]; d != nil {
		return d.soa
	}
	return nil
}

// AddEphemeral serves a TXT record at name until it expires (used for the
// reachability test through public resolvers). name must lie in a served
// zone.
func (s *Server) AddEphemeral(name string, txt []string, ttl time.Duration) {
	// A character-string holds at most 255 bytes: longer values (the large
	// record of the TCP check) are cut, resolvers join them again.
	var cut []string
	for _, t := range txt {
		cut = append(cut, chunk(t)...)
	}
	s.extra.Store(Fqdn(name), ephemeral{txt: cut, expires: time.Now().Add(ttl)})
}

// Start listens on UDP and TCP. It returns the bind error (e.g. port in use
// or missing permission); the server keeps the error for Status.
func (s *Server) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return nil
	}
	var lc net.ListenConfig
	pc, err := lc.ListenPacket(context.Background(), "udp", s.opts.Addr)
	if err != nil {
		s.lastErr = err
		return err
	}
	ln, err := lc.Listen(context.Background(), "tcp", s.opts.Addr)
	if err != nil {
		_ = pc.Close()
		s.lastErr = err
		return err
	}
	tsig := &tsigProvider{keys: s.keys}
	accept := func(dh dns.Header) dns.MsgAcceptAction { return acceptMsg(dh) }
	s.udp = &dns.Server{PacketConn: pc, Handler: s, TsigProvider: tsig, MsgAcceptFunc: accept, UDPSize: dns.MaxMsgSize,
		MsgInvalidFunc: func([]byte, error) {}}
	s.tcp = &dns.Server{Listener: &limitListener{Listener: ln, sem: make(chan struct{}, maxTCPConns)}, Handler: s,
		TsigProvider: tsig, MsgAcceptFunc: accept, MaxTCPQueries: 100, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second,
		MsgInvalidFunc: func([]byte, error) {}}
	s.addrs = []net.Addr{pc.LocalAddr(), ln.Addr()}
	for _, srv := range []*dns.Server{s.udp, s.tcp} {
		go func(srv *dns.Server) {
			if err := srv.ActivateAndServe(); err != nil {
				s.log.Warn("dns server stopped", "error", err)
			}
		}(srv)
	}
	s.running, s.lastErr = true, nil
	s.log.Info("dns server listening", "addr", s.opts.Addr)
	return nil
}

// Stop closes the listeners.
func (s *Server) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.udp.ShutdownContext(ctx)
	_ = s.tcp.ShutdownContext(ctx)
	s.running = false
}

// Status reports whether the server listens, on which addresses, and the
// last bind error.
func (s *Server) Status() (running bool, addrs []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		for _, a := range s.addrs {
			addrs = append(addrs, a.Network()+" "+a.String())
		}
	}
	return s.running, addrs, s.lastErr
}

// LocalAddr returns the UDP address the server listens on ("" when stopped).
func (s *Server) LocalAddr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running || len(s.addrs) == 0 {
		return ""
	}
	return s.addrs[0].String()
}

// acceptMsg is DefaultMsgAcceptFunc with RFC 2136 updates allowed (bounded).
func acceptMsg(dh dns.Header) dns.MsgAcceptAction {
	if dh.Bits&(1<<15) != 0 { // response
		return dns.MsgIgnore
	}
	opcode := int(dh.Bits>>11) & 0xF
	switch opcode {
	case dns.OpcodeQuery, dns.OpcodeNotify:
		if dh.Qdcount != 1 || dh.Ancount > 1 || dh.Nscount > 1 || dh.Arcount > 2 {
			return dns.MsgReject
		}
	case dns.OpcodeUpdate:
		if dh.Qdcount != 1 || dh.Ancount > 4 || dh.Nscount > maxUpdateRRs || dh.Arcount > 2 {
			return dns.MsgReject
		}
	default:
		return dns.MsgRejectNotImplemented
	}
	return dns.MsgAccept
}

func remoteAddr(w dns.ResponseWriter) netip.Addr {
	if ap, err := netip.ParseAddrPort(w.RemoteAddr().String()); err == nil {
		return ap.Addr().Unmap()
	}
	return netip.Addr{}
}

func isUDP(w dns.ResponseWriter) bool {
	_, ok := w.RemoteAddr().(*net.UDPAddr)
	return ok
}

// ServeDNS implements dns.Handler.
func (s *Server) ServeDNS(w dns.ResponseWriter, r *dns.Msg) {
	udp := isUDP(w)
	if udp {
		switch s.rl.check(remoteAddr(w)) {
		case rlDrop:
			return
		case rlSlip:
			m := new(dns.Msg)
			m.SetReply(r)
			m.Truncated = true
			m.Question = r.Question
			_ = w.WriteMsg(m)
			return
		}
	}
	switch r.Opcode {
	case dns.OpcodeQuery:
		s.query(w, r, udp)
	case dns.OpcodeUpdate:
		s.update(w, r)
	default:
		s.reply(w, r, dns.RcodeNotImplemented)
	}
}

// reply sends an empty answer with rcode (never signed).
func (s *Server) reply(w dns.ResponseWriter, r *dns.Msg, rcode int) {
	m := new(dns.Msg)
	m.SetRcode(r, rcode)
	m.RecursionAvailable = false
	_ = w.WriteMsg(m)
}

// tsigOK reports whether r carries a valid signature by key.
func tsigOK(w dns.ResponseWriter, r *dns.Msg, key string) bool {
	t := r.IsTsig()
	return t != nil && w.TsigStatus() == nil && Fqdn(t.Hdr.Name) == Fqdn(key)
}

func (s *Server) zoneFor(name string) *zoneData {
	snap := s.data.Load()
	name = Fqdn(name)
	for {
		if d := snap.zones[name]; d != nil {
			return d
		}
		i, end := dns.NextLabel(name, 0)
		if end {
			return nil
		}
		name = name[i:]
	}
}

func (s *Server) query(w dns.ResponseWriter, r *dns.Msg, udp bool) {
	q := r.Question[0]
	if r.IsTsig() != nil && w.TsigStatus() != nil {
		// A bad signature gets NOTAUTH without answer data.
		s.reply(w, r, dns.RcodeNotAuth)
		return
	}
	if q.Qclass != dns.ClassINET {
		s.reply(w, r, dns.RcodeRefused)
		return
	}
	z := s.zoneFor(q.Name)
	if z == nil {
		// Not our zone: no recursion, no referral to the root.
		s.reply(w, r, dns.RcodeRefused)
		return
	}
	switch q.Qtype {
	case dns.TypeAXFR, dns.TypeIXFR:
		s.transfer(w, r, z, udp)
		return
	}
	m := new(dns.Msg)
	m.SetReply(r)
	m.Authoritative = true
	m.RecursionAvailable = false
	m.Compress = true
	s.answer(m, z, Fqdn(q.Name), q.Qtype)
	size := dns.MinMsgSize
	if opt := r.IsEdns0(); opt != nil {
		if opt.Version() != 0 {
			m.Answer, m.Ns, m.Extra = nil, nil, nil
			m.Rcode = dns.RcodeBadVers
		}
		size = max(int(opt.UDPSize()), dns.MinMsgSize)
		size = min(size, maxUDPSize)
		m.SetEdns0(uint16(size), false)
	}
	if udp {
		m.Truncate(size)
	}
	if t := r.IsTsig(); t != nil {
		m.SetTsig(t.Hdr.Name, t.Algorithm, 300, time.Now().Unix())
	}
	_ = w.WriteMsg(m)
}

// answer fills m with the authoritative answer for name/qtype in z.
func (s *Server) answer(m *dns.Msg, z *zoneData, name string, qtype uint16) {
	if v, ok := s.extra.Load(name); ok {
		e := v.(ephemeral)
		if time.Now().Before(e.expires) {
			if qtype == dns.TypeTXT || qtype == dns.TypeANY {
				m.Answer = append(m.Answer, &dns.TXT{Hdr: dns.RR_Header{Name: name, Rrtype: dns.TypeTXT, Class: dns.ClassINET, Ttl: 1}, Txt: e.txt})
			} else {
				m.Ns = append(m.Ns, negSOA(z))
			}
			return
		}
		s.extra.Delete(name)
	}
	set, exists := z.rrs[name]
	if !exists && !z.names[name] {
		// Wildcard (RFC 4592): closest encloser, then *.<encloser>.
		enc := name
		for enc != z.origin {
			i, _ := dns.NextLabel(enc, 0)
			enc = enc[i:]
			if z.rrs[enc] != nil || z.names[enc] {
				break
			}
		}
		if w, ok := z.rrs["*."+enc]; ok {
			set, exists = w, true
		}
	}
	if !exists {
		if z.names[name] {
			m.Ns = append(m.Ns, negSOA(z)) // empty non-terminal: NODATA
			return
		}
		m.Rcode = dns.RcodeNameError
		m.Ns = append(m.Ns, negSOA(z))
		return
	}
	synth := func(list []dns.RR) []dns.RR {
		out := make([]dns.RR, 0, len(list))
		for _, rr := range list {
			c := dns.Copy(rr)
			c.Header().Name = name
			out = append(out, c)
		}
		return out
	}
	if qtype == dns.TypeANY {
		// RFC 8482: one small synthesized record instead of everything.
		m.Answer = append(m.Answer, &dns.HINFO{Hdr: dns.RR_Header{Name: name, Rrtype: dns.TypeHINFO, Class: dns.ClassINET, Ttl: 3600},
			Cpu: "RFC8482"})
		return
	}
	if cn := set[dns.TypeCNAME]; len(cn) > 0 && qtype != dns.TypeCNAME {
		m.Answer = append(m.Answer, synth(cn)...)
		// Follow the chain inside the zone (bounded).
		target := cn[0].(*dns.CNAME).Target
		for range 8 {
			if !InZone(target, z.origin) {
				return
			}
			next := z.rrs[target]
			if next == nil {
				return
			}
			if c := next[dns.TypeCNAME]; len(c) > 0 {
				m.Answer = append(m.Answer, c...)
				target = c[0].(*dns.CNAME).Target
				continue
			}
			m.Answer = append(m.Answer, next[qtype]...)
			return
		}
		return
	}
	if name != z.origin && len(set[dns.TypeNS]) > 0 && qtype != dns.TypeDS {
		// Delegation below the zone: referral with glue.
		m.Authoritative = false
		m.Ns = append(m.Ns, set[dns.TypeNS]...)
		s.glue(m, z, set[dns.TypeNS])
		return
	}
	list := set[qtype]
	if len(list) == 0 {
		m.Ns = append(m.Ns, negSOA(z))
		return
	}
	m.Answer = append(m.Answer, synth(list)...)
	if qtype == dns.TypeNS {
		s.glue(m, z, list)
	}
}

// glue adds the addresses of in-zone name servers to the additional section.
func (s *Server) glue(m *dns.Msg, z *zoneData, ns []dns.RR) {
	for _, rr := range ns {
		target := rr.(*dns.NS).Ns
		if set := z.rrs[target]; set != nil {
			m.Extra = append(m.Extra, set[dns.TypeA]...)
			m.Extra = append(m.Extra, set[dns.TypeAAAA]...)
		}
	}
}

// negSOA is the SOA for negative answers: its TTL is the negative caching
// time (RFC 2308).
func negSOA(z *zoneData) dns.RR {
	c := dns.Copy(z.soa).(*dns.SOA)
	c.Hdr.Ttl = min(c.Hdr.Ttl, c.Minttl)
	return c
}

// transfer serves AXFR (and IXFR as a full transfer) over TCP to allowed
// clients.
func (s *Server) transfer(w dns.ResponseWriter, r *dns.Msg, z *zoneData, udp bool) {
	client := remoteAddr(w)
	ev := TransferEvent{Zone: strings.TrimSuffix(z.origin, "."), Client: client, Serial: z.soa.Serial}
	refuse := func(reason string, rcode int) {
		ev.Reason = reason
		s.log.Info("dns transfer refused", "zone", z.origin, "client", client.String(), "reason", reason)
		if s.opts.OnTransfer != nil {
			s.opts.OnTransfer(ev)
		}
		s.reply(w, r, rcode)
	}
	if Fqdn(r.Question[0].Name) != z.origin {
		refuse("not the zone apex", dns.RcodeNotAuth)
		return
	}
	if udp {
		if r.Question[0].Qtype == dns.TypeIXFR && s.allowedTransfer(w, r, z, client) == "" {
			// RFC 1995: answer IXFR over UDP with the SOA only.
			m := new(dns.Msg)
			m.SetReply(r)
			m.Authoritative = true
			m.Answer = []dns.RR{z.soa}
			if t := r.IsTsig(); t != nil {
				m.SetTsig(t.Hdr.Name, t.Algorithm, 300, time.Now().Unix())
			}
			_ = w.WriteMsg(m)
			return
		}
		refuse("transfer over UDP", dns.RcodeRefused)
		return
	}
	if reason := s.allowedTransfer(w, r, z, client); reason != "" {
		rcode := dns.RcodeRefused
		if r.IsTsig() != nil && w.TsigStatus() != nil {
			rcode = dns.RcodeNotAuth
		}
		refuse(reason, rcode)
		return
	}
	ch := make(chan *dns.Envelope)
	tr := new(dns.Transfer)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = tr.Out(w, r, ch)
	}()
	batch := []dns.RR{z.soa}
	flush := func() {
		ch <- &dns.Envelope{RR: batch}
		batch = nil
	}
	for _, n := range z.order {
		for t, list := range z.rrs[n] {
			if t == dns.TypeSOA {
				continue
			}
			for _, rr := range list {
				batch = append(batch, rr)
				if len(batch) >= 100 {
					flush()
				}
			}
		}
	}
	batch = append(batch, z.soa)
	flush()
	close(ch)
	wg.Wait()
	ev.Allowed = true
	s.log.Info("dns transfer served", "zone", z.origin, "client", client.String(), "serial", z.soa.Serial)
	if s.opts.OnTransfer != nil {
		s.opts.OnTransfer(ev)
	}
}

// allowedTransfer returns why a transfer is refused ("" = allowed).
func (s *Server) allowedTransfer(w dns.ResponseWriter, r *dns.Msg, z *zoneData, client netip.Addr) string {
	ok := false
	for _, p := range z.TransferFrom {
		if p.Contains(client) {
			ok = true
			break
		}
	}
	if !ok {
		return "address not allowed"
	}
	if z.TransferKey != "" && !tsigOK(w, r, z.TransferKey) {
		return "TSIG missing or invalid"
	}
	if t := r.IsTsig(); t != nil && w.TsigStatus() != nil {
		return "TSIG invalid"
	}
	return ""
}

// update applies an RFC 2136 update limited to _acme-challenge TXT records.
func (s *Server) update(w dns.ResponseWriter, r *dns.Msg) {
	q := r.Question[0]
	z := s.data.Load().zones[Fqdn(q.Name)]
	if z == nil || q.Qtype != dns.TypeSOA || q.Qclass != dns.ClassINET {
		s.reply(w, r, dns.RcodeNotAuth)
		return
	}
	if z.UpdateKey == "" || s.opts.Update == nil || !tsigOK(w, r, z.UpdateKey) {
		s.log.Info("dns update refused", "zone", z.origin, "client", remoteAddr(w).String(), "reason", "TSIG")
		s.reply(w, r, dns.RcodeRefused)
		return
	}
	ops, err := parseUpdate(r, z)
	if err != nil {
		s.log.Info("dns update refused", "zone", z.origin, "client", remoteAddr(w).String(), "reason", err.Error())
		s.signedReply(w, r, dns.RcodeRefused)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.opts.Update(ctx, strings.TrimSuffix(z.origin, "."), ops); err != nil {
		s.log.Warn("dns update failed", "zone", z.origin, "error", err)
		s.signedReply(w, r, dns.RcodeServerFailure)
		return
	}
	s.signedReply(w, r, dns.RcodeSuccess)
}

func (s *Server) signedReply(w dns.ResponseWriter, r *dns.Msg, rcode int) {
	m := new(dns.Msg)
	m.SetRcode(r, rcode)
	if t := r.IsTsig(); t != nil {
		m.SetTsig(t.Hdr.Name, t.Algorithm, 300, time.Now().Unix())
	}
	_ = w.WriteMsg(m)
}

// ErrUpdateNotAllowed is returned for updates outside the ACME scope.
var ErrUpdateNotAllowed = errors.New("only TXT records of _acme-challenge names may be changed")

// parseUpdate checks every change before anything is applied.
func parseUpdate(r *dns.Msg, z *zoneData) ([]UpdateOp, error) {
	if len(r.Answer) > 0 {
		return nil, errors.New("prerequisites are not supported")
	}
	if len(r.Ns) == 0 {
		return nil, errors.New("no changes")
	}
	var ops []UpdateOp
	for _, rr := range r.Ns {
		h := rr.Header()
		name := Fqdn(h.Name)
		if !InZone(name, z.origin) || !strings.HasPrefix(name, "_acme-challenge.") {
			return nil, ErrUpdateNotAllowed
		}
		switch h.Class {
		case dns.ClassINET:
			txt, ok := rr.(*dns.TXT)
			if !ok {
				return nil, ErrUpdateNotAllowed
			}
			v := strings.Join(txt.Txt, "")
			if len(v) == 0 || len(v) > 255 {
				return nil, errors.New("TXT value must be 1 to 255 bytes")
			}
			ops = append(ops, UpdateOp{Name: name, Value: v, TTL: min(max(h.Ttl, 1), 3600)})
		case dns.ClassANY:
			if h.Rrtype != dns.TypeTXT && h.Rrtype != dns.TypeANY || h.Rdlength != 0 {
				return nil, ErrUpdateNotAllowed
			}
			ops = append(ops, UpdateOp{Name: name, Delete: true})
		case dns.ClassNONE:
			txt, ok := rr.(*dns.TXT)
			if !ok {
				return nil, ErrUpdateNotAllowed
			}
			ops = append(ops, UpdateOp{Name: name, Delete: true, Value: strings.Join(txt.Txt, "")})
		default:
			return nil, ErrUpdateNotAllowed
		}
	}
	return ops, nil
}

// Notify tells the secondaries of zone that its serial changed. It returns
// the first error per target.
func (s *Server) Notify(ctx context.Context, zone string) map[string]error {
	d := s.data.Load().zones[Fqdn(zone)]
	out := map[string]error{}
	if d == nil {
		return out
	}
	for _, target := range d.Notify {
		addr := target
		if _, _, err := net.SplitHostPort(addr); err != nil {
			addr = net.JoinHostPort(addr, "53")
		}
		m := new(dns.Msg)
		m.SetNotify(d.origin)
		m.Answer = []dns.RR{d.soa}
		c := &dns.Client{Net: "udp", Timeout: 3 * time.Second, TsigProvider: &tsigProvider{keys: s.keys}}
		if d.TransferKey != "" {
			if k, ok := s.keys.get(d.TransferKey); ok {
				m.SetTsig(k.Name, k.Algorithm, 300, time.Now().Unix())
			}
		}
		var err error
		for range 3 {
			if ctx.Err() != nil {
				err = ctx.Err()
				break
			}
			var resp *dns.Msg
			resp, _, err = c.ExchangeContext(ctx, m, addr)
			if err == nil && resp.Rcode != dns.RcodeSuccess {
				err = fmt.Errorf("rcode %s", dns.RcodeToString[resp.Rcode])
			}
			if err == nil {
				break
			}
		}
		out[target] = err
	}
	return out
}

// limitListener bounds simultaneous TCP connections.
type limitListener struct {
	net.Listener
	sem chan struct{}
}

func (l *limitListener) Accept() (net.Conn, error) {
	l.sem <- struct{}{}
	c, err := l.Listener.Accept()
	if err != nil {
		<-l.sem
		return nil, err
	}
	return &limitConn{Conn: c, release: func() { <-l.sem }}, nil
}

type limitConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}
