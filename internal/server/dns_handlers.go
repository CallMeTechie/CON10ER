package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/miekg/dns"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/dnscheck"
	"github.com/callmetechie/con10er/internal/dnsprovider"
	"github.com/callmetechie/con10er/internal/dnsserver"
	"github.com/callmetechie/con10er/internal/store"
)

var (
	errDNSZoneNotFound = errStatus(http.StatusNotFound, "not_found", "DNS-Zone nicht gefunden")
	errDNSZoneConflict = errStatus(http.StatusConflict, "conflict", "Für diesen Namen gibt es schon eine Zone")
)

func (h *handlers) loadDNSZone(ctx context.Context, perm, id string) (store.DNSZone, error) {
	if _, err := require(ctx, perm); err != nil {
		return store.DNSZone{}, err
	}
	z, err := h.opts.Store.GetDNSZone(ctx, id)
	if isStoreNotFound(err) {
		return z, errDNSZoneNotFound
	}
	return z, err
}

func parentOf(zone string) string {
	_, rest, ok := strings.Cut(zone, ".")
	if !ok {
		return ""
	}
	return rest
}

func (h *handlers) toAPIDnsZone(z store.DNSZone) api.DnsZone {
	out := api.DnsZone{Id: z.ID, Name: z.Name, Mode: api.DnsZoneMode(z.Mode), State: api.DnsZoneState(z.State), HasToken: len(z.Token) > 0,
		TokenOk: z.TokenOK, TokenInfo: nonEmpty(z.TokenInfo), TokenCheckedAt: z.TokenCheckedAt, WildcardNames: z.WildcardNames,
		TargetIpv4: nonEmpty(z.TargetIPv4), TargetIpv6: nonEmpty(z.TargetIPv6), Dyndns: z.DynDNS, Ttl: z.TTL,
		Serial: z.Serial, Nameservers: []string{}, SecondaryName: nonEmpty(z.SecondaryName), SecondaryIps: z.SecondaryIPs,
		TransferTsig: z.TransferTSIG, Notify: z.Notify, LastChecks: map[string]api.DnsZoneCheck{}, AssistantNames: z.AssistantNames, CreatedBy: z.CreatedBy,
		CreatedAt: z.CreatedAt, UpdatedAt: z.UpdatedAt}
	if out.WildcardNames == nil {
		out.WildcardNames = []string{}
	}
	if out.SecondaryIps == nil {
		out.SecondaryIps = []string{}
	}
	if z.Provider != "" {
		out.Provider = ptr(api.DnsProvider(z.Provider))
	}
	if z.Mode == store.DNSModeAuthoritative {
		out.Nameservers = nameservers(z)
		out.ParentZone = nonEmpty(parentOf(z.Name))
		out.TsigKeyName = strings.TrimSuffix(tsigName("transfer", z.Name), ".")
	}
	if z.DynDNSState != "" {
		var s dynState
		if json.Unmarshal([]byte(z.DynDNSState), &s) == nil {
			out.DyndnsState = &api.DnsDynState{Ipv4: nonEmpty(s.IPv4), Ipv6: nonEmpty(s.IPv6), CheckedAt: s.CheckedAt, ChangedAt: s.ChangedAt,
				Error: nonEmpty(s.Error)}
		}
	}
	if z.LastTransfer != "" {
		var t transferInfo
		if json.Unmarshal([]byte(z.LastTransfer), &t) == nil {
			out.LastTransfer = &api.DnsTransferInfo{Client: t.Client, Serial: t.Serial, At: t.At, Allowed: t.Allowed, Reason: nonEmpty(t.Reason)}
		}
	}
	if z.LastCheck != "" {
		_ = json.Unmarshal([]byte(z.LastCheck), &out.LastChecks)
	}
	return out
}

func (h *handlers) withDelegationVia(zones []store.DNSZone, out api.DnsZone, z store.DNSZone) api.DnsZone {
	if z.Mode == store.DNSModeAuthoritative {
		if pz, ok := h.delegationProvider(zones, z); ok {
			out.DelegationVia = ptr(pz.Name)
		}
	}
	return out
}

