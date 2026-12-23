package database

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ngahizie/bootcamp-be/internal/config"
)

const (
	defaultPingTimeout     = 3 * time.Second
	defaultMaxConnLifetime = time.Hour
)

// NewPool membuat pgxpool dari konfigurasi aplikasi tanpa langsung membuka koneksi.
// Mengembalikan error jika DSN tidak valid atau ukuran pool tidak dapat diterapkan.
func NewPool(ctx context.Context, cfg config.Config) (*pgxpool.Pool, error) {
	poolCfg, err := pgxpool.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	// Supabase transaction pooler (port 6543) tidak mendukung named prepared
	// statement; pakai QueryExecModeExec khusus untuk koneksi itu.
	if poolCfg.ConnConfig.Port == 6543 {
		poolCfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	}
	poolCfg.MaxConns = cfg.DBMaxConns
	poolCfg.MaxConnLifetime = defaultMaxConnLifetime

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("create database pool: %w", err)
	}
	return pool, nil
}

// Ping memeriksa koneksi database dengan timeout terbatas.
// Error yang dikembalikan hanya untuk log server, tidak boleh dikirim ke client.
func Ping(ctx context.Context, pool *pgxpool.Pool) error {
	pingCtx, cancel := context.WithTimeout(ctx, defaultPingTimeout)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}
	return nil
}
