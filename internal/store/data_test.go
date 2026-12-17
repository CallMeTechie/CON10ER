package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/config"
)

// eachDB runs fn against a fresh, migrated SQLite database and, when
// CON10ER_TEST_POSTGRES_DSN is set, against a fresh PostgreSQL schema.
func eachDB(t *testing.T, fn func(t *testing.T, db *DB)) {
	t.Run("sqlite", func(t *testing.T) {
		// Not t.TempDir(): a second subtest is named "sqlite#01", and "#"
		// ends the path of an SQLite URI, so every process would share
		// one file in the temp directory.
		dir, err := os.MkdirTemp("", "c10store")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		db, err := Open(context.Background(), config.DriverSQLite, filepath.Join(dir, "c.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if _, err := db.Migrate(context.Background(), quiet); err != nil {
			t.Fatal(err)
		}
		fn(t, db)
	})
	dsn := os.Getenv("CON10ER_TEST_POSTGRES_DSN")
	if dsn == "" {
		return
	}
	t.Run("postgres", func(t *testing.T) {
		fn(t, freshPostgres(t, dsn))
	})
}

// freshPostgres creates an isolated schema and returns a migrated DB using it.
func freshPostgres(t *testing.T, dsn string) *DB {
	t.Helper()
	db := emptyPostgres(t, dsn)
	if _, err := db.Migrate(context.Background(), quiet); err != nil {
		t.Fatal(err)
	}
	return db
}

// emptyPostgres creates an isolated schema and returns an unmigrated DB using it.
func emptyPostgres(t *testing.T, dsn string) *DB {
	t.Helper()
	ctx := context.Background()
	admin, err := Open(ctx, config.DriverPostgres, dsn)
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	schema := "t_" + hex.EncodeToString(b)
	if _, err := admin.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.Background(), `DROP SCHEMA `+schema+` CASCADE`)
		_ = admin.Close()
	})
	scoped := dsn
	if u, err := url.Parse(dsn); err == nil && strings.HasPrefix(dsn, "postgres") {
		q := u.Query()
		q.Set("search_path", schema)
		u.RawQuery = q.Encode()
		scoped = u.String()
	} else {
		scoped += " search_path=" + schema
	}
	db, err := Open(ctx, config.DriverPostgres, scoped)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestUsersAndSessions(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		u := User{ID: "u1", Username: "Admin", DisplayName: "Ad Min", PasswordHash: "h", Role: "administrator", CreatedAt: now, UpdatedAt: now}
		if err := db.CreateFirstUser(ctx, u); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateFirstUser(ctx, User{ID: "u2", Username: "x", PasswordHash: "h", Role: "viewer", CreatedAt: now, UpdatedAt: now}); !errors.Is(err, ErrConflict) {
			t.Fatalf("second first user: %v", err)
		}
		if err := db.CreateUser(ctx, User{ID: "u3", Username: "admin", PasswordHash: "h", Role: "viewer", CreatedAt: now, UpdatedAt: now}); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate username (case-insensitive): %v", err)
		}
		got, err := db.GetUserByUsername(ctx, "ADMIN")
		if err != nil || got.ID != "u1" || !got.CreatedAt.Equal(now) || got.Disabled || got.LockedUntil != nil {
			t.Fatalf("get by name: %+v %v", got, err)
		}
		lock := now.Add(time.Minute)
		got.Disabled, got.LockedUntil, got.FailedLogins = true, &lock, 3
		if err := db.UpdateUser(ctx, got); err != nil {
			t.Fatal(err)
		}
		got, _ = db.GetUser(ctx, "u1")
		if !got.Disabled || got.LockedUntil == nil || !got.LockedUntil.Equal(lock) || got.FailedLogins != 3 {
			t.Fatalf("update: %+v", got)
		}
		if n, _ := db.CountActiveRole(ctx, "administrator"); n != 0 {
			t.Fatalf("active admins = %d", n)
		}

		s := Session{ID: "s1", TokenHash: "th", UserID: "u1", CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}
		if err := db.CreateSession(ctx, s); err != nil {
			t.Fatal(err)
		}
		_ = db.CreateSession(ctx, Session{ID: "s2", TokenHash: "th2", UserID: "u1", CreatedAt: now, LastSeenAt: now.Add(-48 * time.Hour), ExpiresAt: now.Add(time.Hour)})
		if gs, err := db.GetSessionByTokenHash(ctx, "th"); err != nil || gs.ID != "s1" || !gs.ExpiresAt.Equal(s.ExpiresAt) {
			t.Fatalf("get session: %+v %v", gs, err)
		}
		if n, err := db.DeleteExpiredSessions(ctx, now, 24*time.Hour); err != nil || n != 1 {
			t.Fatalf("expired: %d %v", n, err)
		}
		if err := db.DeleteUser(ctx, "u1"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetSessionByTokenHash(ctx, "th"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("session should cascade: %v", err)
		}
	})
}

