package database

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Querier adalah kontrak minimal yang dipenuhi pgx.Tx dan pgxpool.Pool.
// Dipakai repository agar kode query bisa menerima pool atau transaksi.
type Querier interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// WithinTx menjalankan fn di dalam satu transaksi database.
// Transaksi di-rollback otomatis jika fn mengembalikan error atau panic,
// dan di-commit hanya jika fn sukses. Error dibungkus dengan konteks tahap transaksi.
func WithinTx(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}

	committed := false
	defer func() {
		if !committed {
			// Rollback memakai context yang tidak ikut dibatalkan agar cleanup tetap terjadi.
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()

	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	committed = true
	return nil
}

// SQLState mengembalikan SQLSTATE PostgreSQL dari error jika tersedia.
func SQLState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

// IsSQLState melaporkan apakah err merupakan error PostgreSQL dengan kode SQLSTATE tertentu.
func IsSQLState(err error, code string) bool {
	return SQLState(err) == code
}
