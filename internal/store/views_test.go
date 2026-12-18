package store

import (
	"context"
	"testing"
	"time"
)

// The 0.6.0 migration makes the assistant's settings and maintenance windows
// per tenant: the server-wide values become the default tenant's and every
// existing tenant's, so nothing changes.
func TestTenantSettingsMigrationCopiesValues(t *testing.T) {
	eachEmptyDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		p, err := db.migrationProvider()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.UpTo(ctx, 59); err != nil {
			t.Fatal(err)
		}
		now := micros(time.Now())
		if _, err := db.ExecContext(ctx, db.q(`INSERT INTO tenants (id, name, slug, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`),
			"t2", "Zwei", "zwei", now, now); err != nil {
			t.Fatal(err)
		}
		for k, v := range map[string]string{"assistant.enabled": "false", "assistant.rules": `{"dailyLimit":9}`, "assistant.config": `{"access":"read"}`} {
			if err := db.SetSetting(ctx, k, v); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := db.ExecContext(ctx, db.q(`INSERT INTO maintenance_windows (id, name, start_minute, end_minute, weekdays, created_by,
			created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`), "w1", "Nacht", 60, 120, 127, "admin", now, now); err != nil {
			t.Fatal(err)
		}
		if _, err := p.UpTo(ctx, 60); err != nil {
			t.Fatal(err)
		}
		for _, tenant := range []string{DefaultTenantID, "t2"} {
			v, ok, err := db.LookupTenantSetting(ctx, tenant, "assistant.enabled")
			if err != nil || !ok || v != "false" {
				t.Fatalf("%s enabled: %q %v %v", tenant, v, ok, err)
			}
			if v, ok, _ := db.LookupTenantSetting(ctx, tenant, "assistant.rules"); !ok || v != `{"dailyLimit":9}` {
				t.Fatalf("%s rules: %q", tenant, v)
			}
			ws, err := db.ListMaintenanceWindows(WithTenant(ctx, tenant))
			if err != nil || len(ws) != 1 || ws[0].Name != "Nacht" {
				t.Fatalf("%s windows: %+v %v", tenant, ws, err)
			}
		}
		if _, err := db.GetMaintenanceWindow(WithTenant(ctx, DefaultTenantID), "w1"); err != nil {
			t.Fatalf("default keeps the window id: %v", err)
		}
		if _, err := p.DownTo(ctx, 59); err != nil {
			t.Fatalf("down: %v", err)
		}
	})
}
