package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/store"
)

// A Komplettsicherung is a file: whoever imports one could have written it.
// The import therefore never does more than the person importing may do
// through the API. Every row is written in a transaction and then checked
// with the permission and the validation of the API, inside the target
// tenant; items that fail are left out and named in the report.
//
// The restore of a whole server on a fresh installation (setup token) has no
// guard: it brings the operator's server back as it was.

// Classes of columns of an imported table.
const (
	fbColKey      = 'k' // key or parent, decided by the import
	fbColChecked  = 'c' // checked by the rule of the table
	fbColFree     = 'f' // display, history or markers without effect on others
	fbColStatus   = 's' // what this server found out itself: never from the file
	fbColOperator = 'o' // set by platform administrators only
)

// fbRule says who may import a table and how its rows are checked.
type fbRule struct {
	// cols classifies every column: "class:name,name class:name". A column
	// without a class fails TestFullBackupEveryTableHasARule.
	cols string
	// perm is the permission for writing or deleting a row (root tables).
	perm func(g *fbGuard, ctx context.Context, r store.Row) error
	// before checks what is replaced or deleted (state before the import).
	before func(g *fbGuard, ctx context.Context, r store.Row) error
	// check validates a written row like the API and may correct columns
	// with c.fix (nil: a child row checked together with its parent).
	check func(g *fbGuard, ctx context.Context, c *fbCheck) error
	// rights: check is about permissions and also runs when undoing.
	rights bool
}

// fbCheck is a written row under check.
type fbCheck struct {
	it     *fbItem
	tx     *sql.Tx
	tenant string
	row    store.Row
	// old is the row before the import (nil for new rows).
	old      store.Row
	children map[string][]store.Row
	fixes    store.Row
}

func (c *fbCheck) fix(col string, v any) { c.fixes[col] = v }

// want refuses a name or address the API would have stored differently.
func (c *fbCheck) want(col, v string) error {
	if c.row.Str(col) != v {
		return badRequest(col + ": ungültiger Wert")
	}
	return nil
}

// fbGuard holds the rights of the person importing.
type fbGuard struct {
	h *handlers
	p *principal
	// trusted: the file is a checkpoint this server wrote and sealed itself
	// (undo). Values are not validated again, rights are checked.
	trusted bool
	skip    map[*fbItem]error
	ctxs    map[string]context.Context
	deploy  map[string]bool
	quota   map[string]int
}

func (h *handlers) fbNewGuard(p *principal, trusted bool) *fbGuard {
	return &fbGuard{h: h, p: p, trusted: trusted, skip: map[*fbItem]error{}, ctxs: map[string]context.Context{}, deploy: map[string]bool{}}
}

// fbTargetCheckedKey marks a context whose backup targets were checked
// before the transaction: no DNS lookups while it holds the database.
type fbTargetCheckedKey struct{}

// scope returns ctx as the API sees it for this person in tenant.
func (g *fbGuard) scope(ctx context.Context, tenant string) (context.Context, error) {
	base, ok := g.ctxs[tenant]
	if !ok {
		p := *g.p
		if p.Grants.Tenant() != tenant {
			if p.View != nil {
				return nil, errForbidden
			}
			var restrict []string
			if p.Token != nil {
				restrict = p.Token.Permissions
			}
			gr, err := g.h.opts.Auth.GrantsIn(ctx, p.User, restrict, tenant)
			if err != nil {
				return nil, err
			}
			if gr.Tenant() != tenant {
				return nil, errForbidden
			}
			p.Grants = gr
		}
		base = context.WithValue(store.WithTenant(context.Background(), tenant), ctxPrincipal, &p)
		g.ctxs[tenant] = base
	}
	pr, _ := principalFrom(base)
	return context.WithValue(store.WithTenant(ctx, tenant), ctxPrincipal, pr), nil
}

// platform reports whether the person administers the whole server.
func (g *fbGuard) platform() bool { return g.p.Grants.PlatformAdmin() }

// mayDeploy reports whether the import may set and start revisions of stacks
// on a host: with stack:deploy and without a four-eyes rule for deployments.
// Without it only the draft is imported.
func (g *fbGuard) mayDeploy(ctx context.Context, tenant, envID string) bool {
	if g == nil {
		return true
	}
	if v, ok := g.deploy[envID]; ok {
		return v
	}
	gctx, err := g.scope(ctx, tenant)
	if err == nil {
		_, err = requireEnv(gctx, auth.PermStackDeploy, envID)
	}
	ok := err == nil
	if ok {
		_, on := g.h.fourEyesRule(gctx, store.RuleDeploy, envID)
		ok = !on
	}
	g.deploy[envID] = ok
	return ok
}

