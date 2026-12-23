package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/config"
)

// The purge tests look at the schema itself: every table of the newest
// migration gets a row per tenant, so a table added later is part of them.

type purgeFK struct{ table, col, parent, parentCol, onDelete string }

// schemaOf reads tables and foreign keys from a fresh SQLite database (both
// drivers have the same schema).
func schemaOf(t *testing.T) (tables []string, fks []purgeFK) {
	t.Helper()
	dir, err := os.MkdirTemp("", "c10schema")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	db, err := Open(context.Background(), config.DriverSQLite, filepath.Join(dir, "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Migrate(context.Background(), quiet); err != nil {
		t.Fatal(err)
	}
	read := func(q string, args []any, scan func(func(...any) error) error) {
		rows, err := db.QueryContext(context.Background(), q, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			if err := scan(rows.Scan); err != nil {
				t.Fatal(err)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	read(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'goose_%' ORDER BY name`, nil,
		func(scan func(...any) error) error {
			var n string
			err := scan(&n)
			tables = append(tables, n)
			return err
		})
	for _, tb := range tables {
		read(`SELECT "table", "from", COALESCE("to", ''), on_delete FROM pragma_foreign_key_list(?)`, []any{tb}, func(scan func(...any) error) error {
			fk := purgeFK{table: tb}
			err := scan(&fk.parent, &fk.col, &fk.parentCol, &fk.onDelete)
			fks = append(fks, fk)
			return err
		})
	}
	if len(tables) < 90 {
		t.Fatalf("only %d tables found", len(tables))
	}
	return tables, fks
}

// Every table has exactly one decision, and rows that belong to a tenant
// cannot be declared to stay by accident.
func TestPurgeCoversEveryTable(t *testing.T) {
	tables, fks := schemaOf(t)
	steps := map[string]bool{}
	for _, s := range purgeSteps {
		steps[s.table] = true
		if !strings.Contains(s.sql(), s.table) || !strings.Contains(s.sql(), "?") {
			t.Errorf("step of %s does not name its table and the tenant", s.table)
		}
	}
	for _, tb := range tables {
		n := 0
		if steps[tb] {
			n++
		}
		if _, ok := purgeCascades[tb]; ok {
			n++
		}
		if purgeKeeps[tb] != "" {
			n++
		}
		if n != 1 {
			t.Errorf("table %s is in %d of purgeSteps, purgeCascades, purgeKeeps (want exactly one): decide what deleting a cloud tenant does with it", tb, n)
		}
	}
	for tb := range steps {
		if !slices.Contains(tables, tb) {
			t.Errorf("purgeSteps names %s, which does not exist", tb)
		}
	}
	for tb := range purgeKeeps {
		if !slices.Contains(tables, tb) {
			t.Errorf("purgeKeeps names %s, which does not exist", tb)
		}
	}
	for tb, parent := range purgeCascades {
		if !slices.ContainsFunc(fks, func(f purgeFK) bool { return f.table == tb && f.parent == parent && f.onDelete == "CASCADE" }) {
			t.Errorf("%s has no foreign key to %s with ON DELETE CASCADE", tb, parent)
		}
		if _, cascades := purgeCascades[parent]; !steps[parent] && !cascades {
			t.Errorf("%s goes with %s, which is never deleted", tb, parent)
		}
	}
}

// purgeSeed fills every table with one row of a tenant. Every text value
// carries the ID of the tenant, so its rows can be found again.
type purgeSeed struct {
	db     *DB
	tables []string
	fks    []purgeFK
	seq    int64
	hosts  int
}

func (s *purgeSeed) tenant(t *testing.T, id, kind string) {
	t.Helper()
	ctx := context.Background()
	if id != DefaultTenantID {
		if err := s.db.CreateTenant(ctx, Tenant{ID: id, Name: "Name " + id, Slug: "slug-" + id, Kind: kind, CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	// Cloud hosts belong to the operator, whoever has a slot on them.
	s.hosts++
	operator := fmt.Sprintf("operator-host-%d", s.hosts)
	if _, err := s.db.ExecContext(ctx, s.db.q(`INSERT INTO environments (id, name, kind, docker_host, created_at, tenant_id) VALUES (?, ?, 'agent', '', 1, 'default')`),
		operator, operator); err != nil {
		t.Fatal(err)
	}
	fixed := map[string]any{
		"cloud_hosts.env_id": operator, "cloud_slots.host_env_id": operator, "cloud_host_images.host_env_id": operator, "cloud_slots.env_id": "env-" + id,
		"environments.id": "env-" + id, "users.id": "user-" + id, "users.kind": UserKindUser, "users.username": "u-" + id,
		"role_bindings.subject_type": "user", "role_bindings.subject_id": "user-" + id,
		"fullbackup_files.scope": FullBackupTenantScope(id), "fullbackup_runs.scope": FullBackupTenantScope(id),
		"fullbackup_schedules.scope": FullBackupTenantScope(id), "fullbackup_keys.scope": FullBackupTenantScope(id),
		"settings.key":             "edge.kubeToken.env-" + id,
		"support_tickets.id":       "ticket-" + id,
		"proxy_routes.hostname":    "www." + id + ".example",
		"proxy_certificates.name":  "www." + id + ".example",
		"tls_acme_cache.key":       "edge/0123456789ab/cert/www." + id + ".example",
		"edge_wildcards.domain":    id + ".example",
		"scan_module_usage.module": "secrets", "scan_module_usage.source": "manual", "scan_module_usage.id": fmt.Sprintf("usage-%d", s.seq),
		"settings.updated_at":           "2026-01-01T00:00:00Z",
		"scan_module_usage.free_reason": "", "scan_policies.scope": "stack",
		"support_events.grant_id": id + "/support_grants.id",
		"audit_events.seq":        1000 + s.hosts, "audit_events.chain": 2, "audit_personal.seq": 1000 + s.hosts, "audit_personal.part": 2, "audit_personal.data": `{}`,
		"cloud_tenants.state": CloudActive, "scan_policies.id": "policy-" + id,
	}
	done := map[string]bool{"tenants": true}
	for len(done) < len(s.tables) {
		progress := false
		for _, tb := range s.tables {
			if done[tb] {
				continue
			}
			parents := map[string]purgeFK{}
			ready := true
			for _, fk := range s.fks {
				if fk.table == tb && fk.parent != tb {
					parents[fk.col] = fk
					ready = ready && done[fk.parent]
				}
			}
			if !ready {
				continue
			}
			s.row(t, tb, id, parents, fixed)
			done[tb], progress = true, true
		}
		if !progress {
			t.Fatal("foreign keys form a circle")
		}
	}
}

func (s *purgeSeed) row(t *testing.T, table, id string, parents map[string]purgeFK, fixed map[string]any) {
	t.Helper()
	ctx := context.Background()
	cols, err := s.db.Columns(ctx, table)
	if err != nil {
		t.Fatal(err)
	}
	if table == "cloud_tenants" && id != "cloud-a" && id != "cloud-bb" {
		return
	}
	var names, marks []string
	var args []any
	for _, c := range cols {
		s.seq++
		var v any
		fk, isFK := parents[c.Name]
		switch {
		case fixed[table+"."+c.Name] != nil:
			v = fixed[table+"."+c.Name]
		case isFK:
			to := fk.parentCol
			if to == "" {
				to = "id"
			}
			where := map[string]string{"tenants": "id = '" + id + "'"}[fk.parent]
			if where == "" {
				where = "CAST(" + quoteIdent(to) + " AS TEXT) LIKE '%" + id + "%'"
				if fk.parent == "metric_series" { // numbered
					where = "environment_id = 'env-" + id + "'"
				}
				if fk.parent == "users" || fk.parent == "environments" {
					where = "tenant_id = '" + id + "' AND id NOT LIKE 'operator-%'"
				}
			}
			if err := s.db.QueryRowContext(ctx, `SELECT `+quoteIdent(to)+` FROM `+fk.parent+` WHERE `+where).Scan(&v); err != nil {
				t.Fatalf("%s.%s: parent %s: %v", table, c.Name, fk.parent, err)
			}
			if b, ok := v.([]byte); ok {
				v = string(b)
			}
		case c.Name == "tenant_id" || c.Name == "active_tenant_id":
			v = id
		case c.Name == "environment_id" || c.Name == "second_environment_id":
			v = "env-" + id
		case c.Name == "user_id" || c.Name == "target_user_id" || c.Name == "requested_by_id":
			v = "user-" + id
		case c.Name == "ticket_id":
			v = "ticket-" + id
		case c.Kind == ColInt:
			v = s.seq
		case c.Kind == ColReal:
			v = float64(s.seq)
		case c.Kind == ColBool:
			v = false
		case c.Kind == ColBlob:
			v = []byte(id)
		default:
			v = fmt.Sprintf("%s/%s.%s", id, table, c.Name)
		}
		names, marks, args = append(names, quoteIdent(c.Name)), append(marks, "?"), append(args, v)
	}
	if _, err := s.db.ExecContext(ctx, s.db.q(`INSERT INTO `+table+` (`+strings.Join(names, ", ")+`) VALUES (`+strings.Join(marks, ", ")+`)`), args...); err != nil {
		t.Fatalf("seeding %s for %s: %v", table, id, err)
	}
}

// dump returns every row of every table as text.
func (s *purgeSeed) dump(t *testing.T) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, tb := range s.tables {
		rows, err := s.db.SelectRows(context.Background(), nil, tb, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			keys := make([]string, 0, len(r))
			for k := range r {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			if tb == "settings" && strings.HasPrefix(r.Str("key"), "audit.scrub") {
				continue // the leftovers in the file are due
			}
			var b strings.Builder
			for _, k := range keys {
				v := r[k]
				if raw, ok := v.([]byte); ok {
					v = string(raw)
				}
				fmt.Fprintf(&b, "%s=%v|", k, v)
			}
			if tb == "metric_points" { // only numbers: named after the host of their series
				var env string
				if err := s.db.QueryRowContext(context.Background(), s.db.q(`SELECT environment_id FROM metric_series WHERE id = ?`), r["series_id"]).
					Scan(&env); err != nil {
					t.Fatal(err)
				}
				b.WriteString(env)
			}
			out[tb] = append(out[tb], b.String())
		}
		slices.Sort(out[tb])
	}
	return out
}

func without(rows []string, mark string) []string {
	return slices.DeleteFunc(slices.Clone(rows), func(r string) bool { return strings.Contains(r, mark) })
}

func TestPurgeTenant(t *testing.T) {
	tables, fks := schemaOf(t)
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		s := &purgeSeed{db: db, tables: tables, fks: fks}
		const a, b, normal = "cloud-a", "cloud-bb", "normal-ccc"
		s.tenant(t, a, TenantKindCloud)
		s.tenant(t, b, TenantKindCloud)
		s.tenant(t, normal, TenantKindStandard)
		s.tenant(t, DefaultTenantID, "")

		before := s.dump(t)
		for _, tb := range tables {
			for _, id := range []string{a, b, normal, DefaultTenantID} {
				if tb == "cloud_tenants" && id != a && id != b {
					continue
				}
				if len(without(before[tb], id)) == len(before[tb]) {
					t.Fatalf("%s holds no row of %s: the test would prove nothing for it", tb, id)
				}
			}
		}

		// Only cloud tenants, and nothing changes when refused.
		for id, want := range map[string]error{normal: ErrNotCloudTenant, DefaultTenantID: ErrNotCloudTenant, "": ErrNotFound, "nobody": ErrNotFound, "%": ErrNotFound} {
			if err := db.PurgeTenant(ctx, id, time.Now()); !errors.Is(err, want) {
				t.Errorf("purging %q: %v, want %v", id, err, want)
			}
		}
		same := func(what string, x, y map[string][]string, mark string) {
			t.Helper()
			for _, tb := range tables {
				g, w := x[tb], y[tb]
				if mark != "" {
					g, w = without(g, mark), without(w, mark)
				}
				if tb == "scan_module_usage" && mark != "" {
					g, w = without(g, "tenant_id=deleted|"), without(w, "tenant_id=deleted|")
				}
				if !slices.Equal(g, w) {
					t.Errorf("%s: %s changed\n got %q\nwant %q", what, tb, g, w)
				}
			}
		}
		same("refused purge", s.dump(t), before, "")

		// A failure in the middle takes everything back.
		if _, err := db.ExecContext(ctx, db.q(`UPDATE tenants SET parent_id = ? WHERE id = ?`), a, normal); err != nil {
			t.Fatal(err)
		}
		if err := db.PurgeTenant(ctx, a, time.Now()); !errors.Is(err, ErrTenantNotEmpty) {
			t.Errorf("purging a tenant with sub-tenants: %v", err)
		}
		if _, err := db.ExecContext(ctx, db.q(`UPDATE tenants SET parent_id = '' WHERE id = ?`), normal); err != nil {
			t.Fatal(err)
		}
		orig := purgeSteps
		purgeSteps = append(slices.Clone(orig), purgeStep{table: "tenants", query: `DELETE FROM no_such_table WHERE id = ?`})
		err := db.PurgeTenant(ctx, a, time.Now())
		purgeSteps = orig
		if err == nil {
			t.Error("a failing step was not reported")
		}
		same("failed purge", s.dump(t), before, "")

		if err := db.PurgeTenant(ctx, a, time.Now()); err != nil {
			t.Fatal(err)
		}
		after := s.dump(t)
		same("purge", after, before, a)
		// Nothing of the tenant is left but the audit log and the tombstone.
		for _, tb := range tables {
			for _, r := range after[tb] {
				if strings.Contains(r, a) && tb != "audit_events" && tb != "cloud_tenants" && purgeKeeps[tb] == "" {
					t.Errorf("left behind in %s: %s", tb, r)
				}
			}
		}
		if len(after["audit_events"]) != len(before["audit_events"]) {
			t.Error("the purge changed the audit log")
		}
		if !slices.ContainsFunc(after["scan_module_usage"], func(r string) bool { return strings.Contains(r, "tenant_id=deleted|") }) {
			t.Error("the module usage no longer counts against the quota of the server")
		}
		c, err := db.GetCloudTenant(ctx, a)
		if err != nil || c.State != CloudDeleted || c.AdminEmail != "" || c.ExternalRef == "" ||
			c.Name != DeletedCloudName(a) || c.Slug != DeletedCloudName(a) {
			t.Errorf("tombstone = %+v, %v", c, err)
		}
		if err := db.PurgeTenant(ctx, a, time.Now()); !errors.Is(err, ErrNotFound) {
			t.Errorf("second purge: %v", err)
		}
		// The other cloud tenant can still be deleted afterwards.
		if err := db.PurgeTenant(ctx, b, time.Now()); err != nil {
			t.Fatal(err)
		}
		same("second tenant", s.dump(t), after, b)
	})
}

// People and rows that touch two tenants: only the side of the deleted
// tenant goes.
func TestPurgeTenantAcrossTenants(t *testing.T) {
	tables, fks := schemaOf(t)
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		s := &purgeSeed{db: db, tables: tables, fks: fks}
		s.tenant(t, "cloud-a", TenantKindCloud)
		s.tenant(t, "normal-ccc", TenantKindStandard)
		exec := func(q string, args ...any) {
			t.Helper()
			if _, err := db.ExecContext(ctx, db.q(q), args...); err != nil {
				t.Fatal(err)
			}
		}
		count := func(q string, args ...any) (n int) {
			t.Helper()
			if err := db.QueryRowContext(ctx, db.q(q), args...).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}
		// An operator of another tenant looks at the cloud tenant and holds a role in it.
		exec(`UPDATE sessions SET tenant_id = 'cloud-a' WHERE user_id = 'user-normal-ccc'`)
		exec(`INSERT INTO role_bindings (id, subject_type, subject_id, role, created_at, created_by, tenant_id)
			SELECT 'guest', 'user', 'user-normal-ccc', role, 1, 'x', 'cloud-a' FROM role_bindings WHERE tenant_id = 'normal-ccc'`)
		// The certificate of a name both tenants route stays, with its key.
		exec(`UPDATE proxy_routes SET hostname = 'shared.example', path_prefix = tenant_id`)
		exec(`UPDATE proxy_certificates SET name = 'shared.example' WHERE name LIKE '%cloud-a%'`)
		exec(`UPDATE tls_acme_cache SET key = 'edge/0123456789ab/cert/shared.example' WHERE key LIKE '%cloud-a%'`)

		if err := db.PurgeTenant(ctx, "cloud-a", time.Now()); err != nil {
			t.Fatal(err)
		}
		if n := count(`SELECT COUNT(*) FROM sessions WHERE user_id = 'user-normal-ccc' AND tenant_id = 'normal-ccc'`); n != 1 {
			t.Errorf("the operator's session: %d", n)
		}
		if n := count(`SELECT COUNT(*) FROM users WHERE id = 'user-normal-ccc'`); n != 1 {
			t.Error("a guest of the tenant was deleted")
		}
		if n := count(`SELECT COUNT(*) FROM role_bindings WHERE subject_id = 'user-normal-ccc'`); n != 1 {
			t.Errorf("bindings of the guest: %d, want only the one of their own tenant", n)
		}
		if n := count(`SELECT COUNT(*) FROM proxy_certificates WHERE name = 'shared.example'`) +
			count(`SELECT COUNT(*) FROM tls_acme_cache WHERE key LIKE '%shared.example'`); n != 2 {
			t.Errorf("shared certificate: %d of 2 rows", n)
		}
	})
}
