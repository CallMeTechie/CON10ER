// Command con10er-relay is the relay for remote support ("Fernsupport",
// 0.6.0) at support.con10er.com. Installations dial in when their
// administrator grants remote support; the vendor's support staff come in
// with a short-lived token of the shop. The relay only forwards bytes and
// keeps its state in memory. See docs/fernsupport.md.
//
//	con10er-relay              run the relay (configured by environment)
//	con10er-relay keygen       create a key pair for the shop
//	con10er-relay sign …       sign a token (tests and diagnosis)
//	con10er-relay -version
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/callmetechie/con10er/internal/logging"
	"github.com/callmetechie/con10er/internal/relay"
	"github.com/callmetechie/con10er/internal/supportlink"
	"github.com/callmetechie/con10er/internal/version"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "keygen":
			os.Exit(keygen())
		case "sign":
			os.Exit(sign(os.Args[2:]))
		}
	}
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("con10er-relay", version.String())
		return
	}
	var level slog.Level
	_ = level.UnmarshalText([]byte(env("CON10ER_RELAY_LOG_LEVEL", "info")))
	log := logging.New(os.Stderr, env("CON10ER_RELAY_LOG_FORMAT", "json"), &level)
	if err := run(log); err != nil {
		log.Error("relay stopped", "error", err)
		os.Exit(1)
	}
}

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func config(log *slog.Logger) (relay.Config, string, error) {
	keys, err := supportlink.ParseKeys(os.Getenv("CON10ER_RELAY_SHOP_KEYS"))
	if err != nil {
		return relay.Config{}, "", fmt.Errorf("CON10ER_RELAY_SHOP_KEYS: %w", err)
	}
	if len(keys) == 0 {
		return relay.Config{}, "", errors.New("CON10ER_RELAY_SHOP_KEYS: at least one public key of the shop (ed25519:…) is required")
	}
	cfg := relay.Config{
		Domain:        strings.ToLower(env("CON10ER_RELAY_DOMAIN", "")),
		Scheme:        env("CON10ER_RELAY_SCHEME", "https"),
		Port:          env("CON10ER_RELAY_PUBLIC_PORT", ""),
		SessionDomain: strings.ToLower(env("CON10ER_RELAY_SESSION_DOMAIN", "")),
		Keys:          keys,
		Logger:        log,
	}
	if cfg.Domain == "" {
		return cfg, "", errors.New("CON10ER_RELAY_DOMAIN is required, e.g. support.con10er.com")
	}
	if cfg.Scheme != "https" && cfg.Scheme != "http" {
		return cfg, "", errors.New("CON10ER_RELAY_SCHEME: https or http")
	}
	if pool := env("CON10ER_RELAY_SESSION_POOL", ""); pool != "" {
		cfg.SessionPool = strings.FieldsFunc(pool, func(r rune) bool { return r == ',' || r == ' ' })
	}
	for _, p := range strings.FieldsFunc(env("CON10ER_RELAY_TRUSTED_PROXIES", ""), func(r rune) bool { return r == ',' || r == ' ' }) {
		pf, err := netip.ParsePrefix(p)
		if err != nil {
			return cfg, "", fmt.Errorf("CON10ER_RELAY_TRUSTED_PROXIES: %w", err)
		}
		cfg.TrustedProxies = append(cfg.TrustedProxies, pf)
	}
	if v := env("CON10ER_RELAY_MAX_INSTALLATIONS", ""); v != "" {
		if cfg.MaxInstallations, err = strconv.Atoi(v); err != nil {
			return cfg, "", fmt.Errorf("CON10ER_RELAY_MAX_INSTALLATIONS: %w", err)
		}
	}
	return cfg, env("CON10ER_RELAY_LISTEN", ":8080"), nil
}

func run(log *slog.Logger) error {
	cfg, listen, err := config(log)
	if err != nil {
		return err
	}
	r, err := relay.New(cfg)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go r.Run(ctx)
	srv := &http.Server{Addr: listen, Handler: r, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute,
		MaxHeaderBytes: 32 << 10}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	kids := make([]string, 0, len(cfg.Keys))
	for k := range cfg.Keys {
		kids = append(kids, k)
	}
	log.Info("relay listening", "listen", listen, "domain", cfg.Domain, "sessionDomain", cfg.SessionDomain,
		"sessionPool", len(cfg.SessionPool), "keys", kids, "version", version.Version)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(sctx)
}

func keygen() int {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println("# Public key (relay: CON10ER_RELAY_SHOP_KEYS, installations: CON10ER_SUPPORT_VENDOR_KEYS)")
	fmt.Println(supportlink.FormatPublicKey(pub))
	fmt.Println("# Key ID:", supportlink.KeyID(pub))
	fmt.Println("# Private key (only the shop, as a secret)")
	fmt.Println(supportlink.FormatPrivateKey(priv))
	return 0
}

func sign(args []string) int {
	fs := flag.NewFlagSet("sign", flag.ContinueOnError)
	scope := fs.String("scope", supportlink.ScopeConnect, "connect, list or assist")
	aud := fs.String("aud", "support.con10er.com", "audience: the relay's host name")
	email := fs.String("email", "", "e-mail address of the support person")
	name := fs.String("name", "", "name of the support person")
	code := fs.String("code", "", "support code (scopes connect and assist)")
	customer := fs.String("customer", "", "customer name (optional)")
	ttl := fs.Duration("ttl", 2*time.Minute, "lifetime, at most 5m (assist: at most 7 days)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	key, err := supportlink.ParsePrivateKey(os.Getenv("CON10ER_RELAY_SIGNING_KEY"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "CON10ER_RELAY_SIGNING_KEY:", err)
		return 2
	}
	jti := make([]byte, 16)
	_, _ = rand.Read(jti)
	now := time.Now()
	tok, err := supportlink.Sign(key, supportlink.Claims{Iss: supportlink.Issuer, Aud: *aud, Sub: *email, Name: *name, Scope: *scope,
		Code: *code, Customer: *customer, Iat: now.Unix(), Exp: now.Add(*ttl).Unix(), Jti: hex.EncodeToString(jti)})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(tok)
	return 0
}
