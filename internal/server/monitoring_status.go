package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/monitoring"
	"github.com/callmetechie/con10er/internal/store"
)

// Status pages (M32): public, read-only views of selected uptime checks at
// /status/<slug> (web UI) backed by GET /api/v1/public/status/<slug>. The
// public answer only holds the labels and descriptions the page defines,
// the status, availability per day and incidents with generated texts:
// no targets, addresses, error messages, hosts or tenant data.

// ---- management ----

func pageNotFound(err error) error {
	if isStoreNotFound(err) {
		return errStatus(http.StatusNotFound, "not_found", "Statusseite nicht gefunden")
	}
	return err
}

var slugUnsafe = regexp.MustCompile(`[^a-z0-9]+`)

// newPageSlug derives a slug from the title and appends 16 random
// characters (80 bits), so pages cannot be guessed.
func newPageSlug(title string) string {
	base := strings.Trim(slugUnsafe.ReplaceAllString(tenantSlug(title), "-"), "-")
	if len(base) > 40 {
		base = strings.Trim(base[:40], "-")
	}
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	tail := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
	if base == "" {
		return tail
	}
	return base + "-" + tail
}

func (h *handlers) toAPIPage(p store.StatusPage, stacks map[string]string) api.StatusPage {
	out := api.StatusPage{Id: p.ID, Title: p.Title, Description: p.Description, StackId: p.StackID, Slug: p.Slug,
		Path: "/status/" + p.Slug, Domain: p.Domain, Entries: []api.StatusPageEntry{}, Enabled: p.Enabled,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}
	if n, ok := stacks[p.StackID]; ok {
		out.StackName = &n
	}
	if h.opts.PublicURL != "" {
		out.Url = ptr(strings.TrimRight(h.opts.PublicURL, "/") + out.Path)
	}
	for _, e := range p.Entries {
		out.Entries = append(out.Entries, api.StatusPageEntry{CheckId: e.CheckID, Label: e.Label, Description: nonEmpty(e.Description)})
	}
	return out
}

func (h *handlers) stackNames(ctx context.Context) map[string]string {
	out := map[string]string{}
	envs, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return out
	}
	for _, e := range envs {
		if list, err := h.opts.Store.ListStacks(ctx, e.ID); err == nil {
			for _, s := range list {
				out[s.ID] = s.Name
			}
		}
	}
	return out
}

func (h *handlers) ListStatusPages(ctx context.Context, _ api.ListStatusPagesRequestObject) (api.ListStatusPagesResponseObject, error) {
	if _, err := require(ctx, auth.PermMonitoringRead); err != nil {
		return nil, err
	}
	pages, err := h.opts.Store.ListStatusPages(ctx)
	if err != nil {
		return nil, err
	}
	stacks := h.stackNames(ctx)
	out := api.ListStatusPages200JSONResponse{}
	for _, p := range pages {
		out = append(out, h.toAPIPage(p, stacks))
	}
	return out, nil
}

// applyPage validates the input of a status page.
func (h *handlers) applyPage(ctx context.Context, p *store.StatusPage, in api.StatusPageInput) error {
	p.Title = strings.TrimSpace(in.Title)
	if p.Title == "" || utf8.RuneCountInString(p.Title) > 100 {
		return badRequest("Titel fehlt oder ist zu lang")
	}
	p.Description = strings.TrimSpace(deref(in.Description))
	p.StackID = deref(in.StackId)
	if p.StackID != "" {
		s, err := h.opts.Store.GetStack(ctx, p.StackID)
		if err != nil {
			return badRequest("Projekt nicht gefunden")
		}
		if _, err := requireEnv(ctx, auth.PermStackRead, s.EnvironmentID); err != nil {
			return err
		}
	}
	p.Domain = strings.ToLower(strings.TrimSpace(deref(in.Domain)))
	if p.Domain != "" && !validHostname(p.Domain) {
		return badRequest("Domain ist kein gültiger Hostname")
	}
	p.Entries = nil
	seen := map[string]bool{}
	for _, e := range in.Entries {
		if seen[e.CheckId] {
			continue
		}
		seen[e.CheckId] = true
		if _, err := h.opts.Store.GetUptimeCheck(ctx, e.CheckId); err != nil {
			return badRequest("Uptime-Check nicht gefunden")
		}
		label := strings.TrimSpace(e.Label)
		if label == "" {
			return badRequest("Jeder Dienst braucht einen öffentlichen Namen")
		}
		p.Entries = append(p.Entries, store.StatusPageEntry{CheckID: e.CheckId, Label: label, Description: strings.TrimSpace(deref(e.Description))})
	}
	p.Enabled = in.Enabled == nil || *in.Enabled
	return nil
}

