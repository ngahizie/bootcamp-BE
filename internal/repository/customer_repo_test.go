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

// TestCustomerRepository_Integration menjalankan migrasi 000001+000002 dan
// alur register/login/update pelanggan terhadap PostgreSQL nyata di schema
// sementara. Skip jelas bila TEST_DATABASE_URL tidak diset.
func TestCustomerRepository_Integration(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("test_customer_%d", time.Now().UnixNano())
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
	defer func() { _, _ = pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") }()
	for _, file := range []string{
		"../../migrations/000001_init_schema.up.sql",
		"../../migrations/000002_customers.up.sql",
	} {
		migration, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read migration: %v", err)
		}
		if _, err := pool.Exec(ctx, string(migration)); err != nil {
			t.Fatalf("run migration %s: %v", file, err)
		}
	}

	svc, err := service.NewCustomerService(repository.NewCustomerRepository(pool),
		"ganti-dengan-secret-uji-minimal-32-karakter", 24, nil)
	if err != nil {
		t.Fatal(err)
	}
	registered, err := svc.Register(ctx, service.RegisterInput{
		Nama: "Sari", Email: "sari@example.com", Telepon: "081234567890",
		Kota: "Cianjur", Password: "password-kuat",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Login(ctx, "081234567890", "password-kuat"); err != nil {
		t.Fatalf("login telepon: %v", err)
	}
	if _, err := svc.Register(ctx, service.RegisterInput{
		Nama: "Sari Lagi", Email: "sari@example.com", Password: "password-kuat",
	}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplikat email: err = %v", err)
	}
	kota := "Bandung"
	updated, err := svc.UpdateProfile(ctx,
		service.CustomerIdentity{CustomerID: registered.Customer.ID},
		service.UpdateProfileInput{Kota: &kota})
	if err != nil || updated.Kota != "Bandung" {
		t.Fatalf("update: %v %+v", err, updated)
	}
	// bookings.customer_id ada dan nullable.
	var customerID *string
	if err := pool.QueryRow(ctx, `SELECT customer_id::text FROM bookings LIMIT 1`).Scan(&customerID); err != nil &&
		err.Error() != "no rows in result set" {
		t.Fatalf("kolom bookings.customer_id: %v", err)
	}
}
