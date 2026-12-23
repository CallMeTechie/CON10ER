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
	// ServiceActor marks an assistant that acts for a service account: its
	// name is no person's. Only used when the event is written.
	ServiceActor bool `json:"-"`

	// chain is 1 for an old event that is not converted yet.
	chain int
	// plain, parts and digests are the event as it is stored: the fields
	// above hold both together (see audit_personal.go).
	plain   auditPlainFields
	parts   map[int]*auditPart
	digests map[int]string
}

type auditPlainFields struct {
	actorName, sourceIP, userAgent, resourceID, resourceName, details string
}

func (e *AuditEvent) keepPlain() {
	e.plain = auditPlainFields{e.ActorName, e.SourceIP, e.UserAgent, e.ResourceID, e.ResourceName, e.Details}
}

// legacyHash is the chain hash of old events: it covered the
// text itself, so nothing could be deleted.
func (e *AuditEvent) legacyHash() string {
	b, _ := json.Marshal(e) // cannot fail: only strings and integers
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// chainHash returns the hash of e in the chain: what is not personal, the
// digests of the personal parts and the hash of the previous event.
func (e *AuditEvent) chainHash() string {
	b, _ := json.Marshal([]any{2, e.ID, e.AtMicros, e.ActorType, e.ActorID, e.plain.actorName, e.plain.sourceIP, e.plain.userAgent, e.Action,
		e.ResourceType, e.plain.resourceID, e.plain.resourceName, e.EnvironmentID, e.Outcome, e.plain.details, e.RequestID, e.TenantID,
		encodeDigests(e.digests), e.PrevHash})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// seal splits e into its plain values and personal parts and computes salts
// and digests. The fields of e keep the text.
func (e *AuditEvent) seal(serviceActor, cloud bool) {
	c := *e
	parts := c.split(serviceActor, cloud)
	c.keepPlain()
	e.plain, e.parts, e.digests = c.plain, parts, map[int]string{}
	for k, p := range parts {
		p.salt = newAuditSalt()
		e.digests[k] = auditDigest(k, p.salt, p.name, p.encode())
	}
}

const (
	auditColumns = `e.seq, e.id, e.at, e.actor_type, e.actor_id, e.actor_name, e.source_ip, e.user_agent, e.action,
	e.resource_type, e.resource_id, e.resource_name, e.environment_id, e.outcome, e.details, e.request_id, e.prev_hash, e.hash,
	e.tenant_id, e.chain, e.personal`
	auditPartColumns = `, p1.salt, p1.name, p1.data, p2.salt, p2.name, p2.data, p3.salt, p3.name, p3.data`
	auditFrom        = ` FROM audit_events e
	LEFT JOIN audit_personal p1 ON p1.seq = e.seq AND p1.part = 1
	LEFT JOIN audit_personal p2 ON p2.seq = e.seq AND p2.part = 2
	LEFT JOIN audit_personal p3 ON p3.seq = e.seq AND p3.part = 3`
)

// scanAudit reads the columns auditColumns, and auditPartColumns with
// withParts. The fields then hold the text again as far as it still exists.
func scanAudit(row interface{ Scan(...any) error }, withParts bool) (AuditEvent, error) {
	var (
		e        AuditEvent
		personal string
		p        [9]sql.NullString
	)
	dest := []any{&e.Seq, &e.ID, &e.AtMicros, &e.ActorType, &e.ActorID, &e.ActorName, &e.SourceIP, &e.UserAgent,
		&e.Action, &e.ResourceType, &e.ResourceID, &e.ResourceName, &e.EnvironmentID, &e.Outcome, &e.Details,
		&e.RequestID, &e.PrevHash, &e.Hash, &e.TenantID, &e.chain, &personal}
	if withParts {
		for i := range p {
			dest = append(dest, &p[i])
		}
	}
	if err := row.Scan(dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AuditEvent{}, ErrNotFound
		}
		return e, err
	}
	e.At = fromMicros(e.AtMicros)
	if e.chain == 1 {
		// Not converted yet: split it here, so that readers see no difference.
		c := e
		e.parts, e.digests = c.split(false, false), map[int]string{}
		c.keepPlain()
		e.plain = c.plain
		return e, nil
	}
	e.keepPlain()
	e.digests, e.parts = decodeDigests(personal), map[int]*auditPart{}
	for i, k := range auditParts {
		if !p[3*i].Valid {
			continue
		}
		part, err := decodePart(p[3*i].String, p[3*i+1].String, p[3*i+2].String)
		if err != nil {
			continue // damaged: VerifyAudit reports it
		}
		e.parts[k] = part
	}
	e.restore()
	return e, nil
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
	anchored := d.auditAnchored.Load()
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		if err := d.lockAudit(ctx, tx); err != nil {
			return err
		}
		if !anchored {
			if err := d.anchorOldChain(ctx, tx); err != nil {
				return err
			}
		}
		return d.appendAuditTx(ctx, tx, e)
	})
	if err == nil && !anchored && txOf(ctx) == nil {
		d.auditAnchored.Store(true)
	}
	return err
}