var hostnameRE = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

func validHostname(s string) bool { return len(s) <= 253 && hostnameRE.MatchString(s) }

func (h *handlers) CreateStatusPage(ctx context.Context, req api.CreateStatusPageRequestObject) (api.CreateStatusPageResponseObject, error) {
	if _, err := require(ctx, auth.PermMonitoringManage); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, badRequest("Angaben fehlen")
	}
	now := time.Now().UTC()
	p := store.StatusPage{ID: uuid.NewString(), CreatedBy: actorName(ctx), CreatedAt: now, UpdatedBy: actorName(ctx), UpdatedAt: now}
	if err := h.applyPage(ctx, &p, *req.Body); err != nil {
		return nil, err
	}
	p.Slug = newPageSlug(p.Title)
	if err := h.opts.Store.CreateStatusPage(ctx, p); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "status_page.create", ResourceType: "status_page", ResourceID: p.ID, ResourceName: p.Title,
		Outcome: outcomeSuccess, Details: map[string]any{"entries": len(p.Entries), "path": "/status/" + p.Slug}})
	return api.CreateStatusPage201JSONResponse(h.toAPIPage(p, h.stackNames(ctx))), nil
}

func (h *handlers) UpdateStatusPage(ctx context.Context, req api.UpdateStatusPageRequestObject) (api.UpdateStatusPageResponseObject, error) {
	if _, err := require(ctx, auth.PermMonitoringManage); err != nil {
		return nil, err
	}
	p, err := h.opts.Store.GetStatusPage(ctx, req.PageId)
	if err != nil {
		return nil, pageNotFound(err)
	}
	if req.Body == nil {
		return nil, badRequest("Angaben fehlen")
	}
	if err := h.applyPage(ctx, &p, *req.Body); err != nil {
		return nil, err
	}
	p.UpdatedBy, p.UpdatedAt = actorName(ctx), time.Now().UTC()
	if err := h.opts.Store.UpdateStatusPage(ctx, p); err != nil {
		return nil, pageNotFound(err)
	}
	h.audit(ctx, auditEntry{Action: "status_page.update", ResourceType: "status_page", ResourceID: p.ID, ResourceName: p.Title,
		Outcome: outcomeSuccess, Details: map[string]any{"entries": len(p.Entries), "enabled": p.Enabled}})
	return api.UpdateStatusPage200JSONResponse(h.toAPIPage(p, h.stackNames(ctx))), nil
}

func (h *handlers) DeleteStatusPage(ctx context.Context, req api.DeleteStatusPageRequestObject) (api.DeleteStatusPageResponseObject, error) {
	if _, err := require(ctx, auth.PermMonitoringManage); err != nil {
		return nil, err
	}
	p, err := h.opts.Store.GetStatusPage(ctx, req.PageId)
	if err != nil {
		return nil, pageNotFound(err)
	}
	if err := h.opts.Store.DeleteStatusPage(ctx, p.ID); err != nil {
		return nil, pageNotFound(err)
	}
	h.audit(ctx, auditEntry{Action: "status_page.delete", ResourceType: "status_page", ResourceID: p.ID, ResourceName: p.Title,
		Outcome: outcomeSuccess})
	return api.DeleteStatusPage204Response{}, nil
}

// ---- public view ----

var errPublicNotFound = errStatus(http.StatusNotFound, "not_found", "Statusseite nicht gefunden")

func publicServiceStatus(c store.UptimeCheck) api.PublicStatusServiceStatus {
	switch {
	case !c.Enabled || c.Status == statusUnknown:
		return api.PublicStatusServiceStatusUnknown
	case c.Status == statusDown:
		return api.PublicStatusServiceStatusOutage
	case c.Status == statusPartial || c.Status == statusSlow:
		return api.PublicStatusServiceStatusDegraded
	}
	return api.PublicStatusServiceStatusOperational
}

