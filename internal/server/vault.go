package server

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"golang.org/x/crypto/ssh"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/compose"
	"github.com/callmetechie/con10er/internal/gitsync"
	"github.com/callmetechie/con10er/internal/labels"
	"github.com/callmetechie/con10er/internal/registryauth"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/vault"
)

// Tresor (0.5.0): credentials of a tenant with write-only values.
const (
	vaultUnusedAfter    = 60 * 24 * time.Hour  // "seit N Tagen ungenutzt"
	vaultExpiringWindow = 30                   // days; at least, or the reminder days
	vaultUsageRetention = 180 * 24 * time.Hour // usage log lines are kept this long
	vaultPollDedupe     = time.Hour            // Git polling and pulls log at most hourly
	eventVaultExpiring  = "vault.expiring"
	vaultFieldValue     = "value"
	vaultFieldUsername  = "username"
	vaultFieldPassword  = "password"
)

func init() {
	notificationEvents = append(notificationEvents,
		eventInfo{eventVaultExpiring, "Ein Eintrag im Tresor läuft bald ab (nach der eingestellten Erinnerung) oder ist abgelaufen", sevWarning})
}

var (
	errVaultNotFound = errStatus(http.StatusNotFound, "not_found", "Tresor-Eintrag nicht gefunden")
	// Product rule: a value the assistant may write with never goes into a container.
	errVaultWriteInStack = errStatus(http.StatusConflict, "vault_ai_write",
		"Einträge, mit denen die KI schreiben darf, lassen sich nicht in Stacks verwenden. Stell die KI-Nutzung auf „Aus“ oder „Nur lesen“ oder nimm einen anderen Eintrag.")
)

// vaultService uses entries server-side (see package vault).
func (h *handlers) vaultService() *vault.Service {
	s := &vault.Service{Store: h.opts.Store}
	if h.opts.Secrets != nil {
		s.Opener = h.opts.Secrets
	}
	return s
}

// openVault decrypts the value of an entry for internal use.
func (h *handlers) openVault(e store.VaultEntry) ([]byte, error) {
	if h.opts.Secrets == nil {
		return nil, errors.New("secret key not configured")
	}
	v, err := h.opts.Secrets.Open(e.Secret, e.AAD())
	if err != nil {
		return nil, fmt.Errorf("Tresor-Eintrag %s lässt sich nicht entschlüsseln (falscher CON10ER_SECRET_KEY?)", e.Name)
	}
	return v, nil
}

// vaultFieldValue returns the part of an entry a stack secret refers to.
func vaultField(e store.VaultEntry, field string, secret []byte) string {
	if field == vaultFieldUsername {
		return e.Username
	}
	return string(secret)
}

// hasUsername reports whether entries of a kind have a user name part.
func hasUsername(e store.VaultEntry) bool {
	switch e.Kind {
	case store.VaultUserPass, store.VaultRegistry:
		return true
	case store.VaultGit:
		return e.AuthMode != store.GitCredentialSSH
	}
	return false
}

// checkVaultField validates the field a stack secret takes from an entry.
func checkVaultField(e store.VaultEntry, field string) (string, error) {
	if field == "" {
		if hasUsername(e) {
			return vaultFieldPassword, nil
		}
		return vaultFieldValue, nil
	}
	switch field {
	case vaultFieldValue:
		return field, nil
	case vaultFieldUsername, vaultFieldPassword:
		if !hasUsername(e) {
			return "", badRequest("Dieser Eintrag hat keinen Benutzernamen – Feld „Wert“ verwenden")
		}
		if field == vaultFieldUsername && e.Username == "" {
			return "", badRequest("Der Eintrag hat keinen Benutzernamen")
		}
		return field, nil
	}
	return "", badRequest("Feld: value, username oder password")
}

func daysUntil(now, t time.Time) int {
	d := t.Sub(now).Hours() / 24
	if d >= 0 {
		return int(math.Ceil(d))
	}
	return int(math.Floor(d))
}

// vaultStatus derives the status of an entry: expired, expiring (within
// the reminder window, at least 30 days), unused (60 days without use and
// referred to nowhere) or ok.
func vaultStatus(e store.VaultEntry, now time.Time, referenced bool) (api.VaultStatus, *int, *int) {
	if e.ExpiresAt != nil {
		days := daysUntil(now, *e.ExpiresAt)
		if !now.Before(*e.ExpiresAt) {
			return "expired", &days, nil
		}
		if days <= max(e.RemindDays, vaultExpiringWindow) {
			return "expiring", &days, nil
		}
		return "ok", &days, nil
	}
	last := e.CreatedAt
	if e.LastUsedAt != nil && e.LastUsedAt.After(last) {
		last = *e.LastUsedAt
	}
	if !referenced && now.Sub(last) >= vaultUnusedAfter {
		d := int(now.Sub(last).Hours() / 24)
		return "unused", nil, &d
	}
	return "ok", nil, nil
}

func (h *handlers) toAPIVault(e store.VaultEntry, used api.VaultUsedBy, now time.Time) api.VaultEntry {
	referenced := len(used.Stacks) > 0 || len(used.GitSources) > 0 || used.Catalogs > 0 || used.ImagePulls
	status, days, unused := vaultStatus(e, now, referenced)
	t, l := e.Targets, e.HostLabel
	if t == nil {
		t = []string{}
	}
	if l == nil {
		l = []string{}
	}
	out := api.VaultEntry{Id: e.ID, Name: e.Name, Kind: api.VaultKind(e.Kind), Username: nonEmpty(e.Username), HasValue: len(e.Secret) > 0,
		PublicKey: nonEmpty(e.PublicKey), KnownHosts: nonEmpty(e.KnownHosts), Host: nonEmpty(e.Host), Description: nonEmpty(e.Description),
		Targets: t, AiAccess: api.VaultAIAccess(e.AIAccess), WriteNeedsApproval: e.WriteNeedsApproval, AiForBuiltin: e.AIForBuiltin,
		AiForMcp: e.AIForMCP, ExpiresAt: e.ExpiresAt, RemindDays: e.RemindDays, Status: status, DaysLeft: days, UnusedDays: unused,
		UsePulls: e.UsePulls, UseScans: e.UseScans, HostLabel: l, HasCa: e.CACert != "", CaName: nonEmpty(e.CAName),
		ValueChangedAt: e.ValueChangedAt, ValueChangedBy: nonEmpty(e.ValueChangedBy), LastUsedAt: e.LastUsedAt, CreatedBy: e.CreatedBy,
		CreatedAt: e.CreatedAt, UpdatedBy: nonEmpty(e.UpdatedBy), UpdatedAt: e.UpdatedAt, UsedBy: used}
	if e.Kind == store.VaultGit && e.AuthMode != "" {
		out.AuthMode = ptr(api.VaultEntryAuthMode(e.AuthMode))
	}
	if e.Origin != "" {
		out.Origin = ptr(api.VaultEntryOrigin(e.Origin))
	}
	if e.PublicKey != "" {
		if pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(e.PublicKey)); err == nil {
			out.Fingerprint = ptr(ssh.FingerprintSHA256(pk))
		}
	}
	if e.Kind == store.VaultRegistry {
		if e.LastTestAt != nil {
			out.LastTestAt, out.LastTestOk, out.LastTestMessage = e.LastTestAt, ptr(e.LastTestOK), nonEmpty(e.LastTestMessage)
		}
		if e.CACert != "" {
			if exp, err := parseCA(e.CACert); err == nil {
				out.CaExpiresAt = &exp
			}
		}
	}
	if out.UsedBy.Stacks == nil {
		out.UsedBy.Stacks = []string{}
	}
	if out.UsedBy.GitSources == nil {
		out.UsedBy.GitSources = []string{}
	}
	return out
}