func (h *handlers) GetDNSServer(ctx context.Context, _ api.GetDNSServerRequestObject) (api.GetDNSServerResponseObject, error) {
	if _, err := require(ctx, auth.PermDNSRead); err != nil {
		return nil, err
	}
	running, addrs, err := h.dns.srv.Status()
	v4, v6 := h.publicIPs(ctx, false)
	out := api.DnsServerStatus{Enabled: !h.opts.DNS.Disabled, Listen: h.opts.DNS.listen(), Running: running, Addresses: addrs,
		LocalAddresses: []string{}, Host: nonEmpty(hostName())}
	if out.Addresses == nil {
		out.Addresses = []string{}
	}
	if err != nil && !running {
		out.Error = ptr(err.Error())
	}
	local := dnscheck.LocalAddrs()
	if _, ok := h.cloudClient(ctx); ok {
		// Nothing about the server but its public address, which is in DNS anyway.
		out.Host, out.Error, out.Addresses, local = nil, nil, []string{}, nil
	}
	for _, a := range local {
		out.LocalAddresses = append(out.LocalAddresses, a.String())
	}
	if v4.IsValid() {
		out.PublicIpv4 = ptr(v4.String())
		out.NatSuspected = len(local) > 0 && !slices.Contains(local, v4)
	}
	if v6.IsValid() {
		out.PublicIpv6 = ptr(v6.String())
	}
	if zones, err := h.opts.Store.ListDNSZones(ctx); err == nil {
		for _, z := range zones {
			if z.Mode == store.DNSModeAuthoritative {
				out.Zones++
			}
		}
	}
	return api.GetDNSServer200JSONResponse(out), nil
}

func (h *handlers) ListDNSZones(ctx context.Context, _ api.ListDNSZonesRequestObject) (api.ListDNSZonesResponseObject, error) {
	if _, err := require(ctx, auth.PermDNSRead); err != nil {
		return nil, err
	}
	zones, err := h.opts.Store.ListDNSZones(ctx)
	if err != nil {
		return nil, err
	}
	out := api.ListDNSZones200JSONResponse{}
	for _, z := range zones {
		out = append(out, h.withDelegationVia(zones, h.toAPIDnsZone(z), z))
	}
	return out, nil
}

func (h *handlers) GetDNSZone(ctx context.Context, req api.GetDNSZoneRequestObject) (api.GetDNSZoneResponseObject, error) {
	z, err := h.loadDNSZone(ctx, auth.PermDNSRead, req.ZoneId)
	if err != nil {
		return nil, err
	}
	zones, _ := h.opts.Store.ListDNSZones(ctx)
	return api.GetDNSZone200JSONResponse(h.withDelegationVia(zones, h.toAPIDnsZone(z), z)), nil
}

func validWildcardNames(list []string) ([]string, error) {
	var out []string
	for _, n := range list {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" {
			continue
		}
		if err := dnsserver.ValidRecordName(n); err != nil {
			return nil, badRequest("wildcardNames: " + err.Error())
		}
		out = append(out, n)
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) == 0 {
		out = []string{"*"}
	}
	return out, nil
}

func validTarget(v string, v6 bool) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	ip, err := netip.ParseAddr(v)
	if err != nil || ip.Unmap().Is6() != v6 || !ip.IsGlobalUnicast() && !ip.IsPrivate() {
		if v6 {
			return "", badRequest("targetIpv6: IPv6-Adresse erwartet")
		}
		return "", badRequest("targetIpv4: IPv4-Adresse erwartet")
	}
	return ip.Unmap().String(), nil
}

// zoneInput is the common part of create and patch.
type zoneInput struct {
	mode, provider, token         *string
	wildcards, secondaryIPs       *[]string
	v4, v6, secondaryName         *string
	dyndns, transferTSIG, notifyB *bool
	assistantNames                *bool // only from dnsZonePerson
}

// dnsZonePerson refuses everyone but a signed-in person in their own
// session: what the assistant may do alone in a zone is never decided by the
// assistant, a token, a service account or a borrowed view.
func dnsZonePerson(ctx context.Context) error {
	p, err := require(ctx, auth.PermDNSManage)
	if err != nil {
		return err
	}
	if p.Token != nil {
		return errSessionRequired
	}
	if a, ok := assistantFrom(ctx); (ok && a.Assistant) || p.View != nil || p.User.Kind == store.UserKindService {
		return errStatus(http.StatusForbidden, "person_required",
			"Ob der KI-Assistent in einer Zone selbständig Adressen anlegt, entscheidet nur ein Mensch in seiner eigenen Sitzung")
	}
	return nil
}