func dayStatus(d store.UptimeDay) api.PublicStatusDayStatus {
	switch {
	case d.Total == 0:
		return api.PublicStatusDayStatusNone
	case d.Up == d.Total && d.Slow*10 < d.Total:
		return api.PublicStatusDayStatusOk
	case float64(d.Up) >= 0.95*float64(d.Total):
		return api.PublicStatusDayStatusDegraded
	}
	return api.PublicStatusDayStatusOutage
}

func publicIncidentTitle(label, kind string) string {
	switch kind {
	case statusDown:
		return label + " nicht erreichbar"
	case statusSlow:
		return label + " verlangsamt"
	}
	return label + " eingeschränkt"
}

// publicIncidentText is generated from the kind and times only.
func publicIncidentText(kind string, i store.Incident, now time.Time) string {
	if i.EndedAt == nil {
		var what string
		switch kind {
		case statusDown:
			what = "Der Dienst ist nicht erreichbar"
		case statusSlow:
			what = "Der Dienst antwortet langsamer als üblich"
		default:
			what = "Der Dienst ist von einem Teil der Prüfpunkte nicht erreichbar"
		}
		return what + ". Wir prüfen die Ursache. Seit " + humanDuration(now.Sub(i.StartedAt)) + "."
	}
	var what string
	switch kind {
	case statusDown:
		what = "Der Dienst war nicht erreichbar"
	case statusSlow:
		what = "Der Dienst hat langsamer geantwortet als üblich"
	default:
		what = "Der Dienst war von einem Teil der Prüfpunkte nicht erreichbar"
	}
	return what + ", " + humanDuration(i.EndedAt.Sub(i.StartedAt)) + ". Behoben."
}

// publicStatus builds the public view of a page.
func (h *handlers) publicStatus(ctx context.Context, slug string, now time.Time) (api.PublicStatusPage, error) {
	ctx = store.Unscoped(ctx)
	p, err := h.opts.Store.GetStatusPageBySlug(ctx, slug)
	if err != nil || !p.Enabled {
		return api.PublicStatusPage{}, errPublicNotFound
	}
	tctx := store.WithTenant(ctx, p.TenantID)
	out := api.PublicStatusPage{Title: p.Title, Description: p.Description, Status: api.PublicStatusPageStatusOperational,
		Services: []api.PublicStatusService{}, Incidents: []api.PublicStatusIncident{}, GeneratedAt: now}
	var ids []string
	labels := map[string]string{}
	checks := map[string]store.UptimeCheck{}
	for _, e := range p.Entries {
		c, err := h.opts.Store.GetUptimeCheck(tctx, e.CheckID)
		if err != nil {
			continue // deleted or (never) of another tenant
		}
		ids, labels[c.ID], checks[c.ID] = append(ids, c.ID), e.Label, c
	}
	start := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -89)
	days, err := h.opts.Store.UptimeDays(tctx, ids, start)
	if err != nil {
		return out, err
	}
	byCheck := map[string]map[int64]store.UptimeDay{}
	for _, d := range days {
		if byCheck[d.CheckID] == nil {
			byCheck[d.CheckID] = map[int64]store.UptimeDay{}
		}
		byCheck[d.CheckID][d.Day.Unix()] = d
	}
	worst := 0
	for _, e := range p.Entries {
		c, ok := checks[e.CheckID]
		if !ok {
			continue
		}
		svc := api.PublicStatusService{Label: e.Label, Description: e.Description, Status: publicServiceStatus(c), Days: []api.PublicStatusDay{}}
		var total, up int64
		for i := range 90 {
			day := start.AddDate(0, 0, i)
			d := byCheck[c.ID][day.Unix()]
			total, up = total+d.Total, up+d.Up
			svc.Days = append(svc.Days, api.PublicStatusDay{Day: openapi_types.Date{Time: day}, Status: dayStatus(d)})
		}
		if total > 0 {
			svc.Availability90d = ptr(float32(float64(up) * 100 / float64(total)))
		}
		switch svc.Status {
		case api.PublicStatusServiceStatusOutage:
			worst = 2
		case api.PublicStatusServiceStatusDegraded:
			worst = max(worst, 1)
		}
		out.Services = append(out.Services, svc)
	}
	out.Status = []api.PublicStatusPageStatus{api.PublicStatusPageStatusOperational, api.PublicStatusPageStatusDegraded,
		api.PublicStatusPageStatusOutage}[worst]
	if len(ids) > 0 {
		incs, err := h.opts.Store.ListIncidents(tctx, store.IncidentFilter{CheckIDs: ids, Since: now.AddDate(0, 0, -90), Limit: 20})
		if err != nil {
			return out, err
		}
		for _, i := range incs {
			if i.Kind == statusExpiring || len(out.Incidents) == 10 {
				continue // certificates are an internal matter
			}
			kind := api.PublicStatusIncidentKind(i.Kind)
			if kind != api.PublicStatusIncidentKindDown && kind != api.PublicStatusIncidentKindSlow {
				kind = api.PublicStatusIncidentKindPartial
			}
			out.Incidents = append(out.Incidents, api.PublicStatusIncident{Service: labels[i.CheckID], Kind: kind,
				Title: publicIncidentTitle(labels[i.CheckID], i.Kind),
				Text:  publicIncidentText(i.Kind, i, now), StartedAt: i.StartedAt, EndedAt: i.EndedAt})
		}
	}
	return out, nil
}