// vaultUsedBy returns per entry where it is used, for the tenant of ctx.
func (h *handlers) vaultUsedBy(ctx context.Context, entries []store.VaultEntry) (map[string]api.VaultUsedBy, error) {
	out := map[string]api.VaultUsedBy{}
	refs, err := h.opts.Store.VaultSecretRefs(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, r := range refs {
		u := out[r.EntryID]
		if !slices.Contains(u.Stacks, r.StackName) {
			u.Stacks = append(u.Stacks, r.StackName)
		}
		out[r.EntryID] = u
	}
	git, err := h.opts.Store.VaultGitRefs(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, r := range git {
		u := out[r.EntryID]
		if r.Kind == "catalog" {
			u.Catalogs++
		} else {
			u.GitSources = append(u.GitSources, r.Name)
		}
		out[r.EntryID] = u
	}
	for _, e := range entries {
		if e.Kind == store.VaultRegistry && (e.UsePulls || e.UseScans) {
			u := out[e.ID]
			u.ImagePulls = true
			out[e.ID] = u
		}
	}
	return out, nil
}

func (h *handlers) vaultEntry(ctx context.Context, id string) (store.VaultEntry, error) {
	e, err := h.opts.Store.GetVaultEntry(ctx, id)
	if isStoreNotFound(err) {
		return e, errVaultNotFound
	}
	return e, err
}

func (h *handlers) apiVaultEntry(ctx context.Context, e store.VaultEntry) (api.VaultEntry, error) {
	used, err := h.vaultUsedBy(ctx, []store.VaultEntry{e})
	if err != nil {
		return api.VaultEntry{}, err
	}
	return h.toAPIVault(e, used[e.ID], time.Now()), nil
}

func (h *handlers) ListVault(ctx context.Context, _ api.ListVaultRequestObject) (api.ListVaultResponseObject, error) {
	if _, err := require(ctx, auth.PermVaultRead); err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListVaultEntries(ctx)
	if err != nil {
		return nil, err
	}
	used, err := h.vaultUsedBy(ctx, list)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := api.VaultOverview{Entries: make([]api.VaultEntry, 0, len(list)), Total: len(list)}
	for _, e := range list {
		a := h.toAPIVault(e, used[e.ID], now)
		out.Entries = append(out.Entries, a)
		if a.Status == "expiring" || a.Status == "expired" {
			out.ExpiringCount++
			if a.DaysLeft != nil && (out.NextExpiring == nil || *a.DaysLeft < out.NextExpiring.DaysLeft) {
				out.NextExpiring = &struct {
					DaysLeft int    `json:"daysLeft"`
					Name     string `json:"name"`
				}{DaysLeft: *a.DaysLeft, Name: e.Name}
			}
		}
		if e.AIAccess == store.VaultAIRead || e.AIAccess == store.VaultAIWrite {
			out.AiCount++
			if e.AIAccess == store.VaultAIWrite {
				out.AiWriteCount++
			}
		}
		if e.Origin != "" {
			out.TakenOver++
		}
	}
	y, m, d := now.Date()
	if out.UsesToday, err = h.opts.Store.CountVaultUsageSince(ctx, time.Date(y, m, d, 0, 0, 0, 0, now.Location())); err != nil {
		return nil, err
	}
	return api.ListVault200JSONResponse(out), nil
}

func (h *handlers) GetVaultEntry(ctx context.Context, req api.GetVaultEntryRequestObject) (api.GetVaultEntryResponseObject, error) {
	if _, err := require(ctx, auth.PermVaultRead); err != nil {
		return nil, err
	}
	e, err := h.vaultEntry(ctx, req.EntryId)
	if err != nil {
		return nil, err
	}
	a, err := h.apiVaultEntry(ctx, e)
	if err != nil {
		return nil, err
	}
	return api.GetVaultEntry200JSONResponse(a), nil
}

var vaultKinds = []string{store.VaultToken, store.VaultUserPass, store.VaultSSH, store.VaultRegistry, store.VaultGit, store.VaultSecret}

func validLine(s string, n int) bool { return len(s) <= n && !strings.ContainsAny(s, "\r\n\x00") }

// applyVaultInput checks the input and applies it to e. It returns the
// names of the changed fields and whether a new value was set.
func (h *handlers) applyVaultInput(e *store.VaultEntry, in api.VaultEntryInput, create bool, by string, now time.Time) ([]string, bool, error) {
	var changed []string
	mark := func(f string) { changed = append(changed, f) }
	if create {
		if in.Kind == nil || !slices.Contains(vaultKinds, string(*in.Kind)) {
			return nil, false, badRequest("Art fehlt oder ist unbekannt")
		}
		e.Kind = string(*in.Kind)
		if e.Kind == store.VaultGit {
			e.AuthMode = store.GitCredentialHTTPS
		}
	} else if in.Kind != nil && string(*in.Kind) != e.Kind {
		return nil, false, badRequest("Die Art eines Eintrags lässt sich nicht ändern – leg dafür einen neuen Eintrag an")
	}
	oldMode := e.AuthMode
	if in.AuthMode != nil {
		if e.Kind != store.VaultGit {
			return nil, false, badRequest("„Anmeldung per“ gibt es nur bei Git-Zugängen")
		}
		if e.AuthMode != string(*in.AuthMode) {
			e.AuthMode = string(*in.AuthMode)
			mark("authMode")
		}
	}
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" || len(n) > 100 || !validLine(n, 100) {
			return nil, false, badRequest("Name: 1 bis 100 Zeichen")
		}
		if n != e.Name {
			e.Name = n
			mark("name")
		}
	} else if create {
		return nil, false, badRequest("Name fehlt")
	}
	if in.Username != nil {
		u := strings.TrimSpace(*in.Username)
		if !validLine(u, 255) {
			return nil, false, badRequest("Benutzername ist ungültig oder zu lang")
		}
		if u != e.Username {
			e.Username = u
			mark("username")
		}
	}
	if in.Description != nil {
		d := strings.TrimSpace(*in.Description)
		if len(d) > 1000 || strings.ContainsRune(d, 0) {
			return nil, false, badRequest("Zweck: höchstens 1000 Zeichen")
		}
		if d != e.Description {
			e.Description = d
			mark("description")
		}
	}
	if in.Targets != nil {
		var ts []string
		for _, t := range *in.Targets {
			n, err := vault.NormalizeTarget(t)
			if err != nil {
				return nil, false, badRequest(err.Error())
			}
			if !slices.Contains(ts, n) {
				ts = append(ts, n)
			}
		}
		if len(ts) > 50 {
			return nil, false, badRequest("Höchstens 50 Ziele")
		}
		if !slices.Equal(ts, e.Targets) {
			e.Targets = ts
			mark("targets")
		}
	}
	if in.AiAccess != nil {
		a := string(*in.AiAccess)
		if a != store.VaultAIOff && a != store.VaultAIRead && a != store.VaultAIWrite {
			return nil, false, badRequest("KI-Nutzung: off, read oder write")
		}
		if a != e.AIAccess {
			e.AIAccess = a
			mark("aiAccess")
		}
	} else if create {
		e.AIAccess = store.VaultAIOff
	}
	setBool := func(dst *bool, v *bool, name string, def bool) {
		switch {
		case v != nil && *v != *dst:
			*dst = *v
			mark(name)
		case v == nil && create:
			*dst = def
		}
	}
	setBool(&e.WriteNeedsApproval, in.WriteNeedsApproval, "writeNeedsApproval", true)
	setBool(&e.AIForBuiltin, in.AiForBuiltin, "aiForBuiltin", true)
	setBool(&e.AIForMCP, in.AiForMcp, "aiForMcp", true)
	switch {
	case deref(in.ClearExpiry):
		if e.ExpiresAt != nil {
			e.ExpiresAt, e.ExpiryNotifiedAt = nil, nil
			mark("expiresAt")
		}
	case in.ExpiresAt != nil:
		t := in.ExpiresAt.UTC()
		if e.ExpiresAt == nil || !e.ExpiresAt.Equal(t) {
			e.ExpiresAt, e.ExpiryNotifiedAt = &t, nil
			mark("expiresAt")
		}
	}
	if in.RemindDays != nil {
		if *in.RemindDays < 0 || *in.RemindDays > 365 {
			return nil, false, badRequest("Erinnerung: 0 bis 365 Tage vorher")
		}
		if *in.RemindDays != e.RemindDays {
			e.RemindDays, e.ExpiryNotifiedAt = *in.RemindDays, nil
			mark("remindDays")
		}
	}
	// Registry settings.
	if e.Kind == store.VaultRegistry {
		if in.Host != nil || create {
			host, err := registryauth.NormalizeHost(deref(in.Host))
			if err != nil {
				return nil, false, badRequest("Registry: " + err.Error())
			}
			if host != e.Host {
				e.Host = host
				mark("host")
			}
		}
		setBool(&e.UsePulls, in.UsePulls, "usePulls", true)
		setBool(&e.UseScans, in.UseScans, "useScans", true)
		if in.HostLabel != nil {
			sel, err := labels.ParseSelector(*in.HostLabel)
			if err != nil {
				return nil, false, badRequest(err.Error())
			}
			if l := sel.Strings(); !slices.Equal(l, e.HostLabel) {
				e.HostLabel = l
				mark("hostLabel")
			}
		}
		if deref(in.ClearCa) && e.CACert != "" {
			e.CACert, e.CAName = "", ""
			mark("ca")
		}
		if ca := strings.TrimSpace(deref(in.CaCert)); ca != "" {
			if _, err := parseCA(ca); err != nil {
				return nil, false, badRequest(err.Error())
			}
			e.CACert, e.CAName = ca+"\n", strings.TrimSpace(deref(in.CaName))
			if e.CAName == "" {
				e.CAName = "ca.pem"
			}
			mark("ca")
		}
		if create && e.Username == "" {
			return nil, false, badRequest("Benutzer fehlt (bei Tokens oft beliebig, z. B. der Kontoname)")
		}
	} else if in.Host != nil || in.HostLabel != nil || in.CaCert != nil {
		return nil, false, badRequest("Registry-Einstellungen gibt es nur bei Registry-Zugängen")
	}
	isSSH := e.Kind == store.VaultSSH || (e.Kind == store.VaultGit && e.AuthMode == store.GitCredentialSSH)
	if in.KnownHosts != nil {
		k := strings.TrimSpace(*in.KnownHosts)
		if k != "" {
			if !isSSH {
				return nil, false, badRequest("Host-Schlüssel gibt es nur für SSH")
			}
			if len(k) > 65536 {
				return nil, false, badRequest("Host-Schlüssel sind zu lang")
			}
			if _, err := gitsync.ParseHostKeys(k); err != nil {
				return nil, false, badRequest(err.Error())
			}
		}
		if k != e.KnownHosts {
			e.KnownHosts = k
			mark("knownHosts")
		}
	}
	if e.Kind == store.VaultUserPass && create && e.Username == "" {
		return nil, false, badRequest("Benutzername fehlt")
	}
	// The value.
	value, gen := deref(in.Value), deref(in.GenerateKey)
	if gen && !isSSH {
		return nil, false, badRequest("Schlüssel erzeugen gibt es nur für SSH")
	}
	if value == "" && !gen {
		if create {
			return nil, false, badRequest("Wert fehlt")
		}
		if oldMode != e.AuthMode {
			return nil, false, badRequest("Beim Wechsel der Anmeldung braucht es einen neuen Wert")
		}
		return changed, false, nil
	}
	if err := h.setVaultValue(e, value, gen, by, now); err != nil {
		return nil, false, err
	}
	return append(changed, "value"), true, nil
}

