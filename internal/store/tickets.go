package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Support-Anfragen (0.6.0): requests of people inside the installation that
// travel up level by level and, from the operator, to the vendor.

// Levels of a request, from the person who asked to the vendor.
const (
	TicketLevelUser     = "user"
	TicketLevelTenant   = "tenant"
	TicketLevelProvider = "provider"
	TicketLevelServer   = "server"
	TicketLevelVendor   = "vendor"
)

// TicketLevelRank orders the levels (user 0 … vendor 4; -1 for unknown).
func TicketLevelRank(level string) int {
	switch level {
	case TicketLevelUser:
		return 0
	case TicketLevelTenant:
		return 1
	case TicketLevelProvider:
		return 2
	case TicketLevelServer:
		return 3
	case TicketLevelVendor:
		return 4
	}
	return -1
}

// Statuses of a request.
const (
	TicketNew     = "new"
	TicketOpen    = "open"
	TicketWaiting = "waiting" // an admin answered and waits for the person
	TicketVendor  = "vendor"  // with the vendor
	TicketDone    = "done"
)

// Kinds of messages.
const (
	MsgMessage       = "message"        // written by a person
	MsgNote          = "note"           // internal note of a level
	MsgEvent         = "event"          // forwarded, escalated, status changed
	MsgVendor        = "vendor"         // answer of the vendor's support
	MsgRemoteRequest = "remote_request" // the vendor asks for remote support
	MsgToVendor      = "to_vendor"      // follow-up of the operator for the vendor
)

// Audiences of messages.
const (
	AudienceAll   = "all"   // everyone on the request
	AudienceUp    = "up"    // its level and the levels above
	AudienceLevel = "level" // only its level (internal note)
)

// Kinds of files.
const (
	TicketFileUpload = "upload"
	TicketFileBundle = "bundle"
)

// NoticeSupportRequest is the kind of notices about support requests.
const NoticeSupportRequest = "support_request"

// Ticket is a support request.
type Ticket struct {
	ID            string
	Number        int64
	TenantID      string
	ProviderID    string // provider of the tenant ("" when none; the tenant itself when it is one)
	RequesterID   string
	RequesterName string
	Subject       string
	Topic         string
	Urgency       string
	Refs          string // JSON list of {type, id, name}
	Context       string // JSON: what the person saw
	Level         string // level that has the request now
	Status        string
	CreatedAt     time.Time
	UpdatedAt     time.Time
	ClosedAt      *time.Time
}

// TicketMessage is one entry of the thread.
type TicketMessage struct {
	ID         string
	TicketID   string
	Kind       string
	Level      string
	Audience   string
	AuthorID   string
	AuthorName string
	Body       string
	Data       string // JSON
	CreatedAt  time.Time
}

// TicketFile is an attachment or a support bundle; Data is encrypted.
type TicketFile struct {
	ID          string
	TicketID    string
	MessageID   string
	Kind        string
	Name        string
	ContentType string
	Size        int64
	Data        []byte // nil when not loaded or purged
	CreatedBy   string
	CreatedAt   time.Time
	PurgedAt    *time.Time
}

const ticketColumns = `id, number, tenant_id, provider_id, requester_id, requester_name, subject, topic, urgency, refs,
	context, level, status, created_at, updated_at, closed_at`

func scanTicket(row interface{ Scan(...any) error }) (Ticket, error) {
	var (
		t                Ticket
		created, updated int64
		closed           sql.NullInt64
	)
	err := row.Scan(&t.ID, &t.Number, &t.TenantID, &t.ProviderID, &t.RequesterID, &t.RequesterName, &t.Subject, &t.Topic,
		&t.Urgency, &t.Refs, &t.Context, &t.Level, &t.Status, &created, &updated, &closed)
	if errors.Is(err, sql.ErrNoRows) {
		return Ticket{}, ErrNotFound
	}
	if err != nil {
		return Ticket{}, err
	}
	t.CreatedAt, t.UpdatedAt, t.ClosedAt = fromMicros(created), fromMicros(updated), fromNullMicros(closed)
	return t, nil
}

