package repository_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/repository"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

// TestUserRepository_LoginFlowAndTenantIsolation menjalankan alur login/me terhadap
// PostgreSQL nyata di schema sementara. Skip jelas bila TEST_DATABASE_URL tidak diset.
func TestUserRepository_LoginFlowAndTenantIsolation(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("test_auth_%d", time.Now().UnixNano())

	poolCfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	poolCfg.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		t.Fatalf("create pool: %v", err)
	}
	defer pool.Close()

	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	defer func() {
		_, _ = pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	}()

	migration, err := os.ReadFile("../../migrations/000001_init_schema.up.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	if _, err := pool.Exec(ctx, string(migration)); err != nil {
		t.Fatalf("run migration: %v", err)
	}

	hash, err := service.HashPassword("demo12345")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	var businessA, businessB, userA string
	err = pool.QueryRow(ctx, `
		INSERT INTO businesses (slug, nama_usaha, alamat, no_wa, jam_buka, jam_tutup)
		VALUES ('usaha-a', 'Usaha A', 'Jl. A', '6281234567890', '09:00', '17:00')
		RETURNING id::text`).Scan(&businessA)
	if err != nil {
		t.Fatalf("insert business A: %v", err)
	}
	err = pool.QueryRow(ctx, `
		INSERT INTO businesses (slug, nama_usaha, alamat, no_wa, jam_buka, jam_tutup)
		VALUES ('usaha-b', 'Usaha B', 'Jl. B', '6281234567891', '09:00', '17:00')
		RETURNING id::text`).Scan(&businessB)
	if err != nil {
		t.Fatalf("insert business B: %v", err)
	}
	err = pool.QueryRow(ctx, `
		INSERT INTO users (business_id, email, password_hash)
		VALUES ($1, 'owner@usaha-a.test', $2)
		RETURNING id::text`, businessA, hash).Scan(&userA)
	if err != nil {
		t.Fatalf("insert user A: %v", err)
	}

	auth, err := service.NewAuthService(repository.NewUserRepository(pool),
		"integration-secret-yang-lebih-dari-32-byte", 24)
	if err != nil {
		t.Fatalf("new auth service: %v", err)
	}

	result, err := auth.Login(ctx, "owner@usaha-a.test", "demo12345")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if result.Business.NamaUsaha != "Usaha A" {
		t.Errorf("business = %q, want Usaha A", result.Business.NamaUsaha)
	}
	if _, err := auth.Login(ctx, "owner@usaha-a.test", "password-salah"); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Errorf("login password salah err = %v", err)
	}

	identity, err := auth.VerifyToken(result.Token)
	if err != nil {
		t.Fatalf("verify token: %v", err)
	}
	if _, _, err := auth.Me(ctx, identity); err != nil {
		t.Fatalf("me tenant sendiri: %v", err)
	}
	// IDOR dasar: identitas user A dengan business B tidak boleh membaca apa pun.
	if _, _, err := auth.Me(ctx, service.Identity{UserID: userA, BusinessID: businessB}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("me lintas tenant err = %v, want ErrNotFound", err)
	}
}
