package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Moving stacks of CON10ER Cloud to another host. The rows of a move are its
// journal; CommitCloudMove is the one moment at which stacks change places.

// CloudMove is one task of the operator.
type CloudMove struct {
	ID     string
	Kind   string
	HostID string // the host the stacks leave
	// HostName stays when the host is removed.
	HostName string
	// TargetID is the host the operator chose, "" = CON10ER does.
	TargetID string
	// NoBackup also builds stacks anew that have no backup (CloudMoveLost).
	NoBackup   bool
	Status     string
	CreatedBy  string
	CreatedAt  time.Time
	FinishedAt *time.Time
	Items      []CloudMoveItem
}

// Kinds and states of CloudMove.
const (
	CloudMoveStack = "stack"
	CloudMoveHost  = "host"
	CloudMoveLost  = "lost"

	CloudMoveRunning  = "running"
	CloudMoveDone     = "done"
	CloudMoveCanceled = "canceled"
)

// CloudMoveStackRef is a stack in a CloudMoveItem.
type CloudMoveStackRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// CloudMoveItem is what moves together. Without stacks it is the volumes of a
// customer that belong to no stack any more.
type CloudMoveItem struct {
	ID         string
	MoveID     string
	Position   int
	TenantID   string
	Label      string
	Stacks     []CloudMoveStackRef
	SourceEnv  string
	TargetHost string
	Phase      string
	Attempts   int
	Detail     string // JSON
	Code       string // why it failed
	Message    string
	BackupAt   *time.Time
	StartedAt  *time.Time
	FinishedAt *time.Time
}

// Phases of CloudMoveItem. From CloudMovePrepare to CloudMoveUndo something
// exists on the target; until CloudMoveDone the stacks belong to the source.
const (
	CloudMoveQueued  = "queued"
	CloudMovePrepare = "prepare" // the source runs
	CloudMoveStop    = "stop"    // the source stops or stands still
	CloudMoveStart   = "start"   // the target may run
	CloudMoveUndo    = "undo"
	CloudMoveMoved   = "moved"
	CloudMoveFailed  = "failed"
	CloudMoveSkipped = "skipped"
)

// Active reports whether an item holds its stacks and a place.
func (i CloudMoveItem) Active() bool {
	return i.Phase == CloudMovePrepare || i.Phase == CloudMoveStop || i.Phase == CloudMoveStart || i.Phase == CloudMoveUndo
}

// cloudUsed counts the stacks of a cloud host h and those on their way there.
const cloudUsed = `((SELECT COUNT(*) FROM stacks s JOIN cloud_slots c ON c.env_id = s.environment_id WHERE c.host_env_id = h.env_id)
	+ (SELECT COALESCE(SUM(m.places), 0) FROM cloud_move_items m WHERE m.target_host_id = h.env_id AND m.phase IN ('prepare', 'stop', 'start', 'undo')))`

const moveColumns = `id, kind, host_env_id, host_name, target_env_id, no_backup, status, created_by, created_at, finished_at`

const moveItemColumns = `id, move_id, position, tenant_id, label, stacks, source_env_id, target_host_id, phase, attempts, detail, code, message,
	backup_at, started_at, finished_at`