// CreateTicket stores a request with the next free number and its first
// message (and returns the number).
func (d *DB) CreateTicket(ctx context.Context, t Ticket, first TicketMessage) (int64, error) {
	var number int64
	for range 5 {
		err := d.InTx(ctx, func(tx *sql.Tx) error {
			var last sql.NullInt64
			if err := tx.QueryRowContext(ctx, `SELECT MAX(number) FROM support_tickets`).Scan(&last); err != nil {
				return err
			}
			number = last.Int64 + 1
			if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO support_tickets (`+ticketColumns+`)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
				t.ID, number, t.TenantID, t.ProviderID, t.RequesterID, t.RequesterName, t.Subject, t.Topic, t.Urgency,
				t.Refs, t.Context, t.Level, t.Status, micros(t.CreatedAt), micros(t.UpdatedAt), nullMicros(t.ClosedAt)); err != nil {
				return err
			}
			return insertTicketMessage(ctx, d, tx, first)
		})
		if isUniqueViolation(err) {
			continue
		}
		return number, err
	}
	return 0, ErrConflict
}

// GetTicket returns a request by ID or, for a string of digits, by number.
func (d *DB) GetTicket(ctx context.Context, idOrNumber string) (Ticket, error) {
	idOrNumber = strings.TrimPrefix(idOrNumber, "#")
	if idOrNumber != "" && strings.Trim(idOrNumber, "0123456789") == "" && len(idOrNumber) < 15 {
		return scanTicket(d.QueryRowContext(ctx, d.q(`SELECT `+ticketColumns+` FROM support_tickets WHERE number = ?`), idOrNumber))
	}
	return scanTicket(d.QueryRowContext(ctx, d.q(`SELECT `+ticketColumns+` FROM support_tickets WHERE id = ?`), idOrNumber))
}

// ListTickets returns every request, newest activity first. Who sees which
// is decided by the caller (levels and tenants).
func (d *DB) ListTickets(ctx context.Context) ([]Ticket, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+ticketColumns+` FROM support_tickets ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Ticket
	for rows.Next() {
		t, err := scanTicket(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// UpdateTicketState sets level and status (and closed_at for done) and
// touches updated_at.
func (d *DB) UpdateTicketState(ctx context.Context, id, level, status string, at time.Time) error {
	var closed *time.Time
	if status == TicketDone {
		closed = &at
	}
	_, err := d.ExecContext(ctx, d.q(`UPDATE support_tickets SET level = ?, status = ?, updated_at = ?, closed_at = ? WHERE id = ?`),
		level, status, micros(at), nullMicros(closed), id)
	return err
}

func insertTicketMessage(ctx context.Context, d *DB, q querier, m TicketMessage) error {
	if m.Data == "" {
		m.Data = "{}"
	}
	_, err := q.ExecContext(ctx, d.q(`INSERT INTO support_ticket_messages (id, ticket_id, kind, level, audience, author_id,
		author_name, body, data, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		m.ID, m.TicketID, m.Kind, m.Level, m.Audience, m.AuthorID, m.AuthorName, m.Body, m.Data, micros(m.CreatedAt))
	return err
}

// AddTicketMessage stores a message and touches the request.
func (d *DB) AddTicketMessage(ctx context.Context, m TicketMessage) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if err := insertTicketMessage(ctx, d, tx, m); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, d.q(`UPDATE support_tickets SET updated_at = ? WHERE id = ?`), micros(m.CreatedAt), m.TicketID)
		return err
	})
}

const ticketMessageColumns = `id, ticket_id, kind, level, audience, author_id, author_name, body, data, created_at`

func scanTicketMessage(row interface{ Scan(...any) error }) (TicketMessage, error) {
	var (
		m  TicketMessage
		at int64
	)
	err := row.Scan(&m.ID, &m.TicketID, &m.Kind, &m.Level, &m.Audience, &m.AuthorID, &m.AuthorName, &m.Body, &m.Data, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return TicketMessage{}, ErrNotFound
	}
	m.CreatedAt = fromMicros(at)
	return m, err
}

