package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/imageupdate"
	"github.com/callmetechie/con10er/internal/labels"
	"github.com/callmetechie/con10er/internal/registryauth"
	"github.com/callmetechie/con10er/internal/store"
)

var errRegistryNotFound = errStatus(http.StatusNotFound, "not_found", "Registry-Zugangsdaten nicht gefunden")

// parseCA checks a PEM bundle and returns the expiry of its first certificate.
func parseCA(pemText string) (time.Time, error) {
	rest := []byte(pemText)
	var first *x509.Certificate
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			break
		}
		if b.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			return time.Time{}, fmt.Errorf("CA-Zertifikat: %w", err)
		}
		if first == nil {
			first = c
		}
	}
	if first == nil {
		return time.Time{}, errors.New("CA-Zertifikat: kein PEM-Zertifikat gefunden")
	}
	return first.NotAfter, nil
}

func toAPIRegistry(c store.RegistryCredential) api.RegistryCredential {
	l := c.Label
	if l == nil {
		l = []string{}
	}
	out := api.RegistryCredential{Id: c.ID, Host: c.Host, Username: c.Username, Description: nonEmpty(c.Description), UsePulls: c.UsePulls,
		UseScans: c.UseScans, Label: l, HasPassword: len(c.Secret) > 0, HasCa: c.CACert != "", CaName: nonEmpty(c.CAName),
		LastTestAt: c.LastTestAt, LastTestOk: c.LastTestOK, LastTestMessage: nonEmpty(c.LastTestMessage), CreatedBy: c.CreatedBy,
		UpdatedAt: c.UpdatedAt, UpdatedBy: nonEmpty(c.UpdatedBy)}
	if c.CACert != "" {
		if exp, err := parseCA(c.CACert); err == nil {
			out.CaExpiresAt = &exp
		}
	}
	return out
}

func (h *handlers) ListRegistryCredentials(ctx context.Context, _ api.ListRegistryCredentialsRequestObject) (api.ListRegistryCredentialsResponseObject, error) {
	if _, err := require(ctx, auth.PermRegistryManage); err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListRegistryCredentials(ctx)
	if err != nil {
		return nil, err
	}
	out := api.ListRegistryCredentials200JSONResponse{}
	for _, c := range list {
		out = append(out, toAPIRegistry(c))
	}
	return out, nil
}

// applyRegistryInput validates the input into c. The password is sealed
// when given; required reports whether it must be.
func (h *handlers) applyRegistryInput(c *store.RegistryCredential, in api.RegistryCredentialInput, required bool) error {
	host, err := registryauth.NormalizeHost(in.Host)
	if err != nil {
		return badRequest(err.Error())
	}
	user := strings.TrimSpace(in.Username)
	if user == "" || len(user) > 200 || strings.ContainsAny(user, "\r\n\x00") {
		return badRequest("Benutzer fehlt oder ist ungültig")
	}
	sel, err := labels.ParseSelector(deref(in.Label))
	if err != nil {
		return badRequest(err.Error())
	}
	c.Host, c.Username, c.Label = host, user, sel.Strings()
	c.Description = strings.TrimSpace(deref(in.Description))
	c.UsePulls, c.UseScans = in.UsePulls == nil || *in.UsePulls, in.UseScans == nil || *in.UseScans
	if pw := deref(in.Password); pw != "" {
		if h.opts.Secrets == nil {
			return errors.New("secret key not configured")
		}
		c.Secret, c.AAD = h.opts.Secrets.Seal([]byte(pw), store.VaultAAD(c.ID)), store.VaultAAD(c.ID)
	} else if required {
		return badRequest("Token oder Passwort fehlt")
	}
	if deref(in.ClearCa) {
		c.CACert, c.CAName = "", ""
	}
	if ca := strings.TrimSpace(deref(in.CaCert)); ca != "" {
		if _, err := parseCA(ca); err != nil {
			return badRequest(err.Error())
		}
		c.CACert, c.CAName = ca+"\n", strings.TrimSpace(deref(in.CaName))
		if c.CAName == "" {
			c.CAName = "ca.pem"
		}
	}
	return nil
}