// zoneWritable reports whether CON10ER can set records in a zone.
func zoneWritable(z store.DNSZone) bool {
	return z.Mode == store.DNSModeAuthoritative || dnsprovider.HasAPI(z.Provider) && len(z.Token) > 0
}

func (h *handlers) applyZoneInput(z *store.DNSZone, in zoneInput) error {
	if in.mode != nil {
		switch *in.mode {
		case store.DNSModeProvider, store.DNSModeAuthoritative:
			z.Mode = *in.mode
		default:
			return badRequest("mode: provider oder authoritative")
		}
	}
	if in.provider != nil {
		if *in.provider != "" && !slices.Contains(dnsprovider.Kinds, *in.provider) {
			return badRequest("provider: unbekannter Anbieter")
		}
		if *in.provider != z.Provider {
			// The access of one provider is never sent to another one.
			z.Token, z.TokenOK, z.TokenInfo, z.TokenCheckedAt = nil, false, "", nil
		}
		z.Provider = *in.provider
	}
	if in.token != nil && strings.TrimSpace(*in.token) != "" {
		if h.opts.Secrets == nil {
			return errSecretsMissing
		}
		z.Token = h.opts.Secrets.Seal([]byte(strings.TrimSpace(*in.token)), dnsTokenAAD+z.ID)
		z.TokenOK, z.TokenInfo, z.TokenCheckedAt = false, "", nil
	}
	if in.wildcards != nil {
		w, err := validWildcardNames(*in.wildcards)
		if err != nil {
			return err
		}
		z.WildcardNames = w
	}
	var err error
	if in.v4 != nil {
		if z.TargetIPv4, err = validTarget(*in.v4, false); err != nil {
			return err
		}
	}
	if in.v6 != nil {
		if z.TargetIPv6, err = validTarget(*in.v6, true); err != nil {
			return err
		}
	}
	if in.secondaryName != nil {
		n := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(*in.secondaryName)), ".")
		if n != "" && !validHostName(n) {
			return badRequest("secondaryName: z. B. ns2." + z.Name)
		}
		if n == nsName(*z) {
			return badRequest("secondaryName: " + n + " ist schon dieser Server")
		}
		z.SecondaryName = n
	}
	if in.secondaryIPs != nil {
		ips, err := validIPList(*in.secondaryIPs)
		if err != nil {
			return err
		}
		if len(ips) > 10 {
			return badRequest("secondaryIps: höchstens 10 Adressen")
		}
		z.SecondaryIPs = ips
	}
	if in.dyndns != nil {
		z.DynDNS = *in.dyndns
	}
	if in.transferTSIG != nil {
		z.TransferTSIG = *in.transferTSIG
	}
	if in.notifyB != nil {
		z.Notify = *in.notifyB
	}
	if in.assistantNames != nil {
		z.AssistantNames = *in.assistantNames
		if z.AssistantNames && !zoneWritable(*z) {
			return badRequest("assistantNames: hinterlege zuerst den API-Zugang des Anbieters")
		}
	}
	z.AssistantNames = z.AssistantNames && zoneWritable(*z)
	if z.Mode == store.DNSModeProvider && z.DynDNS && !dnsprovider.HasAPI(z.Provider) {
		return badRequest("dyndns: braucht einen Anbieter mit API und ein Token")
	}
	if z.Mode == store.DNSModeAuthoritative {
		if len(z.TSIGSecret) == 0 {
			z.TSIGSecret = h.sealDNSSecret(z.ID, "transfer")
		}
	}
	return nil
}

func strPtr[T ~string](p *T) *string {
	if p == nil {
		return nil
	}
	s := string(*p)
	return &s
}

func zoneDetails(z store.DNSZone) map[string]any {
	return map[string]any{"mode": z.Mode, "state": z.State, "provider": z.Provider, "wildcardNames": z.WildcardNames,
		"targetIpv4": z.TargetIPv4, "targetIpv6": z.TargetIPv6, "dyndns": z.DynDNS,
		"secondaryName": z.SecondaryName, "secondaryIps": z.SecondaryIPs, "transferTsig": z.TransferTSIG, "notify": z.Notify,
		"hasToken": len(z.Token) > 0, "assistantNames": z.AssistantNames}
}