// setVaultValue seals a new value into e (SSH: checks the private key or
// generates a key pair and keeps the public key).
func (h *handlers) setVaultValue(e *store.VaultEntry, value string, generate bool, by string, now time.Time) error {
	if h.opts.Secrets == nil {
		return errSecretsMissing
	}
	if len(value) > 65536 {
		return badRequest("Wert ist zu lang")
	}
	isSSH := e.Kind == store.VaultSSH || (e.Kind == store.VaultGit && e.AuthMode == store.GitCredentialSSH)
	switch {
	case isSSH && generate:
		priv, pub, _, err := gitsync.GenerateKey("con10er-" + e.Name)
		if err != nil {
			return err
		}
		value, e.PublicKey = priv, pub
	case isSSH:
		pub, _, err := gitsync.PublicKey(value)
		if err != nil {
			return badRequest(err.Error())
		}
		e.PublicKey = pub
	default:
		if strings.TrimSpace(value) == "" {
			return badRequest("Wert fehlt")
		}
		e.PublicKey = ""
	}
	e.Secret, e.SealAAD = h.opts.Secrets.Seal([]byte(value), store.VaultAAD(e.ID)), ""
	e.ValueHash = h.opts.Secrets.Digest([]byte(value))
	e.ValueChangedAt, e.ValueChangedBy = now, by
	return nil
}

