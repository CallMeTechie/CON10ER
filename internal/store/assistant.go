package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Conversation is a chat of one user with the built-in assistant.
type Conversation struct {
	ID        string
	UserID    string
	Title     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ChatMessage is one message of a conversation. Content is the JSON array
// of content blocks.
type ChatMessage struct {
	ConversationID string
	Seq            int64
	Role           string // user or assistant
	Content        string
	CreatedAt      time.Time
	// Context is the page context of a user message (JSON, 0.8.0).
	Context string
}

// CreateConversation stores a new conversation.
func (d *DB) CreateConversation(ctx context.Context, c Conversation) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO assistant_conversations (id, user_id, title, created_at, updated_at, tenant_id)
		VALUES (?, ?, ?, ?, ?, ?)`), c.ID, c.UserID, c.Title, micros(c.CreatedAt), micros(c.UpdatedAt), tenantOf(ctx))
	return err
}

// GetConversation returns a conversation.
func (d *DB) GetConversation(ctx context.Context, id string) (Conversation, error) {
	var (
		c       Conversation
		cr, upd int64
	)
	cond, args := tenantCond(ctx, "tenant_id")
	err := d.QueryRowContext(ctx, d.q(`SELECT id, user_id, title, created_at, updated_at FROM assistant_conversations WHERE id = ?`+cond),
		append([]any{id}, args...)...).
		Scan(&c.ID, &c.UserID, &c.Title, &cr, &upd)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	c.CreatedAt, c.UpdatedAt = fromMicros(cr), fromMicros(upd)
	return c, err
}

// ListConversations returns the conversations of a user, newest first.
// Those without a message are left out: nothing was said yet.
func (d *DB) ListConversations(ctx context.Context, userID string, limit int) ([]Conversation, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT id, user_id, title, created_at, updated_at FROM assistant_conversations
		WHERE user_id = ? AND EXISTS (SELECT 1 FROM assistant_messages am WHERE am.conversation_id = assistant_conversations.id)`+
		cond+` ORDER BY updated_at DESC LIMIT ?`), append(append([]any{userID}, args...), limit)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Conversation
	for rows.Next() {
		var (
			c       Conversation
			cr, upd int64
		)
		if err := rows.Scan(&c.ID, &c.UserID, &c.Title, &cr, &upd); err != nil {
			return nil, err
		}
		c.CreatedAt, c.UpdatedAt = fromMicros(cr), fromMicros(upd)
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteConversation removes a conversation with its messages.
func (d *DB) DeleteConversation(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM assistant_conversations WHERE id = ?`), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetConversationTitle renames a conversation.
func (d *DB) SetConversationTitle(ctx context.Context, id, title string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE assistant_conversations SET title = ? WHERE id = ?`), title, id)
	return err
}

// AppendChatMessage adds a message at the end of a conversation and
// returns its sequence number.
func (d *DB) AppendChatMessage(ctx context.Context, m ChatMessage) (int64, error) {
	var seq int64
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		var maxSeq sql.NullInt64
		if err := tx.QueryRowContext(ctx, d.q(`SELECT MAX(seq) FROM assistant_messages WHERE conversation_id = ?`),
			m.ConversationID).Scan(&maxSeq); err != nil {
			return err
		}
		seq = maxSeq.Int64 + 1
		if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO assistant_messages (conversation_id, seq, role, content, created_at, context)
			VALUES (?, ?, ?, ?, ?, ?)`), m.ConversationID, seq, m.Role, m.Content, micros(m.CreatedAt), m.Context); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, d.q(`UPDATE assistant_conversations SET updated_at = ? WHERE id = ?`),
			micros(m.CreatedAt), m.ConversationID)
		return err
	})
	return seq, err
}

// ListChatMessages returns the messages of a conversation in order.
func (d *DB) ListChatMessages(ctx context.Context, conversationID string) ([]ChatMessage, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT conversation_id, seq, role, content, created_at, context FROM assistant_messages
		WHERE conversation_id = ? ORDER BY seq`), conversationID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ChatMessage
	for rows.Next() {
		var (
			m  ChatMessage
			at int64
		)
		if err := rows.Scan(&m.ConversationID, &m.Seq, &m.Role, &m.Content, &at, &m.Context); err != nil {
			return nil, err
		}
		m.CreatedAt = fromMicros(at)
		out = append(out, m)
	}
	return out, rows.Err()
}

// DeleteConversationsBefore removes conversations not updated since t
// (retention) and returns how many were removed.
func (d *DB) DeleteConversationsBefore(ctx context.Context, t time.Time) (int64, error) {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM assistant_conversations WHERE updated_at < ?`), micros(t))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// LookupSetting returns the value of a setting; ok is false when unset.
func (d *DB) LookupSetting(ctx context.Context, key string) (string, bool, error) {
	v, err := d.GetSetting(ctx, key)
	if errors.Is(err, ErrNotFound) {
		return "", false, nil
	}
	return v, err == nil, err
}
