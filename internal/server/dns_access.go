package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/dnsprovider"
	"github.com/callmetechie/con10er/internal/dnsserver"
	"github.com/callmetechie/con10er/internal/store"
)

// One access for several zones: a person enters the access of a DNS provider
// once, sees the zones it covers and takes over the ones they want. Every
// zone keeps its own sealed copy, as if it had been entered there.

const (
	dnsTakeOverMax     = 200
	dnsTakeOverTimeout = 45 * time.Second
	dnsTakeOverChecks  = 8 // accesses checked at the same time
)

// dnsAccess is an access that is entered now or stored with a zone.
type dnsAccess struct{ provider, token string }

func (h *handlers) dnsAccessOf(ctx context.Context, zoneID *string, provider *api.DnsProvider, token *string) (dnsAccess, error) {
	a := dnsAccess{provider: deref(strPtr(provider)), token: strings.TrimSpace(deref(token))}
	if id := deref(zoneID); id != "" {
		if a.token != "" || a.provider != "" {
			return a, badRequest("Entweder zoneId oder provider und token angeben")
		}
		z, err := h.loadDNSZone(ctx, auth.PermDNSManage, id)
		if err != nil {
			return a, err
		}
		if z.Mode != store.DNSModeProvider {
			return a, badRequest("Für diese Zone ist CON10ER der DNS-Server, sie hat keinen Zugang zu einem Anbieter")
		}
		a.provider = z.Provider
		if a.token, err = h.openDNSToken(z); err != nil {
			return a, err
		}
	}
	if a.token == "" {
		return a, badRequest("Der Zugang fehlt")
	}
	if len(a.token) > 4096 {
		return a, badRequest("token: höchstens 4096 Zeichen")
	}
	return a, nil
}

// dnsAccessZones returns the zones the access sees.
func (h *handlers) dnsAccessZones(ctx context.Context, a dnsAccess) ([]string, error) {
	if !dnsprovider.HasAPI(a.provider) {
		return nil, badRequest("Für diesen Anbieter gibt es keine API-Anbindung")
	}
	p, err := h.dnsProviderWith(a.provider, a.token, "")
	if err != nil {
		return nil, badRequest(plainError(err).Error())
	}
	l, ok := p.(dnsprovider.ZoneLister)
	if !ok {
		return nil, badRequest("Bei diesem Anbieter kann CON10ER die Zonen nicht auflisten; richte sie einzeln ein")
	}
	cctx, cancel := context.WithTimeout(ctx, dnsTakeOverTimeout)
	defer cancel()
	zones, err := l.Zones(cctx)
	switch {
	case err == nil:
		return zones, nil
	case dnsprovider.ReasonOf(err) != "":
		return nil, errStatus(http.StatusBadRequest, "provider_access", truncate(err.Error(), 400))
	}
	return nil, errStatus(http.StatusBadGateway, "provider_error", truncate(err.Error(), 400))
}

func (h *handlers) dnsZonesByName(ctx context.Context) (map[string]store.DNSZone, error) {
	list, err := h.opts.Store.ListDNSZones(ctx)
	out := make(map[string]store.DNSZone, len(list))
	for _, z := range list {
		out[z.Name] = z
	}
	return out, err
}

func (h *handlers) ListDNSAccessZones(ctx context.Context, req api.ListDNSAccessZonesRequestObject) (api.ListDNSAccessZonesResponseObject, error) {
	if _, err := require(ctx, auth.PermDNSManage); err != nil {
		return nil, err
	}
	a, err := h.dnsAccessOf(ctx, req.Body.ZoneId, req.Body.Provider, req.Body.Token)
	if err != nil {
		return nil, err
	}
	names, err := h.dnsAccessZones(ctx, a)
	if err != nil {
		return nil, err
	}
	known, err := h.dnsZonesByName(ctx)
	if err != nil {
		return nil, err
	}
	out := api.ListDNSAccessZones200JSONResponse{Provider: api.DnsProvider(a.provider), Zones: []api.DnsAccessZone{}}
	for _, n := range names {
		row := api.DnsAccessZone{Name: n, State: api.DnsAccessZoneStateNew}
		if z, ok := known[n]; ok {
			row.State, row.ZoneId, row.HasToken = api.DnsAccessZoneStateConnected, &z.ID, ptr(len(z.Token) > 0)
			if z.Provider != "" {
				row.Provider = ptr(api.DnsProvider(z.Provider))
			}
			if z.Mode == store.DNSModeAuthoritative {
				row.State = api.DnsAccessZoneStateAuthoritative
			}
		}
		out.Zones = append(out.Zones, row)
	}
	return out, nil
}

// dnsAccessCheck is the outcome of Verify for one zone.
type dnsAccessCheck struct {
	at   *time.Time
	ok   bool
	info string
}

// checkDNSAccess verifies the access for every zone, only reading. A zone
// that is not reached in time stays unchecked.
func (h *handlers) checkDNSAccess(ctx context.Context, a dnsAccess, names []string) map[string]dnsAccessCheck {
	ctx, cancel := context.WithTimeout(ctx, dnsTakeOverTimeout)
	defer cancel()
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		sem = make(chan struct{}, dnsTakeOverChecks)
		out = map[string]dnsAccessCheck{}
	)
	for _, n := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}
			p, err := h.dnsProviderWith(a.provider, a.token, n)
			info := ""
			if err == nil {
				info, err = p.Verify(ctx)
			}
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				info = truncate(plainError(err).Error(), 300)
			}
			mu.Lock()
			defer mu.Unlock()
			out[n] = dnsAccessCheck{at: ptr(time.Now().UTC()), ok: err == nil, info: info}
		}()
	}
	wg.Wait()
	return out
}

