package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/store"
)

// CON10ER Cloud (0.11.0): the shop creates a tenant per cloud subscription
// through the cloud API (service account with cloud:manage). The plan sets
// limits (stacks, people) and features (own hosts, SSO, four-eyes, alerts, audit export)
// of the tenant; the state follows the subscription: trial, active,
// past_due, suspended (no sign-in), read_only (sign in, look, download a
// Komplettsicherung) and finally deleted. Everything is behind
// CON10ER_CLOUD=on.

// CloudOptions configures CON10ER Cloud.
type CloudOptions struct {
	// Enabled switches the cloud API, the operator page and the lifecycle job on.
	Enabled bool
	// LifecycleInterval is how often the lifecycle job runs (default 1 hour,
	// negative disables the loop; tests call cloudLifecycle directly).
	LifecycleInterval time.Duration
	// Dial and Online replace the tunnel to the cloud hosts (tests).
	Dial   func(ctx context.Context, hostEnvID string) (net.Conn, error)
	Online func(hostEnvID string) bool
	// Disk replaces the free and total bytes of a cloud host (tests).
	Disk func(hostEnvID string) (free, total uint64, ok bool)
	// Now replaces the clock of the lifecycle (tests).
	Now func() time.Time
}

const (
	// Pages of the shop (below CON10ER_SHOP_URL): where a tenant changes its
	// plan (answers of plan_limit) and where the operator finds the customers.
	cloudShopAccountPath = "/de/konto/cloud"
	cloudShopAdminPath   = "/de/admin/kunden"
	// cloudReminderEarly and cloudReminderLate are the reminders before deletion.
	cloudReminderEarly = 7 * 24 * time.Hour
	cloudReminderLate  = 24 * time.Hour
	// cloudTrialGrace is how long a trial may run past its end without word from the shop.
	cloudTrialGrace = 3 * 24 * time.Hour
	// cloudForgetTimeout bounds removing the Komplettsicherungen of a deleted
	// tenant from its backup targets.
	cloudForgetTimeout = time.Minute
	// noticeCloud is the kind of user notices of CON10ER Cloud.
	noticeCloud = "cloud"
)

// cloudPlan is the default of a plan.
type cloudPlan struct {
	stacks, users int
	features      api.CloudFeatures
}

var cloudPlanOrder = []string{"start", "team", "business"}

var cloudPlans = map[string]cloudPlan{
	"start": {stacks: 3, users: 3},
	"team":  {stacks: 10, users: 10, features: api.CloudFeatures{OwnHosts: true, Sso: true, FourEyes: true, Alerts: true}},
	"business": {stacks: 30, users: -1, features: api.CloudFeatures{OwnHosts: true, Sso: true, FourEyes: true, Alerts: true, AuditExport: true,
		PrioritySupport: true}},
}

// cloudState serialises what changes cloud tenants, so parallel requests of
// the shop and the lifecycle job do not overwrite each other, and what
// counts against a limit between the check and the new row.
type cloudState struct {
	tenants sync.Mutex
	limits  keyLocks // by tenant
	slots   slotState
	keep    keepState
	holds   holdState
}

// cloudPlanName is the name of a plan in messages.
func cloudPlanName(plan string) string {
	if plan == "" {
		return "Cloud"
	}
	return "Cloud " + strings.ToUpper(plan[:1]) + plan[1:]
}

var (
	errCloudDisabled = errStatus(http.StatusNotFound, "cloud_disabled", "CON10ER Cloud ist auf diesem Server nicht eingeschaltet (CON10ER_CLOUD=on)")
	errCloudNotFound = errStatus(http.StatusNotFound, "not_found", "Cloud-Mandant nicht gefunden")
	errNotCloud      = errStatus(http.StatusNotFound, "not_cloud", "Der aktive Mandant ist kein Cloud-Mandant")
	errInvalidPlan   = errStatus(http.StatusUnprocessableEntity, "invalid_plan", "Unbekannter Plan: start, team oder business")
	errTenantDeleted = errStatus(http.StatusConflict, "tenant_deleted", "Der Cloud-Mandant ist gelöscht")
	errReadOnly      = errStatus(http.StatusForbidden, "tenant_read_only",
		"Dein Cloud-Abo ist gekündigt: der Arbeitsbereich ist nur noch lesbar. Anmelden, ansehen und die Komplettsicherung herunterladen geht bis zur Löschung.")
	errSuspended = errStatus(http.StatusForbidden, "tenant_suspended",
		"Dieser Arbeitsbereich ist gesperrt, meist wegen einer offenen Zahlung. Bezahle sie im Kundenbereich des Shops, dann läuft er wieder. Sonst hilft dir der Support.")
)