// CreateCloudMove stores a move with its items.
func (d *DB) CreateCloudMove(ctx context.Context, m CloudMove) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO cloud_moves (`+moveColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULL)`),
			m.ID, m.Kind, m.HostID, m.HostName, m.TargetID, m.NoBackup, m.Status, m.CreatedBy, micros(m.CreatedAt)); err != nil {
			return err
		}
		for _, i := range m.Items {
			raw, err := json.Marshal(i.Stacks)
			if err != nil {
				return err
			}
			if i.Stacks == nil {
				raw = []byte("[]")
			}
			if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO cloud_move_items (id, move_id, position, tenant_id, label, stacks, places, source_env_id, phase, code,
				message, backup_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`), i.ID, m.ID, i.Position, i.TenantID, i.Label, string(raw), len(i.Stacks),
				i.SourceEnv, i.Phase, i.Code, i.Message, nullMicros(i.BackupAt)); err != nil {
				return err
			}
		}
		return nil
	})
}

// ListCloudMoves returns the newest moves with their items, and every one
// that still runs.
func (d *DB) ListCloudMoves(ctx context.Context, limit int) ([]CloudMove, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+moveColumns+` FROM cloud_moves ORDER BY created_at DESC, id`)
	if err != nil {
		return nil, err
	}
	var out []CloudMove
	for rows.Next() {
		var (
			m  CloudMove
			at int64
			to sql.NullInt64
		)
		if err := rows.Scan(&m.ID, &m.Kind, &m.HostID, &m.HostName, &m.TargetID, &m.NoBackup, &m.Status, &m.CreatedBy, &at, &to); err != nil {
			_ = rows.Close()
			return nil, err
		}
		m.CreatedAt, m.FinishedAt = fromMicros(at), fromNullMicros(to)
		if len(out) < limit || m.FinishedAt == nil {
			out = append(out, m)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Items, err = d.cloudMoveItems(ctx, `move_id = ?`, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// GetCloudMove returns one move with its items.
func (d *DB) GetCloudMove(ctx context.Context, id string) (CloudMove, error) {
	list, err := d.ListCloudMoves(ctx, 1<<30)
	if err != nil {
		return CloudMove{}, err
	}
	if i := slices.IndexFunc(list, func(m CloudMove) bool { return m.ID == id }); i >= 0 {
		return list[i], nil
	}
	return CloudMove{}, ErrNotFound
}

// ActiveCloudMoveItems returns the items that hold stacks, of all moves.
func (d *DB) ActiveCloudMoveItems(ctx context.Context) ([]CloudMoveItem, error) {
	return d.cloudMoveItems(ctx, `phase IN ('prepare', 'stop', 'start', 'undo')`)
}

func (d *DB) cloudMoveItems(ctx context.Context, where string, args ...any) ([]CloudMoveItem, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+moveItemColumns+` FROM cloud_move_items WHERE `+where+` ORDER BY move_id, position, id`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []CloudMoveItem{}
	for rows.Next() {
		var (
			i                CloudMoveItem
			raw              string
			backup, from, to sql.NullInt64
		)
		if err := rows.Scan(&i.ID, &i.MoveID, &i.Position, &i.TenantID, &i.Label, &raw, &i.SourceEnv, &i.TargetHost, &i.Phase, &i.Attempts, &i.Detail,
			&i.Code, &i.Message, &backup, &from, &to); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &i.Stacks); err != nil {
			return nil, err
		}
		i.BackupAt, i.StartedAt, i.FinishedAt = fromNullMicros(backup), fromNullMicros(from), fromNullMicros(to)
		out = append(out, i)
	}
	return out, rows.Err()
}

// SaveCloudMoveItem writes the journal of an item. ErrNotFound means that the
// customer was deleted meanwhile; what is on the hosts goes with them.
func (d *DB) SaveCloudMoveItem(ctx context.Context, i CloudMoveItem) error {
	raw, err := json.Marshal(i.Stacks)
	if err != nil {
		return err
	}
	res, err := d.ExecContext(ctx, d.q(`UPDATE cloud_move_items SET label = ?, stacks = ?, places = ?, target_host_id = ?, phase = ?, attempts = ?, detail = ?,
		code = ?, message = ?, backup_at = ?, started_at = ?, finished_at = ? WHERE id = ? AND phase <> 'moved'`), i.Label, string(raw), len(i.Stacks),
		i.TargetHost, i.Phase, i.Attempts, i.Detail, i.Code, i.Message, nullMicros(i.BackupAt), nullMicros(i.StartedAt), nullMicros(i.FinishedAt), i.ID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// FinishCloudMove ends a move; what was still waiting is skipped.
func (d *DB) FinishCloudMove(ctx context.Context, id, status string, at time.Time) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`UPDATE cloud_move_items SET phase = 'skipped', code = 'canceled', finished_at = ? WHERE move_id = ? AND phase = 'queued'`),
			micros(at), id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, d.q(`UPDATE cloud_moves SET status = ?, finished_at = ? WHERE id = ?`), status, micros(at), id)
		if err != nil {
			return err
		}
		return mustAffect(res)
	})
}

// CancelCloudMove asks a running move to end.
func (d *DB) CancelCloudMove(ctx context.Context, id string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE cloud_moves SET status = ? WHERE id = ? AND finished_at IS NULL`), CloudMoveCanceled, id)
	return err
}

