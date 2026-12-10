// Package tlsserve runs the HTTP listeners of con10er-server: the plain
// listener (CON10ER_LISTEN) and, when HTTPS in the server is switched on, an
// HTTPS listener with an own certificate or one from ACME (Let's Encrypt)
// plus an HTTP listener for redirects and the HTTP-01 challenge. Changes
// restart only the HTTPS/HTTP listeners, in-process.
package tlsserve

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
)

// Modes.
const (
	ModeOff    = "off"
	ModeCustom = "custom"
	ModeACME   = "acme"
)

// Certificate sources of the custom mode.
const (
	SourceUpload = "upload"
	SourceFiles  = "files"
)

// ACME directories.
const (
	DirectoryProduction = "production"
	DirectoryStaging    = "staging"
	DirectoryCustom     = "custom"

	LetsEncryptProduction = "https://acme-v02.api.letsencrypt.org/directory"
	LetsEncryptStaging    = "https://acme-staging-v02.api.letsencrypt.org/directory"
)

// Settings is the TLS configuration, stored as JSON (settings key
// tls.settings) or given by environment variables.
type Settings struct {
	Mode      string `json:"mode"`
	HTTPSPort int    `json:"httpsPort"`
	// HTTPPort serves redirects and ACME challenges (0: none).
	HTTPPort int  `json:"httpPort"`
	Redirect bool `json:"redirect"`
	HSTS     bool `json:"hsts"`

	CertSource string `json:"certSource,omitempty"`
	CertFile   string `json:"certFile,omitempty"`
	KeyFile    string `json:"keyFile,omitempty"`
	// CertPEM is the uploaded chain; KeySealed the uploaded private key,
	// encrypted with the server's secret key (base64).
	CertPEM   string `json:"certPem,omitempty"`
	KeySealed string `json:"keySealed,omitempty"`

	ACMEDomains      []string `json:"acmeDomains,omitempty"`
	ACMEEmail        string   `json:"acmeEmail,omitempty"`
	ACMEDirectory    string   `json:"acmeDirectory,omitempty"`
	ACMEDirectoryURL string   `json:"acmeDirectoryUrl,omitempty"`
}

// Defaults returns the settings of a fresh installation: HTTPS off.
func Defaults() Settings {
	return Settings{Mode: ModeOff, HTTPSPort: 8443, HTTPPort: 80, Redirect: true, CertSource: SourceUpload,
		ACMEDirectory: DirectoryProduction}
}

// DirectoryURL returns the ACME directory URL.
func (s Settings) DirectoryURL() string {
	switch s.ACMEDirectory {
	case DirectoryStaging:
		return LetsEncryptStaging
	case DirectoryCustom:
		return s.ACMEDirectoryURL
	}
	return LetsEncryptProduction
}

var domainRE = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// Normalize trims and lower-cases fields and fills defaults.
func (s *Settings) Normalize() {
	s.Mode = strings.ToLower(strings.TrimSpace(s.Mode))
	if s.Mode == "" {
		s.Mode = ModeOff
	}
	if s.HTTPSPort == 0 {
		s.HTTPSPort = 8443
	}
	if s.CertSource == "" {
		s.CertSource = SourceUpload
	}
	if s.ACMEDirectory == "" {
		s.ACMEDirectory = DirectoryProduction
	}
	var doms []string
	for _, d := range s.ACMEDomains {
		d = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(d)), ".")
		if d != "" && !contains(doms, d) {
			doms = append(doms, d)
		}
	}
	s.ACMEDomains = doms
	s.ACMEEmail = strings.TrimSpace(s.ACMEEmail)
	s.ACMEDirectoryURL = strings.TrimSpace(s.ACMEDirectoryURL)
	s.CertFile, s.KeyFile = strings.TrimSpace(s.CertFile), strings.TrimSpace(s.KeyFile)
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// Validate checks the settings (German messages for the UI).
func (s Settings) Validate() error {
	var errs []error
	switch s.Mode {
	case ModeOff, ModeCustom, ModeACME:
	default:
		errs = append(errs, fmt.Errorf("unbekannter Modus %q", s.Mode))
	}
	if s.HTTPSPort < 1 || s.HTTPSPort > 65535 {
		errs = append(errs, errors.New("der HTTPS-Port muss zwischen 1 und 65535 liegen"))
	}
	if s.HTTPPort < 0 || s.HTTPPort > 65535 {
		errs = append(errs, errors.New("der HTTP-Port muss zwischen 0 und 65535 liegen"))
	}
	if s.HTTPPort != 0 && s.HTTPPort == s.HTTPSPort {
		errs = append(errs, errors.New("HTTP- und HTTPS-Port müssen verschieden sein"))
	}
	switch s.Mode {
	case ModeCustom:
		switch s.CertSource {
		case SourceUpload:
			if s.CertPEM == "" || s.KeySealed == "" {
				errs = append(errs, errors.New("bitte Zertifikatskette und privaten Schlüssel hochladen"))
			}
		case SourceFiles:
			if !strings.HasPrefix(s.CertFile, "/") || !strings.HasPrefix(s.KeyFile, "/") {
				errs = append(errs, errors.New("bitte absolute Pfade für Zertifikat und Schlüssel angeben"))
			}
		default:
			errs = append(errs, fmt.Errorf("unbekannte Zertifikatsquelle %q", s.CertSource))
		}
	case ModeACME:
		if len(s.ACMEDomains) == 0 {
			errs = append(errs, errors.New("mindestens eine Domain angeben"))
		}
		if len(s.ACMEDomains) > 20 {
			errs = append(errs, errors.New("höchstens 20 Domains"))
		}
		for _, d := range s.ACMEDomains {
			if !domainRE.MatchString(d) {
				errs = append(errs, fmt.Errorf("ungültige Domain %q (Wildcards gehen mit HTTP-01 nicht)", d))
			}
		}
		if s.ACMEEmail != "" {
			if a, err := mail.ParseAddress(s.ACMEEmail); err != nil || a.Address != s.ACMEEmail {
				errs = append(errs, errors.New("ungültige E-Mail-Adresse"))
			}
		}
		switch s.ACMEDirectory {
		case DirectoryProduction, DirectoryStaging:
		case DirectoryCustom:
			u, err := url.Parse(s.ACMEDirectoryURL)
			if err != nil || u.Scheme != "https" || u.Host == "" {
				errs = append(errs, errors.New("die eigene ACME-URL muss mit https:// beginnen"))
			}
		default:
			errs = append(errs, fmt.Errorf("unbekanntes ACME-Verzeichnis %q", s.ACMEDirectory))
		}
		if s.HTTPPort == 0 {
			errs = append(errs, errors.New("ACME mit HTTP-01 braucht einen HTTP-Port"))
		}
	}
	return errors.Join(errs...)
}

// ParseKeyPair checks an uploaded chain and key and returns the chain
// re-encoded (certificates only, leaf first).
func ParseKeyPair(certPEM, keyPEM []byte) (string, error) {
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return "", fmt.Errorf("das Zertifikat und der Schlüssel passen nicht zusammen oder sind kein PEM: %w", err)
	}
	var b strings.Builder
	for _, der := range pair.Certificate {
		if _, err := x509.ParseCertificate(der); err != nil {
			return "", fmt.Errorf("ungültiges Zertifikat: %w", err)
		}
		_ = pem.Encode(&b, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	return b.String(), nil
}