func (h *handlers) GetPublicStatusPage(ctx context.Context, req api.GetPublicStatusPageRequestObject) (api.GetPublicStatusPageResponseObject, error) {
	out, err := h.publicStatus(ctx, req.Slug, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if ri := reqFrom(ctx); ri != nil && ri.w != nil {
		ri.w.Header().Set("Cache-Control", "public, max-age=30")
	}
	return api.GetPublicStatusPage200JSONResponse(out), nil
}

// statusFeed serves the incidents of a status page as Atom feed
// ("Updates abonnieren").
func (h *handlers) statusFeed(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	now := time.Now().UTC()
	page, err := h.publicStatus(r.Context(), slug, now)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	type link struct {
		Href string `xml:"href,attr"`
		Rel  string `xml:"rel,attr,omitempty"`
	}
	type entry struct {
		Title   string `xml:"title"`
		ID      string `xml:"id"`
		Updated string `xml:"updated"`
		Summary string `xml:"summary"`
	}
	type feed struct {
		XMLName xml.Name `xml:"http://www.w3.org/2005/Atom feed"`
		Title   string   `xml:"title"`
		ID      string   `xml:"id"`
		Updated string   `xml:"updated"`
		Link    link     `xml:"link"`
		Entries []entry  `xml:"entry"`
	}
	base := strings.TrimRight(h.opts.PublicURL, "/")
	f := feed{Title: page.Title, ID: "urn:con10er:status:" + slug, Updated: now.Format(time.RFC3339),
		Link: link{Href: base + "/status/" + slug, Rel: "alternate"}}
	for _, i := range page.Incidents {
		upd := i.StartedAt
		if i.EndedAt != nil {
			upd = *i.EndedAt
		}
		f.Entries = append(f.Entries, entry{Title: i.Title, ID: "urn:con10er:status:" + slug + ":" + strconv.FormatInt(i.StartedAt.Unix(), 10),
			Updated: upd.UTC().Format(time.RFC3339), Summary: i.Text})
	}
	w.Header().Set("Content-Type", "application/atom+xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=60")
	_, _ = w.Write([]byte(xml.Header))
	_ = xml.NewEncoder(w).Encode(f)
}

// ---- Prometheus export ----

const prometheusKey = "monitoring.prometheus"

type promSettings struct {
	Enabled   bool       `json:"enabled"`
	TokenHash string     `json:"tokenHash,omitempty"`
	CreatedAt *time.Time `json:"createdAt,omitempty"`
}

func (h *handlers) prometheusSettings(ctx context.Context) (promSettings, error) {
	var s promSettings
	raw, err := h.opts.Store.GetSetting(store.Unscoped(ctx), prometheusKey)
	if err != nil {
		if isStoreNotFound(err) {
			return s, nil
		}
		return s, err
	}
	err = json.Unmarshal([]byte(raw), &s)
	return s, err
}

func (s promSettings) toAPI() api.PrometheusSettings {
	return api.PrometheusSettings{Enabled: s.Enabled, HasToken: s.TokenHash != "", TokenCreatedAt: s.CreatedAt, Path: "/metrics"}
}

func (h *handlers) GetPrometheusSettings(ctx context.Context, _ api.GetPrometheusSettingsRequestObject) (api.GetPrometheusSettingsResponseObject, error) {
	if _, err := require(ctx, auth.PermSettingsManage); err != nil {
		return nil, err
	}
	s, err := h.prometheusSettings(ctx)
	if err != nil {
		return nil, err
	}
	return api.GetPrometheusSettings200JSONResponse(s.toAPI()), nil
}

func (h *handlers) UpdatePrometheusSettings(ctx context.Context, req api.UpdatePrometheusSettingsRequestObject) (api.UpdatePrometheusSettingsResponseObject, error) {
	if _, err := require(ctx, auth.PermSettingsManage); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, badRequest("Angaben fehlen")
	}
	s, err := h.prometheusSettings(ctx)
	if err != nil {
		return nil, err
	}
	s.Enabled = req.Body.Enabled
	var token string
	if deref(req.Body.RotateToken) || (s.Enabled && s.TokenHash == "") {
		b := make([]byte, 24)
		_, _ = rand.Read(b)
		token = "c10m_" + hex.EncodeToString(b)
		sum := sha256.Sum256([]byte(token))
		s.TokenHash, s.CreatedAt = hex.EncodeToString(sum[:]), ptr(time.Now().UTC())
	}
	raw, _ := json.Marshal(s)
	if err := h.opts.Store.SetSetting(store.Unscoped(ctx), prometheusKey, string(raw)); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "monitoring.prometheus.update", ResourceType: "settings", ResourceName: "prometheus",
		Outcome: outcomeSuccess, Details: map[string]any{"enabled": s.Enabled, "newToken": token != ""}})
	out := s.toAPI()
	if token != "" {
		out.Token = &token
	}
	return api.UpdatePrometheusSettings200JSONResponse(out), nil
}

