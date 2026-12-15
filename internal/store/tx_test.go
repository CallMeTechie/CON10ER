package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/config"
)

// Audit appends run alongside other transactions that read before they write.
// With deferred transactions on SQLite such a transaction took the write lock
// only at its first write and failed at once with SQLITE_BUSY when another
// writer had got in first: audit events got lost.
func TestAuditAppendsWithConcurrentWriters(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		const n = 40
		var wg sync.WaitGroup
		errs := make(chan error, 2*n)
		for i := range n {
			wg.Add(2)
			go func() {
				defer wg.Done()
				_, err := db.AppendAudit(ctx, AuditEvent{ID: uuid.NewString(), At: time.Now(), ActorType: "system",
					ActorName: "test", Action: "test.event", Outcome: "success"})
				errs <- err
			}()
			go func() { // reads first, then writes, as claiming a job does
				defer wg.Done()
				errs <- db.InTx(ctx, func(tx *sql.Tx) error {
					var c int
					if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM settings`).Scan(&c); err != nil {
						return err
					}
					_, err := tx.ExecContext(ctx, db.q(`INSERT INTO settings (key, value) VALUES (?, ?)`), fmt.Sprintf("tx-test-%d", i), "v")
					return err
				})
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		v, err := db.VerifyAudit(ctx)
		if err != nil || !v.OK || v.Checked != n {
			t.Fatalf("verify: %+v %v", v, err)
		}
	})
}

// A read-only transaction neither waits for nor blocks a writer that holds
// the write lock.
func TestReadTxTakesNoWriteLock(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		if err := db.SetSetting(ctx, "k", "v1"); err != nil {
			t.Fatal(err)
		}
		locked, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
		go func() {
			done <- db.InTx(ctx, func(tx *sql.Tx) error {
				if _, err := tx.ExecContext(ctx, db.q(`UPDATE settings SET value = ? WHERE key = ?`), "v2", "k"); err != nil {
					return err
				}
				close(locked)
				<-release
				return nil
			})
		}()
		<-locked
		rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		var v string
		err := db.InReadTx(rctx, func(tx *sql.Tx) error {
			return tx.QueryRowContext(rctx, db.q(`SELECT value FROM settings WHERE key = ?`), "k").Scan(&v)
		})
		close(release)
		if err != nil || v != "v1" {
			t.Fatalf("read during a write: %q %v", v, err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

// Writes that must not get lost try again while SQLite stays busy for longer
// than busy_timeout.
func TestRetryBusy(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "c.db")
	db, err := Open(ctx, config.DriverSQLite, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Migrate(ctx, quiet); err != nil {
		t.Fatal(err)
	}
	// A second handle that gives up on the lock after 20 ms.
	impatient, err := Open(ctx, config.DriverSQLite, "file:"+path+"?_pragma=busy_timeout(20)&_pragma=journal_mode(WAL)&_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = impatient.Close() }()

	locked, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- db.InTx(ctx, func(*sql.Tx) error {
			close(locked)
			<-release
			return nil
		})
	}()
	<-locked
	_, err = impatient.ExecContext(ctx, `UPDATE settings SET value = 'x' WHERE key = 'none'`)
	if !isBusy(err) {
		t.Fatalf("expected SQLITE_BUSY, got %v", err)
	}
	time.AfterFunc(300*time.Millisecond, func() { close(release) })
	if err := impatient.EndTerminalSession(ctx, "none", time.Now(), nil); err != nil {
		t.Fatalf("not retried: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if isBusy(nil) || isBusy(sql.ErrNoRows) {
		t.Fatal("isBusy matches other errors")
	}
}
