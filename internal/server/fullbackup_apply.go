package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/store"
)

func newUUID() string    { return uuid.NewString() }
func newShortID() string { return uuid.NewString()[:8] }

// fbResetOnInsert are status columns a new row starts with fresh.
var fbResetOnInsert = map[string]any{
	"sync_status": "pending", "sync_code": "", "sync_message": "", "synced_at": nil, "gc_route_id": int64(0), "gc_ui_url": "",
	"last_job_id": "", "next_run_at": nil, "failed_logins": int64(0), "locked_until": nil, "last_delivery_at": nil, "last_error": "",
	"expiry_notified_at": nil, "host_key_seen": "", "host_key_changed_at": nil,
}

// fbApplyResult lists what the import changed, for the report.
type fbApplyResult struct {
	Created  map[string][]string `json:"created"`  // category → labels
	Replaced map[string][]string `json:"replaced"` // category → labels
	Deleted  map[string][]string `json:"deleted"`
	Skipped  []string            `json:"skipped,omitempty"`
	Warnings []string            `json:"warnings,omitempty"`
	Audit    int                 `json:"audit,omitempty"`
	// Stacks to start after the import (final IDs).
	stacks []string
	// deletedStacks were removed from the database (compose down before).
	newUsers []store.Row
}

func (r *fbApplyResult) add(m map[string][]string, cat, label string) { m[cat] = append(m[cat], label) }