func vaultConflict(err error) error {
	if errors.Is(err, store.ErrConflict) {
		return errStatus(http.StatusConflict, "conflict", "Einen Eintrag mit diesem Namen (oder für diese Registry) gibt es schon")
	}
	return err
}

// logVaultManage writes a management line to the usage log.
func (h *handlers) logVaultManage(ctx context.Context, e store.VaultEntry, action, reason string) {
	name, detail := userActor(ctx)
	err := h.opts.Store.AddVaultUsage(ctx, store.VaultUsage{TenantID: e.TenantID, EntryID: e.ID, ActorKind: vault.ActorUser,
		ActorName: name, ActorDetail: detail, Action: action, Mode: vault.ModeManage, Outcome: store.VaultOutcomeOK, Reason: reason}, 0)
	if err != nil {
		h.log.WarnContext(ctx, "vault usage log", "error", err)
	}
}

// userActor returns how a person appears in the usage log: display name
// (or user name) and, below it, the role (or user name).
func userActor(ctx context.Context) (string, string) {
	p, ok := principalFrom(ctx)
	if !ok {
		return actorName(ctx), ""
	}
	name, detail := p.User.Username, ""
	if p.User.DisplayName != "" {
		name = p.User.DisplayName
	}
	if r := p.User.Role; r != "" {
		detail = strings.ToUpper(r[:1]) + r[1:]
	} else if name != p.User.Username {
		detail = p.User.Username
	}
	return name, detail
}

func (h *handlers) CreateVaultEntry(ctx context.Context, req api.CreateVaultEntryRequestObject) (api.CreateVaultEntryResponseObject, error) {
	p, err := require(ctx, auth.PermVaultManage)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	e := store.VaultEntry{ID: uuid.NewString(), CreatedBy: p.User.Username, CreatedAt: now, UpdatedBy: p.User.Username, UpdatedAt: now,
		UsePulls: true, UseScans: true}
	if _, _, err := h.applyVaultInput(&e, *req.Body, true, p.User.Username, now); err != nil {
		return nil, err
	}
	if err := vendorVaultWrite(p, e, nil, true); err != nil {
		return nil, err
	}
	if err := h.opts.Store.CreateVaultEntry(ctx, e); err != nil {
		return nil, vaultConflict(err)
	}
	if e, err = h.opts.Store.GetVaultEntry(ctx, e.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "vault.entry.create", ResourceType: "vault_entry", ResourceID: e.ID, ResourceName: e.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"kind": e.Kind, "targets": e.Targets, "aiAccess": e.AIAccess,
			"generatedKey": deref(req.Body.GenerateKey)}})
	h.logVaultManage(ctx, e, "Eintrag angelegt", "")
	h.invalidateSecretCache()
	a, err := h.apiVaultEntry(ctx, e)
	if err != nil {
		return nil, err
	}
	return api.CreateVaultEntry201JSONResponse(a), nil
}

func (h *handlers) UpdateVaultEntry(ctx context.Context, req api.UpdateVaultEntryRequestObject) (api.UpdateVaultEntryResponseObject, error) {
	p, err := require(ctx, auth.PermVaultManage)
	if err != nil {
		return nil, err
	}
	e, err := h.vaultEntry(ctx, req.EntryId)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	changed, valueChanged, err := h.applyVaultInput(&e, *req.Body, false, p.User.Username, now)
	if err != nil {
		return nil, err
	}
	if err := vendorVaultWrite(p, e, changed, false); err != nil {
		return nil, err
	}
	if e.AIAccess == store.VaultAIWrite {
		refs, err := h.opts.Store.VaultSecretRefs(ctx, e.ID)
		if err != nil {
			return nil, err
		}
		if len(refs) > 0 {
			return nil, errStatus(http.StatusConflict, "vault_ai_write", fmt.Sprintf(
				"Stacks verwenden diesen Eintrag (%s). Einträge, mit denen die KI schreiben darf, lassen sich nicht in Stacks verwenden – ersetz zuerst die Stack-Secrets.",
				refs[0].StackName+"/"+refs[0].SecretName))
		}
	}
	e.UpdatedBy, e.UpdatedAt = p.User.Username, now
	if err := h.opts.Store.UpdateVaultEntry(ctx, e); err != nil {
		if isStoreNotFound(err) {
			return nil, errVaultNotFound
		}
		return nil, vaultConflict(err)
	}
	h.audit(ctx, auditEntry{Action: "vault.entry.update", ResourceType: "vault_entry", ResourceID: e.ID, ResourceName: e.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"fields": changed, "valueChanged": valueChanged}})
	if valueChanged {
		h.logVaultManage(ctx, e, "Wert ersetzt", "")
		h.invalidateSecretCache()
	}
	a, err := h.apiVaultEntry(ctx, e)
	if err != nil {
		return nil, err
	}
	return api.UpdateVaultEntry200JSONResponse(a), nil
}

