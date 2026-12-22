package gitsync

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/packfile"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/storage/memory"
	"golang.org/x/net/http/httpproxy"
	"golang.org/x/net/proxy"

	"github.com/callmetechie/con10er/internal/netguard"
)

// Git servers are chosen by users of a tenant and must not reach into the
// network of the server or fill its memory. Every connection of an
// operation goes through a guarded dialer that checks the address it
// connects to (also after redirects and DNS changes), and the operation has
// limits for what it receives and unpacks.

// Limits of one operation.
const (
	maxRefs     = 16 << 20  // list of branches and tags
	maxErrBody  = 4 << 10   // body of an error answer
	maxPack     = 100 << 20 // received objects, compressed
	maxUnpacked = 256 << 20 // the same objects unpacked
)

// ErrTooLarge is returned when a repository exceeds the limits.
var ErrTooLarge = fmt.Errorf("the repository is too large (at most %d MiB, %d MiB unpacked)", maxPack>>20, maxUnpacked>>20)

// ErrBusy is returned when an operation waited too long for others.
var ErrBusy = errors.New("too many Git operations at the same time, please try again")

type opKey struct{}

// op is a running operation.
type op struct {
	private  bool
	left     atomic.Int64 // bytes it may still receive
	tooLarge atomic.Bool
	blocked  atomic.Bool
	ssh      string // key in sshOps

	mu     sync.Mutex
	conns  []net.Conn
	closed bool
}

// begin starts an operation: it waits for a slot, so that a few clones at
// most use memory at the same time, and returns a context for go-git.
func (s Source) begin(ctx context.Context, timeout time.Duration, clone bool) (context.Context, *op, func(), error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	sl := &listSlots
	if clone {
		sl = &cloneSlots
	}
	release, err := sl.acquire(ctx, s.Group)
	if err != nil {
		cancel()
		return nil, nil, nil, err
	}
	o := &op{private: s.AllowPrivate}
	o.left.Store(maxRefs)
	if clone {
		o.left.Store(maxRefs + maxPack)
	}
	end := release
	if isSSH(s.URL) {
		o.ssh = fmt.Sprintf("op%d", opSeq.Add(1))
		sshOps.Store(o.ssh, o)
		stop := context.AfterFunc(ctx, o.close)
		end = func() {
			stop()
			sshOps.Delete(o.ssh)
			o.close()
			release()
		}
	}
	return context.WithValue(ctx, opKey{}, o), o, func() { cancel(); end() }, nil
}

func (o *op) close() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.closed = true
	for _, c := range o.conns {
		_ = c.Close()
	}
	o.conns = nil
}

func (o *op) take(n int) error {
	if o.left.Add(-int64(n)) < 0 {
		o.tooLarge.Store(true)
		return ErrTooLarge
	}
	return nil
}

// dial connects to a checked address.
func (o *op) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	d := &netguard.Dialer{Policy: netguard.Policy{AllowPrivate: o.private}}
	c, err := d.DialContext(ctx, network, addr)
	if errors.Is(err, netguard.ErrBlocked) {
		o.blocked.Store(true)
	}
	return c, err
}

// proxied checks a host that a proxy of the operator connects to.
func (o *op) proxied(ctx context.Context, host string) error {
	err := CheckHost(ctx, host, o.private)
	if errors.Is(err, ErrPrivateHost) {
		o.blocked.Store(true)
	}
	return err
}

// ---- slots ----

type slots struct {
	total    chan struct{}
	perGroup int
	mu       sync.Mutex
	groups   map[string]*group
}

type group struct {
	c     chan struct{}
	users int
}

var (
	cloneSlots = slots{total: make(chan struct{}, 4), perGroup: 2}
	listSlots  = slots{total: make(chan struct{}, 16), perGroup: 4}
	opSeq      atomic.Int64
)

