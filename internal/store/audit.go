package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/config"
)

// GenesisHash is the previous-hash value of the first audit event.
const GenesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

// AuditEvent is one entry of the append-only audit log.
type AuditEvent struct {
	Seq           int64     `json:"-"`
	ID            string    `json:"id"`
	At            time.Time `json:"-"`
	AtMicros      int64     `json:"at"`
	ActorType     string    `json:"actorType"`
	ActorID       string    `json:"actorId"`
	ActorName     string    `json:"actorName"`
	SourceIP      string    `json:"sourceIp"`
	UserAgent     string    `json:"userAgent"`
	Action        string    `json:"action"`
	ResourceType  string    `json:"resourceType"`
	ResourceID    string    `json:"resourceId"`
	ResourceName  string    `json:"resourceName"`
	EnvironmentID string    `json:"environmentId"`
	Outcome       string    `json:"outcome"`
	Details       string    `json:"details"`
	RequestID     string    `json:"requestId"`
	PrevHash      string    `json:"prevHash"`
	Hash          string    `json:"-"`
	// TenantID is the tenant the event belongs to. It is not part of the
	// chain hash (events from before 0.4.0 were hashed without it).
	TenantID string `json:"-"`
}

// computeHash returns the chain hash of e. Every field except Seq and Hash
// is covered; the JSON encoding of a struct has a fixed field order.
func (e *AuditEvent) computeHash() string {
	b, _ := json.Marshal(e) // cannot fail: only strings and integers
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

const auditColumns = `seq, id, at, actor_type, actor_id, actor_name, source_ip, user_agent, action,
	resource_type, resource_id, resource_name, environment_id, outcome, details, request_id, prev_hash, hash, tenant_id`

func scanAudit(row interface{ Scan(...any) error }) (AuditEvent, error) {
	var e AuditEvent
	err := row.Scan(&e.Seq, &e.ID, &e.AtMicros, &e.ActorType, &e.ActorID, &e.ActorName, &e.SourceIP, &e.UserAgent,
		&e.Action, &e.ResourceType, &e.ResourceID, &e.ResourceName, &e.EnvironmentID, &e.Outcome, &e.Details,
		&e.RequestID, &e.PrevHash, &e.Hash, &e.TenantID)
	if errors.Is(err, sql.ErrNoRows) {
		return AuditEvent{}, ErrNotFound
	}
	e.At = fromMicros(e.AtMicros)
	return e, err
}

// AppendAudit adds e to the end of the hash chain. ID must be set; At is
// truncated to microseconds. The stored event (with Seq and Hash) is returned.
func (d *DB) AppendAudit(ctx context.Context, e AuditEvent) (AuditEvent, error) {
	d.auditMu.Lock()
	defer d.auditMu.Unlock()

	if e.Details == "" {
		e.Details = "{}"
	}
	e.AtMicros = micros(e.At)
	e.At = fromMicros(e.AtMicros)
	if e.TenantID == "" && e.EnvironmentID != "" {
		_ = d.QueryRowContext(Unscoped(ctx), d.q(`SELECT tenant_id FROM environments WHERE id = ?`), e.EnvironmentID).Scan(&e.TenantID)
	}
	if e.TenantID == "" {
		e.TenantID = tenantOf(ctx)
	}

	err := retryBusy(ctx, func() error { return d.appendAudit(ctx, &e) })
	return e, err
}

func (d *DB) appendAudit(ctx context.Context, e *AuditEvent) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if d.Driver == config.DriverPostgres {
			// Serialise appends across server instances sharing one database.
			if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(4210110)`); err != nil {
				return err
			}
		}
		err := tx.QueryRowContext(ctx, `SELECT hash FROM audit_events ORDER BY seq DESC LIMIT 1`).Scan(&e.PrevHash)
		if errors.Is(err, sql.ErrNoRows) {
			e.PrevHash = GenesisHash
		} else if err != nil {
			return err
		}
		e.Hash = e.computeHash()
		return tx.QueryRowContext(ctx, d.q(`INSERT INTO audit_events (id, at, actor_type, actor_id, actor_name,
			source_ip, user_agent, action, resource_type, resource_id, resource_name, environment_id, outcome,
			details, request_id, prev_hash, hash, tenant_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING seq`),
			e.ID, e.AtMicros, e.ActorType, e.ActorID, e.ActorName, e.SourceIP, e.UserAgent, e.Action, e.ResourceType,
			e.ResourceID, e.ResourceName, e.EnvironmentID, e.Outcome, e.Details, e.RequestID, e.PrevHash, e.Hash, e.TenantID).Scan(&e.Seq)
	})
}

// AuditFilter selects audit events.
type AuditFilter struct {
	Limit        int
	BeforeSeq    int64
	ActionPrefix string
	Actor        string
	// TenantID narrows the platform view to one tenant.
	TenantID string
}

// ListAudit returns events newest first.
func (d *DB) ListAudit(ctx context.Context, f AuditFilter) ([]AuditEvent, error) {
	var (
		where []string
		args  []any
	)
	if f.BeforeSeq > 0 {
		where = append(where, "seq < ?")
		args = append(args, f.BeforeSeq)
	}
	if f.ActionPrefix != "" {
		where = append(where, "action LIKE ? ESCAPE '\\'")
		args = append(args, escapeLike(f.ActionPrefix)+"%")
	}
	if f.Actor != "" {
		where = append(where, "actor_name = ?")
		args = append(args, f.Actor)
	}
	tenant, scoped := TenantFrom(ctx)
	if !scoped {
		tenant = f.TenantID
	}
	if tenant != "" {
		where = append(where, "tenant_id = ?")
		args = append(args, tenant)
	}
	query := `SELECT ` + auditColumns + ` FROM audit_events`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	query += " ORDER BY seq DESC LIMIT ?"
	args = append(args, f.Limit)

	rows, err := d.QueryContext(ctx, d.q(query), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []AuditEvent
	for rows.Next() {
		e, err := scanAudit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// AuditVerification is the result of VerifyAudit.
type AuditVerification struct {
	OK          bool
	Checked     int64
	BrokenAtSeq int64
	Reason      string
}

// VerifyAudit walks the whole chain and checks every link and hash.
func (d *DB) VerifyAudit(ctx context.Context) (AuditVerification, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+auditColumns+` FROM audit_events ORDER BY seq`)
	if err != nil {
		return AuditVerification{}, err
	}
	defer func() { _ = rows.Close() }()
	v := AuditVerification{OK: true}
	prev := GenesisHash
	for rows.Next() {
		e, err := scanAudit(rows)
		if err != nil {
			return AuditVerification{}, err
		}
		v.Checked++
		switch {
		case e.PrevHash != prev:
			return AuditVerification{Checked: v.Checked, BrokenAtSeq: e.Seq, Reason: "link to previous event does not match"}, nil
		case e.computeHash() != e.Hash:
			return AuditVerification{Checked: v.Checked, BrokenAtSeq: e.Seq, Reason: "event content was changed"}, nil
		}
		prev = e.Hash
	}
	return v, rows.Err()
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
