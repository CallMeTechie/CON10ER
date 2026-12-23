package store

import (
	"context"
	"testing"
)

// Migration 00084: people who are already there keep no level of their own
// (the default applies) and are told once; service accounts are not.
func TestMigrateAssistantAutonomy(t *testing.T) {
	eachEmptyDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		p, err := db.migrationProvider()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.UpTo(ctx, 81); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO users (id, username, display_name, password_hash, role, created_at, updated_at, email, kind)
			VALUES ('u-old', 'jrichter', 'Jonas', 'hash', 'operator', 1700000000000, 1700000000000, '', 'user'),
			       ('u-bot', 'bot', 'Bot', '', 'assistant', 1700000000000, 1700000000000, '', '`+UserKindService+`')`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Migrate(ctx, quiet); err != nil {
			t.Fatal(err)
		}
		for id, notice := range map[string]bool{"u-old": true, "u-bot": false, "u-new": false} {
			a, err := db.GetAssistantPreference(ctx, id)
			if err != nil || a.Autonomy != "" || a.Notice != notice {
				t.Errorf("%s: %+v %v", id, a, err)
			}
		}
		if err := db.PutAssistantPreference(ctx, AssistantPreference{UserID: "u-old", Autonomy: "ask"}); err != nil {
			t.Fatal(err)
		}
		if a, err := db.GetAssistantPreference(ctx, "u-old"); err != nil || a.Autonomy != "ask" || a.Notice {
			t.Fatalf("stored: %+v %v", a, err)
		}
	})
}