// fbApplyDB writes the plan into the database in one transaction. Rows
// whose deletion is refused (still referenced) are kept and reported.
func (h *handlers) fbApplyDB(ctx context.Context, plan *fbPlan, settings fbPlanSettings) (*fbApplyResult, error) {
	ctx = store.Unscoped(ctx)
	var res *fbApplyResult
	policies, err := h.opts.Store.RoutePolicies(ctx, slices.Collect(maps.Values(settings.Environments))...)
	if err != nil {
		return nil, err
	}
	err = h.opts.Store.InTx(ctx, func(tx *sql.Tx) error {
		res = &fbApplyResult{Created: map[string][]string{}, Replaced: map[string][]string{}, Deleted: map[string][]string{}}
		// Deletions first, in reverse order of the categories.
		dels := slices.DeleteFunc(slices.Clone(plan.Items), func(it *fbItem) bool { return it.Action != fbActDelete })
		slices.SortStableFunc(dels, func(a, b *fbItem) int {
			return slices.Index(fbCategoryOrder, b.Category) - slices.Index(fbCategoryOrder, a.Category)
		})
		for _, it := range dels {
			if err := h.fbDeleteItem(ctx, tx, it); err != nil {
				res.Warnings = append(res.Warnings, "delete_refused:"+it.Label)
				continue
			}
			res.add(res.Deleted, it.Category, it.Label)
		}
		for _, it := range plan.Items {
			switch it.Action {
			case fbActNew, fbActCopy:
				ok, err := h.fbInsertItem(ctx, tx, plan, settings, it)
				if err != nil {
					return fmt.Errorf("%s %q: %w", it.Kind, it.Label, err)
				}
				if !ok {
					res.Skipped = append(res.Skipped, it.Label)
					continue
				}
				label := it.Label
				if it.NewName != "" {
					label = it.NewName
				}
				res.add(res.Created, it.Category, label)
				if it.Table == "stacks" {
					res.stacks = append(res.stacks, it.finalID)
				}
				if it.Table == "users" && it.Notify {
					res.newUsers = append(res.newUsers, it.file)
				}
			case fbActReplace:
				if err := h.fbReplaceItem(ctx, tx, plan, settings, it); err != nil {
					return fmt.Errorf("%s %q: %w", it.Kind, it.Label, err)
				}
				res.add(res.Replaced, it.Category, it.Label)
				if it.Table == "stacks" {
					res.stacks = append(res.stacks, it.finalID)
				}
			}
		}
		if !plan.server {
			if err := h.fbCheckNames(ctx, tx, plan, policies); err != nil {
				return err
			}
			return h.fbCheckStacks(ctx, tx, plan, settings)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Audit events of the file are appended to the log here.
	for _, r := range plan.audit {
		if rows, err := h.opts.Store.SelectRows(ctx, nil, "audit_events", "id = ?", r.Str("id")); err == nil && len(rows) > 0 {
			continue
		}
		ev := store.AuditEvent{ID: r.Str("id"), At: time.UnixMicro(r.Int("at")).UTC(), ActorType: r.Str("actor_type"), ActorID: r.Str("actor_id"),
			ActorName: r.Str("actor_name"), SourceIP: r.Str("source_ip"), UserAgent: r.Str("user_agent"),
			ResourceType: r.Str("resource_type"), ResourceID: r.Str("resource_id"), ResourceName: r.Str("resource_name"),
			EnvironmentID: fbRemapString(r.Str("environment_id"), plan.remap), Outcome: r.Str("outcome"), Details: r.Str("details"),
			RequestID: r.Str("request_id"), TenantID: plan.auditTo}
		// The action comes from the file (events of the past are kept as they were).
		ev.Action = r.Str("action")
		if _, err := h.opts.Store.AppendAudit(ctx, ev); err == nil {
			res.Audit++
		}
	}
	return res, nil
}

// fbDeleteItem removes a root row (its children cascade). A refusal of
// the database (still referenced) leaves it in place.
func (h *handlers) fbDeleteItem(ctx context.Context, tx *sql.Tx, it *fbItem) error {
	t := it.t
	if _, err := tx.ExecContext(ctx, "SAVEPOINT fbdel"); err != nil {
		return err
	}
	var conds []string
	var args []any
	for _, k := range t.pk {
		conds = append(conds, k+" = ?")
		args = append(args, it.target[k])
	}
	for _, ct := range fbChildren(t.name) {
		if _, err := h.opts.Store.DeleteRows(ctx, tx, ct.name, ct.fk+" = ?", it.target[t.pk[0]]); err != nil {
			_, _ = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT fbdel")
			return err
		}
	}
	if _, err := h.opts.Store.DeleteRows(ctx, tx, t.name, strings.Join(conds, " AND "), args...); err != nil {
		_, _ = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT fbdel")
		return err
	}
	_, err := tx.ExecContext(ctx, "RELEASE SAVEPOINT fbdel")
	return err
}

// fbPrepareRow turns a row of the file into a row for this server: IDs
// mapped, tenant and hosts set, references checked, secrets sealed.
// ok is false when the row must be left out (a required reference is
// missing).
func (h *handlers) fbPrepareRow(ctx context.Context, tx *sql.Tx, plan *fbPlan, settings fbPlanSettings, t *fbTable, src store.Row,
	tenant string, fresh bool, set map[string]any,
) (store.Row, bool, error) {
	r := fbRemapRow(src, plan.remap)
	for k, v := range set {
		r[k] = v
	}
	cols := fbColumnsOf(ctx, h, t.name)
	if slices.Contains(cols, "tenant_id") {
		r["tenant_id"] = tenant
	}
	for _, c := range t.envCols {
		orig := src.Str(c)
		if orig == "" {
			continue
		}
		if m := settings.Environments[orig]; m != "" {
			r[c] = m
		} else if t.name == "backup_repositories" {
			r[c] = nil
		} else {
			r[c] = ""
		}
	}
	if t.name == "roles" || t.name == "role_permissions" || t.name == "role_bindings" {
		col := "role"
		if t.name == "roles" {
			col = "name"
		}
		if to, ok := plan.roleRename[r.Str(col)]; ok {
			r[col] = to
		}
	}
	for c, table := range t.refs {
		v := r.Str(c)
		if v == "" {
			continue
		}
		pk := fbTableByName(table).pk[0]
		rows, err := h.opts.Store.SelectRows(ctx, tx, table, pk+" = ?", v)
		if err != nil {
			return nil, false, err
		}
		if len(rows) == 0 {
			if slices.Contains(t.dropIfMissing, c) {
				return nil, false, nil
			}
			r[c] = nil
		}
	}
	for k, v := range set {
		r[k] = v
	}
	if fresh {
		for k, v := range fbResetOnInsert {
			if _, ok := r[k]; ok {
				r[k] = v
			}
		}
	}
	h.fbSeal(t, r)
	return r, true, nil
}

func (h *handlers) fbInsertItem(ctx context.Context, tx *sql.Tx, plan *fbPlan, settings fbPlanSettings, it *fbItem) (bool, error) {
	t := it.t
	set := map[string]any{}
	if it.finalID != "" {
		set[t.pk[0]] = it.finalID
	}
	if it.NewName != "" && t.rename != "" && t.name != "roles" {
		set[t.rename] = it.NewName
	}
	if it.NewName != "" && t.name == "proxy_routes" {
		set["hostname"] = it.NewName
	}
	r, ok, err := h.fbPrepareRow(ctx, tx, plan, settings, t, it.file, it.targetTenant, true, set)
	if err != nil || !ok {
		return ok, err
	}
	if t.name == "stacks" && it.Action == fbActCopy {
		// A copy is not running yet.
		r["active_revision"], r["deployed_at"] = nil, nil
	}
	if _, err := h.opts.Store.InsertRow(ctx, tx, t.name, r); err != nil {
		return false, err
	}
	return true, h.fbInsertChildren(ctx, tx, plan, settings, it, r[t.pk[0]])
}

func (h *handlers) fbInsertChildren(ctx context.Context, tx *sql.Tx, plan *fbPlan, settings fbPlanSettings, it *fbItem, parentID any) error {
	for _, ct := range fbChildren(it.t.name) {
		for _, src := range it.fileChildren[ct.name] {
			set := map[string]any{ct.fk: parentID}
			if ct.pk[0] == "id" {
				if rows, err := h.opts.Store.SelectRows(ctx, tx, ct.name, "id = ?", src.Str("id")); err == nil && len(rows) > 0 {
					set["id"] = newUUID()
				}
			}
			r, ok, err := h.fbPrepareRow(ctx, tx, plan, settings, ct, src, it.targetTenant, true, set)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			if _, err := h.opts.Store.InsertRow(ctx, tx, ct.name, r); err != nil {
				return err
			}
		}
	}
	return nil
}

func (h *handlers) fbReplaceItem(ctx context.Context, tx *sql.Tx, plan *fbPlan, settings fbPlanSettings, it *fbItem) error {
	t := it.t
	set := map[string]any{}
	for _, k := range t.pk {
		set[k] = it.target[k]
	}
	r, ok, err := h.fbPrepareRow(ctx, tx, plan, settings, t, it.file, it.targetTenant, false, set)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("eine nötige Verknüpfung fehlt")
	}
	for k := range r {
		if fbVolatile[k] && k != "value_hash" && k != "seal_aad" {
			delete(r, k)
		}
	}
	delete(r, "created_at")
	delete(r, "created_by")
	if err := h.opts.Store.UpdateRow(ctx, tx, t.name, r, t.pk); err != nil {
		return err
	}
	for _, ct := range fbChildren(t.name) {
		if _, err := h.opts.Store.DeleteRows(ctx, tx, ct.name, ct.fk+" = ?", it.target[t.pk[0]]); err != nil {
			return err
		}
	}
	return h.fbInsertChildren(ctx, tx, plan, settings, it, it.target[t.pk[0]])
}