func (h *handlers) CreateDNSZone(ctx context.Context, req api.CreateDNSZoneRequestObject) (api.CreateDNSZoneResponseObject, error) {
	if _, err := require(ctx, auth.PermDNSManage); err != nil {
		return nil, err
	}
	b := req.Body
	if b.AssistantNames != nil {
		if err := dnsZonePerson(ctx); err != nil {
			return nil, err
		}
	}
	name := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(b.Name)), ".")
	if err := dnsserver.ValidZoneName(name); err != nil {
		return nil, badRequest("name: " + err.Error())
	}
	if err := h.checkZoneOwner(ctx, tenantOfCtx(ctx), name); err != nil {
		return nil, err
	}
	now := time.Now()
	z := store.DNSZone{ID: uuid.NewString(), Name: name, State: store.DNSStateSetup, WildcardNames: []string{"*"}, TTL: 300,
		TransferTSIG: true, Notify: true, CreatedBy: actorName(ctx), CreatedAt: now, UpdatedAt: now}
	mode := string(b.Mode)
	if err := h.applyZoneInput(&z, zoneInput{mode: &mode, provider: strPtr(b.Provider), token: b.Token, wildcards: b.WildcardNames,
		secondaryIPs: b.SecondaryIps, v4: b.TargetIpv4, v6: b.TargetIpv6, secondaryName: b.SecondaryName, dyndns: b.Dyndns, transferTSIG: b.TransferTsig, notifyB: b.Notify,
		assistantNames: b.AssistantNames}); err != nil {
		return nil, err
	}
	if b.SecondaryIps != nil {
		if err := checkSecondaries(tenantOfCtx(ctx), z.SecondaryIPs); err != nil {
			return nil, err
		}
	}
	if z.Mode == store.DNSModeAuthoritative && z.TargetIPv4 == "" && z.TargetIPv6 == "" {
		// Pin the glue to the address detected now; it can be changed later.
		v4, v6 := h.publicIPs(ctx, false)
		if v4.IsValid() {
			z.TargetIPv4 = v4.String()
		}
		if v6.IsValid() {
			z.TargetIPv6 = v6.String()
		}
	}
	if err := h.opts.Store.CreateDNSZone(ctx, z); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errDNSZoneConflict
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "dns.zone.create", ResourceType: "dns_zone", ResourceID: z.ID, ResourceName: z.Name,
		Outcome: outcomeSuccess, Details: zoneDetails(z)})
	h.kickDNS()
	return api.CreateDNSZone201JSONResponse(h.toAPIDnsZone(z)), nil
}

func (h *handlers) UpdateDNSZone(ctx context.Context, req api.UpdateDNSZoneRequestObject) (api.UpdateDNSZoneResponseObject, error) {
	z, err := h.loadDNSZone(ctx, auth.PermDNSManage, req.ZoneId)
	if err != nil {
		return nil, err
	}
	old := z
	b := req.Body
	if b.AssistantNames != nil {
		if err := dnsZonePerson(ctx); err != nil {
			return nil, err
		}
	}
	if deref(b.ClearToken) {
		z.Token, z.TokenOK, z.TokenInfo, z.TokenCheckedAt = nil, false, "", nil
	}
	if err := h.applyZoneInput(&z, zoneInput{mode: strPtr(b.Mode), provider: strPtr(b.Provider), token: b.Token, wildcards: b.WildcardNames,
		secondaryIPs: b.SecondaryIps, v4: b.TargetIpv4, v6: b.TargetIpv6, secondaryName: b.SecondaryName, dyndns: b.Dyndns, transferTSIG: b.TransferTsig, notifyB: b.Notify,
		assistantNames: b.AssistantNames}); err != nil {
		return nil, err
	}
	if b.SecondaryIps != nil {
		if err := checkSecondaries(z.TenantID, z.SecondaryIPs); err != nil {
			return nil, err
		}
	}
	if b.State != nil {
		z.State = string(*b.State)
	}
	z.UpdatedBy, z.UpdatedAt = actorName(ctx), time.Now()
	if err := h.opts.Store.UpdateDNSZone(ctx, z); err != nil {
		return nil, err
	}
	d := zoneDetails(z)
	d["old"] = zoneDetails(old)
	d["tokenChanged"] = deref(b.Token) != "" || deref(b.ClearToken)
	h.audit(ctx, auditEntry{Action: "dns.zone.update", ResourceType: "dns_zone", ResourceID: z.ID, ResourceName: z.Name,
		Outcome: outcomeSuccess, Details: d})
	h.kickDNS()
	return api.UpdateDNSZone200JSONResponse(h.toAPIDnsZone(z)), nil
}