func (s *slots) acquire(ctx context.Context, name string) (func(), error) {
	s.mu.Lock()
	g := s.groups[name]
	if g == nil {
		g = &group{c: make(chan struct{}, s.perGroup)}
		if s.groups == nil {
			s.groups = map[string]*group{}
		}
		s.groups[name] = g
	}
	g.users++
	s.mu.Unlock()
	leave := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if g.users--; g.users == 0 {
			delete(s.groups, name)
		}
	}
	// The group first: a group that waits for itself takes no slot of others.
	select {
	case g.c <- struct{}{}:
	case <-ctx.Done():
		leave()
		return nil, ErrBusy
	}
	select {
	case s.total <- struct{}{}:
	case <-ctx.Done():
		<-g.c
		leave()
		return nil, ErrBusy
	}
	return func() { <-s.total; <-g.c; leave() }, nil
}

// ---- HTTP ----

// guarded sends the HTTP requests of go-git. Without an operation in the
// context only public addresses are reachable.
type guarded struct{ public, private, proxy http.RoundTripper }

var httpGuard = newGuarded()

func newGuarded() *guarded {
	mk := func(allowPrivate bool) *http.Transport {
		none := &op{private: allowPrivate}
		return &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if o, ok := ctx.Value(opKey{}).(*op); ok && o.private == allowPrivate {
					return o.dial(ctx, network, addr)
				}
				return none.dial(ctx, network, addr)
			},
			ForceAttemptHTTP2: true, MaxIdleConns: 20, IdleConnTimeout: 30 * time.Second, TLSHandshakeTimeout: 10 * time.Second,
			MaxResponseHeaderBytes: 1 << 20,
		}
	}
	viaProxy := mk(true)
	viaProxy.DialContext = (&net.Dialer{Timeout: 10 * time.Second}).DialContext
	viaProxy.Proxy = envProxy
	return &guarded{public: mk(false), private: mk(true), proxy: viaProxy}
}

// envProxy is the proxy the operator set in the environment, read on every
// request (http.ProxyFromEnvironment keeps the first answer).
func envProxy(r *http.Request) (*url.URL, error) {
	return httpproxy.FromEnvironment().ProxyFunc()(r.URL)
}

func (g *guarded) RoundTrip(r *http.Request) (*http.Response, error) {
	o, ok := r.Context().Value(opKey{}).(*op)
	if !ok {
		o = &op{}
		o.left.Store(maxRefs)
	}
	res, err := g.do(r, o)
	if err != nil {
		return nil, err
	}
	switch {
	case res.StatusCode < 200 || res.StatusCode > 299:
		// go-git reads the whole body for its error.
		res.Body = &limitedBody{ReadCloser: res.Body, left: maxErrBody, cut: true}
	case strings.HasSuffix(r.URL.Path, "/info/refs"):
		res.Body = &limitedBody{ReadCloser: res.Body, left: maxRefs, op: o}
	default:
		res.Body = &limitedBody{ReadCloser: res.Body, left: maxPack, op: o}
	}
	return res, nil
}

// do sends r to an address o may reach.
func (g *guarded) do(r *http.Request, o *op) (*http.Response, error) {
	rt := g.public
	if o.private {
		rt = g.private
	}
	if p, err := envProxy(r); err != nil {
		return nil, err
	} else if p != nil {
		// The proxy connects, so only the name can be checked here.
		if err := o.proxied(r.Context(), r.URL.Hostname()); err != nil {
			return nil, err
		}
		rt = g.proxy
	}
	return rt.RoundTrip(r)
}

type limitedBody struct {
	io.ReadCloser
	left int
	cut  bool // end quietly instead of failing
	op   *op
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.left <= 0 && b.cut {
		return 0, io.EOF
	}
	if b.cut && len(p) > b.left {
		p = p[:b.left]
	}
	n, err := b.ReadCloser.Read(p)
	b.left -= n
	if b.cut {
		return n, err
	}
	if b.left < 0 {
		b.op.tooLarge.Store(true)
		return 0, ErrTooLarge
	}
	if terr := b.op.take(n); terr != nil {
		return 0, terr
	}
	return n, err
}

// ---- SSH ----

// sshScheme is the scheme of the "proxy" go-git gets for SSH. It is no
// proxy: go-git offers no other way to choose the dialer of a connection.
const sshScheme = "con10er-git"

