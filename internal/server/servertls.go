package server

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/tlsserve"
)

var errNoTLSManager = errStatus(http.StatusServiceUnavailable, "unavailable", "HTTPS im Server ist in dieser Installation nicht verfügbar")

func (h *handlers) tlsState(ctx context.Context) (api.ServerTls, error) {
	m := h.opts.TLS
	st := m.Status(ctx)
	s := st.Settings
	if s.Mode == "" {
		s, _ = m.LoadSettings(ctx)
	}
	out := api.ServerTls{
		Settings: api.ServerTlsSettings{
			Mode: api.ServerTlsSettingsMode(s.Mode), HttpsPort: s.HTTPSPort, HttpPort: s.HTTPPort, Redirect: s.Redirect, Hsts: s.HSTS,
			CertSource: api.ServerTlsSettingsCertSource(s.CertSource), CertFile: s.CertFile, KeyFile: s.KeyFile,
			HasUploadedCertificate: s.CertPEM != "" && s.KeySealed != "",
			AcmeDomains:            nonNil(s.ACMEDomains), AcmeEmail: s.ACMEEmail,
			AcmeDirectory: api.ServerTlsSettingsAcmeDirectory(s.ACMEDirectory), AcmeDirectoryUrl: s.ACMEDirectoryURL,
		},
		ManagedByEnv:    st.ManagedByEnv,
		Active:          st.Active,
		Issuing:         st.Issuing,
		RenewBeforeDays: ptr(int(tlsserve.RenewBefore.Hours() / 24)),
		Listeners:       []api.ServerTlsListener{},
		History:         []api.ServerTlsEvent{},
	}
	if st.Error != "" {
		out.Error = ptr(st.Error)
	}
	for _, l := range st.Listeners {
		al := api.ServerTlsListener{Addr: l.Addr, Kind: api.ServerTlsListenerKind(l.Kind)}
		if l.Error != "" {
			al.Error = ptr(l.Error)
		}
		out.Listeners = append(out.Listeners, al)
	}
	if c := st.Certificate; c != nil {
		out.Certificate = &api.ServerTlsCertificate{Issuer: c.Issuer, Subject: c.Subject, NotBefore: c.NotBefore, NotAfter: c.NotAfter,
			Sans: nonNil(c.SANs), KeyType: c.KeyType, Sha256: c.SHA256, Serial: c.Serial, ChainPem: string(m.ChainPEM())}
	}
	if h.opts.Store != nil {
		events, err := h.opts.Store.ListTLSEvents(ctx, 8)
		if err != nil {
			return out, err
		}
		for _, e := range events {
			out.History = append(out.History, api.ServerTlsEvent{At: e.At, Kind: api.ServerTlsEventKind(e.Kind), Message: e.Message})
		}
	}
	return out, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (h *handlers) GetServerTLS(ctx context.Context, _ api.GetServerTLSRequestObject) (api.GetServerTLSResponseObject, error) {
	if _, err := require(ctx, auth.PermSettingsManage); err != nil {
		return nil, err
	}
	if h.opts.TLS == nil {
		return nil, errNoTLSManager
	}
	out, err := h.tlsState(ctx)
	if err != nil {
		return nil, err
	}
	return api.GetServerTLS200JSONResponse(out), nil
}

func (h *handlers) UpdateServerTLS(ctx context.Context, req api.UpdateServerTLSRequestObject) (api.UpdateServerTLSResponseObject, error) {
	if _, err := require(ctx, auth.PermSettingsManage); err != nil {
		return nil, err
	}
	m := h.opts.TLS
	if m == nil {
		return nil, errNoTLSManager
	}
	if m.ManagedByEnv() {
		return nil, errStatus(http.StatusConflict, "managed_by_env", "Die TLS-Einstellungen sind über CON10ER_TLS_MODE festgelegt und lassen sich hier nicht ändern")
	}
	b := req.Body
	prev, err := m.LoadSettings(ctx)
	if err != nil {
		return nil, err
	}
	s := prev
	s.Mode, s.HTTPSPort, s.HTTPPort, s.Redirect, s.HSTS = string(b.Mode), b.HttpsPort, b.HttpPort, b.Redirect, b.Hsts
	if b.CertSource != nil {
		s.CertSource = string(*b.CertSource)
	}
	if b.CertFile != nil {
		s.CertFile = *b.CertFile
	}
	if b.KeyFile != nil {
		s.KeyFile = *b.KeyFile
	}
	uploaded := false
	if b.CertificatePem != nil || b.PrivateKeyPem != nil {
		certPEM, keyPEM := strings.TrimSpace(deref(b.CertificatePem)), strings.TrimSpace(deref(b.PrivateKeyPem))
		if certPEM == "" || keyPEM == "" {
			return nil, badRequest("Bitte Zertifikatskette und privaten Schlüssel zusammen hochladen")
		}
		chain, err := tlsserve.ParseKeyPair([]byte(certPEM), []byte(keyPEM))
		if err != nil {
			return nil, badRequest(err.Error())
		}
		s.CertPEM, s.KeySealed, uploaded = chain, m.SealKey([]byte(keyPEM)), true
	}
	if b.AcmeDomains != nil {
		s.ACMEDomains = *b.AcmeDomains
	}
	if b.AcmeEmail != nil {
		s.ACMEEmail = *b.AcmeEmail
	}
	if b.AcmeDirectory != nil {
		s.ACMEDirectory = string(*b.AcmeDirectory)
	}
	if b.AcmeDirectoryUrl != nil {
		s.ACMEDirectoryURL = *b.AcmeDirectoryUrl
	}
	s.Normalize()
	if err := s.Validate(); err != nil {
		return nil, badRequest(err.Error())
	}
	details := map[string]any{"mode": s.Mode, "httpsPort": s.HTTPSPort, "httpPort": s.HTTPPort, "redirect": s.Redirect, "hsts": s.HSTS}
	if s.Mode == tlsserve.ModeACME {
		details["domains"] = s.ACMEDomains
		details["directory"] = s.DirectoryURL()
	}
	if s.Mode == tlsserve.ModeCustom {
		details["certSource"] = s.CertSource
		details["certificateUploaded"] = uploaded
	}
	if err := m.SaveSettings(ctx, s); err != nil {
		h.audit(ctx, auditEntry{Action: "tls.update", ResourceType: "server", ResourceName: "tls", Outcome: outcomeFailure,
			Details: map[string]any{"mode": s.Mode, "error": err.Error()}})
		return nil, errStatus(http.StatusConflict, "tls_failed", err.Error())
	}
	if uploaded && h.opts.Store != nil {
		_ = h.opts.Store.AddTLSEvent(ctx, store.TLSEvent{Kind: store.TLSEventUploaded, Message: "Eigenes Zertifikat hochgeladen"})
	}
	h.audit(ctx, auditEntry{Action: "tls.update", ResourceType: "server", ResourceName: "tls", Outcome: outcomeSuccess, Details: details})
	h.kickEdge() // the names of the certificate are names of CON10ER
	out, err := h.tlsState(ctx)
	if err != nil {
		return nil, err
	}
	return api.UpdateServerTLS200JSONResponse(out), nil
}

func (h *handlers) RenewServerTLS(ctx context.Context, _ api.RenewServerTLSRequestObject) (api.RenewServerTLSResponseObject, error) {
	if _, err := require(ctx, auth.PermSettingsManage); err != nil {
		return nil, err
	}
	m := h.opts.TLS
	if m == nil {
		return nil, errNoTLSManager
	}
	if s := m.Status(ctx).Settings; s.Mode != tlsserve.ModeACME {
		return nil, badRequest("Erneuern geht nur im Modus ACME")
	}
	err := m.Renew(ctx)
	outcome := outcomeSuccess
	details := map[string]any{}
	if err != nil {
		outcome, details["error"] = outcomeFailure, err.Error()
	}
	h.audit(ctx, auditEntry{Action: "tls.renew", ResourceType: "server", ResourceName: "tls", Outcome: outcome, Details: details})
	if err != nil {
		return nil, errStatus(http.StatusBadGateway, "renew_failed", err.Error())
	}
	out, err := h.tlsState(ctx)
	if err != nil {
		return nil, err
	}
	return api.RenewServerTLS200JSONResponse(out), nil
}

func (h *handlers) CheckServerTLSPort(ctx context.Context, req api.CheckServerTLSPortRequestObject) (api.CheckServerTLSPortResponseObject, error) {
	if _, err := require(ctx, auth.PermSettingsManage); err != nil {
		return nil, err
	}
	m := h.opts.TLS
	if m == nil {
		return nil, errNoTLSManager
	}
	s := tlsserve.Settings{Mode: tlsserve.ModeACME, ACMEDomains: req.Body.Domains, HTTPPort: 80, HTTPSPort: 8443}
	s.Normalize()
	if len(s.ACMEDomains) == 0 {
		return nil, badRequest("Bitte mindestens eine Domain angeben")
	}
	if err := s.Validate(); err != nil {
		return nil, badRequest(err.Error())
	}
	if err := m.CheckPort80(ctx, s.ACMEDomains); err != nil {
		var msg []string
		for _, e := range unwrapJoined(err) {
			msg = append(msg, e.Error())
		}
		return api.CheckServerTLSPort200JSONResponse{Ok: false, Message: strings.Join(msg, "; ")}, nil
	}
	return api.CheckServerTLSPort200JSONResponse{Ok: true, Message: "Port 80 erreicht diesen Server"}, nil
}

func unwrapJoined(err error) []error {
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		return j.Unwrap()
	}
	return []error{errors.Unwrap(err), err}[1:]
}