// lockAudit serialises appends across server instances sharing one database.
func (d *DB) lockAudit(ctx context.Context, tx *sql.Tx) error {
	if d.Driver != config.DriverPostgres {
		return nil
	}
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(4210110)`)
	return err
}

// appendAuditTx writes e and its personal parts at the end of the chain.
func (d *DB) appendAuditTx(ctx context.Context, tx *sql.Tx, e *AuditEvent) error {
	err := tx.QueryRowContext(ctx, `SELECT hash FROM audit_events ORDER BY seq DESC LIMIT 1`).Scan(&e.PrevHash)
	if errors.Is(err, sql.ErrNoRows) {
		e.PrevHash = GenesisHash
	} else if err != nil {
		return err
	}
	var kind string
	if err := tx.QueryRowContext(ctx, d.q(`SELECT kind FROM tenants WHERE id = ?`), e.TenantID).Scan(&kind); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	e.chain = 2
	e.seal(e.ServiceActor, kind == TenantKindCloud)
	e.Hash = e.chainHash()
	p := e.plain
	if err := tx.QueryRowContext(ctx, d.q(`INSERT INTO audit_events (id, at, actor_type, actor_id, actor_name,
		source_ip, user_agent, action, resource_type, resource_id, resource_name, environment_id, outcome,
		details, request_id, prev_hash, hash, tenant_id, chain, personal)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 2, ?) RETURNING seq`),
		e.ID, e.AtMicros, e.ActorType, e.ActorID, p.actorName, p.sourceIP, p.userAgent, e.Action, e.ResourceType,
		p.resourceID, p.resourceName, e.EnvironmentID, e.Outcome, p.details, e.RequestID, e.PrevHash, e.Hash, e.TenantID,
		encodeDigests(e.digests)).Scan(&e.Seq); err != nil {
		return err
	}
	for k, part := range e.parts {
		if _, err := tx.ExecContext(ctx, d.q(insertAuditPart), e.Seq, k, e.AtMicros, part.salt, part.name, part.encode()); err != nil {
			return err
		}
	}
	return nil
}

const insertAuditPart = `INSERT INTO audit_personal (seq, part, at, salt, name, data) VALUES (?, ?, ?, ?, ?, ?)`

// AuditFilter selects audit events.
type AuditFilter struct {
	Limit        int
	BeforeSeq    int64
	ActionPrefix string
	// Actor selects by the full actor name. With ActorPlainOnly it only
	// finds names that are no personal data, and events of ActorSelf when
	// Actor is ActorSelfName: a caller who may not reveal names must not be
	// able to test guesses.
	Actor          string
	ActorPlainOnly bool
	ActorSelf      string
	ActorSelfName  string
	// ActorID and ActorType select by the account that acted.
	ActorID   string
	ActorType string
	// Seqs selects single events.
	Seqs []int64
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
		where = append(where, "e.seq < ?")
		args = append(args, f.BeforeSeq)
	}
	if f.ActionPrefix != "" {
		where = append(where, "e.action LIKE ? ESCAPE '\\'")
		args = append(args, escapeLike(f.ActionPrefix)+"%")
	}
	switch {
	case f.Actor == "":
	case !f.ActorPlainOnly:
		where = append(where, "(e.actor_name = ? OR p1.name = ?)")
		args = append(args, f.Actor, f.Actor)
	case f.ActorSelf != "" && strings.EqualFold(f.Actor, f.ActorSelfName):
		where = append(where, "e.actor_id = ?")
		args = append(args, f.ActorSelf)
	default:
		// Entries that are not converted yet still hold names of people here.
		where = append(where, "e.actor_name = ? AND (e.chain = 2 OR e.actor_type IN ('system', 'service', 'webhook') AND e.actor_name NOT LIKE 'job:%')")
		args = append(args, f.Actor)
	}
	if f.ActorID != "" {
		where = append(where, "e.actor_id = ?")
		args = append(args, f.ActorID)
	}
	if f.ActorType != "" {
		where = append(where, "e.actor_type = ?")
		args = append(args, f.ActorType)
	}
	if f.Seqs != nil {
		for _, s := range f.Seqs {
			args = append(args, s)
		}
		where = append(where, "e.seq IN (NULL"+strings.Repeat(", ?", len(f.Seqs))+")")
	}
	tenant, scoped := TenantFrom(ctx)
	if !scoped {
		tenant = f.TenantID
	}
	if tenant != "" {
		where = append(where, "e.tenant_id = ?")
		args = append(args, tenant)
	}
	query := `SELECT ` + auditColumns + auditPartColumns + auditFrom
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	query += " ORDER BY e.seq DESC LIMIT ?"
	args = append(args, f.Limit)

	rows, err := d.QueryContext(ctx, d.q(query), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []AuditEvent
	for rows.Next() {
		e, err := scanAudit(rows, true)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// AuditBackupRows returns the log of a tenant as rows of audit_events with
// the personal data that still exists, as Komplettsicherungen store it.
func (d *DB) AuditBackupRows(ctx context.Context, tenantID string) ([]Row, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+auditColumns+auditPartColumns+auditFrom+` WHERE e.tenant_id = ? ORDER BY e.seq`), tenantID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Row
	for rows.Next() {
		e, err := scanAudit(rows, true)
		if err != nil {
			return nil, err
		}
		out = append(out, Row{"seq": e.Seq, "id": e.ID, "at": e.AtMicros, "actor_type": e.ActorType, "actor_id": e.ActorID,
			"actor_name": e.ActorName, "source_ip": e.SourceIP, "user_agent": e.UserAgent, "action": e.Action, "resource_type": e.ResourceType,
			"resource_id": e.ResourceID, "resource_name": e.ResourceName, "environment_id": e.EnvironmentID, "outcome": e.Outcome,
			"details": e.Details, "request_id": e.RequestID, "prev_hash": e.PrevHash, "hash": e.Hash, "tenant_id": e.TenantID})
	}
	return out, rows.Err()
}