func (h *handlers) DeleteVaultEntry(ctx context.Context, req api.DeleteVaultEntryRequestObject) (api.DeleteVaultEntryResponseObject, error) {
	p, err := require(ctx, auth.PermVaultManage)
	if err != nil {
		return nil, err
	}
	// The assistant reads and writes the Tresor but never deletes (0.8.0),
	// whichever way a call reaches this handler; nor does the remote
	// support, with or without its assistant.
	if vendorView(p) != nil {
		h.audit(ctx, auditEntry{Action: "vault.entry.delete", ResourceType: "vault_entry", ResourceID: req.EntryId,
			Outcome: outcomeDenied, Details: map[string]any{"reason": "remote_support"}})
		return nil, errRemoteVaultDelete
	}
	if a, ok := assistantFrom(ctx); ok && a.Assistant {
		h.audit(ctx, auditEntry{Action: "vault.entry.delete", ResourceType: "vault_entry", ResourceID: req.EntryId,
			Outcome: outcomeDenied, Details: map[string]any{"reason": "assistant"}})
		return nil, errAssistantVaultDelete
	}
	e, err := h.vaultEntry(ctx, req.EntryId)
	if err != nil {
		return nil, err
	}
	refs, err := h.opts.Store.VaultSecretRefs(ctx, e.ID)
	if err != nil {
		return nil, err
	}
	if len(refs) > 0 {
		return nil, errStatus(http.StatusConflict, "in_use", fmt.Sprintf(
			"%d Stack-Secret(s) verweisen auf diesen Eintrag (z. B. %s in %s) – ersetz sie zuerst durch einen eigenen Wert oder einen anderen Eintrag",
			len(refs), refs[0].SecretName, refs[0].StackName))
	}
	git, err := h.opts.Store.VaultGitRefs(ctx, e.ID)
	if err != nil {
		return nil, err
	}
	if len(git) > 0 && !deref(req.Params.Force) {
		return nil, errStatus(http.StatusConflict, "in_use", fmt.Sprintf("Die Zugangsdaten werden von %d Git-Quelle(n) verwendet", len(git)))
	}
	if err := h.opts.Store.DeleteVaultEntry(ctx, e.ID); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errStatus(http.StatusConflict, "in_use", "Der Eintrag wird noch verwendet")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "vault.entry.delete", ResourceType: "vault_entry", ResourceID: e.ID, ResourceName: e.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"kind": e.Kind, "gitSources": len(git)}})
	h.invalidateSecretCache()
	return api.DeleteVaultEntry204Response{}, nil
}

func (h *handlers) ListVaultUsage(ctx context.Context, req api.ListVaultUsageRequestObject) (api.ListVaultUsageResponseObject, error) {
	if _, err := require(ctx, auth.PermVaultRead); err != nil {
		return nil, err
	}
	e, err := h.vaultEntry(ctx, req.EntryId)
	if err != nil {
		return nil, err
	}
	limit := 50
	if req.Params.Limit != nil {
		limit = min(max(*req.Params.Limit, 1), 500)
	}
	lines, err := h.opts.Store.ListVaultUsage(ctx, e.ID, limit)
	if err != nil {
		return nil, err
	}
	out := make(api.ListVaultUsage200JSONResponse, 0, len(lines))
	for _, l := range lines {
		out = append(out, api.VaultUsageLine{Id: l.ID, At: l.At, ActorKind: api.VaultUsageLineActorKind(l.ActorKind), ActorName: l.ActorName,
			ActorDetail: nonEmpty(l.ActorDetail), Action: l.Action, Mode: api.VaultUsageLineMode(l.Mode), Target: nonEmpty(l.Target),
			Outcome: api.VaultUsageLineOutcome(l.Outcome), Reason: nonEmpty(l.Reason), ResourceType: nonEmpty(l.ResourceType),
			ResourceId: nonEmpty(l.ResourceID), ResourceName: nonEmpty(l.ResourceName)})
	}
	return out, nil
}

// stackUsesVar describes a deployed stack in view of some of its secrets:
// whether it is deployed and running, and which services use them.
func (h *handlers) stackSecretState(ctx context.Context, s store.Stack, names []string) (deployed, running bool, services []string) {
	if s.ActiveRevision == nil {
		return false, false, nil
	}
	if r, err := h.opts.Store.GetStackRevision(ctx, s.ID, *s.ActiveRevision); err == nil {
		services = compose.ServicesUsing(r.Compose, names)
	}
	if cs, err := h.projectContainers(ctx, s.EnvironmentID, s.Name); err == nil {
		running = slices.ContainsFunc(cs, func(c container.Summary) bool { return c.State == "running" })
	}
	return true, running, services
}

func (h *handlers) vaultReferences(ctx context.Context, e store.VaultEntry) (api.VaultReferences, error) {
	out := api.VaultReferences{Secrets: []api.VaultSecretRef{}, GitSources: []api.VaultGitRef{},
		ImagePulls: e.Kind == store.VaultRegistry && (e.UsePulls || e.UseScans), AiTools: h.vaultAITools(e)}
	refs, err := h.opts.Store.VaultSecretRefs(ctx, e.ID)
	if err != nil {
		return out, err
	}
	envNames := map[string]string{}
	for _, r := range refs {
		s, err := h.opts.Store.GetStack(ctx, r.StackID)
		if err != nil {
			continue
		}
		if _, ok := envNames[r.EnvironmentID]; !ok {
			if env, err := h.opts.Store.GetEnvironment(ctx, r.EnvironmentID); err == nil {
				envNames[r.EnvironmentID] = env.Name
			}
		}
		deployed, running, services := h.stackSecretState(ctx, s, []string{r.SecretName})
		if services == nil {
			services = []string{}
		}
		applied, _ := h.opts.Store.StackAppliedAt(ctx, s.ID)
		out.Secrets = append(out.Secrets, api.VaultSecretRef{StackId: s.ID, StackName: s.Name, EnvironmentId: r.EnvironmentID,
			EnvironmentName: envNames[r.EnvironmentID], SecretName: r.SecretName, Field: api.VaultSecretRefField(r.Field),
			Deployed: deployed, Running: running, Services: services,
			NeedsRestart: deployed && applied != nil && e.ValueChangedAt.After(*applied)})
	}
	git, err := h.opts.Store.VaultGitRefs(ctx, e.ID)
	if err != nil {
		return out, err
	}
	for _, g := range git {
		out.GitSources = append(out.GitSources, api.VaultGitRef{Kind: api.VaultGitRefKind(g.Kind), Id: g.ID, Name: g.Name, Ref: nonEmpty(g.Ref),
			AutoDeploy: g.AutoDeploy, PollSeconds: g.PollSeconds})
	}
	return out, nil
}