// cloudSlugRE is the form of a short name; cloudReserved are names nobody gets.
var (
	cloudSlugRE   = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}[a-z0-9]$`)
	cloudReserved = []string{"admin", "api", "app", "assets", "auth", "billing", "cloud", "con10er", "default", "demo", "docs", "help",
		"login", "mail", "manage", "root", "shop", "standard", "static", "status", "support", "system", "www"}
)

// cloudSlugProblem returns why slug cannot be used ("" when it can, apart from being taken).
func cloudSlugProblem(slug string) string {
	switch {
	case !cloudSlugRE.MatchString(slug):
		return "invalid"
	case slices.Contains(cloudReserved, slug) || strings.Contains(slug, "--"):
		return "reserved"
	}
	return ""
}

// planLimit are the fields of plan_limit and plan_feature answers.
type planLimit struct {
	Resource string
	Limit    int
	Used     int
	Plan     string
}

// body is the answer of an error; shop is the page where a tenant changes its plan.
func (e *httpError) body(shop string) api.Error {
	out := api.Error{Code: e.Code, Message: e.Message}
	if l := e.Limit; l != nil {
		out.Plan, out.UpgradeUrl = ptr(l.Plan), ptr(shop)
		if l.Resource != "" {
			out.Resource, out.Limit, out.Used = ptr(api.ErrorResource(l.Resource)), ptr(l.Limit), ptr(l.Used)
		}
	}
	return out
}

// shopBase is the shop without a trailing slash (CON10ER_SHOP_URL).
func (h *handlers) shopBase() string {
	if base := strings.TrimRight(h.opts.License.ShopURL, "/"); base != "" {
		return base
	}
	return defaultShopURL
}

// cloudUpgradeURL is where a tenant changes its plan.
func (h *handlers) cloudUpgradeURL() string { return h.shopBase() + cloudShopAccountPath }

func (h *handlers) cloudNow() time.Time {
	if h.opts.Cloud.Now != nil {
		return h.opts.Cloud.Now().UTC()
	}
	return time.Now().UTC()
}

// requireCloud admits callers with cloud:manage while CON10ER Cloud is on.
func (h *handlers) requireCloud(ctx context.Context) (*principal, error) {
	if !h.opts.Cloud.Enabled {
		return nil, errCloudDisabled
	}
	p, err := require(ctx, auth.PermCloudManage)
	if err != nil {
		return nil, err
	}
	h.shopTokenUsed(ctx, p)
	return p, nil
}

// cloudOf returns the cloud row of a tenant, ok false for other tenants.
func (h *handlers) cloudOf(ctx context.Context, tenantID string) (store.CloudTenant, bool) {
	if h.opts.Store == nil || tenantID == "" || tenantID == store.DefaultTenantID {
		return store.CloudTenant{}, false
	}
	c, err := h.opts.Store.GetCloudTenant(store.Unscoped(ctx), tenantID)
	if err != nil || c.State == store.CloudDeleted {
		return store.CloudTenant{}, false
	}
	return c, true
}

// activeCloud is the cloud row of the tenant ctx is scoped to.
func (h *handlers) activeCloud(ctx context.Context) (store.CloudTenant, bool) {
	t, ok := store.TenantFrom(ctx)
	if !ok {
		return store.CloudTenant{}, false
	}
	return h.cloudOf(ctx, t)
}

func cloudFeatures(plan string) api.CloudFeatures { return cloudPlans[plan].features }

// cloudFeatureOf maps a licence feature to the feature of a plan.
func cloudFeatureOf(f api.CloudFeatures, key string) (bool, bool) {
	switch key {
	case license.SSO:
		return f.Sso, true
	case license.FourEyes:
		return f.FourEyes, true
	case license.MonitoringAlerts:
		return f.Alerts, true
	case featureAuditExport:
		return f.AuditExport, true
	case license.PrioritySupport:
		return f.PrioritySupport, true
	}
	return false, false
}

// featureAuditExport is the audit export: free outside CON10ER Cloud, a plan feature in it.
const featureAuditExport = "audit_export"

// tenantFeature reports whether a feature is available in the tenant ctx is
// scoped to: for cloud tenants the plan decides, otherwise the licence.
func (h *handlers) tenantFeature(ctx context.Context, key string) bool {
	if c, ok := h.activeCloud(ctx); ok {
		if on, known := cloudFeatureOf(cloudFeatures(c.Plan), key); known {
			return on
		}
	}
	if key == featureAuditExport {
		return true
	}
	return h.licenseLimits().Has(key)
}

// requireTenantFeature refuses a request when the tenant lacks a feature:
// plan_feature for cloud tenants, the licence message otherwise.
func (h *handlers) requireTenantFeature(ctx context.Context, key string) error {
	if h.tenantFeature(ctx, key) {
		return nil
	}
	if c, ok := h.activeCloud(ctx); ok {
		return errPlanFeature(c.Plan, licenseFeatureName(key))
	}
	return errLicense(key)
}

func errPlanFeature(plan, what string) error {
	return &httpError{Status: http.StatusForbidden, Code: "plan_feature", Limit: &planLimit{Plan: plan},
		Message: fmt.Sprintf("%s gehört nicht zum Plan %s. Ein größerer Plan schaltet es frei.", what, cloudPlanName(plan))}
}

func errPlanLimit(c store.CloudTenant, resource string, limit, used int) error {
	what := map[string]string{"stacks": "Stacks", "users": "Benutzer"}[resource]
	return &httpError{Status: http.StatusForbidden, Code: "plan_limit",
		Limit: &planLimit{Resource: resource, Limit: limit, Used: used, Plan: c.Plan},
		Message: fmt.Sprintf("Alle %d %s des Plans %s sind belegt. Bestehendes läuft weiter; für mehr wechsle den Plan im Shop.",
			limit, what, cloudPlanName(c.Plan))}
}

// errOwnHosts is the answer to connecting a host without the plan for it.
func errOwnHosts(plan string) error {
	return &httpError{Status: http.StatusForbidden, Code: "plan_feature", Limit: &planLimit{Plan: plan},
		Message: fmt.Sprintf("Eigene Hosts gehören nicht zum Plan %s. Deine Stacks laufen in der CON10ER Cloud; ab dem Plan %s bindest du zusätzlich eigene Hosts an.",
			cloudPlanName(plan), cloudPlanName("team"))}
}

// cloudCheckOwnHosts refuses another host of a cloud tenant whose plan has
// no own hosts. Their number is not limited: stacks on them count like all.
func (h *handlers) cloudCheckOwnHosts(ctx context.Context, tenantID string) error {
	c, ok := h.cloudOf(ctx, tenantID)
	if !ok || cloudFeatures(c.Plan).OwnHosts {
		return nil
	}
	return errOwnHosts(c.Plan)
}

// cloudHoldLimits keeps others from using up a limit of a cloud tenant
// between the check and the new row; call the returned function afterwards.
func (h *handlers) cloudHoldLimits(ctx context.Context, tenantID string) func() {
	if _, ok := h.cloudOf(ctx, tenantID); !ok {
		return func() {}
	}
	done, err := h.cloud.limits.lock(context.WithoutCancel(ctx), tenantID)
	if err != nil {
		return func() {} // cannot happen: the context has no end
	}
	return done
}

// cloudCheckUsers refuses another person above the plan of a cloud tenant.
func (h *handlers) cloudCheckUsers(ctx context.Context, tenantID string) error {
	return h.cloudCheckNewUsers(ctx, tenantID, 1)
}

// cloudCheckNewUsers refuses n more people when they do not fit the plan.
func (h *handlers) cloudCheckNewUsers(ctx context.Context, tenantID string, n int) error {
	c, ok := h.cloudOf(ctx, tenantID)
	if !ok || c.LimitUsers < 0 {
		return nil
	}
	u, err := h.opts.Store.CloudUsageOf(store.Unscoped(ctx), tenantID)
	if err != nil {
		return err
	}
	if n > 0 && u.Users+n > c.LimitUsers {
		return errPlanLimit(c, "users", c.LimitUsers, u.Users)
	}
	return nil
}

// cloudAgentOnly refuses direct connections (socket, TCP, Kubernetes) to
// people of cloud tenants: they connect their own hosts through the agent,
// which reaches the server, never the other way round.
func (h *handlers) cloudAgentOnly(ctx context.Context) error {
	if p, ok := principalFrom(ctx); ok && p.Grants.PlatformAdmin() {
		return nil
	}
	if _, ok := h.activeCloud(ctx); ok {
		return errStatus(http.StatusForbidden, "cloud_agent_only", "In CON10ER Cloud bindest du Hosts über den Agent an")
	}
	return nil
}

// tenantOfCtx is the tenant ctx is scoped to, the default tenant when it is not.
func tenantOfCtx(ctx context.Context) string {
	if t, ok := store.TenantFrom(ctx); ok {
		return t
	}
	return store.DefaultTenantID
}

// cloudEnrollCheck is asked by the hub before an agent registers: a host
// the plan does not include is turned away (hosts registered before always
// come back), and read-only or suspended tenants connect nothing. The hub calls done
// when the host is registered.
func (h *handlers) cloudEnrollCheck(ctx context.Context, e store.Environment) (done func(), err error) {
	done = h.cloudHoldLimits(ctx, e.TenantID)
	reason := "tenant_state"
	if err = h.cloudJobAllowed(ctx, e.ID); err == nil && e.AgentCertSerial == "" {
		reason, err = "plan_feature", h.cloudCheckOwnHosts(ctx, e.TenantID)
	}
	if err != nil {
		done()
		h.audit(withActor(ctx, actor{Type: "system", Name: "agent"}), auditEntry{Action: "agent.enroll", ResourceType: "environment",
			ResourceID: e.ID, ResourceName: e.Name, EnvironmentID: e.ID, TenantID: e.TenantID, Outcome: outcomeDenied,
			Details: map[string]any{"reason": reason}})
		return nil, err
	}
	return done, nil
}

// ---- guard of read-only and suspended tenants ----

// cloudGuard refuses requests in suspended cloud tenants and changes in
// read-only ones. It runs after authentication and in the internal API of
// the assistant, so tools and plans are refused the same way.
func (h *handlers) cloudGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := h.cloudRefuses(r)
		if err == nil {
			err = h.slotRefuses(r)
		}
		if err != nil {
			h.writeAPIError(w, r, err)
			return
		}
		if p, ok := principalFrom(r.Context()); ok && p.Grants != nil && p.View == nil && isUpgrade(r) {
			// Terminals of a cloud tenant end when it is suspended or read-only.
			if c, ok := h.cloudOf(r.Context(), p.Grants.Tenant()); ok {
				w = h.trackViewConn(w, r, store.ViewSession{ID: cloudConns(c.TenantID), ExpiresAt: time.Now().Add(cloudConnMax)})
			}
		}
		next.ServeHTTP(w, r)
	})
}

// cloudConnMax is the longest a terminal of a cloud tenant stays open.
const cloudConnMax = 24 * time.Hour

// cloudConns names the open connections of a cloud tenant.
func cloudConns(tenantID string) string { return "cloud:" + tenantID }

func (h *handlers) cloudRefuses(r *http.Request) error {
	p, ok := principalFrom(r.Context())
	if !ok || p.Grants == nil || p.Grants.PlatformAdmin() || h.opts.Store == nil {
		return nil
	}
	tenant := p.Grants.Tenant()
	if tenant == "" || tenant == store.DefaultTenantID {
		return nil
	}
	st, err := h.opts.Store.CloudState(store.Unscoped(r.Context()), tenant)
	if err != nil {
		return err
	}
	if cloudAlwaysAllowed(r.URL.Path) {
		return nil
	}
	switch st {
	case store.CloudSuspended, store.CloudDeleted:
		// The operator may still look at a suspended tenant ("Ansicht übernehmen").
		if p.View != nil && !cloudWrite(r.Method, r.URL.Path) {
			return nil
		}
		return errSuspended
	case store.CloudReadOnly:
		if cloudWrite(r.Method, r.URL.Path) && !cloudReadOnlyAllowed(r.Method, r.URL.Path) {
			return errReadOnly
		}
	}
	return nil
}

// cloudWrite reports whether a request changes something: every method but
// GET, HEAD and OPTIONS, and the terminals (WebSockets over GET).
func cloudWrite(method, path string) bool {
	if method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions {
		return true
	}
	return strings.HasSuffix(path, "/exec") || strings.HasSuffix(path, "/host-shell") || strings.HasSuffix(path, "/attach")
}

// cloudPath is the path of a request below /api/v1.
func cloudPath(path string) string {
	return "/" + strings.TrimPrefix(strings.TrimPrefix(path, "/api/v1"), "/")
}

// cloudAlwaysAllowed are requests of a person that never touch the tenant:
// ending a borrowed view and signing out.
func cloudAlwaysAllowed(path string) bool {
	path = cloudPath(path)
	return path == "/view-sessions/current" || strings.HasPrefix(path, "/view-sessions/current/") || path == "/auth/logout"
}

// cloudReadOnlyAllowed are the changes a read-only tenant may still make:
// its own account (password, second factor, sessions, sign-out) and a
// Komplettsicherung to download and check.
func cloudReadOnlyAllowed(method, path string) bool {
	path = cloudPath(path)
	switch {
	case strings.HasPrefix(path, "/auth/"):
		return true
	case method == http.MethodPost && (path == "/full-backups" || path == "/full-backups/estimate" || path == "/full-backups/selection"):
		return true
	case strings.HasPrefix(path, "/full-backups/key"):
		return true
	case method == http.MethodPost && strings.HasPrefix(path, "/full-backups/files/"):
		// Whether the file is good; it reads, the test restore as well.
		return strings.HasSuffix(path, "/check") || strings.HasSuffix(path, "/test-restore")
	}
	return false
}

// cloudJobAllowed refuses jobs on hosts of read-only or suspended cloud
// tenants: their agents no longer act.
func (h *handlers) cloudJobAllowed(ctx context.Context, envID string) error {
	if envID == "" || h.opts.Store == nil {
		return nil
	}
	e, err := h.opts.Store.GetEnvironment(store.Unscoped(ctx), envID)
	if err != nil {
		return nil //nolint:nilerr // the job reports unknown hosts itself
	}
	st, err := h.opts.Store.CloudState(store.Unscoped(ctx), e.TenantID)
	if err != nil {
		return err
	}
	switch st {
	case store.CloudReadOnly, store.CloudDeleted:
		return errReadOnly
	case store.CloudSuspended:
		return errSuspended
	}
	return nil
}

// cloudLoginRefused refuses the sign-in of people of suspended cloud tenants.
func (h *handlers) cloudLoginRefused(ctx context.Context, u store.User) error {
	if u.TenantID == "" || u.TenantID == store.DefaultTenantID || h.opts.Store == nil {
		return nil
	}
	st, err := h.opts.Store.CloudState(store.Unscoped(ctx), u.TenantID)
	if err != nil {
		return err
	}
	if st == store.CloudSuspended || st == store.CloudDeleted {
		return errSuspended
	}
	return nil
}

// ---- API ----

// toAPICloud describes a cloud tenant with its current usage.
func (h *handlers) toAPICloud(ctx context.Context, c store.CloudTenant) (api.CloudTenant, error) {
	out := api.CloudTenant{TenantId: c.TenantID, Slug: c.Slug, Name: c.Name, ExternalRef: c.ExternalRef, Plan: api.CloudPlan(c.Plan),
		Limits: api.CloudLimits{Stacks: c.LimitStacks, Users: c.LimitUsers}, LimitsOverridden: c.LimitsOverridden,
		PlanLimits: api.CloudLimits{Stacks: cloudPlans[c.Plan].stacks, Users: cloudPlans[c.Plan].users},
		Features:   cloudFeatures(c.Plan), State: api.CloudTenantState(c.State), StateSince: c.StateSince, TrialEndsAt: c.TrialEndsAt, ReadOnlyUntil: c.ReadOnlyUntil,
		DeleteAt: c.DeleteAt, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
		Admin: api.CloudAdmin{UserId: c.AdminUserID, Email: c.AdminEmail, InviteStatus: api.CloudAdminInviteStatusExpired}}
	if c.State == store.CloudDeleted {
		return out, nil
	}
	uctx := store.Unscoped(ctx)
	u, err := h.opts.Store.CloudUsageOf(uctx, c.TenantID)
	if err != nil {
		return out, err
	}
	out.Usage = api.CloudUsage{Stacks: u.Stacks, Users: u.Users, OwnHosts: u.Hosts}
	set, err := h.cloudSettings(ctx)
	if err != nil {
		return out, err
	}
	mb, full, err := h.storageUse(ctx, c.TenantID, set)
	if err != nil {
		return out, err
	}
	out.StorageMb, out.StorageFull = ptr(int(mb)), ptr(full)
	if admin, err := h.opts.Store.GetUser(uctx, c.AdminUserID); err == nil {
		out.Admin.Email = admin.Email
		if admin.Email == "" {
			out.Admin.Email = c.AdminEmail
		}
		switch invites, err := h.opts.Store.OpenEmailTokens(uctx, store.EmailTokenInvite); {
		case admin.PasswordHash != "" || admin.AuthSource == store.AuthSourceExternal:
			out.Admin.InviteStatus = api.CloudAdminInviteStatusAccepted
		case err == nil && invites[admin.ID].After(time.Now()):
			out.Admin.InviteStatus = api.CloudAdminInviteStatusSent
		}
	}
	return out, nil
}

func (h *handlers) loadCloud(ctx context.Context, id string) (store.CloudTenant, error) {
	c, err := h.opts.Store.GetCloudTenant(store.Unscoped(ctx), id)
	if isStoreNotFound(err) {
		return c, errCloudNotFound
	}
	return c, err
}

// idempotent runs a changing request once per Idempotency-Key: the same key
// with the same request gets the stored answer, another request 409.
func (h *handlers) idempotent(ctx context.Context, p *principal, key *string, op string, body any, run func() (int, any, error)) (int, []byte, error) {
	encode := func(status int, v any) (int, []byte, error) {
		if v == nil {
			return status, nil, nil
		}
		b, err := json.Marshal(v)
		return status, b, err
	}
	h.cloud.tenants.Lock()
	defer h.cloud.tenants.Unlock()
	k := strings.TrimSpace(deref(key))
	if k == "" {
		status, v, err := run()
		if err != nil {
			return 0, nil, err
		}
		return encode(status, v)
	}
	if len(k) > 200 {
		return 0, nil, badRequest("Idempotency-Key: höchstens 200 Zeichen")
	}
	raw, _ := json.Marshal(body)
	sum := sha256.Sum256(append([]byte(op+"\n"), raw...))
	hash := hex.EncodeToString(sum[:])
	stored := p.User.ID + "|" + k
	uctx := store.Unscoped(ctx)
	if a, err := h.opts.Store.GetIdempotentAnswer(uctx, stored); err == nil {
		if a.BodyHash != hash {
			return 0, nil, errStatus(http.StatusConflict, "idempotency_conflict",
				"Dieser Idempotency-Key wurde schon für eine andere Anfrage benutzt")
		}
		return a.Status, []byte(a.Response), nil
	} else if !isStoreNotFound(err) {
		return 0, nil, err
	}
	status, v, err := run()
	if err != nil {
		return 0, nil, err
	}
	status, b, err := encode(status, v)
	if err != nil {
		return 0, nil, err
	}
	if err := h.opts.Store.PutIdempotentAnswer(uctx, store.IdempotentAnswer{Key: stored, BodyHash: hash, Status: status,
		Response: string(b), At: time.Now().UTC()}); err != nil {
		h.log.WarnContext(ctx, "storing an idempotent answer failed", "error", err)
	}
	return status, b, nil
}

func decodeCloud(b []byte) (api.CloudTenant, error) {
	var out api.CloudTenant
	err := json.Unmarshal(b, &out)
	return out, err
}

func (h *handlers) ListCloudTenants(ctx context.Context, req api.ListCloudTenantsRequestObject) (api.ListCloudTenantsResponseObject, error) {
	if _, err := h.requireCloud(ctx); err != nil {
		return nil, err
	}
	f := store.CloudTenantFilter{ExternalRef: deref(req.Params.ExternalRef)}
	if req.Params.State != nil {
		f.State = string(*req.Params.State)
	}
	list, err := h.opts.Store.ListCloudTenants(store.Unscoped(ctx), f)
	if err != nil {
		return nil, err
	}
	out := make(api.ListCloudTenants200JSONResponse, 0, len(list))
	for _, c := range list {
		a, err := h.toAPICloud(ctx, c)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

func (h *handlers) GetCloudTenant(ctx context.Context, req api.GetCloudTenantRequestObject) (api.GetCloudTenantResponseObject, error) {
	if _, err := h.requireCloud(ctx); err != nil {
		return nil, err
	}
	c, err := h.loadCloud(ctx, req.TenantId)
	if err != nil {
		return nil, err
	}
	a, err := h.toAPICloud(ctx, c)
	if err != nil {
		return nil, err
	}
	return api.GetCloudTenant200JSONResponse(a), nil
}

// cloudLimits validates limits given by the shop or the operator.
func cloudLimits(l *api.CloudLimits) error {
	if l == nil {
		return nil
	}
	if l.Stacks < -1 || l.Users < -1 || l.Stacks > 100000 || l.Users > 100000 {
		return errStatus(http.StatusUnprocessableEntity, "invalid_limits", "Limits: ganze Zahlen ab 0, -1 = unbegrenzt")
	}
	return nil
}

func (h *handlers) CreateCloudTenant(ctx context.Context, req api.CreateCloudTenantRequestObject) (api.CreateCloudTenantResponseObject, error) {
	p, err := h.requireCloud(ctx)
	if err != nil {
		return nil, err
	}
	b := *req.Body
	status, raw, err := h.idempotent(ctx, p, req.Params.IdempotencyKey, "create", b, func() (int, any, error) {
		return h.createCloud(ctx, p, b)
	})
	if err != nil {
		return nil, err
	}
	out, err := decodeCloud(raw)
	if err != nil {
		return nil, err
	}
	if status == http.StatusOK {
		return api.CreateCloudTenant200JSONResponse(out), nil
	}
	return api.CreateCloudTenant201JSONResponse(out), nil
}

func (h *handlers) createCloud(ctx context.Context, p *principal, b api.CloudTenantCreate) (int, any, error) {
	uctx := store.Unscoped(ctx)
	ref := strings.TrimSpace(b.ExternalRef)
	if ref == "" || len(ref) > 200 {
		return 0, nil, badRequest("externalRef fehlt oder ist zu lang")
	}
	// The same subscription twice: the tenant that exists.
	if c, err := h.opts.Store.GetCloudTenantByRef(uctx, ref); err == nil {
		a, err := h.toAPICloud(ctx, c)
		return http.StatusOK, a, err
	} else if !isStoreNotFound(err) {
		return 0, nil, err
	}
	slug := strings.TrimSpace(b.Slug)
	if why := cloudSlugProblem(slug); why != "" {
		return 0, nil, errStatus(http.StatusUnprocessableEntity, "invalid_slug",
			"Kurzname: 3–32 Zeichen, Kleinbuchstaben, Ziffern und Bindestriche, beginnt mit einem Buchstaben; manche Namen sind reserviert")
	}
	plan, ok := cloudPlans[b.Plan]
	if !ok {
		return 0, nil, errInvalidPlan
	}
	name, err := validName(b.Name, "Name")
	if err != nil {
		return 0, nil, err
	}
	adminName := strings.TrimSpace(b.AdminName)
	if adminName == "" || len(adminName) > 128 {
		return 0, nil, badRequest("adminName: 1–128 Zeichen")
	}
	email, err := normalizeEmail(b.AdminEmail)
	if err != nil || email == "" {
		return 0, nil, badRequest("adminEmail: gültige E-Mail-Adresse")
	}
	if err := cloudLimits(b.Limits); err != nil {
		return 0, nil, err
	}
	if taken, err := h.opts.Store.SlugTaken(uctx, slug); err != nil {
		return 0, nil, err
	} else if taken {
		return 0, nil, errStatus(http.StatusConflict, "slug_taken", "Dieser Kurzname ist vergeben")
	}
	if inUse, err := h.opts.Store.EmailInUse(uctx, email, ""); err != nil {
		return 0, nil, err
	} else if inUse {
		return 0, nil, errStatus(http.StatusConflict, "email_taken",
			"Diese E-Mail-Adresse hat schon ein Konto auf diesem Server. Statt eines zweiten Kontos gibt man diesem Konto eine Rolle im Mandanten (Mandanten-Berechtigung).")
	}
	if !h.mailAvailable(ctx) {
		return 0, nil, errMailUnavailable
	}
	if limit := h.license().Limit(licMaxTenants); limit >= 0 {
		ts, err := h.opts.Store.ListTenants(uctx)
		if err != nil {
			return 0, nil, err
		}
		if len(ts) >= limit {
			return 0, nil, errStatus(http.StatusConflict, "tenant_limit", "Die Lizenz dieses Servers erlaubt keine weiteren Mandanten")
		}
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	t := store.Tenant{ID: uuid.NewString(), Name: name, Slug: slug, Status: store.TenantActive, ContactEmail: email,
		CreatedBy: p.User.Username, CreatedAt: now, UpdatedBy: p.User.Username, UpdatedAt: now, Kind: store.TenantKindCloud}
	if err := h.opts.Store.CreateTenant(uctx, t); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return 0, nil, errStatus(http.StatusConflict, "slug_taken", "Dieser Kurzname ist vergeben")
		}
		return 0, nil, err
	}
	c := store.CloudTenant{TenantID: t.ID, Slug: slug, Name: name, ExternalRef: ref, Plan: b.Plan, LimitStacks: plan.stacks,
		LimitUsers: plan.users, State: store.CloudActive, StateSince: now, AdminEmail: email, CreatedAt: now, UpdatedAt: now}
	if b.TrialEndsAt != nil {
		c.State, c.TrialEndsAt = store.CloudTrial, ptr(b.TrialEndsAt.UTC())
	}
	if b.Limits != nil && (b.Limits.Stacks != plan.stacks || b.Limits.Users != plan.users) {
		c.LimitStacks, c.LimitUsers, c.LimitsOverridden = b.Limits.Stacks, b.Limits.Users, true
	}
	undo := func() { _ = h.opts.Store.PurgeTenant(uctx, t.ID, now) }
	undoAll := func() {
		undo()
		_ = h.opts.Store.DeleteCloudTenant(uctx, t.ID)
	}
	if err := h.opts.Store.CreateCloudTenant(uctx, c); err != nil {
		undo()
		if errors.Is(err, store.ErrConflict) {
			// Created by a parallel request meanwhile.
			if c, err := h.opts.Store.GetCloudTenantByRef(uctx, ref); err == nil {
				a, err := h.toAPICloud(ctx, c)
				return http.StatusOK, a, err
			}
		}
		return 0, nil, err
	}
	tctx := store.WithTenant(uctx, t.ID)
	u, err := h.opts.Auth.CreateAccount(tctx, auth.NewAccount{Email: email, DisplayName: adminName, Role: auth.RoleAdministrator})
	if err == nil {
		err = h.opts.Store.SetUserEmail(tctx, u.ID, email, nil, "", now)
	}
	if err != nil {
		undoAll()
		if msg, ok := validationMessage(err); ok {
			return 0, nil, badRequest(msg)
		}
		if errors.Is(err, store.ErrConflict) {
			return 0, nil, errStatus(http.StatusConflict, "email_taken", "Diese E-Mail-Adresse hat schon ein Konto auf diesem Server")
		}
		return 0, nil, err
	}
	c.AdminUserID = u.ID
	if err := h.opts.Store.UpdateCloudTenant(uctx, c); err != nil {
		undoAll()
		return 0, nil, err
	}
	h.audit(ctx, auditEntry{Action: "cloud.tenant.create", ResourceType: "tenant", ResourceID: t.ID, ResourceName: t.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"slug": slug, "plan": c.Plan, "state": c.State, "externalRef": ref,
			"admin": email, "limits": map[string]int{"stacks": c.LimitStacks, "users": c.LimitUsers}}})
	if u, err = h.opts.Store.GetUser(uctx, u.ID); err == nil {
		if err := h.sendCloudInvite(ctx, u); err != nil {
			h.log.WarnContext(ctx, "cloud invitation failed", "tenant", t.ID, "error", err)
		} else {
			h.audit(ctx, auditEntry{Action: "cloud.tenant.invite", ResourceType: "tenant", ResourceID: t.ID, ResourceName: t.Name,
				Outcome: outcomeSuccess, Details: map[string]any{"email": email}})
		}
	}
	a, err := h.toAPICloud(ctx, c)
	return http.StatusCreated, a, err
}

func (h *handlers) UpdateCloudTenant(ctx context.Context, req api.UpdateCloudTenantRequestObject) (api.UpdateCloudTenantResponseObject, error) {
	p, err := h.requireCloud(ctx)
	if err != nil {
		return nil, err
	}
	b := *req.Body
	_, raw, err := h.idempotent(ctx, p, req.Params.IdempotencyKey, "update:"+req.TenantId, b, func() (int, any, error) {
		a, err := h.updateCloud(ctx, p, req.TenantId, b)
		return http.StatusOK, a, err
	})
	if err != nil {
		return nil, err
	}
	out, err := decodeCloud(raw)
	if err != nil {
		return nil, err
	}
	return api.UpdateCloudTenant200JSONResponse(out), nil
}

var cloudPatchStates = []string{store.CloudTrial, store.CloudActive, store.CloudPastDue, store.CloudSuspended, store.CloudReadOnly}

func (h *handlers) updateCloud(ctx context.Context, p *principal, id string, b api.CloudTenantUpdate) (api.CloudTenant, error) {
	uctx := store.Unscoped(ctx)
	c, err := h.loadCloud(ctx, id)
	if err != nil {
		return api.CloudTenant{}, err
	}
	if c.State == store.CloudDeleted {
		return api.CloudTenant{}, errTenantDeleted
	}
	t, err := h.opts.Store.GetTenant(uctx, c.TenantID)
	if err != nil {
		return api.CloudTenant{}, tenantNotFound(err)
	}
	changes := map[string]any{}
	if b.Name != nil {
		n, err := validName(*b.Name, "Name")
		if err != nil {
			return api.CloudTenant{}, err
		}
		if n != c.Name {
			changes["name"] = map[string]any{"from": c.Name, "to": n}
			c.Name, t.Name = n, n
		}
	}
	if b.ExternalRef != nil {
		ref := strings.TrimSpace(*b.ExternalRef)
		if ref == "" || len(ref) > 200 {
			return api.CloudTenant{}, badRequest("externalRef fehlt oder ist zu lang")
		}
		if ref != c.ExternalRef {
			// h.cloud.tenants is held: nobody takes it in between.
			if _, err := h.opts.Store.GetCloudTenantByRef(uctx, ref); err == nil {
				return api.CloudTenant{}, errStatus(http.StatusConflict, "external_ref_taken", "Ein anderer Mandant hat diese externalRef")
			} else if !isStoreNotFound(err) {
				return api.CloudTenant{}, err
			}
			changes["externalRef"] = map[string]any{"from": c.ExternalRef, "to": ref}
			c.ExternalRef = ref
		}
	}
	if b.Plan != nil && *b.Plan != c.Plan {
		plan, ok := cloudPlans[*b.Plan]
		if !ok {
			return api.CloudTenant{}, errInvalidPlan
		}
		changes["plan"] = map[string]any{"from": c.Plan, "to": *b.Plan}
		c.Plan = *b.Plan
		if !c.LimitsOverridden {
			c.LimitStacks, c.LimitUsers = plan.stacks, plan.users
		}
	} else if b.Plan != nil {
		if _, ok := cloudPlans[*b.Plan]; !ok {
			return api.CloudTenant{}, errInvalidPlan
		}
	}
	if b.Limits != nil {
		if err := cloudLimits(b.Limits); err != nil {
			return api.CloudTenant{}, err
		}
		plan := cloudPlans[c.Plan]
		changes["limits"] = map[string]any{"from": map[string]int{"stacks": c.LimitStacks, "users": c.LimitUsers},
			"to": map[string]int{"stacks": b.Limits.Stacks, "users": b.Limits.Users}}
		c.LimitStacks, c.LimitUsers = b.Limits.Stacks, b.Limits.Users
		// Limits equal to the plan's end the override.
		c.LimitsOverridden = b.Limits.Stacks != plan.stacks || b.Limits.Users != plan.users
	}
	setDate := func(name string, cur **time.Time, v *time.Time) {
		if v == nil {
			return
		}
		x := v.UTC()
		if *cur == nil || !(*cur).Equal(x) {
			changes[name] = x
			*cur = &x
		}
	}
	stateFrom := c.State
	if b.State != nil && *b.State != c.State {
		if !slices.Contains(cloudPatchStates, *b.State) {
			return api.CloudTenant{}, errStatus(http.StatusUnprocessableEntity, "invalid_state",
				"Zustand: trial, active, past_due, suspended oder read_only (gelöscht wird mit DELETE)")
		}
		c.State, c.StateSince = *b.State, time.Now().UTC().Truncate(time.Microsecond)
		switch c.State {
		case store.CloudTrial:
			c.TrialNoticedAt = nil
			fallthrough
		case store.CloudActive, store.CloudPastDue:
			// The subscription runs again: a deletion planned before must not
			// come back with the next cancellation.
			c.ReadOnlyUntil, c.DeleteAt, c.Reminded7dAt, c.Reminded1dAt = nil, nil, nil, nil
		}
	}
	setDate("trialEndsAt", &c.TrialEndsAt, b.TrialEndsAt)
	setDate("readOnlyUntil", &c.ReadOnlyUntil, b.ReadOnlyUntil)
	setDate("deleteAt", &c.DeleteAt, b.DeleteAt)
	if changes["deleteAt"] != nil {
		c.Reminded7dAt, c.Reminded1dAt = nil, nil // a new date gets its reminders again
	}
	if reason := strings.TrimSpace(deref(b.Reason)); reason != "" {
		changes["reason"] = truncate(reason, 500)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	c.UpdatedAt = now
	if err := h.opts.Store.UpdateCloudTenant(uctx, c); err != nil {
		return api.CloudTenant{}, err
	}
	// The tenant itself: name and the sign-in switch.
	wantStatus := store.TenantActive
	if c.State == store.CloudSuspended {
		wantStatus = store.TenantSuspended
	}
	if t.Status != wantStatus || changes["name"] != nil {
		t.Status, t.UpdatedBy, t.UpdatedAt = wantStatus, p.User.Username, now
		if err := h.opts.Store.UpdateTenant(uctx, t); err != nil {
			return api.CloudTenant{}, err
		}
	}
	if len(changes) > 0 {
		h.audit(ctx, auditEntry{Action: "cloud.tenant.update", ResourceType: "tenant", ResourceID: c.TenantID, ResourceName: c.Name,
			Outcome: outcomeSuccess, Details: changes})
	}
	if stateFrom != c.State {
		ended := 0
		if c.State == store.CloudSuspended {
			ended = h.endTenantSessions(ctx, c.TenantID)
		}
		if c.State == store.CloudSuspended || c.State == store.CloudReadOnly {
			closeViewConns(cloudConns(c.TenantID))
			h.endCloudStreams(c.TenantID)
		}
		if cloudHeld(stateFrom) != cloudHeld(c.State) {
			h.kickCloudHolds()
			h.kickEdge()
		}
		h.audit(ctx, auditEntry{Action: "cloud.tenant.state", ResourceType: "tenant", ResourceID: c.TenantID, ResourceName: c.Name,
			Outcome: outcomeSuccess, Details: map[string]any{"from": stateFrom, "to": c.State, "sessionsEnded": ended}})
	}
	return h.toAPICloud(ctx, c)
}

// endTenantSessions signs every person of a tenant out.
func (h *handlers) endTenantSessions(ctx context.Context, tenantID string) int {
	uctx := store.Unscoped(ctx)
	users, err := h.opts.Store.ListUsers(store.WithTenant(uctx, tenantID), "")
	if err != nil {
		h.log.WarnContext(ctx, "listing the users of a suspended tenant failed", "error", err)
		return 0
	}
	n := 0
	for _, u := range users {
		if u.TenantID != tenantID {
			continue
		}
		if err := h.opts.Store.DeleteUserSessions(uctx, u.ID, ""); err == nil {
			n++
		}
	}
	return n
}

func (h *handlers) DeleteCloudTenant(ctx context.Context, req api.DeleteCloudTenantRequestObject) (api.DeleteCloudTenantResponseObject, error) {
	p, err := h.requireCloud(ctx)
	if err != nil {
		return nil, err
	}
	_, _, err = h.idempotent(ctx, p, req.Params.IdempotencyKey, "delete:"+req.TenantId, nil, func() (int, any, error) {
		c, err := h.loadCloud(ctx, req.TenantId)
		if err != nil {
			return 0, nil, err
		}
		if c.State == store.CloudDeleted {
			return http.StatusNoContent, nil, nil
		}
		return http.StatusNoContent, nil, h.deleteCloud(ctx, c, "api")
	})
	if err != nil {
		return nil, err
	}
	return api.DeleteCloudTenant204Response{}, nil
}

// deleteCloud deletes a cloud tenant with its hosts, people and
// Komplettsicherungen; the audit entry goes to the operator.
func (h *handlers) deleteCloud(ctx context.Context, c store.CloudTenant, why string) error {
	uctx := store.Unscoped(ctx)
	// No Komplettsicherung is written or restored while the tenant goes.
	scope := store.FullBackupTenantScope(c.TenantID)
	if err := h.fbClaim(scope, "Löschung"); err != nil {
		return err
	}
	defer h.fbRelease(scope)
	envs, err := h.opts.Store.ListEnvironments(store.WithTenant(uctx, c.TenantID))
	if err != nil {
		return err
	}
	usage, err := h.opts.Store.CloudUsageOf(uctx, c.TenantID)
	if err != nil {
		return err
	}
	// The files first: once the rows are gone nobody knows where they are.
	backups, err := h.cloudDropBackups(uctx, c.TenantID)
	if err != nil {
		return err
	}
	recordings, err := h.opts.Store.TenantRecordings(uctx, c.TenantID)
	if err != nil {
		return err
	}
	for _, p := range recordings {
		if err := removeFile(p); err != nil {
			return err
		}
	}
	now := time.Now().UTC()
	if err := h.opts.Store.PurgeTenant(uctx, c.TenantID, now); err != nil {
		return err
	}
	closeViewConns(cloudConns(c.TenantID))
	for _, e := range envs {
		h.closeSlot(e.ID)
		if h.opts.Hub != nil {
			h.opts.Hub.Disconnect(e.ID)
		}
		if h.opts.Docker != nil {
			h.opts.Docker.Remove(e.ID)
		}
		h.kubeForget(e.ID)
	}
	h.kickRoutes("")
	h.kickCloudCleanups()
	h.kickAuditCare()
	// This entry stays for good: it names the customer by ID only.
	details := map[string]any{"externalRef": c.ExternalRef, "from": c.State, "by": why, "hosts": len(envs),
		"users": usage.Users, "fullBackups": backups.files, "fullBackupsRemote": backups.remote}
	if len(backups.failed) > 0 {
		details["fullBackupsRemoteLeft"] = backups.failed
	}
	h.audit(store.WithTenant(ctx, store.DefaultTenantID), auditEntry{Action: "cloud.tenant.delete", ResourceType: "tenant",
		ResourceID: c.TenantID, ResourceName: store.DeletedCloudName(c.TenantID), TenantID: store.DefaultTenantID, Outcome: outcomeSuccess, Details: details})
	return nil
}

// droppedBackups counts the Komplettsicherungen removed with a tenant.
type droppedBackups struct {
	files  int // files known to the server
	remote int // of these removed from a backup target
	// failed are files that could not be removed from their backup target
	// ("target: file").
	failed []string
}

// cloudDropBackups removes the Komplettsicherungen of a tenant from the
// disk of the server and from the tenant's backup targets, and closes its
// open imports. A file on disk that cannot be removed stops the deletion
// (it is tried again). A target that does not answer does not: it belongs
// to the customer, whose hosts may be gone for good; the audit entry names
// what stayed there.
func (h *handlers) cloudDropBackups(ctx context.Context, tenantID string) (droppedBackups, error) {
	var out droppedBackups
	scope := store.FullBackupTenantScope(tenantID)
	h.fb.mu.Lock()
	for id, s := range h.fb.sessions {
		if s.run.Scope == scope {
			s.close()
			delete(h.fb.sessions, id)
		}
	}
	h.fb.mu.Unlock()
	files, err := h.opts.Store.ListFullBackupFiles(ctx, "", 0)
	if err != nil {
		return out, err
	}
	repos := h.fbRepoNames(ctx)
	rctx, cancel := context.WithTimeout(ctx, cloudForgetTimeout)
	defer cancel()
	for _, f := range files {
		if f.TenantID != tenantID && f.Scope != scope {
			continue
		}
		if f.LocalPath != "" {
			if err := removeFile(f.LocalPath); err != nil {
				return out, err
			}
		}
		out.files++
		if f.SnapshotID == "" || f.RepositoryID == "" {
			continue
		}
		if err := h.fb.forget(rctx, f); err != nil {
			h.log.WarnContext(ctx, "removing a full backup of a deleted tenant from its target failed", "file", f.ID, "error", err)
			// Not the file name: it contains the short name of the customer.
			out.failed = append(out.failed, repos[f.RepositoryID]+": snapshot "+f.SnapshotID)
			continue
		}
		out.remote++
	}
	return out, nil
}

// removeFile deletes a file; one that is gone already is fine.
func removeFile(p string) error {
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) { //nolint:gosec // G703: paths the server built and stored itself
		return err
	}
	return nil
}

func (h *handlers) ResendCloudInvitation(ctx context.Context, req api.ResendCloudInvitationRequestObject) (api.ResendCloudInvitationResponseObject, error) {
	p, err := h.requireCloud(ctx)
	if err != nil {
		return nil, err
	}
	_, _, err = h.idempotent(ctx, p, req.Params.IdempotencyKey, "invite:"+req.TenantId, nil, func() (int, any, error) {
		c, err := h.loadCloud(ctx, req.TenantId)
		if err != nil {
			return 0, nil, err
		}
		if c.State == store.CloudDeleted {
			return 0, nil, errTenantDeleted
		}
		u, err := h.opts.Store.GetUser(store.Unscoped(ctx), c.AdminUserID)
		if err != nil {
			return 0, nil, errStatus(http.StatusConflict, "admin_missing", "Das Admin-Konto des Mandanten gibt es nicht mehr")
		}
		if u.PasswordHash != "" {
			return 0, nil, errStatus(http.StatusConflict, "invite_accepted", "Der Admin hat die Einladung schon angenommen")
		}
		if err := h.sendCloudInvite(ctx, u); err != nil {
			return 0, nil, err
		}
		h.audit(ctx, auditEntry{Action: "cloud.tenant.invite", ResourceType: "tenant", ResourceID: c.TenantID, ResourceName: c.Name,
			Outcome: outcomeSuccess, Details: map[string]any{"email": u.Email, "resend": true}})
		return http.StatusNoContent, nil, nil
	})
	if err != nil {
		return nil, err
	}
	return api.ResendCloudInvitation204Response{}, nil
}

func (h *handlers) CloudSlugAvailable(ctx context.Context, req api.CloudSlugAvailableRequestObject) (api.CloudSlugAvailableResponseObject, error) {
	if _, err := h.requireCloud(ctx); err != nil {
		return nil, err
	}
	slug := strings.TrimSpace(req.Params.Slug)
	if why := cloudSlugProblem(slug); why != "" {
		return api.CloudSlugAvailable200JSONResponse{Available: false, Reason: ptr(why)}, nil
	}
	taken, err := h.opts.Store.SlugTaken(store.Unscoped(ctx), slug)
	if err != nil {
		return nil, err
	}
	if taken {
		return api.CloudSlugAvailable200JSONResponse{Available: false, Reason: ptr("taken")}, nil
	}
	return api.CloudSlugAvailable200JSONResponse{Available: true}, nil
}

func (h *handlers) CloudEmailAvailable(ctx context.Context, req api.CloudEmailAvailableRequestObject) (api.CloudEmailAvailableResponseObject, error) {
	if _, err := h.requireCloud(ctx); err != nil {
		return nil, err
	}
	email, err := normalizeEmail(req.Params.Email)
	if err != nil || email == "" {
		return api.CloudEmailAvailable200JSONResponse{Available: false, Reason: ptr("invalid")}, nil
	}
	inUse, err := h.opts.Store.EmailInUse(store.Unscoped(ctx), email, "")
	if err != nil {
		return nil, err
	}
	if inUse {
		return api.CloudEmailAvailable200JSONResponse{Available: false, Reason: ptr("taken")}, nil
	}
	return api.CloudEmailAvailable200JSONResponse{Available: true}, nil
}

// cloudPlanInfos lists the plans for comparisons in the web interface.
func cloudPlanInfos() []api.CloudPlanInfo {
	out := make([]api.CloudPlanInfo, 0, len(cloudPlanOrder))
	for _, n := range cloudPlanOrder {
		p := cloudPlans[n]
		out = append(out, api.CloudPlanInfo{Plan: api.CloudPlan(n), Limits: api.CloudLimits{Stacks: p.stacks, Users: p.users}, Features: p.features})
	}
	return out
}

func (h *handlers) GetCloudWorkspace(ctx context.Context, _ api.GetCloudWorkspaceRequestObject) (api.GetCloudWorkspaceResponseObject, error) {
	if _, err := requireAccount(ctx); err != nil {
		return nil, err
	}
	c, ok := h.activeCloud(ctx)
	if !ok {
		return nil, errNotCloud
	}
	uctx := store.Unscoped(ctx)
	u, err := h.opts.Store.CloudUsageOf(uctx, c.TenantID)
	if err != nil {
		return nil, err
	}
	out := api.CloudWorkspace{TenantId: c.TenantID, Name: c.Name, Slug: c.Slug, Plan: api.CloudPlan(c.Plan),
		State: api.CloudTenantState(c.State), Limits: api.CloudLimits{Stacks: c.LimitStacks, Users: c.LimitUsers},
		Features: cloudFeatures(c.Plan), Usage: api.CloudUsage{Stacks: u.Stacks, Users: u.Users, OwnHosts: u.Hosts},
		PendingHosts: ptr(u.PendingHosts), CloudStacks: u.CloudStacks, OwnHostStacks: u.Stacks - u.CloudStacks,
		TrialEndsAt: c.TrialEndsAt, ReadOnlyUntil: c.ReadOnlyUntil, DeleteAt: c.DeleteAt,
		UpgradeUrl: h.cloudUpgradeURL(), Plans: cloudPlanInfos(), Notices: []api.CloudStackNotice{}}
	if err := h.describeCloudPlaces(uctx, c, &out); err != nil {
		return nil, err
	}
	return api.GetCloudWorkspace200JSONResponse(out), nil
}

// meCloud is the cloud part of /auth/me.
func (h *handlers) meCloud(ctx context.Context, tenantID string) *api.MeCloud {
	c, ok := h.cloudOf(ctx, tenantID)
	if !ok {
		return nil
	}
	return &api.MeCloud{Plan: api.CloudPlan(c.Plan), State: api.CloudTenantState(c.State)}
}

// ---- lifecycle ----

// startCloud runs the lifecycle job once an hour.
func (h *handlers) startCloud() {
	if !h.opts.Cloud.Enabled || h.opts.Store == nil || h.opts.Cloud.LifecycleInterval < 0 {
		return
	}
	every := h.opts.Cloud.LifecycleInterval
	if every == 0 {
		every = time.Hour
	}
	h.cloud.keep.kick = make(chan struct{}, 1)
	h.cloud.holds.kick = make(chan struct{}, 1)
	h.loops.Add(3)
	go func() {
		defer h.loops.Done()
		h.cloudKeep(h.bg)
	}()
	go func() {
		defer h.loops.Done()
		h.cloudHoldLoop(h.bg)
	}()
	go func() {
		defer h.loops.Done()
		t := time.NewTimer(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-h.bg.Done():
				return
			case <-t.C:
				h.cloudLifecycle(h.bg)
				t.Reset(every)
			}
		}
	}()
}

// cloudLifecycle reminds the admins of read-only tenants 7 days and 1 day
// before deletion, deletes tenants whose time has come and tells the
// operator about trials the shop did not follow up.
func (h *handlers) cloudLifecycle(ctx context.Context) {
	ctx = withActor(store.WithTenant(ctx, store.DefaultTenantID), actor{Type: "system", Name: "cloud"})
	uctx := store.Unscoped(ctx)
	now := h.cloudNow()
	h.cloud.tenants.Lock()
	defer h.cloud.tenants.Unlock()
	list, err := h.opts.Store.ListCloudTenants(uctx, store.CloudTenantFilter{})
	if err != nil {
		h.log.WarnContext(ctx, "cloud lifecycle", "error", err)
		return
	}
	for _, c := range list {
		switch {
		case c.State == store.CloudReadOnly && c.DeleteAt != nil:
			left := c.DeleteAt.Sub(now)
			switch {
			case left <= 0:
				if err := h.deleteCloud(ctx, c, "lifecycle"); err != nil {
					h.log.WarnContext(ctx, "deleting a cloud tenant failed", "tenant", c.TenantID, "error", err)
				}
				continue
			case left <= cloudReminderLate && c.Reminded1dAt == nil:
				h.cloudRemind(ctx, c, "1d")
				c.Reminded1dAt, c.Reminded7dAt = &now, ptr(now)
			case left <= cloudReminderEarly && c.Reminded7dAt == nil && left > cloudReminderLate:
				h.cloudRemind(ctx, c, "7d")
				c.Reminded7dAt = &now
			default:
				continue
			}
			if err := h.opts.Store.UpdateCloudTenant(uctx, c); err != nil {
				h.log.WarnContext(ctx, "cloud reminder", "error", err)
			}
		case c.State == store.CloudTrial && c.TrialEndsAt != nil && now.After(c.TrialEndsAt.Add(cloudTrialGrace)) && c.TrialNoticedAt == nil:
			h.cloudTrialNotice(ctx, c)
			c.TrialNoticedAt = &now
			if err := h.opts.Store.UpdateCloudTenant(uctx, c); err != nil {
				h.log.WarnContext(ctx, "cloud trial notice", "error", err)
			}
		}
	}
	if err := h.opts.Store.PruneIdempotentAnswers(uctx, now.Add(-24*time.Hour)); err != nil {
		h.log.WarnContext(ctx, "pruning idempotent answers", "error", err)
	}
}

// cloudRemind mails the admins of a read-only tenant before its deletion.
func (h *handlers) cloudRemind(ctx context.Context, c store.CloudTenant, which string) {
	admins, err := h.tenantAdminUsers(ctx, c.TenantID)
	if err != nil {
		return
	}
	reactivate := h.cloudUpgradeURL()
	for _, u := range admins {
		h.notice(ctx, u, c.TenantID, noticeCloud, c.TenantID, map[string]any{"event": "delete_" + which, "deleteAt": c.DeleteAt})
		if u.Email == "" {
			continue
		}
		lang := mailLang(u.Locale)
		when := mailTime(*c.DeleteAt, lang, u.Timezone)
		subject := tr(lang, "Dein CON10ER-Cloud-Arbeitsbereich wird in 7 Tagen gelöscht", "Your CON10ER Cloud workspace will be deleted in 7 days")
		if which == "1d" {
			subject = tr(lang, "Morgen wird dein CON10ER-Cloud-Arbeitsbereich gelöscht", "Your CON10ER Cloud workspace will be deleted tomorrow")
		}
		h.mailLater(ctx, u.Email, mailContent{Lang: lang, Event: "cloud.delete_reminder", Subject: subject, Heading: subject,
			Paras: []string{
				tr(lang, "Das Abo von „"+c.Name+"“ ist gekündigt. Am "+when+" löschen wir den Arbeitsbereich mit allen Daten und Sicherungen.",
					"The subscription of “"+c.Name+"” has ended. On "+when+" we delete the workspace with all data and backups."),
				tr(lang, "Willst du weitermachen? Dann klick bis dahin im Kundenbereich auf „Wieder aktivieren“: Deine Stacks und Daten sind sofort wieder da. "+reactivate,
					"Want to go on? Choose “Reactivate” in your customer area before then: your stacks and data are back at once. "+reactivate),
				tr(lang, "Lade vorher die Komplettsicherung herunter, wenn du CON10ER selbst betreiben oder später zurückkommen willst. Deine Container auf deinen Servern laufen weiter.",
					"Download the full backup before, if you want to run CON10ER yourself or come back later. Your containers on your servers keep running."),
			},
			Button: tr(lang, "Komplettsicherung herunterladen", "Download the full backup"), Link: h.link(ctx, "/backups?tab=complete")})
	}
}

// cloudTrialNotice tells the operators about a trial that ended without word from the shop.
func (h *handlers) cloudTrialNotice(ctx context.Context, c store.CloudTenant) {
	admins, err := h.platformAdminUsers(ctx)
	if err != nil {
		return
	}
	for _, u := range admins {
		h.notice(ctx, u, store.DefaultTenantID, noticeCloud, c.TenantID, map[string]any{"event": "trial_overdue", "tenant": c.Name,
			"slug": c.Slug, "trialEndsAt": c.TrialEndsAt})
	}
}

// notice stores a notice for the inbox of u.
func (h *handlers) notice(ctx context.Context, u store.User, tenant, kind, ref string, data map[string]any) {
	b, _ := json.Marshal(data)
	n := store.UserNotice{ID: uuid.NewString(), UserID: u.ID, TenantID: tenant, Kind: kind, RefID: ref, Data: string(b),
		CreatedAt: time.Now().UTC()}
	if err := h.opts.Store.CreateUserNotice(store.Unscoped(ctx), n); err != nil {
		h.log.WarnContext(ctx, "storing a notice failed", "kind", kind, "error", err)
	}
}