func (h *handlers) DeleteDNSZone(ctx context.Context, req api.DeleteDNSZoneRequestObject) (api.DeleteDNSZoneResponseObject, error) {
	z, err := h.loadDNSZone(ctx, auth.PermDNSManage, req.ZoneId)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.DeleteDNSZone(ctx, z.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "dns.zone.delete", ResourceType: "dns_zone", ResourceID: z.ID, ResourceName: z.Name,
		Outcome: outcomeSuccess, Details: zoneDetails(z)})
	h.kickDNS()
	return api.DeleteDNSZone204Response{}, nil
}

func (h *handlers) CheckDNSZoneToken(ctx context.Context, req api.CheckDNSZoneTokenRequestObject) (api.CheckDNSZoneTokenResponseObject, error) {
	z, err := h.loadDNSZone(ctx, auth.PermDNSManage, req.ZoneId)
	if err != nil {
		return nil, err
	}
	if !dnsprovider.HasAPI(z.Provider) {
		return nil, badRequest("Für diesen Anbieter gibt es keine API-Anbindung")
	}
	var info string
	p, verr := h.dnsProvider(z)
	if verr == nil {
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		info, verr = p.Verify(cctx)
		cancel()
	}
	var he *httpError
	if errors.As(verr, &he) {
		verr = errors.New(he.Message)
	}
	now := time.Now().UTC()
	// The check took a while: keep what was changed meanwhile.
	checked := z.Token
	if z, err = h.loadDNSZone(ctx, auth.PermDNSManage, z.ID); err != nil {
		return nil, err
	}
	if !bytes.Equal(checked, z.Token) {
		return nil, errStatus(http.StatusConflict, "conflict", "Der Zugang wurde gerade geändert, prüfe ihn noch einmal")
	}
	z.TokenOK, z.TokenCheckedAt, z.TokenInfo = verr == nil, &now, info
	if verr != nil {
		z.TokenInfo = truncate(verr.Error(), 300)
	}
	if err := h.opts.Store.UpdateDNSZone(ctx, z); err != nil {
		return nil, err
	}
	outcome := outcomeSuccess
	if verr != nil {
		outcome = outcomeFailure
	}
	h.audit(ctx, auditEntry{Action: "dns.token.check", ResourceType: "dns_zone", ResourceID: z.ID, ResourceName: z.Name, Outcome: outcome,
		Details: map[string]any{"provider": z.Provider, "message": z.TokenInfo}})
	return api.CheckDNSZoneToken200JSONResponse{Ok: z.TokenOK, Message: z.TokenInfo, CheckedAt: now}, nil
}

func (h *handlers) ApplyDNSWildcard(ctx context.Context, req api.ApplyDNSWildcardRequestObject) (api.ApplyDNSWildcardResponseObject, error) {
	z, err := h.loadDNSZone(ctx, auth.PermDNSManage, req.ZoneId)
	if err != nil {
		return nil, err
	}
	if z.Mode != store.DNSModeProvider {
		return nil, badRequest("Nur für Zonen mit Wildcard beim Anbieter")
	}
	if !dnsprovider.HasAPI(z.Provider) {
		return nil, badRequest("Für diesen Anbieter gibt es keine API-Anbindung, trage die Einträge selbst ein")
	}
	v4, v6 := h.recordTargets(ctx, z)
	if v4 == "" && v6 == "" {
		return nil, badRequest("Keine Ziel-IP bekannt: verbinde GateControl oder trage targetIpv4 oder targetIpv6 ein")
	}
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	err = h.setWildcard(cctx, z, v4, v6)
	out := api.DnsApplyResult{Records: []api.DnsRecord{}}
	for _, n := range z.WildcardNames {
		if v4 != "" {
			out.Records = append(out.Records, api.DnsRecord{Name: n, Type: "A", Value: v4, Ttl: max(z.TTL, 60), Source: api.DnsRecordSourceSystem})
		}
		if v6 != "" {
			out.Records = append(out.Records, api.DnsRecord{Name: n, Type: "AAAA", Value: v6, Ttl: max(z.TTL, 60), Source: api.DnsRecordSourceSystem})
		}
	}
	details := map[string]any{"provider": z.Provider, "names": z.WildcardNames, "ipv4": v4, "ipv6": v6}
	if err != nil {
		details["error"] = err.Error()
		h.audit(ctx, auditEntry{Action: "dns.wildcard.apply", ResourceType: "dns_zone", ResourceID: z.ID, ResourceName: z.Name,
			Outcome: outcomeFailure, Details: details})
		return nil, errStatus(http.StatusBadGateway, "provider_error", err.Error())
	}
	h.audit(ctx, auditEntry{Action: "dns.wildcard.apply", ResourceType: "dns_zone", ResourceID: z.ID, ResourceName: z.Name,
		Outcome: outcomeSuccess, Details: details})
	return api.ApplyDNSWildcard200JSONResponse(out), nil
}