// TicketMessages returns the whole thread, oldest first.
func (d *DB) TicketMessages(ctx context.Context, ticketID string) ([]TicketMessage, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+ticketMessageColumns+` FROM support_ticket_messages WHERE ticket_id = ?
		ORDER BY created_at, id`), ticketID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []TicketMessage
	for rows.Next() {
		m, err := scanTicketMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// GetTicketMessage returns one message.
func (d *DB) GetTicketMessage(ctx context.Context, id string) (TicketMessage, error) {
	return scanTicketMessage(d.QueryRowContext(ctx, d.q(`SELECT `+ticketMessageColumns+` FROM support_ticket_messages WHERE id = ?`), id))
}

// SetTicketMessageAudience changes who may read a message (an internal
// note that goes along with a forward, a vendor answer released downwards).
func (d *DB) SetTicketMessageAudience(ctx context.Context, id, audience string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE support_ticket_messages SET audience = ? WHERE id = ?`), audience, id)
	return err
}

// SetTicketMessageData replaces the data of a message.
func (d *DB) SetTicketMessageData(ctx context.Context, id, data string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE support_ticket_messages SET data = ? WHERE id = ?`), data, id)
	return err
}

const ticketFileColumns = `id, ticket_id, message_id, kind, name, content_type, size, created_by, created_at, purged_at`

func scanTicketFile(row interface{ Scan(...any) error }, withData bool) (TicketFile, error) {
	var (
		f      TicketFile
		at     int64
		purged sql.NullInt64
	)
	dest := []any{&f.ID, &f.TicketID, &f.MessageID, &f.Kind, &f.Name, &f.ContentType, &f.Size, &f.CreatedBy, &at, &purged}
	if withData {
		dest = append(dest, &f.Data)
	}
	err := row.Scan(dest...)
	if errors.Is(err, sql.ErrNoRows) {
		return TicketFile{}, ErrNotFound
	}
	f.CreatedAt, f.PurgedAt = fromMicros(at), fromNullMicros(purged)
	return f, err
}

// AddTicketFile stores an (already encrypted) file.
func (d *DB) AddTicketFile(ctx context.Context, f TicketFile) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO support_ticket_files (id, ticket_id, message_id, kind, name, content_type, size,
		data, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		f.ID, f.TicketID, f.MessageID, f.Kind, f.Name, f.ContentType, f.Size, f.Data, f.CreatedBy, micros(f.CreatedAt))
	return err
}