var sshOps sync.Map // key → *op

func isSSH(raw string) bool {
	return strings.HasPrefix(raw, "ssh://") || !strings.Contains(raw, "://")
}

func (o *op) proxyOptions() transport.ProxyOptions {
	if o.ssh == "" {
		return transport.ProxyOptions{}
	}
	return transport.ProxyOptions{URL: sshScheme + "://" + o.ssh}
}

type sshDialer struct{ o *op }

func (d sshDialer) Dial(network, addr string) (net.Conn, error) {
	return d.DialContext(context.Background(), network, addr)
}

func (d sshDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	var (
		c   net.Conn
		err error
	)
	if os.Getenv("ALL_PROXY") != "" || os.Getenv("all_proxy") != "" {
		host, _, _ := net.SplitHostPort(addr)
		if err = d.o.proxied(ctx, host); err == nil {
			c, err = proxy.Dial(ctx, network, addr)
		}
	} else {
		c, err = d.o.dial(ctx, network, addr)
	}
	if err != nil {
		return nil, err
	}
	d.o.mu.Lock()
	defer d.o.mu.Unlock()
	if d.o.closed {
		_ = c.Close()
		return nil, context.Canceled
	}
	d.o.conns = append(d.o.conns, c)
	return &countedConn{Conn: c, o: d.o}, nil
}

type countedConn struct {
	net.Conn
	o *op
}

func (c *countedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if terr := c.o.take(n); terr != nil {
		_ = c.Conn.Close()
		return 0, terr
	}
	return n, err
}

func init() {
	c := githttp.NewClient(&http.Client{Transport: httpGuard})
	client.InstallProtocol("http", c)
	client.InstallProtocol("https", c)
	proxy.RegisterDialerType(sshScheme, func(u *url.URL, _ proxy.Dialer) (proxy.Dialer, error) {
		o, ok := sshOps.Load(u.Host)
		if !ok {
			return nil, errors.New("git operation is over")
		}
		return sshDialer{o.(*op)}, nil
	})
}

// ---- objects ----

// objects is the storage of a clone. It checks how large the objects of a
// pack are before any of them is unpacked into memory.
type objects struct {
	*memory.Storage
	o *op
}

func newObjects(o *op) *objects { return &objects{Storage: memory.NewStorage(), o: o} }

// PackfileWriter implements storer.PackfileWriter.
func (s *objects) PackfileWriter() (io.WriteCloser, error) { return &packWriter{s: s}, nil }

type packWriter struct {
	s   *objects
	buf bytes.Buffer
	err error
}

func (w *packWriter) Write(p []byte) (int, error) {
	if w.buf.Len()+len(p) > maxPack {
		w.s.o.tooLarge.Store(true)
		w.err = ErrTooLarge
		return 0, w.err
	}
	return w.buf.Write(p)
}

func (w *packWriter) Close() error {
	if w.err != nil || w.buf.Len() == 0 {
		return w.err
	}
	if err := checkPack(w.buf.Bytes(), maxUnpacked); err != nil {
		if errors.Is(err, ErrTooLarge) {
			w.s.o.tooLarge.Store(true)
		}
		return err
	}
	p, err := packfile.NewParserWithStorage(packfile.NewScanner(bytes.NewReader(w.buf.Bytes())), w.s.Storage)
	if err != nil {
		return err
	}
	_, err = p.Parse()
	return err
}

// checkPack adds up what the objects of a pack need in memory, reading them
// one after the other without keeping any.
func checkPack(pack []byte, limit int64) error {
	s := packfile.NewScanner(bytes.NewReader(pack))
	_, count, err := s.Header()
	if err != nil {
		return err
	}
	const perObject = 256 // bookkeeping
	var sum int64
	for range count {
		h, err := s.NextObjectHeader()
		if err != nil {
			return err
		}
		sum += perObject
		if h.Length < 0 || h.Length > limit-sum {
			return ErrTooLarge
		}
		sum += h.Length
		if h.Type != plumbing.OFSDeltaObject && h.Type != plumbing.REFDeltaObject {
			continue
		}
		// A delta names the size of its result at the start.
		var head prefix
		if _, _, err := s.NextObject(&head); err != nil {
			return err
		}
		_, n := binary.Uvarint(head.b)
		if n <= 0 {
			return packfile.ErrInvalidDelta
		}
		size, n := binary.Uvarint(head.b[n:])
		if n <= 0 {
			return packfile.ErrInvalidDelta
		}
		if size > uint64(limit-sum) { //nolint:gosec // sum never exceeds limit
			return ErrTooLarge
		}
		sum += int64(size) //nolint:gosec // checked above
	}
	return nil
}