func (h *handlers) TakeOverDNSZones(ctx context.Context, req api.TakeOverDNSZonesRequestObject) (api.TakeOverDNSZonesResponseObject, error) {
	if _, err := require(ctx, auth.PermDNSManage); err != nil {
		return nil, err
	}
	b := req.Body
	if b.AssistantNames != nil {
		if err := dnsZonePerson(ctx); err != nil {
			return nil, err
		}
	}
	var names []string
	for _, n := range b.Zones {
		n = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(n)), ".")
		if n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	if len(names) == 0 || len(names) > dnsTakeOverMax {
		return nil, badRequest("zones: 1 bis 200 Zonen auswählen")
	}
	if h.opts.Secrets == nil {
		return nil, errSecretsMissing
	}
	a, err := h.dnsAccessOf(ctx, b.ZoneId, b.Provider, b.Token)
	if err != nil {
		return nil, err
	}
	visible, err := h.dnsAccessZones(ctx, a)
	if err != nil {
		return nil, err
	}
	known, err := h.dnsZonesByName(ctx)
	if err != nil {
		return nil, err
	}
	var check []string
	for _, n := range names {
		if slices.Contains(visible, n) && known[n].Mode != store.DNSModeAuthoritative {
			check = append(check, n)
		}
	}
	checks := h.checkDNSAccess(ctx, a, check)
	// The checks took a while; what changed meanwhile counts.
	if known, err = h.dnsZonesByName(ctx); err != nil {
		return nil, err
	}
	out := api.TakeOverDNSZones200JSONResponse{Zones: []api.DnsTakeOverZone{}}
	for _, n := range names {
		row := api.DnsTakeOverZone{Name: n, Result: api.DnsTakeOverZoneResultSkipped}
		z, exists := known[n]
		switch {
		case !slices.Contains(visible, n):
			row.Message = ptr("Dieser Zugang sieht die Zone nicht")
		case exists && z.Mode != store.DNSModeProvider:
			row.Message = ptr("CON10ER ist selbst der DNS-Server dieser Zone, sie bleibt unverändert")
		default:
			z, err := h.takeOverZone(ctx, a, n, z, exists, checks[n], deref(b.AssistantNames))
			var he *httpError
			switch {
			case errors.As(err, &he) && he.Status < 500:
				row.Message = ptr(he.Message)
			case err != nil:
				// The zones before this one are stored; say so instead of failing.
				h.log.ErrorContext(ctx, "dns: zone not taken over", "zone", n, "error", err)
				row.Message = ptr("Die Zone ließ sich nicht speichern, versuche es noch einmal")
			default:
				row.Result, row.Zone = api.DnsTakeOverZoneResultCreated, ptr(h.toAPIDnsZone(z))
				if exists {
					row.Result = api.DnsTakeOverZoneResultUpdated
				}
			}
		}
		out.Zones = append(out.Zones, row)
	}
	h.kickDNS()
	return out, nil
}

// takeOverZone stores the access with one zone: a new one, or the existing
// one, of which nothing but the provider and its access changes. No record
// is set at the provider.
func (h *handlers) takeOverZone(ctx context.Context, a dnsAccess, name string, z store.DNSZone, exists bool, check dnsAccessCheck, assistant bool) (store.DNSZone, error) {
	now := time.Now()
	old := z
	in := zoneInput{provider: &a.provider, token: &a.token}
	if assistant {
		in.assistantNames = &assistant
	}
	if !exists {
		if err := dnsserver.ValidZoneName(name); err != nil {
			return z, badRequest(err.Error())
		}
		if err := h.checkZoneOwner(ctx, tenantOfCtx(ctx), name); err != nil {
			return z, err
		}
		z = store.DNSZone{ID: uuid.NewString(), Name: name, Mode: store.DNSModeProvider, State: store.DNSStateActive,
			WildcardNames: []string{"*"}, TTL: 300, TransferTSIG: true, Notify: true, CreatedBy: actorName(ctx), CreatedAt: now}
	}
	if err := h.applyZoneInput(&z, in); err != nil {
		return z, err
	}
	z.TokenOK, z.TokenInfo, z.TokenCheckedAt, z.UpdatedAt = check.ok, check.info, check.at, now
	d := zoneDetails(z)
	d["takeOver"] = true
	if exists {
		z.UpdatedBy = actorName(ctx)
		if err := h.opts.Store.UpdateDNSZone(ctx, z); err != nil {
			return z, err
		}
		d["old"], d["tokenChanged"] = zoneDetails(old), true
		h.audit(ctx, auditEntry{Action: "dns.zone.update", ResourceType: "dns_zone", ResourceID: z.ID, ResourceName: z.Name,
			Outcome: outcomeSuccess, Details: d})
		return z, nil
	}
	if err := h.opts.Store.CreateDNSZone(ctx, z); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return z, errDNSZoneConflict
		}
		return z, err
	}
	h.audit(ctx, auditEntry{Action: "dns.zone.create", ResourceType: "dns_zone", ResourceID: z.ID, ResourceName: z.Name,
		Outcome: outcomeSuccess, Details: d})
	return z, nil
}