// TicketFiles returns the files of a request without their content.
func (d *DB) TicketFiles(ctx context.Context, ticketID string) ([]TicketFile, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+ticketFileColumns+` FROM support_ticket_files WHERE ticket_id = ?
		ORDER BY created_at, id`), ticketID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []TicketFile
	for rows.Next() {
		f, err := scanTicketFile(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// GetTicketFile returns a file with its (encrypted) content.
func (d *DB) GetTicketFile(ctx context.Context, id string) (TicketFile, error) {
	return scanTicketFile(d.QueryRowContext(ctx, d.q(`SELECT `+ticketFileColumns+`, data FROM support_ticket_files WHERE id = ?`), id), true)
}

// SetTicketFileMessage attaches a file to a message.
func (d *DB) SetTicketFileMessage(ctx context.Context, fileID, messageID string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE support_ticket_files SET message_id = ? WHERE id = ?`), messageID, fileID)
	return err
}

// PurgeTicketFiles removes the content of files of a kind created before
// cutoff (the line stays) and returns how many were purged.
func (d *DB) PurgeTicketFiles(ctx context.Context, kind string, cutoff, at time.Time) (int64, error) {
	res, err := d.ExecContext(ctx, d.q(`UPDATE support_ticket_files SET data = NULL, purged_at = ?
		WHERE kind = ? AND created_at < ? AND purged_at IS NULL`), micros(at), kind, micros(cutoff))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteOldTickets deletes requests without activity since cutoff, with
// their messages, files and escalation, and returns their numbers.
func (d *DB) DeleteOldTickets(ctx context.Context, cutoff time.Time) ([]int64, error) {
	var numbers []int64
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, d.q(`SELECT id, number FROM support_tickets WHERE updated_at < ?`), micros(cutoff))
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var id string
			var n int64
			if err := rows.Scan(&id, &n); err != nil {
				_ = rows.Close()
				return err
			}
			ids, numbers = append(ids, id), append(numbers, n)
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, id := range ids {
			for _, q := range []string{
				`DELETE FROM support_ticket_files WHERE ticket_id = ?`,
				`DELETE FROM support_ticket_messages WHERE ticket_id = ?`,
				`DELETE FROM support_escalations WHERE ticket_id = ?`,
				`DELETE FROM user_notices WHERE ref_id = ?`,
				`DELETE FROM support_tickets WHERE id = ?`,
			} {
				if _, err := tx.ExecContext(ctx, d.q(q), id); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return numbers, err
}

// ---- escalations to the vendor ----

// Escalation states.
const (
	EscalationPending = "pending" // not accepted by the shop yet (retried)
	EscalationSent    = "sent"    // the shop has it; answers are fetched
	EscalationFailed  = "failed"  // refused by the shop (licence, size, …)
)

// Escalation is the hand-over of a request to the vendor.
type Escalation struct {
	TicketID      string
	State         string
	IdemKey       string
	Payload       string
	BundleFileID  string
	VendorID      int64
	VendorNumber  string
	VendorStatus  string
	Priority      string
	Cursor        string
	ResponseDueAt *time.Time
	EscalatedBy   string
	EscalatedName string
	EscalatedAt   time.Time
	Attempts      int
	NextAt        time.Time
	ErrorCode     string
	LastError     string
	LastPollAt    *time.Time
}

const escalationColumns = `ticket_id, state, idem_key, payload, bundle_file_id, vendor_id, vendor_number, vendor_status, priority,
	cursor, response_due_at, escalated_by, escalated_name, escalated_at, attempts, next_at, error_code, last_error, last_poll_at`

func scanEscalation(row interface{ Scan(...any) error }) (Escalation, error) {
	var (
		e               Escalation
		due, poll       sql.NullInt64
		escalated, next int64
	)
	err := row.Scan(&e.TicketID, &e.State, &e.IdemKey, &e.Payload, &e.BundleFileID, &e.VendorID, &e.VendorNumber, &e.VendorStatus,
		&e.Priority, &e.Cursor, &due, &e.EscalatedBy, &e.EscalatedName, &escalated, &e.Attempts, &next, &e.ErrorCode, &e.LastError, &poll)
	if errors.Is(err, sql.ErrNoRows) {
		return Escalation{}, ErrNotFound
	}
	e.ResponseDueAt, e.LastPollAt = fromNullMicros(due), fromNullMicros(poll)
	e.EscalatedAt, e.NextAt = fromMicros(escalated), fromMicros(next)
	return e, err
}

// SaveEscalation inserts or replaces the escalation of a request.
func (d *DB) SaveEscalation(ctx context.Context, e Escalation) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM support_escalations WHERE ticket_id = ?`), e.TicketID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, d.q(`INSERT INTO support_escalations (`+escalationColumns+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			e.TicketID, e.State, e.IdemKey, e.Payload, e.BundleFileID, e.VendorID, e.VendorNumber, e.VendorStatus, e.Priority,
			e.Cursor, nullMicros(e.ResponseDueAt), e.EscalatedBy, e.EscalatedName, micros(e.EscalatedAt), e.Attempts,
			micros(e.NextAt), e.ErrorCode, e.LastError, nullMicros(e.LastPollAt))
		return err
	})
}

// GetEscalation returns the escalation of a request.
func (d *DB) GetEscalation(ctx context.Context, ticketID string) (Escalation, error) {
	return scanEscalation(d.QueryRowContext(ctx, d.q(`SELECT `+escalationColumns+` FROM support_escalations WHERE ticket_id = ?`), ticketID))
}

// Escalations returns every escalation.
func (d *DB) Escalations(ctx context.Context) ([]Escalation, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+escalationColumns+` FROM support_escalations ORDER BY next_at`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Escalation
	for rows.Next() {
		e, err := scanEscalation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