func (h *handlers) ListDNSRecords(ctx context.Context, req api.ListDNSRecordsRequestObject) (api.ListDNSRecordsResponseObject, error) {
	z, err := h.loadDNSZone(ctx, auth.PermDNSRead, req.ZoneId)
	if err != nil {
		return nil, err
	}
	out := api.DnsRecordList{Serial: z.Serial, Records: []api.DnsRecord{}, Problems: []api.DnsRecordProblem{}}
	if z.Mode != store.DNSModeAuthoritative {
		return api.ListDNSRecords200JSONResponse(out), nil
	}
	stored, err := h.opts.Store.ListDNSRecords(ctx, z.ID)
	if err != nil {
		return nil, err
	}
	data, recs := h.zoneData(ctx, z, stored, h.routeHosts(ctx))
	for _, r := range recs {
		ttl := int(r.TTL)
		if ttl == 0 {
			ttl = z.TTL
		}
		out.Records = append(out.Records, api.DnsRecord{Id: nonEmpty(r.ID), Name: r.Name, Type: r.Type, Value: r.Value, Ttl: ttl,
			Source: api.DnsRecordSource(r.Source), Project: nonEmpty(r.Project), Note: nonEmpty(r.Note), ExpiresAt: r.ExpiresAt})
	}
	for _, p := range dnsserver.Validate(data) {
		out.Problems = append(out.Problems, api.DnsRecordProblem{Name: p.Record.Name, Type: p.Record.Type, Value: p.Record.Value, Message: p.Err.Error()})
	}
	return api.ListDNSRecords200JSONResponse(out), nil
}

func (h *handlers) CreateDNSRecord(ctx context.Context, req api.CreateDNSRecordRequestObject) (api.CreateDNSRecordResponseObject, error) {
	z, err := h.loadDNSZone(ctx, auth.PermDNSManage, req.ZoneId)
	if err != nil {
		return nil, err
	}
	if z.Mode != store.DNSModeAuthoritative {
		return nil, badRequest("Einträge gibt es nur in Zonen, für die CON10ER der DNS-Server ist; sonst beim Anbieter eintragen")
	}
	b := req.Body
	name := strings.ToLower(strings.TrimSpace(b.Name))
	if err := dnsserver.ValidRecordName(name); err != nil {
		return nil, badRequest(err.Error())
	}
	rec := dnsserver.Record{Name: name, Type: string(b.Type), TTL: u32(int64(deref(b.Ttl))), Value: strings.TrimSpace(b.Value)}
	if _, err := dnsserver.ParseRecord(rec, z.Name, u32(int64(z.TTL))); err != nil {
		return nil, badRequest(err.Error())
	}
	existing, err := h.opts.Store.ListDNSRecords(ctx, z.ID)
	if err != nil {
		return nil, err
	}
	if len(existing) >= 1000 {
		return nil, badRequest("Zu viele Einträge in dieser Zone (höchstens 1000)")
	}
	data, _ := h.zoneData(ctx, z, append(existing, store.DNSRecord{ZoneID: z.ID, Name: rec.Name, Type: rec.Type, Value: rec.Value}), h.routeHosts(ctx))
	for _, p := range dnsserver.Validate(data) {
		if p.Record.Name == rec.Name && p.Record.Type == rec.Type && p.Record.Value == rec.Value {
			return nil, badRequest(p.Err.Error())
		}
	}
	r := store.DNSRecord{ID: uuid.NewString(), ZoneID: z.ID, Name: rec.Name, Type: rec.Type, Value: rec.Value, TTL: int(rec.TTL),
		Source: store.DNSSourceManual, Note: truncate(strings.TrimSpace(deref(b.Note)), 200), CreatedBy: actorName(ctx), CreatedAt: time.Now()}
	if err := h.opts.Store.CreateDNSRecord(ctx, r); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "dns.record.create", ResourceType: "dns_zone", ResourceID: z.ID, ResourceName: z.Name, Outcome: outcomeSuccess,
		Details: map[string]any{"record": r.ID, "name": r.Name, "type": r.Type, "value": r.Value, "ttl": r.TTL}})
	h.syncDNS(ctx)
	ttl := r.TTL
	if ttl == 0 {
		ttl = z.TTL
	}
	return api.CreateDNSRecord201JSONResponse{Id: &r.ID, Name: r.Name, Type: r.Type, Value: r.Value, Ttl: ttl, Source: api.DnsRecordSourceManual,
		Note: nonEmpty(r.Note)}, nil
}