// prefix keeps the first bytes written to it.
type prefix struct{ b []byte }

func (p *prefix) Write(b []byte) (int, error) {
	if k := 2*binary.MaxVarintLen64 - len(p.b); k > 0 {
		p.b = append(p.b, b[:min(k, len(b))]...)
	}
	return len(b), nil
}

// ---- cloning ----

// clone clones the branch or tag of s shallowly into memory.
func (s Source) clone(ctx context.Context, o *op, am transport.AuthMethod) (*git.Repository, error) {
	opts := &git.CloneOptions{URL: s.URL, Auth: am, Depth: 1, SingleBranch: true, Tags: git.NoTags, ProxyOptions: o.proxyOptions()}
	if s.Ref != "" {
		opts.ReferenceName = plumbing.NewBranchReferenceName(s.Ref)
	}
	repo, err := git.CloneContext(ctx, newObjects(o), nil, opts)
	if err != nil && s.Ref != "" && missingRef(err) {
		opts.ReferenceName = plumbing.NewTagReferenceName(s.Ref)
		repo, err = git.CloneContext(ctx, newObjects(o), nil, opts)
	}
	return repo, err
}

func missingRef(err error) bool {
	return errors.Is(err, plumbing.ErrReferenceNotFound) || strings.Contains(err.Error(), "couldn't find remote ref")
}

// cleanErr turns an error of go-git into one for people. It never repeats
// what the other side sent (body of an error answer, messages over SSH) nor
// credentials in URLs.
func cleanErr(err error, o *op, s Source) error {
	var (
		he  *githttp.Err
		dns *net.DNSError
		ope *net.OpError
		ue  *url.Error
		pue *plumbing.UnexpectedError
	)
	if errors.As(err, &pue) && pue.Err != nil {
		err = pue.Err
	}
	switch {
	case o != nil && o.blocked.Load(), errors.Is(err, netguard.ErrBlocked), errors.Is(err, ErrPrivateHost):
		return ErrPrivateHost
	case o != nil && o.tooLarge.Load(), errors.Is(err, ErrTooLarge):
		return ErrTooLarge
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("the Git server did not answer in time")
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, transport.ErrAuthenticationRequired), errors.Is(err, transport.ErrAuthorizationFailed):
		return errors.New("authentication failed")
	case errors.Is(err, transport.ErrRepositoryNotFound):
		return errors.New("repository not found")
	case errors.Is(err, transport.ErrEmptyRemoteRepository):
		return errors.New("the repository is empty")
	case missingRef(err):
		return fmt.Errorf("ref %q not found", s.Ref)
	case errors.As(err, &dns):
		return fmt.Errorf("host %s not found", dns.Name)
	case errors.As(err, &he):
		return fmt.Errorf("the Git server answered with status %d", he.StatusCode())
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, errHostKey.Error()):
		return errHostKey
	case strings.Contains(msg, "ssh: unable to authenticate"):
		return errors.New("authentication failed")
	case strings.Contains(msg, "x509: "), strings.Contains(msg, "tls: "):
		return errors.New("the certificate or the TLS connection of the Git server is not valid")
	case errors.As(err, &ope) && ope.Op == "dial":
		return fmt.Errorf("the Git server cannot be reached: %w", ope.Err)
	case errors.As(err, &ue) && ue.Timeout():
		return errors.New("the Git server did not answer in time")
	}
	return errors.New("the server did not answer like a Git server or closed the connection")
}