// PruneCloudMoves forgets finished moves from before t.
func (d *DB) PruneCloudMoves(ctx context.Context, t time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM cloud_moves WHERE finished_at < ?`), micros(t))
	return err
}

// CloudMoveCommit is the change of places of the stacks of an item.
type CloudMoveCommit struct {
	Item CloudMoveItem
	// ToEnv is the place on the target.
	ToEnv string
	// Containers are the names of the containers of the stacks, Images the
	// names of their images.
	Containers, Images []string
	// DropSource removes the place they leave: nothing else of the customer
	// is there. Everything that hangs on it goes to the new place.
	DropSource bool
	// Holds are the containers on the target that stand still because the
	// customer is suspended.
	Holds []CloudHold
	// Cleanup is what has to be removed from the source.
	Cleanup CloudCleanup
	At      time.Time
}

// What CommitCloudMove does with every table that has a column for an
// environment. TestCloudMoveCoversEveryTable fails when one is missing, so a
// new table needs a decision.
var (
	// moveWithStack are tables whose rows of a stack go with it.
	moveWithStack = []string{"stacks", "proxy_routes", "stack_group_members", "schedules", "jobs", "module_scan_runs"}
	// moveWithPlace are tables whose other rows go when the place goes.
	moveWithPlace = []string{"proxy_routes", "stack_group_members", "jobs", "module_scan_runs", "scan_module_usage", "terminal_sessions", "approval_grants"}
	// moveReferences are lists of environments. A customer sees all places as
	// one "CON10ER Cloud": who names the old place gets the new one too.
	moveReferences = map[string]string{"alert_rules": "environments", "notification_rules": "environments", "approval_rules": "hosts"}
	// moveSpecial are tables with a statement of their own.
	moveSpecial = map[string]string{
		"role_bindings":       "copied like moveReferences",
		"group_mappings":      "copied like moveReferences",
		"image_update_checks": "copied for the images of the stacks",
		"approval_requests":   "open requests about the stacks name the new place",
		"cloud_holds":         "belong to containers: written anew for those on the target",
		"cloud_move_items":    "the journal itself",
	}
	// moveKeeps are tables that have nothing to follow, with the reason.
	moveKeeps = map[string]string{
		"audit_events":        "append-only; says where it happened",
		"backup_policies":     "not for places in CON10ER Cloud",
		"backup_repositories": "not for places in CON10ER Cloud",
		"backup_snapshots":    "not for places in CON10ER Cloud",
		"cloud_cleanups":      "names hosts, not places",
		"cloud_host_images":   "names hosts, not places",
		"cloud_hosts":         "hosts",
		"cloud_images":        "images on a host: recorded for the target when they arrive there",
		"cloud_moves":         "names hosts, not places",
		"cloud_slots":         "the places",
		"cloud_usage":         "measured again",
		"environment_labels":  "not for places in CON10ER Cloud",
		"gateway_hosts":       "not for places in CON10ER Cloud",
		"host_load_samples":   "not for places in CON10ER Cloud",
		"metric_series":       "not for places in CON10ER Cloud",
		"monitoring_events":   "not for places in CON10ER Cloud",
		"scan_runs":           "not for places in CON10ER Cloud",
		"swarm_stacks":        "not for places in CON10ER Cloud",
		"update_runs":         "updates of agents",
		"uptime_checks":       "the second place of a check is a host with an agent",
	}
)

// CommitCloudMove hands the stacks of an item over to their new place, with
// everything that hangs on them, and records what is to be removed from the
// old one, all in one transaction. ErrNotFound: the customer, the item or a
// stack is gone; ErrConflict: the target has a stack with the name.
func (d *DB) CommitCloudMove(ctx context.Context, c CloudMoveCommit) error {
	from, to := c.Item.SourceEnv, c.ToEnv
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		run := func(q string, args ...any) error {
			_, err := tx.ExecContext(ctx, d.q(q), args...)
			return err
		}
		if err := run(`UPDATE cloud_hosts SET drain = drain`); err != nil { // no placement meanwhile
			return err
		}
		res, err := tx.ExecContext(ctx, d.q(`UPDATE cloud_move_items SET phase = 'moved', detail = '{}', code = '', message = '', finished_at = ?
			WHERE id = ? AND phase IN ('prepare', 'stop', 'start')`), micros(c.At), c.Item.ID)
		if err == nil {
			err = mustAffect(res)
		}
		if err != nil {
			return err
		}
		for _, s := range c.Item.Stacks {
			res, err := tx.ExecContext(ctx, d.q(`UPDATE stacks SET environment_id = ? WHERE id = ? AND environment_id = ?`), to, s.ID, from)
			if err == nil {
				err = mustAffect(res)
			}
			if err != nil {
				return err
			}
			byStack := `%"stackId":"` + s.ID + `"%`
			for _, st := range []struct {
				q    string
				args []any
			}{
				{`UPDATE proxy_routes SET environment_id = ? WHERE environment_id = ? AND target_project = ?`, []any{to, from, s.Name}},
				{`DELETE FROM stack_group_members WHERE environment_id = ? AND project = ?`, []any{to, s.Name}},
				{`UPDATE stack_group_members SET environment_id = ? WHERE environment_id = ? AND project = ?`, []any{to, from, s.Name}},
				{`UPDATE schedules SET environment_id = ? WHERE environment_id = ? AND target LIKE ?`, []any{to, from, byStack}},
				{`UPDATE jobs SET environment_id = ? WHERE environment_id = ? AND target LIKE ?`, []any{to, from, byStack}},
				{`UPDATE module_scan_runs SET environment_id = ? WHERE environment_id = ? AND target_id = ?`, []any{to, from, s.ID}},
				{`DELETE FROM cloud_holds WHERE env_id = ? AND project = ?`, []any{from, s.Name}},
			} {
				if err := run(st.q, st.args...); err != nil {
					return err
				}
			}
			// The steps name the place in their arguments.
			if err := run(`UPDATE approval_requests SET plan = REPLACE(plan, ?, ?), environments = REPLACE(environments, ?, ?)
				WHERE status IN ('pending', 'approved', 'scheduled', 'waiting') AND plan LIKE ?`, from, to, from, to, "%"+s.ID+"%"); err != nil {
				return err
			}
		}
		for _, n := range c.Containers {
			raw, _ := json.Marshal(n)
			for _, t := range []string{"schedules", "jobs"} {
				if err := run(`UPDATE `+t+` SET environment_id = ? WHERE environment_id = ? AND target LIKE ?`, to, from, `%"container":`+string(raw)+`%`); err != nil {
					return err
				}
			}
		}
		for _, ref := range c.Images {
			if err := run(`INSERT INTO image_update_checks (environment_id, image_ref, image_id, local_digests, remote_digest, status, error, checked_at, notified_digest)
				SELECT ?, image_ref, image_id, local_digests, remote_digest, status, error, checked_at, notified_digest FROM image_update_checks
				WHERE environment_id = ? AND image_ref = ? ON CONFLICT (environment_id, image_ref) DO NOTHING`, to, from, ref); err != nil {
				return err
			}
		}
		if err := d.followPlace(ctx, tx, c.Item.TenantID, from, to, c.DropSource, c.At); err != nil {
			return err
		}
		for _, x := range c.Holds {
			if err := d.HoldCloudContainer(WithTx(ctx, tx), x); err != nil {
				return err
			}
		}
		if c.Cleanup.ID != "" {
			if err := insertCleanup(ctx, d, tx, c.Cleanup); err != nil {
				return err
			}
		}
		if !c.DropSource {
			return nil
		}
		for _, t := range moveWithPlace {
			q := `UPDATE ` + t + ` SET environment_id = ? WHERE environment_id = ?`
			if t == "stack_group_members" {
				q += ` AND project NOT IN (SELECT project FROM stack_group_members WHERE environment_id = '` + to + `')`
			}
			if err := run(q, to, from); err != nil {
				return err
			}
		}
		return d.dropSlot(ctx, tx, from)
	})
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// followPlace gives rights, rules and schedules that name the place from the
// place to as well; with drop they lose the old one.
func (d *DB) followPlace(ctx context.Context, tx *sql.Tx, tenantID, from, to string, drop bool, at time.Time) error {
	run := func(q string, args ...any) error {
		_, err := tx.ExecContext(ctx, d.q(q), args...)
		return err
	}
	pairs := func(q string, args ...any) ([][2]string, error) {
		rows, err := tx.QueryContext(ctx, d.q(q), args...)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var out [][2]string
		for rows.Next() {
			var p [2]string
			if err := rows.Scan(&p[0], &p[1]); err != nil {
				return nil, err
			}
			out = append(out, p)
		}
		return out, rows.Err()
	}
	list := func(raw string) (string, bool) {
		var ids []string
		if json.Unmarshal([]byte(raw), &ids) != nil || !slices.Contains(ids, from) {
			return "", false
		}
		if !slices.Contains(ids, to) {
			ids = append(ids, to)
		}
		if drop {
			ids = slices.DeleteFunc(ids, func(s string) bool { return s == from })
		}
		return jsonList(ids), true
	}
	for t, col := range moveReferences {
		key := "id"
		if t == "approval_rules" {
			key = "rule"
		}
		rows, err := pairs(`SELECT `+key+`, `+col+` FROM `+t+` WHERE tenant_id = ? AND `+col+` LIKE ?`, tenantID, "%"+from+"%")
		if err != nil {
			return err
		}
		for _, r := range rows {
			if v, ok := list(r[1]); ok {
				if err := run(`UPDATE `+t+` SET `+col+` = ? WHERE tenant_id = ? AND `+key+` = ?`, v, tenantID, r[0]); err != nil {
					return err
				}
			}
		}
	}
	// Settings of the tenant with a list of environments (the assistant).
	rows, err := pairs(`SELECT key, value FROM tenant_settings WHERE tenant_id = ? AND value LIKE ?`, tenantID, "%"+from+"%")
	if err != nil {
		return err
	}
	for _, r := range rows {
		var m map[string]json.RawMessage
		if json.Unmarshal([]byte(r[1]), &m) != nil {
			continue
		}
		v, ok := list(string(m["environments"]))
		if !ok {
			continue
		}
		m["environments"] = json.RawMessage(v)
		raw, err := json.Marshal(m)
		if err != nil {
			return err
		}
		if err := run(`UPDATE tenant_settings SET value = ? WHERE tenant_id = ? AND key = ?`, string(raw), tenantID, r[0]); err != nil {
			return err
		}
	}
	for _, t := range []struct{ name, cols, same string }{
		{"role_bindings", "subject_type, subject_id, role, tenant_id, created_at, created_by, source",
			"o.subject_type = b.subject_type AND o.subject_id = b.subject_id AND o.role = b.role AND o.tenant_id = b.tenant_id"},
		{"group_mappings", "provider_id, external_group, ignore_case, role, local_group, created_at",
			"o.provider_id = b.provider_id AND o.external_group = b.external_group AND o.role = b.role AND o.local_group = b.local_group"},
	} {
		ids, err := pairs(`SELECT b.id, b.id FROM `+t.name+` b WHERE b.environment_id = ? AND NOT EXISTS (SELECT 1 FROM `+t.name+` o WHERE o.environment_id = ? AND `+t.same+`)`,
			from, to)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := run(`INSERT INTO `+t.name+` (id, environment_id, `+t.cols+`) SELECT ?, ?, `+t.cols+` FROM `+t.name+` WHERE id = ?`,
				uuid.NewString(), to, id[0]); err != nil {
				return err
			}
		}
		if drop {
			if err := run(`DELETE FROM `+t.name+` WHERE environment_id = ?`, from); err != nil {
				return err
			}
		}
	}
	// Schedules for the whole place, e.g. looking for new images.
	scheds, err := pairs(`SELECT id, target FROM schedules WHERE environment_id = ?`, from)
	if err != nil {
		return err
	}
	for _, s := range scheds {
		var target struct {
			StackID   string `json:"stackId"`
			Container string `json:"container"`
		}
		if json.Unmarshal([]byte(s[1]), &target) == nil && (target.StackID != "" || target.Container != "") && !drop {
			continue
		}
		var n int
		if err := tx.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM schedules o, schedules s WHERE s.id = ? AND o.environment_id = ? AND o.job_type = s.job_type
			AND o.target = s.target AND o.cron = s.cron AND o.timezone = s.timezone`), s[0], to).Scan(&n); err != nil {
			return err
		}
		switch {
		case n > 0:
		case drop:
			if err := run(`UPDATE schedules SET environment_id = ? WHERE id = ?`, to, s[0]); err != nil {
				return err
			}
		default:
			if err := run(`INSERT INTO schedules (id, environment_id, name, job_type, target, cron, timezone, jitter_seconds, enabled, next_run_at, created_by, created_at,
				updated_by, updated_at) SELECT ?, ?, name, job_type, target, cron, timezone, jitter_seconds, enabled, next_run_at, created_by, created_at, updated_by, ?
				FROM schedules WHERE id = ?`, uuid.NewString(), to, micros(at), s[0]); err != nil {
				return err
			}
		}
	}
	return nil
}