func (h *handlers) DeleteDNSRecord(ctx context.Context, req api.DeleteDNSRecordRequestObject) (api.DeleteDNSRecordResponseObject, error) {
	z, err := h.loadDNSZone(ctx, auth.PermDNSManage, req.ZoneId)
	if err != nil {
		return nil, err
	}
	r, err := h.opts.Store.GetDNSRecord(ctx, req.RecordId)
	if err != nil || r.ZoneID != z.ID {
		return nil, errStatus(http.StatusNotFound, "not_found", "Eintrag nicht gefunden")
	}
	if err := h.opts.Store.DeleteDNSRecord(ctx, r.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "dns.record.delete", ResourceType: "dns_zone", ResourceID: z.ID, ResourceName: z.Name, Outcome: outcomeSuccess,
		Details: map[string]any{"record": r.ID, "name": r.Name, "type": r.Type, "value": r.Value, "source": r.Source}})
	h.syncDNS(ctx)
	return api.DeleteDNSRecord204Response{}, nil
}

func (h *handlers) RevealDNSTsigKey(ctx context.Context, req api.RevealDNSTsigKeyRequestObject) (api.RevealDNSTsigKeyResponseObject, error) {
	z, err := h.loadDNSZone(ctx, auth.PermDNSManage, req.ZoneId)
	if err != nil {
		return nil, err
	}
	if a, ok := assistantFrom(ctx); ok && a.Assistant {
		return nil, errStatus(http.StatusForbidden, "forbidden", "Schlüssel zeigt CON10ER nur Menschen")
	}
	if z.Mode != store.DNSModeAuthoritative {
		return nil, badRequest("TSIG-Schlüssel gibt es nur für Zonen, für die CON10ER der DNS-Server ist")
	}
	purpose := string(req.Body.Purpose)
	secret := h.openDNSSecret(z, purpose)
	if secret == "" {
		return nil, errStatus(http.StatusConflict, "no_key", "Für diese Zone gibt es keinen Schlüssel")
	}
	h.audit(ctx, auditEntry{Action: "dns.tsig.reveal", ResourceType: "dns_zone", ResourceID: z.ID, ResourceName: z.Name, Outcome: outcomeSuccess,
		Details: map[string]any{"purpose": purpose}})
	return api.RevealDNSTsigKey200JSONResponse{Name: strings.TrimSuffix(tsigName(purpose, z.Name), "."), Algorithm: strings.TrimSuffix(dnsAlgo, "."),
		Secret: secret, Purpose: api.DnsTsigKeyPurpose(purpose)}, nil
}

func (h *handlers) LookupDNS(ctx context.Context, req api.LookupDNSRequestObject) (api.LookupDNSResponseObject, error) {
	if _, err := require(ctx, auth.PermDNSRead); err != nil {
		return nil, err
	}
	b := req.Body
	name := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(b.Name)), ".")
	if _, ok := dns.IsDomainName(name); !ok || !strings.Contains(name, ".") {
		return nil, badRequest("name: vollständiger Name, z. B. ns1.apps.example.de")
	}
	servers := slices.Clone(h.dns.check.Resolvers)
	res := dnsCheckResult{Kind: "lookup"}
	if deref(b.Authoritative) {
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		parent, ps, err := h.dns.check.ParentServers(cctx, name)
		cancel()
		if err == nil && len(ps) > 0 {
			servers = append(servers, ps[0])
			res.ParentZone = parent
		} else if err != nil {
			res.Message = "Nameserver der übergeordneten Zone nicht gefunden: " + err.Error()
		}
	}
	var values []string
	if b.Values != nil {
		values = *b.Values
	}
	res.Servers = servers
	res.Rows = h.dns.check.Check(ctx, []dnscheck.Expect{{Name: name, Type: string(b.Type), Values: values}}, servers)
	res.OK = len(values) > 0 && res.Rows[0].Visible == res.Rows[0].Total
	res.CheckedAt = time.Now().UTC()
	return api.LookupDNS200JSONResponse(res.toAPI()), nil
}

