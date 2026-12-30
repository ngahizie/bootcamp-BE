package repository_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/repository"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

// TestCustomerRepository_Integration menjalankan migrasi 000001+000004 dan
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
	// Seluruh migrasi: riwayat booking membaca expires_at/cancel_reason
	// dari migrasi 000009 (issue #43).
	migrationFiles, err := filepath.Glob("../../migrations/*.up.sql")
	if err != nil || len(migrationFiles) == 0 {
		t.Fatalf("glob migrations: %v", err)
	}
	sort.Strings(migrationFiles)
	for _, file := range migrationFiles {
		migration, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read migration: %v", err)
		}
		if _, err := pool.Exec(ctx, string(migration)); err != nil {
			t.Fatalf("run migration %s: %v", file, err)
		}
	}

	svc, err := service.NewCustomerService(repository.NewCustomerRepository(pool), repository.NewCustomerRepository(pool),
		"ganti-dengan-secret-uji-minimal-32-karakter", 24, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Register(ctx, service.RegisterInput{
		Nama: "Sari", Email: "sari@example.com", Telepon: "081234567890",
		Kota: "Cianjur", Password: "password-kuat",
	}); err != nil {
		t.Fatal(err)
	}
	registered, err := svc.Login(ctx, "081234567890", "password-kuat")
	if err != nil {
		t.Fatalf("login telepon: %v", err)
	}
	// Anti-enumerasi #63: duplikat email/telepon di PostgreSQL nyata
	// selesai tanpa error, sama seperti pendaftaran baru.
	for _, in := range []service.RegisterInput{
		{Nama: "Sari Lagi", Email: "sari@example.com", Password: "password-lain"},
		{Nama: "Sari Lagi", Email: "lain@example.com", Telepon: "081234567890", Password: "password-lain"},
	} {
		if err := svc.Register(ctx, in); err != nil {
			t.Fatalf("duplikat %+v: err = %v", in.Email, err)
		}
	}
	kota := "Bandung"
	updated, err := svc.UpdateProfile(ctx,
		service.CustomerIdentity{CustomerID: registered.Customer.ID},
		service.UpdateProfileInput{Kota: &kota})
	if err != nil || updated.Kota != "Bandung" {
		t.Fatalf("update: %v %+v", err, updated)
	}
	// Riwayat booking (issue #28): hanya milik pelanggan sesi, urut terbaru,
	// booking pelanggan lain dan tanpa customer_id tidak ikut.
	var bizID, svcID string
	if err := pool.QueryRow(ctx, `INSERT INTO businesses
		(slug, nama_usaha, alamat, no_wa, jam_buka, jam_tutup)
		VALUES ('barber-a', 'Barber A', 'Jl. A', '6281234567890', '09:00', '20:00')
		RETURNING id::text`).Scan(&bizID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO services
		(business_id, nama_layanan, harga, durasi_menit)
		VALUES ($1, 'Potong', 20000, 30) RETURNING id::text`, bizID).Scan(&svcID); err != nil {
		t.Fatal(err)
	}
	if err := svc.Register(ctx, service.RegisterInput{
		Nama: "Budi", Email: "budi@example.com", Password: "password-kuat",
	}); err != nil {
		t.Fatal(err)
	}
	other, err := svc.Login(ctx, "budi@example.com", "password-kuat")
	if err != nil {
		t.Fatal(err)
	}
	insert := func(code, tanggal, jam string, customerID *string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO bookings
			(business_id, service_id, kode_booking, nama_pelanggan, no_wa,
			 tanggal, jam_mulai, jam_selesai, status, sumber, customer_id)
			VALUES ($1, $2, $3, 'Sari', '6281234567890', $4, $5,
			        ($5::time + interval '30 minutes'), 'menunggu', 'online', $6)`,
			bizID, svcID, code, tanggal, jam, customerID); err != nil {
			t.Fatal(err)
		}
	}
	insert("INV-OLD001", "2026-12-20", "10:00", &registered.Customer.ID)
	insert("INV-NEW001", "2026-12-28", "10:00", &registered.Customer.ID)
	insert("INV-OTH001", "2026-12-29", "10:00", &other.Customer.ID)
	insert("INV-NON001", "2026-12-30", "10:00", nil)
	history, err := svc.ListBookings(ctx,
		service.CustomerIdentity{CustomerID: registered.Customer.ID}, 20, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || history[0].KodeBooking != "INV-NEW001" ||
		history[1].KodeBooking != "INV-OLD001" ||
		history[0].NamaUsaha != "Barber A" || history[0].NamaLayanan != "Potong" {
		t.Fatalf("history = %+v", history)
	}
	if history[0].BusinessSlug != "barber-a" {
		t.Fatalf("business_slug riwayat = %q, want barber-a", history[0].BusinessSlug)
	}
	if history[0].BookingMode != domain.BookingModeTimeSlot || history[0].JumlahTamu != nil ||
		history[0].ExpiresAt != nil || history[0].CancelReason != nil {
		t.Fatalf("field booking riwayat tidak sesuai: %+v", history[0])
	}
	// Linking Google menginvalidasi password lokal lama (anti-squatting):
	// akun menjadi google-only dan login password lama gagal generik.
	repo := repository.NewCustomerRepository(pool)
	linked, err := repo.LinkGoogle(ctx, registered.Customer.ID, "google-sub-sari")
	if err != nil {
		t.Fatal(err)
	}
	if linked.Provider != "google" || linked.PasswordHash != nil ||
		linked.GoogleSub == nil || *linked.GoogleSub != "google-sub-sari" {
		t.Fatalf("linked = %+v", linked)
	}
	if _, err := svc.Login(ctx, "sari@example.com", "password-kuat"); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("login password lama setelah linking: err = %v", err)
	}
	// bookings.customer_id ada dan nullable.
	var customerID *string
	if err := pool.QueryRow(ctx, `SELECT customer_id::text FROM bookings LIMIT 1`).Scan(&customerID); err != nil &&
		err.Error() != "no rows in result set" {
		t.Fatalf("kolom bookings.customer_id: %v", err)
	}
}
