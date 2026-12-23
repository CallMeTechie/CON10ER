package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// AssistantPreference is how independently the built-in assistant works
// for a person (0.12.0).
type AssistantPreference struct {
	UserID string
	// Autonomy is read, ask or auto; empty means the default.
	Autonomy string
	// Notice: the person has not yet seen that the default changed.
	Notice    bool
	UpdatedAt time.Time
}

// GetAssistantPreference returns the choice of a person (zero value: none).
func (d *DB) GetAssistantPreference(ctx context.Context, userID string) (AssistantPreference, error) {
	p := AssistantPreference{UserID: userID}
	var at int64
	err := d.QueryRowContext(ctx, d.q(`SELECT autonomy, notice, updated_at FROM assistant_preferences WHERE user_id = ?`), userID).
		Scan(&p.Autonomy, &p.Notice, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if at > 0 {
		p.UpdatedAt = fromMicros(at)
	}
	return p, err
}

// PutAssistantPreference stores the choice of a person.
func (d *DB) PutAssistantPreference(ctx context.Context, p AssistantPreference) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO assistant_preferences (user_id, autonomy, notice, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET autonomy = excluded.autonomy, notice = excluded.notice, updated_at = excluded.updated_at`),
		p.UserID, p.Autonomy, p.Notice, micros(p.UpdatedAt))
	return err
}