func (h *handlers) GetVaultReferences(ctx context.Context, req api.GetVaultReferencesRequestObject) (api.GetVaultReferencesResponseObject, error) {
	if _, err := require(ctx, auth.PermVaultRead); err != nil {
		return nil, err
	}
	e, err := h.vaultEntry(ctx, req.EntryId)
	if err != nil {
		return nil, err
	}
	refs, err := h.vaultReferences(ctx, e)
	if err != nil {
		return nil, err
	}
	return api.GetVaultReferences200JSONResponse(refs), nil
}

func (h *handlers) RotateVaultEntry(ctx context.Context, req api.RotateVaultEntryRequestObject) (api.RotateVaultEntryResponseObject, error) {
	p, err := require(ctx, auth.PermVaultManage)
	if err != nil {
		return nil, err
	}
	e, err := h.vaultEntry(ctx, req.EntryId)
	if err != nil {
		return nil, err
	}
	b := req.Body
	now := time.Now().UTC()
	in := api.VaultEntryInput{Value: &b.Value, Username: b.Username, ExpiresAt: b.ExpiresAt, ClearExpiry: b.ClearExpiry}
	if b.Value == "" {
		return nil, badRequest("Neuer Wert fehlt")
	}
	changed, _, err := h.applyVaultInput(&e, in, false, p.User.Username, now)
	if err != nil {
		return nil, err
	}
	if err := vendorVaultWrite(p, e, changed, false); err != nil {
		return nil, err
	}
	refs, err := h.opts.Store.VaultSecretRefs(ctx, e.ID)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	if b.RestartStacks != nil {
		for _, id := range *b.RestartStacks {
			want[id] = true
		}
	}
	for id := range want {
		if !slices.ContainsFunc(refs, func(r store.VaultSecretRef) bool { return r.StackID == id }) {
			return nil, badRequest("Dieser Stack verwendet den Eintrag nicht: " + id)
		}
	}
	e.UpdatedBy, e.UpdatedAt = p.User.Username, now
	if err := h.opts.Store.UpdateVaultEntry(ctx, e); err != nil {
		return nil, vaultConflict(err)
	}
	h.invalidateSecretCache()
	// Restart (recreate) the chosen stacks: the services using the value,
	// or the whole stack when that cannot be told.
	res := api.VaultRotateResult{Restarts: []api.VaultRestart{}}
	done := map[string]bool{}
	for _, r := range refs {
		if !want[r.StackID] || done[r.StackID] {
			continue
		}
		done[r.StackID] = true
		var names []string
		for _, x := range refs {
			if x.StackID == r.StackID {
				names = append(names, x.SecretName)
			}
		}
		rs := api.VaultRestart{StackId: r.StackID, StackName: r.StackName}
		s, err := h.opts.Store.GetStack(ctx, r.StackID)
		if err == nil {
			_, _, services := h.stackSecretState(ctx, s, names)
			body := &api.StackActionRequest{}
			if len(services) > 0 {
				body.Services = &services
			}
			var resp api.StackActionResponseObject
			resp, err = h.StackAction(ctx, api.StackActionRequestObject{StackId: r.StackID, Action: api.StackActionRecreate, Body: body})
			if op, ok := resp.(api.StackAction202JSONResponse); ok && err == nil {
				rs.OperationId = &op.Id
			}
		}
		if err != nil {
			rs.Error = ptr(errorText(err))
		}
		res.Restarts = append(res.Restarts, rs)
	}
	started := 0
	for _, r := range res.Restarts {
		if r.Error == nil {
			started++
		}
	}
	reason := "kein Neustart nötig"
	switch {
	case len(res.Restarts) > 0:
		reason = fmt.Sprintf("%d von %d Stack(s) neu gestartet", started, len(res.Restarts))
	case len(refs) > 0:
		reason = "Stacks übernehmen ihn beim nächsten Neustart"
	}
	h.audit(ctx, auditEntry{Action: "vault.entry.rotate", ResourceType: "vault_entry", ResourceID: e.ID, ResourceName: e.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"restarted": started, "restartsFailed": len(res.Restarts) - started,
			"stacks": len(refs), "expiresAt": e.ExpiresAt}})
	h.logVaultManage(ctx, e, "Wert erneuert", reason)
	if res.Entry, err = h.apiVaultEntry(ctx, e); err != nil {
		return nil, err
	}
	return api.RotateVaultEntry200JSONResponse(res), nil
}

// errorText is the message of an API error for people.
func errorText(err error) string {
	var he *httpError
	if errors.As(err, &he) {
		return he.Message
	}
	return err.Error()
}

func (h *handlers) TestVaultEntry(ctx context.Context, req api.TestVaultEntryRequestObject) (api.TestVaultEntryResponseObject, error) {
	if _, err := require(ctx, auth.PermVaultManage); err != nil {
		return nil, err
	}
	e, err := h.vaultEntry(ctx, req.EntryId)
	if err != nil {
		return nil, err
	}
	if e.Kind != store.VaultRegistry {
		return nil, badRequest("Testen gibt es für Registry-Zugänge")
	}
	res, err := h.testRegistryLogin(ctx, e.Host, e.Username, "", e.CACert, &e)
	if err != nil {
		return nil, err
	}
	outcome := outcomeSuccess
	if !res.Ok {
		outcome = "failure"
	}
	h.audit(ctx, auditEntry{Action: "vault.entry.test", ResourceType: "vault_entry", ResourceID: e.ID, ResourceName: e.Name,
		Outcome: outcome, Details: map[string]any{"message": res.Message}})
	return api.TestVaultEntry200JSONResponse(res), nil
}

// --- stack secrets referring to the vault ---