// serveMetrics is the Prometheus export (text format 0.0.4) at /metrics:
// off by default, with a bearer token.
func (h *handlers) serveMetrics(w http.ResponseWriter, r *http.Request) {
	ctx := store.Unscoped(r.Context())
	s, err := h.prometheusSettings(ctx)
	if err != nil || !s.Enabled || s.TokenHash == "" {
		http.NotFound(w, r)
		return
	}
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	sum := sha256.Sum256([]byte(strings.TrimSpace(tok)))
	want, _ := hex.DecodeString(s.TokenHash)
	if !ok || subtle.ConstantTimeCompare(sum[:], want) != 1 {
		w.Header().Set("WWW-Authenticate", `Bearer realm="con10er-metrics"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	body, err := h.prometheusText(ctx, time.Now().UTC())
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write([]byte(body))
}

// promWriter collects metric families.
type promWriter struct {
	order []string
	help  map[string]string
	lines map[string][]string
}

func (p *promWriter) add(name, help string, labels [][2]string, v float64) {
	if p.help == nil {
		p.help, p.lines = map[string]string{}, map[string][]string{}
	}
	if _, ok := p.help[name]; !ok {
		p.order = append(p.order, name)
		p.help[name] = help
	}
	var parts []string
	for _, l := range labels {
		parts = append(parts, l[0]+`="`+promEscape(l[1])+`"`)
	}
	p.lines[name] = append(p.lines[name], name+"{"+strings.Join(parts, ",")+"} "+strconv.FormatFloat(v, 'f', -1, 64))
}

func promEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s)
}

func (p *promWriter) String() string {
	var b strings.Builder
	for _, n := range p.order {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s gauge\n", n, p.help[n], n)
		for _, l := range p.lines[n] {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

func (h *handlers) prometheusText(ctx context.Context, now time.Time) (string, error) {
	data, err := h.loadAlertData(ctx, now)
	if err != nil {
		return "", err
	}
	tenants := map[string]string{}
	if ts, err := h.opts.Store.ListTenants(ctx); err == nil {
		for _, t := range ts {
			tenants[t.ID] = t.Slug
		}
	}
	var p promWriter
	ids := make([]int64, 0, len(data.series))
	for id := range data.series {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		sr := data.series[id]
		a, ok := data.latest[id]
		if !ok {
			continue
		}
		e := data.envByID[sr.EnvironmentID]
		if sr.Container == "" {
			l := [][2]string{{"host", e.Name}, {"tenant", tenants[e.TenantID]}}
			p.add("con10er_host_cpu_percent", "CPU use of the host in percent (last minute)", l, a.CPU)
			p.add("con10er_host_memory_used_bytes", "Used memory of the host", l, a.Mem)
			p.add("con10er_host_memory_total_bytes", "Total memory of the host", l, a.MemLimit)
			p.add("con10er_host_disk_used_bytes", "Used bytes of the measured file system", l, a.Disk)
			p.add("con10er_host_disk_total_bytes", "Size of the measured file system", l, a.DiskTotal)
			p.add("con10er_host_network_receive_bytes_per_second", "Received bytes per second", l, a.Rx)
			p.add("con10er_host_network_transmit_bytes_per_second", "Sent bytes per second", l, a.Tx)
			continue
		}
		l := [][2]string{{"host", e.Name}, {"container", sr.Container}, {"stack", sr.Stack}, {"tenant", tenants[e.TenantID]}}
		p.add("con10er_container_cpu_percent", "CPU use of the container in percent of one CPU (last minute)", l, a.CPU)
		p.add("con10er_container_memory_used_bytes", "Used memory of the container", l, a.Mem)
		p.add("con10er_container_memory_limit_bytes", "Memory limit of the container (0 without limit)", l, a.MemLimit)
		p.add("con10er_container_network_receive_bytes_per_second", "Received bytes per second", l, a.Rx)
		p.add("con10er_container_network_transmit_bytes_per_second", "Sent bytes per second", l, a.Tx)
		p.add("con10er_container_restarts_last_hour", "Restarts in the last hour", l, float64(data.restarts[id]))
	}
	for _, c := range data.checks {
		if !c.Enabled {
			continue
		}
		l := [][2]string{{"check", c.Name}, {"kind", c.Kind}, {"tenant", tenants[c.TenantID]}}
		up := 0.0
		if c.Status != statusDown && c.Status != statusUnknown {
			up = 1
		}
		p.add("con10er_uptime_up", "1 when the check reached its target in the last run", l, up)
		if c.LastLatencyMs != nil {
			p.add("con10er_uptime_latency_milliseconds", "Response time of the last run", l, float64(*c.LastLatencyMs))
		}
		if c.TLSExpiresAt != nil {
			p.add("con10er_uptime_tls_expiry_days", "Days until the certificate expires", l, c.TLSExpiresAt.Sub(now).Hours()/24)
		}
	}
	rules, err := h.opts.Store.ListAlertRules(ctx)
	if err != nil {
		return "", err
	}
	states, err := h.opts.Store.ListAlertStates(ctx, "")
	if err != nil {
		return "", err
	}
	firing := map[string]int{}
	for _, s := range states {
		if s.Phase == monitoring.PhaseFiring {
			firing[s.RuleID]++
		}
	}
	for _, r := range rules {
		if r.Enabled {
			p.add("con10er_alerts_firing", "Subjects for which the alert rule fires", [][2]string{{"rule", r.Name},
				{"tenant", tenants[r.TenantID]}}, float64(firing[r.ID]))
		}
	}
	h.edgeCertMetrics(&p, now)
	return p.String(), nil
}

// edgeCertMetrics exports the certificates of CON10ER Edge: validity, the
// next attempt after a failure and the orders since the start (so that
// repeated issuance shows up before the CA's limits are reached).
func (h *handlers) edgeCertMetrics(p *promWriter, now time.Time) {
	if h.edge == nil || h.edge.certs == nil {
		return
	}
	counters := h.edge.certs.Counters()
	for _, st := range h.edge.certs.Status() {
		l := [][2]string{{"name", st.Name}}
		valid := 0.0
		if st.NotAfter != nil && st.NotAfter.After(now) {
			valid = 1
			p.add("con10er_edge_certificate_expiry_timestamp_seconds", "End of the certificate CON10ER Edge serves (Unix time)", l,
				float64(st.NotAfter.Unix()))
		}
		p.add("con10er_edge_certificate_valid", "1 when CON10ER Edge serves a valid certificate for the name", l, valid)
		next := 0.0
		if st.NextAttempt != nil {
			next = float64(st.NextAttempt.Unix())
		}
		p.add("con10er_edge_certificate_next_attempt_timestamp_seconds", "Next order after a failure or rate limit (0: none waiting)", l, next)
		rl := 0.0
		if st.RateLimited {
			rl = 1
		}
		p.add("con10er_edge_certificate_rate_limited", "1 while the CA's rate limit holds for the name", l, rl)
		c := counters[st.Name]
		p.add("con10er_edge_certificate_issued", "Certificates issued for the name since the start of CON10ER", l, float64(c.Issued))
		p.add("con10er_edge_certificate_order_failures", "Failed orders for the name since the start of CON10ER", l, float64(c.Failed))
	}
}