func (h *handlers) CreateRegistryCredential(ctx context.Context, req api.CreateRegistryCredentialRequestObject) (api.CreateRegistryCredentialResponseObject, error) {
	if _, err := require(ctx, auth.PermRegistryManage); err != nil {
		return nil, err
	}
	now := time.Now()
	c := store.RegistryCredential{ID: uuid.NewString(), CreatedBy: actorName(ctx), CreatedAt: now, UpdatedAt: now}
	if err := h.applyRegistryInput(&c, *req.Body, true); err != nil {
		return nil, err
	}
	if err := h.opts.Store.CreateRegistryCredential(ctx, c); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errStatus(http.StatusConflict, "conflict", "Für diesen Registry-Host gibt es schon Zugangsdaten")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "registry.create", ResourceType: "registry_credential", ResourceID: c.ID, ResourceName: c.Host,
		Outcome: outcomeSuccess, Details: map[string]any{"username": c.Username, "label": c.Label, "pulls": c.UsePulls, "scans": c.UseScans}})
	return api.CreateRegistryCredential201JSONResponse(toAPIRegistry(c)), nil
}

func (h *handlers) UpdateRegistryCredential(ctx context.Context, req api.UpdateRegistryCredentialRequestObject) (api.UpdateRegistryCredentialResponseObject, error) {
	if _, err := require(ctx, auth.PermRegistryManage); err != nil {
		return nil, err
	}
	c, err := h.opts.Store.GetRegistryCredential(ctx, req.CredentialId)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errRegistryNotFound
		}
		return nil, err
	}
	old := c
	if err := h.applyRegistryInput(&c, *req.Body, false); err != nil {
		return nil, err
	}
	c.UpdatedBy, c.UpdatedAt = actorName(ctx), time.Now()
	if err := h.opts.Store.UpdateRegistryCredential(ctx, c); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errStatus(http.StatusConflict, "conflict", "Für diesen Registry-Host gibt es schon Zugangsdaten")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "registry.update", ResourceType: "registry_credential", ResourceID: c.ID, ResourceName: c.Host,
		Outcome: outcomeSuccess, Details: map[string]any{"username": c.Username, "label": c.Label, "pulls": c.UsePulls, "scans": c.UseScans,
			"secretChanged": deref(req.Body.Password) != "", "oldHost": old.Host, "caChanged": old.CACert != c.CACert}})
	return api.UpdateRegistryCredential200JSONResponse(toAPIRegistry(c)), nil
}

func (h *handlers) DeleteRegistryCredential(ctx context.Context, req api.DeleteRegistryCredentialRequestObject) (api.DeleteRegistryCredentialResponseObject, error) {
	if _, err := require(ctx, auth.PermRegistryManage); err != nil {
		return nil, err
	}
	c, err := h.opts.Store.GetRegistryCredential(ctx, req.CredentialId)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errRegistryNotFound
		}
		return nil, err
	}
	if err := h.opts.Store.DeleteRegistryCredential(ctx, c.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "registry.delete", ResourceType: "registry_credential", ResourceID: c.ID, ResourceName: c.Host,
		Outcome: outcomeSuccess})
	return api.DeleteRegistryCredential204Response{}, nil
}