// delegationProvider finds a zone with provider API token that contains
// the parent of an authoritative zone, so CON10ER can enter the delegation.
func (h *handlers) delegationProvider(zones []store.DNSZone, z store.DNSZone) (store.DNSZone, bool) {
	var best store.DNSZone
	for _, p := range zones {
		if p.ID == z.ID || p.Mode != store.DNSModeProvider || len(p.Token) == 0 || !p.TokenOK || !dnsprovider.HasAPI(p.Provider) {
			continue
		}
		if dnsserver.InZone(z.Name, p.Name) && z.Name != p.Name && len(p.Name) > len(best.Name) {
			best = p
		}
	}
	return best, best.ID != ""
}

func (h *handlers) ApplyDNSDelegation(ctx context.Context, req api.ApplyDNSDelegationRequestObject) (api.ApplyDNSDelegationResponseObject, error) {
	z, err := h.loadDNSZone(ctx, auth.PermDNSManage, req.ZoneId)
	if err != nil {
		return nil, err
	}
	if z.Mode != store.DNSModeAuthoritative {
		return nil, badRequest("Nur für Zonen, für die CON10ER der DNS-Server ist")
	}
	zones, err := h.opts.Store.ListDNSZones(ctx)
	if err != nil {
		return nil, err
	}
	pz, ok := h.delegationProvider(zones, z)
	if !ok {
		return nil, badRequest("Für die übergeordnete Zone ist kein Anbieter mit API-Token eingerichtet; trage die Delegation selbst ein")
	}
	p, err := h.dnsProvider(pz)
	if err != nil {
		return nil, err
	}
	v4, v6 := h.serverIPs(ctx, z)
	rel := dnsserver.Relative(z.Name, pz.Name)
	ns := nameservers(z)
	out := api.DnsApplyResult{Records: []api.DnsRecord{}}
	type set struct {
		name, typ string
		values    []string
	}
	sets := []set{{rel, "NS", ns}}
	if v4 != "" {
		sets = append(sets, set{dnsserver.Relative(nsName(z), pz.Name), "A", []string{v4}})
	}
	if v6 != "" {
		sets = append(sets, set{dnsserver.Relative(nsName(z), pz.Name), "AAAA", []string{v6}})
	}
	if z.SecondaryName != "" && dnsserver.InZone(z.SecondaryName, z.Name) {
		var a, aaaa []string
		for _, ip := range z.SecondaryIPs {
			if addr, err := netip.ParseAddr(ip); err == nil && addr.Is4() {
				a = append(a, ip)
			} else if err == nil {
				aaaa = append(aaaa, ip)
			}
		}
		for typ, vals := range map[string][]string{"A": a, "AAAA": aaaa} {
			if len(vals) > 0 {
				sets = append(sets, set{dnsserver.Relative(z.SecondaryName, pz.Name), typ, vals})
			}
		}
	}
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var applyErr error
	for _, s := range sets {
		if applyErr = p.Set(cctx, s.name, s.typ, s.values, 300); applyErr != nil {
			break
		}
		for _, v := range s.values {
			out.Records = append(out.Records, api.DnsRecord{Name: s.name, Type: s.typ, Value: v, Ttl: 300, Source: api.DnsRecordSourceSystem})
		}
	}
	details := map[string]any{"parentZone": pz.Name, "provider": pz.Provider, "records": len(out.Records)}
	outcome := outcomeSuccess
	if applyErr != nil {
		outcome, details["error"] = outcomeFailure, applyErr.Error()
	}
	h.audit(ctx, auditEntry{Action: "dns.delegation.apply", ResourceType: "dns_zone", ResourceID: z.ID, ResourceName: z.Name, Outcome: outcome,
		Details: details})
	if applyErr != nil {
		return nil, errStatus(http.StatusBadGateway, "provider_error", applyErr.Error())
	}
	return api.ApplyDNSDelegation200JSONResponse(out), nil
}
