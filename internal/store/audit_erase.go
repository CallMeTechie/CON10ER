package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/config"
)

// Deleting personal data of the audit log. The entries themselves stay.

// purgeAuditPersonal removes what the log says about the people of a cloud
// tenant, in its own log and in that of the operator. Call it while the
// tenant and its users still exist. Names of the operator's people stay.
func (d *DB) purgeAuditPersonal(ctx context.Context, tx *sql.Tx, tenantID string) error {
	for _, q := range []string{
		// Everything but who acted in the tenant's own log …
		`DELETE FROM audit_personal WHERE part <> 1 AND seq IN (SELECT seq FROM audit_events WHERE tenant_id = ?)`,
		// … and who acted, unless it was someone of another tenant.
		`DELETE FROM audit_personal WHERE part = 1 AND seq IN (SELECT seq FROM audit_events WHERE tenant_id = ?
			AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id = audit_events.actor_id AND u.tenant_id <> ?))`,
		// Its people in other logs.
		`DELETE FROM audit_personal WHERE part = 1 AND seq IN (SELECT seq FROM audit_events WHERE actor_id IN ` + purgeUsers + `)`,
		// What other logs say about the tenant or its people.
		`DELETE FROM audit_personal WHERE part = 2 AND seq IN (SELECT seq FROM audit_events WHERE (resource_type = 'tenant' AND resource_id = ?)
			OR (resource_type = 'user' AND resource_id IN ` + purgeUsers + `) OR details LIKE '%' || ? || '%')`,
	} {
		args := make([]any, strings.Count(q, "?"))
		for i := range args {
			args[i] = tenantID
		}
		if _, err := tx.ExecContext(ctx, d.q(q), args...); err != nil {
			return fmt.Errorf("purging audit_personal: %w", err)
		}
	}
	// Addresses typed or named without an ID, e.g. a failed sign-in.
	var values []string
	rows, err := tx.QueryContext(ctx, d.q(`SELECT username, COALESCE(email, ''), COALESCE(pending_email, '') FROM users WHERE tenant_id = ?
		UNION ALL SELECT admin_email, '', '' FROM cloud_tenants WHERE tenant_id = ?
		UNION ALL SELECT contact_email, '', '' FROM tenants WHERE id = ?`), tenantID, tenantID, tenantID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var v [3]string
		if err := rows.Scan(&v[0], &v[1], &v[2]); err != nil {
			return err
		}
		for _, s := range v {
			if s = strings.ToLower(s); strings.Contains(s, "@") && !slices.Contains(values, s) {
				values = append(values, s)
			}
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	// An address that someone of another tenant uses as well stays.
	known, err := d.knownAddresses(ctx, tx, values, tenantID)
	if err != nil {
		return err
	}
	values = slices.DeleteFunc(values, func(v string) bool { return known[v] })
	if _, err := d.eraseAuditValues(ctx, tx, values, ""); err != nil {
		return err
	}
	return d.setScrubDue(ctx, tx, scrubNow)
}

// knownAddresses returns which of the names belong to an existing user
// outside of tenant except.
func (d *DB) knownAddresses(ctx context.Context, tx *sql.Tx, names []string, except string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, n := range names {
		var c int
		if err := tx.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM users WHERE tenant_id <> ?
			AND (lower(username) = ? OR lower(COALESCE(email, '')) = ?)`), except, n, n).Scan(&c); err != nil {
			return nil, err
		}
		out[n] = c > 0
	}
	return out, nil
}

// eraseAuditValues removes the parts that contain one of the names (lower
// case) as a whole word: an address anywhere in a text, any other name only
// as a whole value. With tenant only in the log of that tenant. An entry
// nobody is signed in for (a failed sign-in) loses its address and browser
// as well. It returns the number of parts.
func (d *DB) eraseAuditValues(ctx context.Context, tx *sql.Tx, names []string, tenant string) (int64, error) {
	var total int64
	for _, n := range names {
		word := `(^|[^a-z0-9._%+-])` + regexp.QuoteMeta(n) + `($|[^a-z0-9._-]|\.($|[^a-z0-9]))`
		if !strings.Contains(n, "@") {
			word = `(^|"|assistant:|job:)` + regexp.QuoteMeta(n) + `($|")`
		}
		re, err := regexp.Compile(word)
		if err != nil {
			return total, err
		}
		q := `SELECT p.seq, p.part, p.name, p.data, e.actor_id FROM audit_personal p JOIN audit_events e ON e.seq = p.seq
			WHERE (lower(p.name) LIKE ? ESCAPE '\' OR lower(p.data) LIKE ? ESCAPE '\')`
		like := "%" + escapeLike(n) + "%"
		args := []any{like, like}
		if tenant != "" {
			q += ` AND e.tenant_id = ?`
			args = append(args, tenant)
		}
		type key struct {
			seq  int64
			part int
		}
		var hits []key
		rows, err := tx.QueryContext(ctx, d.q(q), args...)
		if err != nil {
			return total, err
		}
		for rows.Next() {
			var k key
			var name, data, actorID string
			if err := rows.Scan(&k.seq, &k.part, &name, &data, &actorID); err != nil {
				_ = rows.Close()
				return total, err
			}
			if !re.MatchString(strings.ToLower(name)) && !re.MatchString(strings.ToLower(data)) {
				continue
			}
			if hits = append(hits, k); actorID == "" && k.part != AuditPartActor {
				hits = append(hits, key{k.seq, AuditPartActor})
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return total, err
		}
		for _, k := range hits {
			res, err := tx.ExecContext(ctx, d.q(`DELETE FROM audit_personal WHERE seq = ? AND part = ?`), k.seq, k.part)
			if err != nil {
				return total, err
			}
			c, _ := res.RowsAffected()
			total += c
		}
	}
	return total, nil
}

// AuditPerson is a deleted user the log still has personal data of.
type AuditPerson struct {
	ID     string
	Name   string
	Events int64
	LastAt time.Time
}

// auditScope limits a query on audit_events e to the tenant of ctx.
func auditScope(ctx context.Context) (string, []any) {
	if t, ok := TenantFrom(ctx); ok {
		return ` AND e.tenant_id = ?`, []any{t}
	}
	return "", nil
}

// ListAuditPeople returns the deleted users that still have personal data
// in the log of the tenant of ctx, or in every log.
func (d *DB) ListAuditPeople(ctx context.Context) ([]AuditPerson, error) {
	cond, args := auditScope(ctx)
	rows, err := d.QueryContext(ctx, d.q(`SELECT x.id, MAX(x.name), COUNT(*), MAX(x.at) FROM (
			SELECT e.actor_id AS id, p.name AS name, e.at AS at FROM audit_events e JOIN audit_personal p ON p.seq = e.seq AND p.part = 1
			WHERE e.actor_id <> '' AND p.name <> ''`+cond+`
			UNION ALL
			SELECT e.resource_id, p.name, e.at FROM audit_events e JOIN audit_personal p ON p.seq = e.seq AND p.part = 2
			WHERE e.resource_type = 'user' AND e.resource_id <> '' AND e.resource_id <> e.actor_id AND p.name <> ''`+cond+`
		) x WHERE NOT EXISTS (SELECT 1 FROM users u WHERE u.id = x.id) GROUP BY x.id ORDER BY MAX(x.at) DESC LIMIT 200`),
		append(slices.Clone(args), args...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []AuditPerson
	for rows.Next() {
		var p AuditPerson
		var at int64
		if err := rows.Scan(&p.ID, &p.Name, &p.Events, &at); err != nil {
			return nil, err
		}
		p.LastAt = fromMicros(at)
		out = append(out, p)
	}
	return out, rows.Err()
}

// ErrUserExists means that the personal data of an existing user stays.
var ErrUserExists = errors.New("the user still exists")

// EraseAuditUser removes the personal data of a deleted user from the log
// of the tenant of ctx, or from every log. It first converts old entries.
// It returns the number of entries it changed; ErrNotFound when there is
// nothing about this user.
func (d *DB) EraseAuditUser(ctx context.Context, userID string) (int64, error) {
	if len(userID) < 8 || !technicalID.MatchString(userID) {
		return 0, ErrNotFound
	}
	if err := d.ConvertAudit(ctx, false); err != nil {
		return 0, err
	}
	var total int64
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		total = 0
		var n int
		if err := tx.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM users WHERE id = ?`), userID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrUserExists
		}
		cond, scope := auditScope(ctx)
		tenant, _ := TenantFrom(ctx)
		about := `(e.actor_id = ? AND p.part = 1) OR (p.part = 2 AND ((e.resource_type = 'user' AND e.resource_id = ?)
			OR e.details LIKE '%' || ? || '%' OR EXISTS (SELECT 1 FROM audit_personal c WHERE c.seq = e.seq AND c.part = 3 AND c.data LIKE '%' || ? || '%')))
			OR (p.part = 1 AND e.actor_id = '' AND e.details LIKE '%"importedActorId":"' || ? || '"%')`
		ids := []any{userID, userID, userID, userID, userID}
		// The names under which the log knows the user, for entries without an ID.
		rows, err := tx.QueryContext(ctx, d.q(`SELECT DISTINCT p.name FROM audit_events e JOIN audit_personal p ON p.seq = e.seq
			WHERE p.name <> '' AND ((e.actor_id = ? AND p.part = 1) OR (p.part = 2 AND e.resource_type = 'user' AND e.resource_id = ?))`+cond),
			append([]any{userID, userID}, scope...)...)
		if err != nil {
			return err
		}
		var names []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				_ = rows.Close()
				return err
			}
			name = strings.ToLower(strings.TrimPrefix(name, "assistant:"))
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, d.q(`DELETE FROM audit_personal WHERE EXISTS (SELECT 1 FROM audit_events e
			WHERE e.seq = audit_personal.seq`+cond+` AND (`+strings.ReplaceAll(about, "p.part", "audit_personal.part")+`))`),
			append(slices.Clone(scope), ids...)...)
		if err != nil {
			return err
		}
		total, _ = res.RowsAffected()
		known, err := d.knownAddresses(ctx, tx, names, "")
		if err != nil {
			return err
		}
		more, err := d.eraseAuditValues(ctx, tx, slices.DeleteFunc(names, func(n string) bool { return known[n] }), tenant)
		if err != nil {
			return err
		}
		if total += more; total == 0 {
			return ErrNotFound
		}
		return d.setScrubDue(ctx, tx, scrubNow)
	})
	return total, err
}

// ExpireAuditPersonal removes the personal data of entries from before a
// time, in small steps. It returns the number of parts removed.
func (d *DB) ExpireAuditPersonal(ctx context.Context, before time.Time) (int64, error) {
	var total int64
	for {
		var n int64
		err := retryBusy(ctx, func() error {
			return d.InTx(ctx, func(tx *sql.Tx) error {
				var last sql.NullInt64
				// The oldest steps first, whole entries each time.
				if err := tx.QueryRowContext(ctx, d.q(`SELECT MAX(at) FROM (SELECT at FROM audit_personal WHERE at < ? ORDER BY at LIMIT 2000) x`),
					micros(before)).Scan(&last); err != nil || !last.Valid {
					return err
				}
				res, err := tx.ExecContext(ctx, d.q(`DELETE FROM audit_personal WHERE at <= ?`), last.Int64)
				if err != nil {
					return err
				}
				n, _ = res.RowsAffected()
				return d.setScrubDue(ctx, tx, scrubWeekly)
			})
		})
		total += n
		if err != nil || n == 0 {
			return total, err
		}
	}
}

// ---- leftovers in the database file ----

// SQLite keeps copies of moved rows in unused space of its pages, also with
// secure_delete, and old versions of pages in the WAL. Rewriting the file
// and emptying the WAL removes them. It is due at once after someone's data
// was deleted, and at most weekly when only the time limit deletes.
const (
	settingAuditScrub   = "audit.scrubDue"
	settingAuditScrubAt = "audit.scrubbedAt"
	scrubNow            = "now"
	scrubWeekly         = "weekly"
	scrubEvery          = 7 * 24 * time.Hour
)

func (d *DB) setScrubDue(ctx context.Context, tx *sql.Tx, when string) error {
	if when == scrubWeekly {
		var n int
		if err := tx.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM settings WHERE key = ?`), settingAuditScrub).Scan(&n); err != nil || n > 0 {
			return err
		}
	} else if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM settings WHERE key = ?`), settingAuditScrub); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, d.q(`INSERT INTO settings (key, value) VALUES (?, ?)`), settingAuditScrub, when)
	return err
}

// ScrubDeleted removes leftovers of deleted personal data from the files of
// the database when that is due. Until it succeeded it stays due.
func (d *DB) ScrubDeleted(ctx context.Context) error {
	ctx = Unscoped(ctx)
	due, err := d.GetSetting(ctx, settingAuditScrub)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if due == scrubWeekly {
		if at, err := d.GetSetting(ctx, settingAuditScrubAt); err == nil {
			if t, err := time.Parse(time.RFC3339, at); err == nil && time.Since(t) < scrubEvery {
				return nil
			}
		}
	}
	if d.Driver == config.DriverPostgres {
		// VACUUM FULL writes new files and drops the old ones.
		for _, t := range []string{"audit_events", "audit_personal", "audit_conversion"} {
			if _, err := d.DB.ExecContext(ctx, `VACUUM FULL `+t); err != nil {
				return err
			}
		}
	} else if err := d.scrubSQLite(ctx); err != nil {
		return err
	}
	if err := d.SetSetting(ctx, settingAuditScrubAt, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	// Deleted meanwhile: stays due.
	_, err = d.ExecContext(ctx, d.q(`DELETE FROM settings WHERE key = ? AND value = ?`), settingAuditScrub, due)
	return err
}

func (d *DB) scrubSQLite(ctx context.Context) error {
	if err := retryBusy(ctx, func() error {
		_, err := d.DB.ExecContext(ctx, `VACUUM`)
		return err
	}); err != nil {
		return fmt.Errorf("vacuum: %w", err)
	}
	for wait := 50 * time.Millisecond; ; wait = min(2*wait, 5*time.Second) {
		var busy, frames, moved int
		if err := d.DB.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &frames, &moved); err != nil && !isBusy(err) {
			return fmt.Errorf("wal checkpoint: %w", err)
		} else if err == nil && busy == 0 {
			return nil
		}
		select { // a reader still uses the old pages
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}