func TestAuditChain(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		for i := range 5 {
			e, err := db.AppendAudit(ctx, AuditEvent{ID: "e" + string(rune('a'+i)), At: time.Now(), ActorType: "user",
				ActorName: "admin", Action: "container.stop", Outcome: "success", Details: `{"i":1}`})
			if err != nil {
				t.Fatal(err)
			}
			if e.Seq == 0 || e.Hash == "" {
				t.Fatalf("append: %+v", e)
			}
		}
		v, err := db.VerifyAudit(ctx)
		if err != nil || !v.OK || v.Checked != 5 {
			t.Fatalf("verify: %+v %v", v, err)
		}
		page, err := db.ListAudit(ctx, AuditFilter{Limit: 2, ActionPrefix: "container."})
		if err != nil || len(page) != 2 || page[0].Seq <= page[1].Seq {
			t.Fatalf("list: %+v %v", page, err)
		}
		if _, err := db.ExecContext(ctx, `UPDATE audit_events SET actor_name = 'mallory'`); err == nil {
			t.Fatal("update must be refused by trigger")
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM audit_events`); err == nil {
			t.Fatal("delete must be refused by trigger")
		}
	})
}

func TestAuditTamperDetection(t *testing.T) {
	db, err := Open(context.Background(), config.DriverSQLite, filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	if _, err := db.Migrate(ctx, quiet); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b", "c"} {
		if _, err := db.AppendAudit(ctx, AuditEvent{ID: id, At: time.Now(), ActorType: "user", Action: "x", Outcome: "success"}); err != nil {
			t.Fatal(err)
		}
	}
	// An attacker with direct database access drops the trigger and edits a row.
	if _, err := db.ExecContext(ctx, `DROP TRIGGER audit_events_no_update`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE audit_events SET outcome = 'failure' WHERE id = 'b'`); err != nil {
		t.Fatal(err)
	}
	v, err := db.VerifyAudit(ctx)
	if err != nil || v.OK || v.BrokenAtSeq != 2 {
		t.Fatalf("tampering not detected: %+v %v", v, err)
	}
}

func TestEnvironments(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		if _, err := db.GetLocalEnvironment(ctx); !errors.Is(err, ErrNotFound) {
			t.Fatalf("want not found: %v", err)
		}
		e := Environment{ID: "e1", Name: "local", Kind: EnvironmentLocal, DockerHost: "unix:///var/run/docker.sock", CreatedAt: time.Now()}
		if err := db.CreateEnvironment(ctx, e); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetLocalEnvironment(ctx)
		if err != nil || got.ID != "e1" {
			t.Fatalf("%+v %v", got, err)
		}
		list, err := db.ListEnvironments(ctx)
		if err != nil || len(list) != 1 {
			t.Fatalf("%v %v", list, err)
		}
	})
}