// dropSlot deletes an empty place.
func (d *DB) dropSlot(ctx context.Context, tx *sql.Tx, envID string) error {
	var n int
	if err := tx.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM stacks WHERE environment_id = ?`), envID).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrCloudHostInUse
	}
	_, err := tx.ExecContext(ctx, d.q(`DELETE FROM environments WHERE id = ? AND kind = ?`), envID, EnvironmentCloud)
	return err
}

// DropEmptySlot deletes the place of a customer if no stack is in it. It
// reports whether it did.
func (d *DB) DropEmptySlot(ctx context.Context, envID string) (bool, error) {
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE cloud_hosts SET drain = drain`); err != nil {
			return err
		}
		return d.dropSlot(ctx, tx, envID)
	})
	if errors.Is(err, ErrCloudHostInUse) {
		return false, nil
	}
	return err == nil, err
}

// CloudCleanupDetail is what a removal with exact objects takes, stored in
// CloudCleanup.Detail. Names carry the prefix.
type CloudCleanupDetail struct {
	Projects []string             `json:"projects,omitempty"`
	Networks []string             `json:"networks,omitempty"`
	Volumes  []CloudCleanupVolume `json:"volumes,omitempty"`
	// Whole takes every volume of the projects: all there is was made by a
	// move that did not come to its end.
	Whole bool `json:"whole,omitempty"`
	// BackupAt is how old the data was with which the stacks went on.
	BackupAt *time.Time `json:"backupAt,omitempty"`
}

