package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// Personal data in the audit log: revealing and deleting it, and the
// background work (converting old entries, the time limit, leftovers in the
// database file). How it is stored: internal/store/audit_personal.go.

// settingAuditDays is the number of days personal data stays; 0 = forever.
const settingAuditDays = "audit.personalDays"

var errRevealDenied = errStatus(http.StatusForbidden, "audit_reveal_denied",
	"Verdeckte Angaben im Audit-Log gibt es nur mit eigener Anmeldung, nicht in einer übernommenen Ansicht, im Fernsupport oder für den Assistenten")

// requireReveal returns the principal if it may see personal data of the
// audit log in full.
func (h *handlers) requireReveal(ctx context.Context) (*principal, error) {
	if _, err := require(ctx, auth.PermAuditRead); err != nil {
		return nil, err
	}
	p, err := require(ctx, auth.PermAuditReveal)
	if err != nil {
		return nil, err
	}
	if _, assistant := assistantFrom(ctx); assistant || p.View != nil || h.hidesEmails(ctx) {
		return nil, errRevealDenied
	}
	return p, nil
}

// requireAuditInBackup guards Komplettsicherungen that contain the audit log:
// it is in the encrypted file in full.
func (h *handlers) requireAuditInBackup(ctx context.Context, wanted bool) error {
	if !wanted {
		return nil
	}
	if _, err := h.requireReveal(ctx); err != nil {
		return errStatus(http.StatusForbidden, "audit_reveal_required",
			"Das Audit-Log steht in der Komplettsicherung mit allen Namen und Adressen. Dafür brauchst du die Berechtigung audit:reveal.")
	}
	return nil
}

// auditScopeCtx widens ctx to every tenant for the server audit log.
func auditScopeCtx(ctx context.Context, scope *api.AuditScope) (context.Context, error) {
	if scope == nil || *scope != api.AuditScopeServer {
		return ctx, nil
	}
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	return store.Unscoped(ctx), nil
}

func toAPIAuditPerson(p store.AuditPerson, name string) api.AuditPerson {
	return api.AuditPerson{Id: p.ID, Name: name, Events: p.Events, LastAt: p.LastAt}
}

// RevealAuditPersonal shows events in full. Every tenant whose log is
// concerned gets an entry about it first.
func (h *handlers) RevealAuditPersonal(ctx context.Context, req api.RevealAuditPersonalRequestObject) (api.RevealAuditPersonalResponseObject, error) {
	if _, err := h.requireReveal(ctx); err != nil {
		return nil, err
	}
	lctx, err := auditScopeCtx(ctx, req.Body.Scope)
	if err != nil {
		return nil, err
	}
	seqs, ids := deref(req.Body.Seqs), deref(req.Body.People)
	if len(seqs) > 500 || len(ids) > 200 || len(seqs)+len(ids) == 0 {
		return nil, badRequest("Wähle 1 bis 500 Einträge")
	}
	res := api.AuditRevealResult{Items: []api.AuditEvent{}, People: []api.AuditPerson{}}
	perTenant := map[string][]int64{}
	if len(seqs) > 0 {
		events, err := h.opts.Store.ListAudit(lctx, store.AuditFilter{Limit: len(seqs), Seqs: seqs})
		if err != nil {
			return nil, err
		}
		for _, e := range events {
			s := e.Data()
			if s.Actor != store.AuditDataShown && s.Resource != store.AuditDataShown {
				continue // nothing hidden
			}
			perTenant[e.TenantID] = append(perTenant[e.TenantID], e.Seq)
			res.Items = append(res.Items, apiAudit(e, s))
		}
	}
	for t, list := range perTenant {
		if err := h.writeAudit(ctx, auditEntry{Action: "audit.reveal", ResourceType: "audit", TenantID: t, Outcome: outcomeSuccess,
			Details: map[string]any{"count": len(list), "events": list}}); err != nil {
			return nil, err
		}
	}
	if len(ids) > 0 {
		people, err := h.opts.Store.ListAuditPeople(lctx)
		if err != nil {
			return nil, err
		}
		want := map[string]bool{}
		for _, id := range ids {
			want[id] = true
		}
		var shown []string
		for _, p := range people {
			if want[p.ID] {
				shown = append(shown, p.ID)
				res.People = append(res.People, toAPIAuditPerson(p, p.Name))
			}
		}
		if len(shown) > 0 {
			if err := h.writeAudit(ctx, auditEntry{Action: "audit.reveal", ResourceType: "audit", Outcome: outcomeSuccess,
				Details: map[string]any{"count": len(shown), "users": shown}}); err != nil {
				return nil, err
			}
		}
	}
	return api.RevealAuditPersonal200JSONResponse(res), nil
}

func (h *handlers) auditDays(ctx context.Context) int {
	v, err := h.opts.Store.GetSetting(store.Unscoped(ctx), settingAuditDays)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(v)
	return max(n, 0)
}