func TestAgentEnvironment(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := db.CreateEnvironment(ctx, Environment{ID: "e1", Name: "edge", Kind: EnvironmentAgent, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := db.SetEnrollToken(ctx, "e1", "h1", now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		e, err := db.GetEnvironment(ctx, "e1")
		if err != nil || !e.EnrollPending {
			t.Fatalf("pending: %+v %v", e, err)
		}
		if _, err := db.ConsumeEnrollToken(ctx, "h1", now.Add(2*time.Minute)); !errors.Is(err, ErrNotFound) {
			t.Fatalf("expired token accepted: %v", err)
		}
		got, err := db.ConsumeEnrollToken(ctx, "h1", now)
		if err != nil || got.ID != "e1" {
			t.Fatalf("consume: %+v %v", got, err)
		}
		if _, err := db.ConsumeEnrollToken(ctx, "h1", now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("token reused: %v", err)
		}
		if err := db.SetAgentCertificate(ctx, "e1", "abc", now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if err := db.TouchAgent(ctx, "e1", now, "1.0", "host1"); err != nil {
			t.Fatal(err)
		}
		e, _ = db.GetEnvironment(ctx, "e1")
		if e.AgentCertSerial != "abc" || e.Hostname != "host1" || e.LastSeenAt == nil || e.EnrollPending {
			t.Fatalf("after connect: %+v", e)
		}
		if err := db.RenameEnvironment(ctx, "e1", "edge-2"); err != nil {
			t.Fatal(err)
		}
		ts := TerminalSession{ID: "t1", UserID: "u", Username: "admin", EnvironmentID: "e1", ContainerID: "c", Command: "sh", StartedAt: now}
		if err := db.CreateTerminalSession(ctx, ts); err != nil {
			t.Fatal(err)
		}
		code := 0
		if err := db.EndTerminalSession(ctx, "t1", now, &code); err != nil {
			t.Fatal(err)
		}
		list, err := db.ListTerminalSessions(ctx, 10)
		if err != nil || len(list) != 1 || list[0].ExitCode == nil {
			t.Fatalf("terminal list: %+v %v", list, err)
		}
		if err := db.DeleteEnvironment(ctx, "e1"); err != nil {
			t.Fatal(err)
		}
	})
}

func TestStacks(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := db.CreateEnvironment(ctx, Environment{ID: "e1", Name: "local", Kind: EnvironmentLocal, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		s := Stack{ID: "s1", EnvironmentID: "e1", Name: "web", CreatedAt: now, CreatedBy: "admin", DraftCompose: "services: {}"}
		if err := db.CreateStack(ctx, s); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateStack(ctx, Stack{ID: "s2", EnvironmentID: "e1", Name: "web", CreatedAt: now, CreatedBy: "x"}); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate name: %v", err)
		}
		v, err := db.SaveStackDraft(ctx, "s1", "services: {a: {image: x}}", "A=1", 1, "bob", now)
		if err != nil || v != 2 {
			t.Fatalf("save: %d %v", v, err)
		}
		if _, err := db.SaveStackDraft(ctx, "s1", "x", "", 1, "eve", now); !errors.Is(err, ErrVersionConflict) {
			t.Fatalf("stale save: %v", err)
		}
		rev, err := db.AddStackRevision(ctx, StackRevision{StackID: "s1", Compose: "c1", CreatedAt: now, CreatedBy: "bob"})
		if err != nil || rev != 1 {
			t.Fatalf("rev: %d %v", rev, err)
		}
		rev, _ = db.AddStackRevision(ctx, StackRevision{StackID: "s1", Compose: "c2", CreatedAt: now, CreatedBy: "bob"})
		got, _ := db.GetStack(ctx, "s1")
		if rev != 2 || got.ActiveRevision == nil || *got.ActiveRevision != 2 || got.DraftEnv != "A=1" {
			t.Fatalf("stack: %+v", got)
		}
		if r, err := db.GetStackRevision(ctx, "s1", 1); err != nil || r.Compose != "c1" {
			t.Fatalf("get rev: %+v %v", r, err)
		}
		if err := db.SetStackSecret(ctx, StackSecret{StackID: "s1", Name: "PW", Value: []byte{1, 2}, UpdatedAt: now, UpdatedBy: "bob"}); err != nil {
			t.Fatal(err)
		}
		if err := db.SetStackSecret(ctx, StackSecret{StackID: "s1", Name: "PW", Value: []byte{3}, UpdatedAt: now, UpdatedBy: "eve"}); err != nil {
			t.Fatal(err)
		}
		sec, _ := db.ListStackSecrets(ctx, "s1")
		if len(sec) != 1 || sec[0].UpdatedBy != "eve" || len(sec[0].Value) != 1 {
			t.Fatalf("secrets: %+v", sec)
		}
		op := StackOperation{ID: "o1", StackID: "s1", Kind: "deploy", Status: "running", StartedAt: now, StartedBy: "bob"}
		if err := db.CreateStackOperation(ctx, op); err != nil {
			t.Fatal(err)
		}
		if err := db.FailRunningOperations(ctx, now); err != nil {
			t.Fatal(err)
		}
		o, err := db.GetStackOperation(ctx, "s1", "o1")
		if err != nil || o.Status != "failed" || o.FinishedAt == nil {
			t.Fatalf("op: %+v %v", o, err)
		}
		r2 := int64(2)
		if err := db.FinishStackOperation(ctx, "o1", "succeeded", "ok", &r2, now); err != nil {
			t.Fatal(err)
		}
		ops, _ := db.ListStackOperations(ctx, "s1", 10)
		if len(ops) != 1 || ops[0].Revision == nil || ops[0].Log != "" {
			t.Fatalf("ops: %+v", ops)
		}
		if err := db.DeleteEnvironment(ctx, "e1"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetStack(ctx, "s1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("cascade: %v", err)
		}
	})
}
