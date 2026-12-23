package database

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ngahizie/bootcamp-be/internal/config"
)

func TestNewPool_TransactionPoolerUsesExecMode(t *testing.T) {
	pool, err := NewPool(context.Background(), config.Config{
		DatabaseURL: "postgres://user:pass@localhost:6543/db?sslmode=disable",
		DBMaxConns:  1,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer pool.Close()
	if mode := pool.Config().ConnConfig.DefaultQueryExecMode; mode != pgx.QueryExecModeExec {
		t.Errorf("DefaultQueryExecMode = %v, want QueryExecModeExec untuk port 6543", mode)
	}
}

func TestNewPool_DirectConnectionKeepsDefaultMode(t *testing.T) {
	pool, err := NewPool(context.Background(), config.Config{
		DatabaseURL: "postgres://user:pass@localhost:5432/db?sslmode=disable",
		DBMaxConns:  1,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer pool.Close()
	if mode := pool.Config().ConnConfig.DefaultQueryExecMode; mode == pgx.QueryExecModeExec {
		t.Errorf("DefaultQueryExecMode = %v, koneksi langsung 5432 harus tetap mode default", mode)
	}
}