// checkVolume checks that the person may restore a volume or directory of a
// host. Overwriting a directory of the host is what a stack could do as
// well, so it needs the right to deploy.
func (g *fbGuard) checkVolume(ctx context.Context, v *fbVolumeItem) error {
	if v.Bind && !bindSourceAllowed(v.Name) || !v.Bind && !backup.ValidVolumeName(v.Name) {
		return badRequest("ungültiges Volume oder Verzeichnis")
	}
	if g == nil {
		return nil
	}
	e, err := g.h.opts.Store.GetEnvironment(store.Unscoped(ctx), v.EnvID)
	if err != nil {
		return err
	}
	gctx, err := g.scope(ctx, e.TenantID)
	if err != nil {
		return err
	}
	if _, err := requireEnv(gctx, auth.PermBackupRestore, v.EnvID); err != nil {
		return err
	}
	if _, on := g.h.fourEyesRule(gctx, store.RuleBackupRestore, v.EnvID); on {
		return errStatus(http.StatusConflict, "four_eyes_required",
			"Wiederherstellen braucht hier eine Vier-Augen-Freigabe – bitte einzeln unter „Backups“ wiederherstellen")
	}
	if v.Bind && !g.mayDeploy(ctx, e.TenantID, v.EnvID) {
		return errForbidden
	}
	return nil
}

// before looks at the plan while nothing has changed yet: rights on what is
// replaced or deleted, and checks that ask the network or a host.
func (g *fbGuard) before(ctx context.Context, plan *fbPlan) {
	for _, it := range plan.Items {
		switch it.Action {
		case fbActNew, fbActCopy, fbActReplace, fbActDelete:
		default:
			continue
		}
		if err := g.beforeItem(ctx, plan, it); err != nil {
			g.skip[it] = err
		}
	}
}

func (g *fbGuard) beforeItem(ctx context.Context, plan *fbPlan, it *fbItem) error {
	gctx, err := g.scope(ctx, it.targetTenant)
	if err != nil {
		return err
	}
	rule := fbRules[it.t.name]
	if it.target != nil && (it.Action == fbActReplace || it.Action == fbActDelete) {
		if err := rule.perm(g, gctx, it.target); err != nil {
			return err
		}
		if rule.before != nil {
			if err := rule.before(g, gctx, it.target); err != nil {
				return err
			}
		}
	}
	if it.Action == fbActDelete {
		if it.t.name == "stacks" {
			_, err := requireEnv(gctx, auth.PermStackDeploy, it.target.Str("environment_id"))
			return err
		}
		return nil
	}
	if g.trusted {
		return nil
	}
	switch it.t.name {
	case "backup_repositories":
		return g.h.checkBackupTarget(gctx, fbRepoOfFile(it.file))
	case "stacks":
		return g.checkOwnProject(gctx, plan, it)
	}
	return nil
}

// refused lists the items left out, for the report.
func (g *fbGuard) refused(plan *fbPlan) []fbRefusal {
	var out []fbRefusal
	for _, it := range plan.Items {
		if err := g.skip[it]; err != nil {
			out = append(out, fbRefusal{Category: it.Category, Kind: it.Kind, Label: it.Label, Reason: truncate(errMessage(err), 300)})
		}
	}
	return out
}

// check validates all written items and returns those to leave out.
func (g *fbGuard) check(ctx context.Context, tx *sql.Tx, items []*fbItem) (map[*fbItem]error, error) {
	g.quota = map[string]int{}
	bad := map[*fbItem]error{}
	for _, it := range items {
		// A statement that fails in a check would end the transaction on
		// PostgreSQL, and every item after it would be left out as well.
		if _, err := tx.ExecContext(ctx, "SAVEPOINT fbcheck"); err != nil {
			return nil, err
		}
		end := "RELEASE SAVEPOINT fbcheck"
		if err := g.checkItem(ctx, tx, it); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			bad[it] = err
			end = "ROLLBACK TO SAVEPOINT fbcheck"
		}
		if _, err := tx.ExecContext(ctx, end); err != nil {
			return nil, err
		}
	}
	return bad, nil
}

