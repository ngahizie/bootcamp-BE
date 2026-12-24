package repository

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

// TestMapCreateBookingError memastikan SQLSTATE PostgreSQL dipetakan ke error
// domain yang benar tanpa pernah menjadi 500 untuk konflik/validasi.
func TestMapCreateBookingError(t *testing.T) {
	cases := []struct {
		name       string
		pgErr      *pgconn.PgError
		wantErr    error
		wantColl   bool
		wantDetail string
	}{
		{name: "23P01 exclusion", pgErr: &pgconn.PgError{Code: "23P01", ConstraintName: "excl_bookings_no_overlap"}, wantErr: domain.ErrSlotConflict},
		{name: "23505 kode_booking collision", pgErr: &pgconn.PgError{Code: "23505", ConstraintName: "bookings_kode_booking_key"}, wantColl: true},
		{name: "23503 composite fk", pgErr: &pgconn.PgError{Code: "23503", ConstraintName: "fk_bookings_service_business"}, wantErr: domain.ErrNotFound},
		{name: "23514 nama pelanggan", pgErr: &pgconn.PgError{Code: "23514", ConstraintName: "chk_booking_customer_name"}, wantDetail: "nama_pelanggan"},
		{name: "23514 catatan", pgErr: &pgconn.PgError{Code: "23514", ConstraintName: "chk_booking_note"}, wantDetail: "catatan"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mapped, collision := mapCreateBookingError(tc.pgErr)
			if collision != tc.wantColl {
				t.Fatalf("collision=%v, want %v", collision, tc.wantColl)
			}
			if tc.wantErr != nil && !errors.Is(mapped, tc.wantErr) {
				t.Fatalf("error %v, want %v", mapped, tc.wantErr)
			}
			if tc.wantDetail != "" {
				var validationErr *domain.ValidationError
				if !errors.As(mapped, &validationErr) {
					t.Fatalf("error %v bukan ValidationError", mapped)
				}
				if _, ok := validationErr.Details[tc.wantDetail]; !ok {
					t.Fatalf("details %v tidak memuat %q", validationErr.Details, tc.wantDetail)
				}
			}
		})
	}
}

// TestBookingRepository_CreateOnlineConstraintMapping membuktikan error
// constraint PostgreSQL nyata (23503 composite FK, 23514 CHECK) dan aturan
// transaksi (overlap, batas WA) dipetakan benar oleh CreateOnline.
func TestBookingRepository_CreateOnlineConstraintMapping(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("test_booking_repo_%d", time.Now().UnixNano())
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

	var businessID, serviceID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO businesses (slug, nama_usaha, alamat, no_wa, jam_buka, jam_tutup)
		VALUES ('usaha-a', 'Usaha A', 'Jl. A', '6281234567890', '09:00', '20:00')
		RETURNING id::text`).Scan(&businessID); err != nil {
		t.Fatalf("seed business: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO services (business_id, nama_layanan, harga, durasi_menit, is_active)
		VALUES ($1, 'Potong Rambut', 35000, 30, true) RETURNING id::text`, businessID).Scan(&serviceID); err != nil {
		t.Fatalf("seed service: %v", err)
	}

	repo := NewBookingRepository(pool)
	date := time.Now().AddDate(0, 0, 7).Format("2006-01-02")
	valid := domain.BookingCreate{
		BusinessID:    businessID,
		ServiceID:     serviceID,
		Tanggal:       date,
		StartMinutes:  600, // 10:00
		EndMinutes:    630, // 10:30
		NamaPelanggan: "Budi Santoso",
		NoWA:          "6281234567890",
	}

	// 23503: layanan tidak ada (composite FK) → ErrNotFound.
	missingService := valid
	missingService.ServiceID = "00000000-0000-0000-0000-000000000000"
	if _, err := repo.CreateOnline(ctx, missingService); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("service tidak ada: error %v, want ErrNotFound", err)
	}

	// 23514: nama di bawah CHECK (1 karakter setelah trim) → ValidationError
	// pada field nama_pelanggan.
	shortName := valid
	shortName.NamaPelanggan = "A"
	var validationErr *domain.ValidationError
	if _, err := repo.CreateOnline(ctx, shortName); !errors.As(err, &validationErr) {
		t.Errorf("nama terlalu pendek: error %v, want ValidationError", err)
	} else if _, ok := validationErr.Details["nama_pelanggan"]; !ok {
		t.Errorf("details %v tidak memuat nama_pelanggan", validationErr.Details)
	}

	// Insert valid lalu slot yang sama → ErrSlotConflict (cek dalam transaksi).
	created, err := repo.CreateOnline(ctx, valid)
	if err != nil {
		t.Fatalf("CreateOnline valid: %v", err)
	}
	if created.KodeBooking == "" || created.Status != domain.BookingStatusPending ||
		created.Sumber != domain.BookingSourceOnline || created.JamSelesai != "10:30" {
		t.Errorf("booking tersimpan tidak sesuai: %+v", created)
	}
	if _, err := repo.CreateOnline(ctx, valid); !errors.Is(err, domain.ErrSlotConflict) {
		t.Errorf("overlap: error %v, want ErrSlotConflict", err)
	}

	// Batas 3 booking aktif per WA: isi slot 10:30 dan 11:00 lalu slot 11:30 ditolak.
	for _, start := range []int{630, 660} {
		next := valid
		next.StartMinutes = start
		next.EndMinutes = start + 30
		if _, err := repo.CreateOnline(ctx, next); err != nil {
			t.Fatalf("CreateOnline slot %d: %v", start, err)
		}
	}
	over := valid
	over.StartMinutes = 690
	over.EndMinutes = 720
	if _, err := repo.CreateOnline(ctx, over); !errors.Is(err, domain.ErrBookingLimit) {
		t.Errorf("batas WA: error %v, want ErrBookingLimit", err)
	}
}