// registryCheckerWithCA is the registry client, trusting an extra CA.
func (h *handlers) registryCheckerWithCA(caPEM string) *imageupdate.Checker {
	c := h.registryChecker()
	if caPEM == "" || h.opts.RegistryClient != nil {
		return c
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	pool.AppendCertsFromPEM([]byte(caPEM))
	if t, ok := c.Client.Transport.(*http.Transport); ok {
		t.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return c
}

func (h *handlers) TestRegistryCredential(ctx context.Context, req api.TestRegistryCredentialRequestObject) (api.TestRegistryCredentialResponseObject, error) {
	if _, err := require(ctx, auth.PermRegistryManage); err != nil {
		return nil, err
	}
	b := req.Body
	var (
		stored   *store.VaultEntry
		host     = deref(b.Host)
		username = strings.TrimSpace(deref(b.Username))
		password = deref(b.Password)
		ca       = strings.TrimSpace(deref(b.CaCert))
	)
	if id := deref(b.CredentialId); id != "" {
		e, err := h.opts.Store.GetVaultEntry(ctx, id)
		if err != nil || e.Kind != store.VaultRegistry {
			if err == nil || isStoreNotFound(err) {
				return nil, errRegistryNotFound
			}
			return nil, err
		}
		stored = &e
		if host == "" {
			host = e.Host
		}
		if username == "" {
			username = e.Username
		}
		if ca == "" {
			ca = e.CACert
		}
	}
	res, err := h.testRegistryLogin(ctx, host, username, password, ca, stored)
	if err != nil {
		return nil, err
	}
	outcome := outcomeSuccess
	if !res.Ok {
		outcome = "failure"
	}
	h.audit(ctx, auditEntry{Action: "registry.test", ResourceType: "registry_credential", ResourceID: deref(b.CredentialId), ResourceName: host,
		Outcome: outcome, Details: map[string]any{"message": res.Message}})
	return api.TestRegistryCredential200JSONResponse(res), nil
}

// testRegistryLogin logs in at a registry. Without a password the value of
// stored is used; the result is recorded on stored.
func (h *handlers) testRegistryLogin(ctx context.Context, host, username, password, ca string, stored *store.VaultEntry) (api.RegistryTestResult, error) {
	if password == "" && stored != nil {
		pw, err := h.openVault(*stored)
		if err != nil {
			return api.RegistryTestResult{}, err
		}
		password = string(pw)
		clear(pw)
	}
	host, err := registryauth.NormalizeHost(host)
	if err != nil {
		return api.RegistryTestResult{}, badRequest(err.Error())
	}
	if ca != "" {
		if _, err := parseCA(ca); err != nil {
			return api.RegistryTestResult{}, badRequest(err.Error())
		}
	}
	var creds *imageupdate.Credentials
	if username != "" || password != "" {
		creds = &imageupdate.Credentials{Username: username, Password: password}
	}
	tctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	reg := registryauth.Registry(host)
	now := time.Now().UTC()
	res := api.RegistryTestResult{Ok: true, Message: "Anmeldung an " + reg + " erfolgreich", TestedAt: now}
	if err := h.registryCheckerWithCA(ca).Login(tctx, reg, creds); err != nil {
		res.Ok = false
		switch {
		case errors.Is(err, imageupdate.ErrUnauthorized):
			res.Message = "401 Unauthorized von " + reg
		default:
			res.Message = truncate(fmt.Sprintf("Fehler bei %s: %s", reg, registryErrText(err)), 300)
		}
	}
	if stored != nil {
		if err := h.opts.Store.SetVaultTestResult(ctx, stored.ID, now, res.Ok, res.Message); err != nil {
			return res, err
		}
		outcome, reason := store.VaultOutcomeOK, ""
		if !res.Ok {
			outcome, reason = store.VaultOutcomeFailed, res.Message
		}
		name, detail := userActor(ctx)
		_ = h.opts.Store.AddVaultUsage(ctx, store.VaultUsage{TenantID: stored.TenantID, EntryID: stored.ID, ActorKind: "user",
			ActorName: name, ActorDetail: detail, Action: "Anmeldung getestet", Mode: "read", Target: reg, Outcome: outcome, Reason: reason}, 0)
	}
	return res, nil
}

// registryErrText shortens network errors of a login test.
func registryErrText(err error) string {
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return "Host nicht gefunden"
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "keine Antwort (Zeitüberschreitung)"
	}
	return err.Error()
}

// registryCredentials returns the decrypted registry entries of the tenant
// of a host.
func (h *handlers) registryCredentials(ctx context.Context, envID string) ([]registryauth.Credential, []string) {
	list, err := h.opts.Store.ListRegistryCredentialsForEnvironment(ctx, envID)
	if err != nil || len(list) == 0 || h.opts.Secrets == nil {
		return nil, nil
	}
	hl, err := h.opts.Store.GetHostLabels(ctx, envID)
	if err != nil {
		h.log.WarnContext(ctx, "host labels", "env", envID, "error", err)
	}
	out := make([]registryauth.Credential, 0, len(list))
	for _, c := range list {
		pw, err := h.opts.Secrets.Open(c.Secret, c.AAD)
		if err != nil {
			h.log.WarnContext(ctx, "registry secret cannot be decrypted", "registry", c.Host, "error", err)
			continue
		}
		out = append(out, registryauth.Credential{ID: c.ID, Host: c.Host, Username: c.Username, Password: string(pw),
			UsePulls: c.UsePulls, UseScans: c.UseScans, Label: c.Label})
	}
	return out, hl.Labels
}

// dockerConfigFor renders the registry logins for compose commands of a
// stack on a host (nil without matching credentials).
func (h *handlers) dockerConfigFor(ctx context.Context, envID string, images []string) []byte {
	creds, hostLabels := h.registryCredentials(ctx, envID)
	if len(creds) == 0 {
		return nil
	}
	m := registryauth.ForImages(creds, images, hostLabels, registryauth.ForPulls)
	if len(m) == 0 {
		return nil
	}
	for reg, c := range m {
		h.logRegistryUse(ctx, c.ID, "Image-Pull", reg)
	}
	return registryauth.DockerConfig(m)
}

// logRegistryUse notes in the usage log that a registry entry was used
// (at most hourly per kind of use).
func (h *handlers) logRegistryUse(ctx context.Context, id, action, target string) {
	err := h.opts.Store.AddVaultUsage(store.Unscoped(ctx), store.VaultUsage{EntryID: id, ActorKind: "system", ActorName: "CON10ER",
		ActorDetail: action, Action: "Für " + action + " eingesetzt", Mode: "read", Target: target, Outcome: store.VaultOutcomeOK}, vaultPollDedupe)
	if err != nil && !isStoreNotFound(err) {
		h.log.WarnContext(ctx, "vault usage log", "error", err)
	}
}

// pullAuthFor returns the X-Registry-Auth value for pulling ref on a host.
func (h *handlers) pullAuthFor(ctx context.Context, envID, ref string) string {
	creds, hostLabels := h.registryCredentials(ctx, envID)
	if c, ok := registryauth.Match(creds, ref, hostLabels, registryauth.ForPulls); ok {
		h.logRegistryUse(ctx, c.ID, "Image-Pull", registryauth.Registry(c.Host))
		return registryauth.PullAuth(c)
	}
	return ""
}

// scannerEnvFor returns registry credentials for a scanner container.
func (h *handlers) scannerEnvFor(ctx context.Context, envID, scanner, ref string) []string {
	creds, hostLabels := h.registryCredentials(ctx, envID)
	if c, ok := registryauth.Match(creds, ref, hostLabels, registryauth.ForScans); ok {
		h.logRegistryUse(ctx, c.ID, "Scan", registryauth.Registry(c.Host))
		return registryauth.ScannerEnv(scanner, c)
	}
	return nil
}

// registryCredsFor returns credentials for registry API calls (image update
// checks, tag lookups) of ref on a host, and the CA to trust.
func (h *handlers) registryCredsFor(ctx context.Context, envID, ref string) (*imageupdate.Credentials, string) {
	creds, hostLabels := h.registryCredentials(ctx, envID)
	c, ok := registryauth.Match(creds, ref, hostLabels, registryauth.ForPulls)
	if !ok {
		return nil, ""
	}
	ca := ""
	if sc, err := h.opts.Store.GetRegistryCredential(ctx, c.ID); err == nil {
		ca = sc.CACert
	}
	return &imageupdate.Credentials{Username: c.Username, Password: c.Password}, ca
}

// imagesOfServices returns the image of every service of a compose config
// (services that only build are left out), sorted by service.
func imagesOfServices(services map[string]json.RawMessage) []serviceImage {
	out := make([]serviceImage, 0, len(services))
	for name, raw := range services {
		img := composeImage(raw)
		if img != "" {
			out = append(out, serviceImage{Service: name, Image: img})
		}
	}
	slices.SortFunc(out, func(a, b serviceImage) int { return strings.Compare(a.Service, b.Service) })
	return out
}

type serviceImage struct {
	Service string
	Image   string
}