func (g *fbGuard) checkItem(ctx context.Context, tx *sql.Tx, it *fbItem) error {
	gctx, err := g.scope(ctx, it.targetTenant)
	if err != nil {
		return err
	}
	gctx = store.WithTx(gctx, tx)
	gctx = context.WithValue(gctx, fbTargetCheckedKey{}, true)
	t, st := it.t, g.h.opts.Store
	where, args := "", []any{}
	for i, k := range t.pk {
		if i > 0 {
			where += " AND "
		}
		where += k + " = ?"
		if k == "tenant_id" {
			args = append(args, it.targetTenant)
		} else {
			args = append(args, it.written[k])
		}
	}
	rows, err := st.SelectRows(gctx, tx, t.name, where, args...)
	if err != nil {
		return err
	}
	if len(rows) != 1 {
		return errNotFound
	}
	c := &fbCheck{it: it, tx: tx, tenant: it.targetTenant, row: rows[0], children: map[string][]store.Row{}, fixes: store.Row{}}
	if it.Action == fbActReplace {
		c.old = it.target
	}
	for _, ct := range fbChildren(t.name) {
		ch, err := st.SelectRows(gctx, tx, ct.name, ct.fk+" = ?", rows[0][t.pk[0]])
		if err != nil {
			return err
		}
		c.children[ct.name] = ch
	}
	rule := fbRules[t.name]
	if err := rule.perm(g, gctx, c.row); err != nil {
		return err
	}
	if err := g.runCheck(gctx, rule, t, c); err != nil {
		return err
	}
	for _, ct := range fbChildren(t.name) {
		cr := fbRules[ct.name]
		for _, r := range c.children[ct.name] {
			cc := &fbCheck{it: it, tx: tx, tenant: c.tenant, row: r, children: map[string][]store.Row{}, fixes: store.Row{}}
			if err := g.runCheck(gctx, cr, ct, cc); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *fbGuard) runCheck(ctx context.Context, rule fbRule, t *fbTable, c *fbCheck) error {
	if rule.check == nil || (g.trusted && !rule.rights) {
		return nil
	}
	if err := rule.check(g, ctx, c); err != nil {
		return err
	}
	if len(c.fixes) == 0 {
		return nil
	}
	for _, k := range t.pk {
		c.fixes[k] = c.row[k]
	}
	return g.h.opts.Store.UpdateRow(ctx, c.tx, t.name, c.fixes, t.pk)
}

// strip removes the columns the file does not decide.
func (g *fbGuard) strip(t *fbTable, r store.Row) {
	for _, c := range []string{"updated_by", "draft_updated_by"} {
		if _, ok := r[c]; ok {
			r[c] = g.p.User.Username
		}
	}
	if g.trusted {
		return
	}
	for name, class := range fbColClasses(t.name) {
		if class == fbColStatus || (class == fbColOperator && !g.platform()) {
			delete(r, name)
		}
	}
}

// fbColClasses returns the class of every column of a table.
func fbColClasses(table string) map[string]rune {
	out := map[string]rune{}
	for _, part := range strings.Fields(fbRules[table].cols) {
		class, names, _ := strings.Cut(part, ":")
		for _, n := range strings.Split(names, ",") {
			out[n] = rune(class[0])
		}
	}
	return out
}

var errFbRefused = errors.New("items refused")

// fbRefusal is an item the import left out, with the reason.
type fbRefusal struct {
	Category string `json:"category"`
	Kind     string `json:"kind"`
	Label    string `json:"label"`
	Reason   string `json:"reason"`
}

// checkOwnProject keeps CON10ER's own containers out of reach of a stack of
// the file, like taking over a project does.
func (g *fbGuard) checkOwnProject(ctx context.Context, plan *fbPlan, it *fbItem) error {
	if it.Action == fbActReplace {
		return nil
	}
	env := fbRemapString(it.file.Str("environment_id"), plan.remap)
	name := it.file.Str("name")
	if it.NewName != "" {
		name = it.NewName
	}
	if cs, err := g.h.projectContainers(ctx, env, name); err == nil && selfProject(cs) {
		return errStatus(http.StatusConflict, "self_project", "Das ist CON10ER selbst")
	}
	return nil
}

// Permissions of a table for the whole tenant or for the host of a row.
func fbPerm(perm string) func(*fbGuard, context.Context, store.Row) error {
	return func(_ *fbGuard, ctx context.Context, _ store.Row) error {
		_, err := require(ctx, perm)
		return err
	}
}

func fbEnvPerm(perm string) func(*fbGuard, context.Context, store.Row) error {
	return func(_ *fbGuard, ctx context.Context, r store.Row) error {
		_, err := requireEnv(ctx, perm, r.Str("environment_id"))
		return err
	}
}
