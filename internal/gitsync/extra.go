package gitsync

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	gitconfig "github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/storage/memory"
	"golang.org/x/crypto/ssh"
)

// ErrPrivateHost is returned by CheckHost for hosts in private networks.
var ErrPrivateHost = errors.New("host resolves to a private, loopback or link-local address")

// HostOf returns the host name of a repository URL (https://, ssh://,
// scp-like git@host:path). file:// URLs have no host and return "".
func HostOf(raw string) (string, error) {
	if strings.HasPrefix(raw, "git@") && strings.Contains(raw, ":") && !strings.Contains(raw, "://") {
		h, _, _ := strings.Cut(strings.TrimPrefix(raw, "git@"), ":")
		if h == "" {
			return "", errors.New("missing host")
		}
		return h, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if u.Scheme == "file" {
		return "", nil
	}
	if u.Hostname() == "" {
		return "", errors.New("missing host")
	}
	return u.Hostname(), nil
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// PublicAddr reports whether a is a public unicast address.
func PublicAddr(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsValid() && a.IsGlobalUnicast() && !a.IsPrivate() && !cgnat.Contains(a)
}

// CheckHost rejects hosts that are, or resolve to, loopback, private,
// link-local or otherwise non-public addresses unless allowPrivate is set.
// This is an early check with a clear answer; the address is checked again
// when it is dialed (see guard.go).
func CheckHost(ctx context.Context, host string, allowPrivate bool) error {
	if allowPrivate || host == "" {
		return nil
	}
	host = strings.TrimSuffix(strings.Trim(host, "[]"), ".")
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return ErrPrivateHost
	}
	if a, err := netip.ParseAddr(host); err == nil {
		if !PublicAddr(a) {
			return ErrPrivateHost
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", host, err)
	}
	if len(addrs) == 0 {
		return fmt.Errorf("resolve %s: no addresses", host)
	}
	for _, a := range addrs {
		if !PublicAddr(a) {
			return ErrPrivateHost
		}
	}
	return nil
}

// CheckURL validates the URL and checks its host with CheckHost.
func CheckURL(ctx context.Context, raw string, allowFile, allowPrivate bool) error {
	if err := ValidateURL(raw, allowFile); err != nil {
		return err
	}
	h, err := HostOf(raw)
	if err != nil {
		return err
	}
	return CheckHost(ctx, h, allowPrivate)
}

// Head returns the commit a ref points to without fetching objects (like
// git ls-remote). An empty ref means the default branch (HEAD). Annotated
// tags are resolved to their commit.
func Head(ctx context.Context, s Source) (string, error) {
	am, err := auth(s.Credential)
	if err != nil {
		return "", err
	}
	ctx, o, end, err := s.begin(ctx, time.Minute, false)
	if err != nil {
		return "", err
	}
	defer end()
	rem := git.NewRemote(memory.NewStorage(), &gitconfig.RemoteConfig{Name: "origin", URLs: []string{s.URL}})
	refs, err := rem.ListContext(ctx, &git.ListOptions{Auth: am, PeelingOption: git.AppendPeeled, ProxyOptions: o.proxyOptions()})
	if err != nil {
		return "", cleanErr(err, o, s)
	}
	byName := map[string]*plumbing.Reference{}
	for _, r := range refs {
		byName[r.Name().String()] = r
	}
	resolve := func(name string) string {
		r := byName[name]
		for i := 0; r != nil && r.Type() == plumbing.SymbolicReference && i < 5; i++ {
			r = byName[r.Target().String()]
		}
		if r == nil {
			return ""
		}
		return r.Hash().String()
	}
	if s.Ref == "" {
		if h := resolve("HEAD"); h != "" {
			return h, nil
		}
		return "", errors.New("remote has no default branch")
	}
	if h := resolve(plumbing.NewBranchReferenceName(s.Ref).String()); h != "" {
		return h, nil
	}
	tag := plumbing.NewTagReferenceName(s.Ref).String()
	if h := resolve(tag + "^{}"); h != "" {
		return h, nil
	}
	if h := resolve(tag); h != "" {
		return h, nil
	}
	return "", fmt.Errorf("ref %q not found", s.Ref)
}

var errHostKey = errors.New("ssh host key does not match the pinned key")

// HostKeyCallback accepts the keys listed in spec (authorized_keys or
// known_hosts lines; comments and empty lines are ignored).
func HostKeyCallback(spec string) (ssh.HostKeyCallback, error) {
	keys, err := ParseHostKeys(spec)
	if err != nil {
		return nil, err
	}
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		for _, k := range keys {
			if bytes.Equal(k.Marshal(), key.Marshal()) {
				return nil
			}
		}
		return errHostKey
	}, nil
}

// ParseHostKeys parses pinned host keys (see HostKeyCallback).
func ParseHostKeys(spec string) ([]ssh.PublicKey, error) {
	var keys []ssh.PublicKey
	for _, line := range strings.Split(spec, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line)); err == nil {
			keys = append(keys, k)
			continue
		}
		_, _, k, _, _, err := ssh.ParseKnownHosts([]byte(line))
		if err != nil {
			return nil, fmt.Errorf("known host key: cannot parse %q", truncate(line, 40))
		}
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return nil, errors.New("known host key: no key found")
	}
	return keys, nil
}

// PublicKey returns the public key (authorized_keys format) and its SHA256
// fingerprint for a PEM-encoded private key without passphrase.
func PublicKey(privatePEM string) (authorized, fingerprint string, err error) {
	signer, err := ssh.ParsePrivateKey([]byte(privatePEM))
	if err != nil {
		var missing *ssh.PassphraseMissingError
		if errors.As(err, &missing) {
			return "", "", errors.New("ssh key: keys with passphrase are not supported")
		}
		return "", "", fmt.Errorf("ssh key: %w", err)
	}
	pub := signer.PublicKey()
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))), ssh.FingerprintSHA256(pub), nil
}

// GenerateKey creates an Ed25519 key pair. It returns the private key in
// OpenSSH PEM format, the public key (authorized_keys format, with comment)
// and its fingerprint.
func GenerateKey(comment string) (privatePEM, authorized, fingerprint string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", "", err
	}
	block, err := ssh.MarshalPrivateKey(priv, comment)
	if err != nil {
		return "", "", "", err
	}
	sp, err := ssh.NewPublicKey(pub)
	if err != nil {
		return "", "", "", err
	}
	authorized = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sp)))
	if comment != "" {
		authorized += " " + comment
	}
	return string(pem.EncodeToMemory(block)), authorized, ssh.FingerprintSHA256(sp), nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
