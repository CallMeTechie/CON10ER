package store

import (
	"context"
	"database/sql"
)

type ctxTx struct{}

// WithTx makes every query of the returned context run inside tx, so that
// checks written for the API also see rows a running transaction wrote (the
// import of a Komplettsicherung). The context must not outlive fn of InTx.
func WithTx(ctx context.Context, tx *sql.Tx) context.Context {
	return context.WithValue(ctx, ctxTx{}, tx)
}

func txOf(ctx context.Context) *sql.Tx {
	tx, _ := ctx.Value(ctxTx{}).(*sql.Tx)
	return tx
}

// QueryContext runs a query, inside the transaction of ctx if it has one.
func (d *DB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if tx := txOf(ctx); tx != nil {
		return tx.QueryContext(ctx, query, args...)
	}
	return d.DB.QueryContext(ctx, query, args...)
}

// QueryRowContext runs a query for one row like QueryContext.
func (d *DB) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if tx := txOf(ctx); tx != nil {
		return tx.QueryRowContext(ctx, query, args...)
	}
	return d.DB.QueryRowContext(ctx, query, args...)
}

// ExecContext runs a statement like QueryContext.
func (d *DB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if tx := txOf(ctx); tx != nil {
		return tx.ExecContext(ctx, query, args...)
	}
	return d.DB.ExecContext(ctx, query, args...)
}
