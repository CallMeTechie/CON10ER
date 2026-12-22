package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestRowsRoundTrip(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC()
		if err := db.CreateTenant(ctx, Tenant{ID: "t1", Name: "Eins", Slug: "eins", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		row := Row{"id": "v1", "tenant_id": "t1", "name": "smtp-pass", "kind": "password", "secret": []byte{0, 1, 2, 255},
			"write_needs_approval": false, "ai_for_mcp": true, "expires_at": nil, "remind_days": int64(7), "value_changed_at": now.UnixMicro(),
			"created_by": "tom", "created_at": now.UnixMicro(), "updated_at": now.UnixMicro(), "not_a_column": "x"}
		dropped, err := db.InsertRow(ctx, nil, "vault_entries", row)
		if err != nil {
			t.Fatal(err)
		}
		if len(dropped) != 1 || dropped[0] != "not_a_column" {
			t.Fatalf("dropped %v", dropped)
		}
		rows, err := db.SelectRows(ctx, nil, "vault_entries", "tenant_id = ?", "t1")
		if err != nil || len(rows) != 1 {
			t.Fatalf("select: %v %d", err, len(rows))
		}
		got := rows[0]
		if got["write_needs_approval"] != false || got["ai_for_mcp"] != true || got["remind_days"] != int64(7) || got["expires_at"] != nil {
			t.Fatalf("values: %#v", got)
		}
		if string(got.Bytes("secret")) != string([]byte{0, 1, 2, 255}) {
			t.Fatal("blob")
		}
		// Through JSON and back in under another key.
		raw, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		var back Row
		if err := json.Unmarshal(raw, &back); err != nil {
			t.Fatal(err)
		}
		back["id"], back["name"] = "v2", "smtp-pass-kopie"
		if _, err := db.InsertRow(ctx, nil, "vault_entries", back); err != nil {
			t.Fatal(err)
		}
		back["description"] = "geändert"
		if err := db.UpdateRow(ctx, nil, "vault_entries", back, []string{"id"}); err != nil {
			t.Fatal(err)
		}
		rows, _ = db.SelectRows(ctx, nil, "vault_entries", "id = ?", "v2")
		if rows[0].Str("description") != "geändert" || string(rows[0].Bytes("secret")) != string([]byte{0, 1, 2, 255}) || rows[0]["ai_for_mcp"] != true {
			t.Fatalf("after update: %#v", rows[0])
		}
		// Unique violation maps to ErrConflict.
		if _, err := db.InsertRow(ctx, nil, "vault_entries", back); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate: %v", err)
		}
		// Left out on purpose, it does not end the transaction.
		if err := db.InTx(ctx, func(tx *sql.Tx) error {
			if ok, err := db.InsertRowIfNew(ctx, tx, "vault_entries", back); ok || err != nil {
				t.Errorf("row that is there: %v %v", ok, err)
			}
			back["id"], back["name"] = "v3", "smtp-pass-neu"
			ok, err := db.InsertRowIfNew(ctx, tx, "vault_entries", back)
			if !ok {
				t.Errorf("new row: %v %v", ok, err)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if n, err := db.DeleteRows(ctx, nil, "vault_entries", "tenant_id = ?", "t1"); err != nil || n != 3 {
			t.Fatalf("delete: %d %v", n, err)
		}
		cols, err := db.Columns(ctx, "alert_rules")
		if err != nil {
			t.Fatal(err)
		}
		kinds := map[string]ColumnKind{}
		for _, c := range cols {
			kinds[c.Name] = c.Kind
		}
		if kinds["threshold"] != ColReal || kinds["enabled"] != ColBool || kinds["duration_seconds"] != ColInt || kinds["name"] != ColText {
			t.Fatalf("kinds %v", kinds)
		}
		if _, err := db.Columns(ctx, "no_such_table"); err == nil {
			t.Fatal("unknown table")
		}
	})
}

func TestFullBackupRecords(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		k := FullBackupKey{Scope: FullBackupTenantScope("t1"), PublicKey: []byte{1, 2}, Fingerprint: "c10k1-x", Slots: "[]", PassphraseSetAt: now,
			RecoverySetAt: now, CreatedAt: now}
		if err := db.PutFullBackupKey(ctx, k); err != nil {
			t.Fatal(err)
		}
		k.Fingerprint = "c10k1-y"
		if err := db.PutFullBackupKey(ctx, k); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetFullBackupKey(ctx, k.Scope)
		if err != nil || got.Fingerprint != "c10k1-y" || !got.CreatedAt.Equal(now) {
			t.Fatalf("key: %+v %v", got, err)
		}
		f := FullBackupFile{ID: "f1", Scope: k.Scope, TenantID: "t1", Kind: "tenant", Origin: "manual", Name: "x.c10backup", Status: FullBackupRunning,
			CreatedAt: now}
		if err := db.CreateFullBackupFile(ctx, f); err != nil {
			t.Fatal(err)
		}
		if err := db.FailRunningFullBackups(ctx, now); err != nil {
			t.Fatal(err)
		}
		gf, err := db.GetFullBackupFile(ctx, "f1")
		if err != nil || gf.Status != FullBackupFailed || gf.FinishedAt == nil {
			t.Fatalf("file: %+v %v", gf, err)
		}
		s := FullBackupSchedule{Scope: k.Scope, TenantID: "t1", Enabled: true, Frequency: "daily", MinuteOfDay: 180, Timezone: "Europe/Berlin",
			KeepLast: 14, KeepMonthly: 6, CheckWeekday: -1, UpdatedAt: now}
		if err := db.PutFullBackupSchedule(ctx, s); err != nil {
			t.Fatal(err)
		}
		gs, err := db.GetFullBackupSchedule(ctx, k.Scope)
		if err != nil || !gs.Enabled || gs.CheckWeekday != -1 || gs.Timezone != "Europe/Berlin" {
			t.Fatalf("schedule: %+v %v", gs, err)
		}
		r := FullBackupRun{ID: "r1", Scope: k.Scope, Kind: "import", Status: "preview", Steps: "[]", Report: "{}", CreatedAt: now}
		if err := db.SaveFullBackupRun(ctx, r); err != nil {
			t.Fatal(err)
		}
		runs, err := db.ListFullBackupRuns(ctx, k.Scope, 10)
		if err != nil || len(runs) != 1 {
			t.Fatalf("runs: %v %d", err, len(runs))
		}
	})
}