// resolveStackSecret returns the value of a stack secret: its own value or
// the referenced part of a vault entry.
func (h *handlers) resolveStackSecret(ctx context.Context, stackID string, s store.StackSecret, entries map[string]store.VaultEntry) (string, error) {
	if h.opts.Secrets == nil {
		return "", errors.New("secret key not configured")
	}
	if s.VaultEntryID == "" {
		v, err := h.opts.Secrets.Open(s.Value, stackID+"/"+s.Name)
		if err != nil {
			return "", fmt.Errorf("secret %s cannot be decrypted (wrong CON10ER_SECRET_KEY?): %w", s.Name, err)
		}
		return string(v), nil
	}
	e, ok := entries[s.VaultEntryID]
	if !ok {
		var err error
		if e, err = h.opts.Store.GetVaultEntry(store.Unscoped(ctx), s.VaultEntryID); err != nil {
			return "", fmt.Errorf("secret %s refers to a vault entry that no longer exists", s.Name)
		}
		entries[s.VaultEntryID] = e
	}
	v, err := h.openVault(e)
	if err != nil {
		return "", err
	}
	out := vaultField(e, s.VaultField, v)
	clear(v)
	return out, nil
}

// logStackVaultUse writes a usage line for every vault entry a stack takes
// its secrets from (deploys and restarts).
func (h *handlers) logStackVaultUse(ctx context.Context, s store.Stack, list []store.StackSecret, action string) {
	seen := map[string][]string{}
	for _, x := range list {
		if x.VaultEntryID != "" {
			seen[x.VaultEntryID] = append(seen[x.VaultEntryID], x.Name)
		}
	}
	for id, names := range seen {
		err := h.opts.Store.AddVaultUsage(store.Unscoped(ctx), store.VaultUsage{EntryID: id, ActorKind: vault.ActorStack,
			ActorName: "Stack " + s.Name, ActorDetail: "Secret " + strings.Join(names, ", "), Action: action, Mode: vault.ModeRead,
			Outcome: store.VaultOutcomeOK, ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name}, 0)
		if err != nil && !isStoreNotFound(err) {
			h.log.WarnContext(ctx, "vault usage log", "error", err)
		}
	}
}

// stackSecretAPI turns the secrets of a stack into their API form with
// vault state, restart need and same values in other stacks.
func (h *handlers) stackSecretAPI(ctx context.Context, s store.Stack, list []store.StackSecret) []api.StackSecret {
	out := make([]api.StackSecret, 0, len(list))
	now := time.Now()
	applied, _ := h.opts.Store.StackAppliedAt(ctx, s.ID)
	var activeCompose *string
	compFor := func() string {
		if activeCompose == nil {
			c := ""
			if s.ActiveRevision != nil {
				if r, err := h.opts.Store.GetStackRevision(ctx, s.ID, *s.ActiveRevision); err == nil {
					c = r.Compose
				}
			}
			activeCompose = &c
		}
		return *activeCompose
	}
	for _, x := range list {
		a := api.StackSecret{Name: x.Name, UpdatedAt: x.UpdatedAt, UpdatedBy: nonEmpty(x.UpdatedBy), Source: "own"}
		if x.VaultEntryID != "" {
			a.Source = "vault"
			a.VaultEntryId = ptr(x.VaultEntryID)
			a.VaultField = ptr(api.StackSecretVaultField(x.VaultField))
			if e, err := h.opts.Store.GetVaultEntry(ctx, x.VaultEntryID); err == nil {
				st, days, _ := vaultStatus(e, now, true)
				a.VaultEntryName, a.VaultEntryKind, a.VaultStatus, a.VaultDaysLeft = ptr(e.Name), ptr(api.VaultKind(e.Kind)), &st, days
				a.VaultValueChangedAt = ptr(e.ValueChangedAt)
				if applied != nil && e.ValueChangedAt.After(*applied) {
					a.NeedsRestart = ptr(true)
					if c := compFor(); c != "" {
						svc := compose.ServicesUsing(c, []string{x.Name})
						a.Services = &svc
					}
				}
			}
		} else if x.ValueHash != "" {
			if same, err := h.opts.Store.StackSecretsWithHash(ctx, x.ValueHash); err == nil {
				var names []string
				for _, r := range same {
					if r.StackID != s.ID && !slices.Contains(names, r.StackName) {
						names = append(names, r.StackName)
					}
				}
				if len(names) > 0 {
					a.SameValueIn = &names
				}
			}
		}
		out = append(out, a)
	}
	return out
}

// linkStackSecret sets a stack secret to refer to a vault entry.
func (h *handlers) linkStackSecret(ctx context.Context, p *principal, s store.Stack, name, entryID, field string) (store.StackSecret, store.VaultEntry, error) {
	if !p.Grants.Has(auth.PermVaultManage) {
		return store.StackSecret{}, store.VaultEntry{}, errStatus(http.StatusForbidden, "forbidden",
			"Tresor-Einträge in Stacks verwenden erfordert vault:manage")
	}
	if compose.ControlVariable(name) && h.guardedTenant(ctx, tenantOfCtx(ctx)) {
		return store.StackSecret{}, store.VaultEntry{}, badRequest("Der Name " + name + " ist reserviert, bitte einen anderen nehmen")
	}
	e, err := h.vaultEntry(ctx, entryID)
	if err != nil {
		return store.StackSecret{}, e, err
	}
	if e.AIAccess == store.VaultAIWrite {
		return store.StackSecret{}, e, errVaultWriteInStack
	}
	if vendorView(p) != nil && !slices.Contains(vendorVaultKinds, e.Kind) {
		return store.StackSecret{}, e, errStatus(http.StatusForbidden, "remote_vault_kind",
			"Im Fernsupport lassen sich nur Tresor-Einträge der Arten Secret, Token und Benutzer/Passwort in Stacks verwenden")
	}
	if field, err = checkVaultField(e, field); err != nil {
		return store.StackSecret{}, e, err
	}
	return store.StackSecret{StackID: s.ID, Name: name, VaultEntryID: e.ID, VaultField: field, UpdatedAt: time.Now(),
		UpdatedBy: p.User.Username}, e, nil
}