func (h *handlers) GetAuditPersonal(ctx context.Context, req api.GetAuditPersonalRequestObject) (api.GetAuditPersonalResponseObject, error) {
	if _, err := h.requireReveal(ctx); err != nil {
		return nil, err
	}
	lctx, err := auditScopeCtx(ctx, req.Params.Scope)
	if err != nil {
		return nil, err
	}
	people, err := h.opts.Store.ListAuditPeople(lctx)
	if err != nil {
		return nil, err
	}
	conv, err := h.opts.Store.AuditConversionState(ctx)
	if err != nil {
		return nil, err
	}
	_, perr := requirePlatform(ctx)
	out := api.AuditPersonalOverview{People: make([]api.AuditPerson, 0, len(people)), RetentionDays: h.auditDays(ctx), CanSetRetention: perr == nil,
		Converting: !conv.Done}
	if !conv.Done && perr == nil {
		out.Converted, out.ToConvert = ptr(conv.Converted), ptr(conv.Total)
	}
	for _, p := range people {
		out.People = append(out.People, toAPIAuditPerson(p, store.MaskText(p.Name)))
	}
	return api.GetAuditPersonal200JSONResponse(out), nil
}

func (h *handlers) EraseAuditPersonal(ctx context.Context, req api.EraseAuditPersonalRequestObject) (api.EraseAuditPersonalResponseObject, error) {
	if _, err := h.requireReveal(ctx); err != nil {
		return nil, err
	}
	if _, err := require(ctx, auth.PermUserManage); err != nil {
		return nil, err
	}
	lctx, err := auditScopeCtx(ctx, req.Body.Scope)
	if err != nil {
		return nil, err
	}
	n, err := h.opts.Store.EraseAuditUser(lctx, req.Body.UserId)
	switch {
	case errors.Is(err, store.ErrUserExists):
		return nil, errStatus(http.StatusConflict, "user_exists", "Dieses Konto gibt es noch. Lösche zuerst den Benutzer.")
	case errors.Is(err, store.ErrNotFound):
		return nil, errStatus(http.StatusNotFound, "not_found", "Zu diesem Benutzer stehen keine persönlichen Daten mehr im Audit-Log")
	case err != nil:
		return nil, err
	}
	h.kickAuditCare()
	h.audit(ctx, auditEntry{Action: "audit.personal.erase", ResourceType: "user", ResourceID: req.Body.UserId, Outcome: outcomeSuccess,
		Details: map[string]any{"records": n}})
	return api.EraseAuditPersonal200JSONResponse{Erased: n}, nil
}

func (h *handlers) UpdateAuditRetention(ctx context.Context, req api.UpdateAuditRetentionRequestObject) (api.UpdateAuditRetentionResponseObject, error) {
	if _, err := h.requireReveal(ctx); err != nil {
		return nil, err
	}
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	days := req.Body.Days
	if days < 0 || days > 36500 {
		return nil, badRequest("Die Frist muss zwischen 0 und 36500 Tagen liegen (0 = nie löschen)")
	}
	old := h.auditDays(ctx)
	if err := h.opts.Store.SetSetting(store.Unscoped(ctx), settingAuditDays, strconv.Itoa(days)); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "audit.personal.settings", ResourceType: "audit", TenantID: store.DefaultTenantID, Outcome: outcomeSuccess,
		Details: map[string]any{"days": days, "oldDays": old}})
	h.kickAuditCare()
	return api.UpdateAuditRetention200JSONResponse{Days: days}, nil
}

// ---- background ----

const auditCareEvery = time.Hour

func (h *handlers) kickAuditCare() {
	select {
	case h.auditCare <- struct{}{}:
	default:
	}
}

// startAuditCare converts the entries of the old chain once, and then keeps
// the time limit and removes leftovers of deleted data.
func (h *handlers) startAuditCare() {
	h.auditCare = make(chan struct{}, 1)
	if h.opts.Store == nil {
		return
	}
	h.loops.Add(1)
	go func() {
		defer h.loops.Done()
		var exp auditExpiry
		t := time.NewTicker(auditCareEvery)
		defer t.Stop()
		for {
			if err := h.careForAudit(store.Unscoped(h.bg), &exp); err != nil && h.bg.Err() == nil {
				h.log.Error("personal data of the audit log", "error", err)
			}
			select {
			case <-h.bg.Done():
				return
			case <-t.C:
			case <-h.auditCare:
			}
		}
	}()
}

// auditExpiry remembers when the time limit was applied: once a day, and at
// once after it was changed.
type auditExpiry struct {
	days int
	at   time.Time
}

func (h *handlers) careForAudit(ctx context.Context, exp *auditExpiry) error {
	db := h.opts.Store
	st, err := db.AuditConversionState(ctx)
	if err != nil {
		return err
	}
	if !st.Done {
		start := time.Now()
		h.log.Info("converting the audit log: personal data moves to its own table", "events", st.Total)
		if err := db.ConvertAudit(ctx, true); err != nil {
			return err
		}
		h.log.Info("audit log converted", "took", time.Since(start).Round(time.Millisecond).String())
	}
	if days := h.auditDays(ctx); days > 0 && (days != exp.days || time.Since(exp.at) > 24*time.Hour) {
		before := time.Now().AddDate(0, 0, -days)
		n, err := db.ExpireAuditPersonal(ctx, before)
		if n > 0 {
			if aerr := AuditSystem(ctx, db, "audit.personal.expire", "audit", "", "", map[string]any{"records": n, "days": days,
				"before": before.UTC().Format(time.RFC3339)}); aerr != nil {
				h.log.Error("writing audit event failed", "error", aerr, "action", "audit.personal.expire")
			}
		}
		if err != nil {
			return err
		}
		exp.days, exp.at = days, time.Now()
	}
	return db.ScrubDeleted(ctx)
}