// CloudCleanupVolume is a volume with the time it was made: a later one with
// the same name is somebody's new data.
type CloudCleanupVolume struct {
	Name    string `json:"name"`
	Created string `json:"created,omitempty"`
}

// Objects reads the detail of a removal.
func (c CloudCleanup) Objects() CloudCleanupDetail {
	var out CloudCleanupDetail
	_ = json.Unmarshal([]byte(c.Detail), &out)
	return out
}

// Takes reports whether a removal has to do with a project.
func (c CloudCleanup) Takes(prefix, project string) bool {
	if c.Prefix != prefix || c.Kind == CloudCleanupLeft {
		return false
	}
	if c.Detail != "" {
		return slices.Contains(c.Objects().Projects, project)
	}
	return c.Project == "" || c.Project == project
}

// SetCloudCleanup changes kind and detail of a removal and starts it anew.
func (d *DB) SetCloudCleanup(ctx context.Context, id, kind, detail string) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE cloud_cleanups SET kind = ?, detail = ?, attempts = 0, last_try_at = NULL, last_error = '' WHERE id = ?`), kind, detail, id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DropCloudCleanupsOf forgets the removals on an environment that is deleted.
func (d *DB) DropCloudCleanupsOf(ctx context.Context, hostEnvID string) error {
	if strings.TrimSpace(hostEnvID) == "" {
		return nil
	}
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM cloud_cleanups WHERE host_env_id = ?`), hostEnvID)
	return err
}