func (h *handlers) MoveStackSecretToVault(ctx context.Context, req api.MoveStackSecretToVaultRequestObject) (api.MoveStackSecretToVaultResponseObject, error) {
	p, err := require(ctx, auth.PermVaultManage)
	if err != nil {
		return nil, err
	}
	s, _, err := h.loadStack(ctx, auth.PermStackWrite, req.StackId)
	if err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListStackSecrets(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(x store.StackSecret) bool { return x.Name == req.Name })
	if i < 0 {
		return nil, errStatus(http.StatusNotFound, "not_found", "Secret nicht gefunden")
	}
	src := list[i]
	if src.VaultEntryID != "" {
		return nil, errStatus(http.StatusConflict, "conflict", "Das Secret verweist schon auf den Tresor")
	}
	value, err := h.resolveStackSecret(ctx, s.ID, src, nil)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	desc := strings.TrimSpace(deref(req.Body.Description))
	if desc == "" {
		desc = "Aus Stack " + s.Name + " (" + src.Name + ") übernommen"
	}
	e := store.VaultEntry{ID: uuid.NewString(), Kind: store.VaultSecret, AIAccess: store.VaultAIOff, WriteNeedsApproval: true,
		AIForBuiltin: true, AIForMCP: true, UsePulls: true, UseScans: true, CreatedBy: p.User.Username, CreatedAt: now,
		UpdatedBy: p.User.Username, UpdatedAt: now}
	if _, _, err := h.applyVaultInput(&e, api.VaultEntryInput{Name: &req.Body.EntryName, Kind: ptr(api.VaultKind(store.VaultSecret)),
		Description: &desc, Value: &value}, true, p.User.Username, now); err != nil {
		return nil, err
	}
	targets := []store.VaultSecretRef{{StackID: s.ID, StackName: s.Name, EnvironmentID: s.EnvironmentID, SecretName: src.Name,
		UpdatedAt: src.UpdatedAt}}
	if deref(req.Body.IncludeSameValue) && src.ValueHash != "" {
		same, err := h.opts.Store.StackSecretsWithHash(ctx, src.ValueHash)
		if err != nil {
			return nil, err
		}
		for _, r := range same {
			if r.StackID == s.ID && r.SecretName == src.Name {
				continue
			}
			// Only stacks the caller may write to.
			if _, err := requireEnv(ctx, auth.PermStackWrite, r.EnvironmentID); err == nil {
				targets = append(targets, r)
			}
		}
	}
	// The value itself did not change: stacks need no restart for it.
	e.ValueChangedAt = src.UpdatedAt
	for _, t := range targets {
		if t.UpdatedAt.Before(e.ValueChangedAt) {
			e.ValueChangedAt = t.UpdatedAt
		}
	}
	if err := h.opts.Store.CreateVaultEntry(ctx, e); err != nil {
		return nil, vaultConflict(err)
	}
	res := api.MoveToVaultResult{}
	for _, t := range targets {
		if err := h.opts.Store.SetStackSecret(ctx, store.StackSecret{StackID: t.StackID, Name: t.SecretName, VaultEntryID: e.ID,
			VaultField: vaultFieldValue, UpdatedAt: now, UpdatedBy: p.User.Username}); err != nil {
			return nil, err
		}
		res.Converted = append(res.Converted, api.VaultConvertedSecret{SecretName: t.SecretName, StackId: t.StackID, StackName: t.StackName})
		h.audit(ctx, auditEntry{Action: "stack.secret.move_to_vault", ResourceType: "stack", ResourceID: t.StackID, ResourceName: t.StackName,
			EnvironmentID: t.EnvironmentID, Outcome: outcomeSuccess, Details: map[string]any{"secret": t.SecretName, "vaultEntry": e.Name}})
	}
	h.audit(ctx, auditEntry{Action: "vault.entry.create", ResourceType: "vault_entry", ResourceID: e.ID, ResourceName: e.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"kind": e.Kind, "fromStack": s.Name, "secret": src.Name}})
	h.logVaultManage(ctx, e, "Aus Stack-Secret übernommen", fmt.Sprintf("%d Secret(s) verweisen jetzt hierher", len(targets)))
	if res.Entry, err = h.apiVaultEntry(ctx, e); err != nil {
		return nil, err
	}
	return api.MoveStackSecretToVault200JSONResponse(res), nil
}

// --- expiry reminders and housekeeping ---

func (h *handlers) startVault() {
	if h.opts.Store == nil {
		return
	}
	h.loops.Add(1)
	go func() {
		defer h.loops.Done()
		// First run a few minutes after the start, then hourly.
		t := time.NewTimer(3 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-h.bg.Done():
				return
			case <-t.C:
			}
			h.vaultHousekeeping(h.bg, time.Now().UTC())
			t.Reset(time.Hour)
		}
	}()
}

// vaultHousekeeping sends one reminder per entry when its expiry comes
// within the reminder days (or has passed) and prunes the usage log.
func (h *handlers) vaultHousekeeping(ctx context.Context, now time.Time) {
	ctx = withActor(store.Unscoped(ctx), actor{Type: "system", Name: "vault"})
	list, err := h.opts.Store.ListVaultEntries(ctx)
	if err != nil {
		if ctx.Err() == nil {
			h.log.ErrorContext(ctx, "list vault entries", "error", err)
		}
		return
	}
	for _, e := range list {
		if e.ExpiresAt == nil || e.RemindDays <= 0 && now.Before(*e.ExpiresAt) {
			continue
		}
		due := e.ExpiresAt.Add(-time.Duration(e.RemindDays) * 24 * time.Hour)
		if now.Before(due) || e.ExpiryNotifiedAt != nil && !e.ExpiryNotifiedAt.Before(due) {
			continue
		}
		days := daysUntil(now, *e.ExpiresAt)
		title, body := "Läuft bald ab: "+e.Name, fmt.Sprintf("Der Tresor-Eintrag %q läuft am %s ab (in %d Tagen). Erneuere den Wert im Tresor.",
			e.Name, e.ExpiresAt.Format("02.01.2006"), days)
		if days <= 0 {
			title, body = "Abgelaufen: "+e.Name, fmt.Sprintf("Der Tresor-Eintrag %q ist am %s abgelaufen. Erneuere den Wert im Tresor.",
				e.Name, e.ExpiresAt.Format("02.01.2006"))
		}
		h.notify(store.WithTenant(ctx, e.TenantID), "", message{event: eventVaultExpiring, severity: sevWarning, title: title, body: body,
			link: "/settings/tenant/tresor/" + e.ID})
		if err := h.opts.Store.MarkVaultExpiryNotified(ctx, e.ID, now); err != nil {
			h.log.ErrorContext(ctx, "mark vault reminder", "error", err)
		}
	}
	if _, err := h.opts.Store.PruneVaultUsage(ctx, now.Add(-vaultUsageRetention)); err != nil && ctx.Err() == nil {
		h.log.ErrorContext(ctx, "prune vault usage", "error", err)
	}
}
