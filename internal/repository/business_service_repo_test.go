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
)

// setupBusinessServiceSchema membuat schema sementara berisi migrasi awal di
// PostgreSQL nyata (TEST_DATABASE_URL) dan membersihkannya setelah tes.
func setupBusinessServiceSchema(t *testing.T) *pgxpool.Pool {
	t.Helper()
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("test_bizsvc_%d", time.Now().UnixNano())
	poolCfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	poolCfg.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		t.Fatalf("create pool: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	// Seluruh migrasi: repository membaca kolom kategori/booking_mode/
	// total_tables dari migrasi terbaru (issue #43).
	migrations, err := filepath.Glob("../../migrations/*.up.sql")
	if err != nil || len(migrations) == 0 {
		t.Fatalf("glob migrations: %v", err)
	}
	sort.Strings(migrations)
	for _, file := range migrations {
		migration, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read migration %s: %v", file, err)
		}
		if _, err := pool.Exec(ctx, string(migration)); err != nil {
			t.Fatalf("run migration %s: %v", file, err)
		}
	}
	return pool
}

func insertBusiness(t *testing.T, pool *pgxpool.Pool, slug, name string) string {
	t.Helper()
	var id string
	err := pool.QueryRow(context.Background(), `
		INSERT INTO businesses (slug, nama_usaha, alamat, no_wa, jam_buka, jam_tutup,
			jam_istirahat_mulai, jam_istirahat_selesai)
		VALUES ($1, $2, 'Jl. Tes', '6281234567890', '09:00', '20:00', '12:00', '13:00')
		RETURNING id::text`, slug, name).Scan(&id)
	if err != nil {
		t.Fatalf("insert business %s: %v", slug, err)
	}
	return id
}

func insertService(t *testing.T, pool *pgxpool.Pool, businessID, name string, active bool) string {
	t.Helper()
	var id string
	err := pool.QueryRow(context.Background(), `
		INSERT INTO services (business_id, nama_layanan, harga, durasi_menit, is_active)
		VALUES ($1, $2, 35000, 30, $3) RETURNING id::text`, businessID, name, active).Scan(&id)
	if err != nil {
		t.Fatalf("insert service %s: %v", name, err)
	}
	return id
}

// TestBusinessServiceRepository_ProfileSettingsAndTenantIsolation membuktikan
// profil publik, penggantian set hari libur, CRUD layanan, dan isolasi tenant
// terhadap PostgreSQL nyata, termasuk booking historis setelah soft disable.
func TestBusinessServiceRepository_ProfileSettingsAndTenantIsolation(t *testing.T) {
	pool := setupBusinessServiceSchema(t)
	ctx := context.Background()
	businessRepo := repository.NewBusinessRepository(pool)
	serviceRepo := repository.NewServiceRepository(pool)

	businessA := insertBusiness(t, pool, "usaha-a", "Usaha A")
	businessB := insertBusiness(t, pool, "usaha-b", "Usaha B")
	for _, weekday := range []int{6, 1} {
		if _, err := pool.Exec(ctx,
			`INSERT INTO business_weekly_holidays (business_id, weekday) VALUES ($1, $2)`,
			businessA, weekday); err != nil {
			t.Fatalf("insert weekly holiday: %v", err)
		}
	}
	for _, date := range []string{"2026-12-31", "2026-12-25"} {
		if _, err := pool.Exec(ctx,
			`INSERT INTO business_special_holidays (business_id, holiday_date) VALUES ($1, $2::date)`,
			businessA, date); err != nil {
			t.Fatalf("insert special holiday: %v", err)
		}
	}
	activeServiceA := insertService(t, pool, businessA, "Potong Rambut", true)
	inactiveServiceA := insertService(t, pool, businessA, "Layanan Lama", false)
	serviceB := insertService(t, pool, businessB, "Layanan B", true)

	// Profil publik: hari libur terurut, slug asing tidak ditemukan.
	profile, err := businessRepo.GetBySlug(ctx, "usaha-a")
	if err != nil {
		t.Fatalf("get by slug: %v", err)
	}
	if fmt.Sprint(profile.HariLiburRutin) != "[1 6]" ||
		fmt.Sprint(profile.TanggalLiburKhusus) != "[2026-12-25 2026-12-31]" {
		t.Errorf("hari libur tidak terurut: %v %v", profile.HariLiburRutin, profile.TanggalLiburKhusus)
	}
	if profile.JamBuka != "09:00" || profile.JamIstirahatMulai == nil || *profile.JamIstirahatMulai != "12:00" {
		t.Errorf("jam usaha tidak sesuai: %+v", profile)
	}
	if _, err := businessRepo.GetBySlug(ctx, "tidak-ada"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("slug asing err = %v, want ErrNotFound", err)
	}

	// Daftar publik hanya aktif; daftar admin menyertakan nonaktif.
	publicServices, err := serviceRepo.ListByBusiness(ctx, businessA, true)
	if err != nil || len(publicServices) != 1 || publicServices[0].ID != activeServiceA {
		t.Fatalf("layanan publik = %v, err %v", publicServices, err)
	}
	adminServices, err := serviceRepo.ListByBusiness(ctx, businessA, false)
	if err != nil || len(adminServices) != 2 {
		t.Fatalf("layanan admin = %v, err %v", adminServices, err)
	}

	// Booking historis yang merujuk layanan aktif A.
	if _, err := pool.Exec(ctx, `
		INSERT INTO bookings (business_id, service_id, kode_booking, nama_pelanggan,
			no_wa, tanggal, jam_mulai, jam_selesai, status, sumber)
		VALUES ($1, $2, 'INV-TEST01', 'Budi Santoso', '6281234567890',
			'2026-12-28', '10:00', '10:30', 'menunggu', 'online')`,
		businessA, activeServiceA); err != nil {
		t.Fatalf("insert booking: %v", err)
	}

	// Update pengaturan A mengganti seluruh set libur secara atomik.
	updated := profile
	updated.NamaUsaha = "Usaha A Baru"
	updated.JamBuka = "08:00"
	updated.JamIstirahatMulai = nil
	updated.JamIstirahatSelesai = nil
	updated.HariLiburRutin = []int{0}
	updated.TanggalLiburKhusus = []string{"2027-01-01"}
	result, err := businessRepo.UpdateSettings(ctx, updated)
	if err != nil {
		t.Fatalf("update settings: %v", err)
	}
	if result.Slug != "usaha-a" || result.JamIstirahatMulai != nil {
		t.Errorf("hasil update tidak sesuai: %+v", result)
	}
	var oldWeekly, oldSpecial int
	if err := pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM business_weekly_holidays WHERE business_id = $1 AND weekday IN (1, 6)),
		       (SELECT count(*) FROM business_special_holidays WHERE business_id = $1
		        AND holiday_date IN ('2026-12-25', '2026-12-31'))`, businessA).
		Scan(&oldWeekly, &oldSpecial); err != nil {
		t.Fatalf("count old holidays: %v", err)
	}
	if oldWeekly != 0 || oldSpecial != 0 {
		t.Errorf("set libur lama tersisa: weekly %d special %d", oldWeekly, oldSpecial)
	}
	other, err := businessRepo.GetByID(ctx, businessB)
	if err != nil || other.NamaUsaha != "Usaha B" || len(other.HariLiburRutin) != 0 {
		t.Errorf("tenant B ikut berubah: %+v err %v", other, err)
	}
	ghost := updated
	ghost.ID = "99999999-9999-4999-8999-999999999999"
	if _, err := businessRepo.UpdateSettings(ctx, ghost); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("update usaha asing err = %v, want ErrNotFound", err)
	}

	// CRUD layanan + IDOR: tenant B tidak bisa membaca/mengubah layanan A.
	created, err := serviceRepo.Create(ctx, domain.Service{
		BusinessID: businessA, NamaLayanan: "Creambath", Harga: 75000, DurasiMenit: 45, IsActive: true,
	})
	if err != nil || created.ID == "" {
		t.Fatalf("create service: %+v err %v", created, err)
	}
	if _, err := serviceRepo.GetByIDAndBusiness(ctx, created.ID, businessB); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("get lintas tenant err = %v, want ErrNotFound", err)
	}
	crossUpdate := created
	crossUpdate.BusinessID = businessB
	crossUpdate.NamaLayanan = "Dibajak"
	if _, err := serviceRepo.Update(ctx, crossUpdate); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("update lintas tenant err = %v, want ErrNotFound", err)
	}
	if _, err := serviceRepo.ToggleActive(ctx, created.ID, businessB); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("toggle lintas tenant err = %v, want ErrNotFound", err)
	}
	stillMine, err := serviceRepo.GetByIDAndBusiness(ctx, created.ID, businessA)
	if err != nil || stillMine.NamaLayanan != "Creambath" || !stillMine.IsActive {
		t.Errorf("layanan A berubah oleh tenant B: %+v err %v", stillMine, err)
	}
	_ = inactiveServiceA
	_ = serviceB

	// Toggle nonaktif: hilang dari publik, booking historis tetap terbaca.
	toggled, err := serviceRepo.ToggleActive(ctx, activeServiceA, businessA)
	if err != nil || toggled.IsActive {
		t.Fatalf("toggle off: %+v err %v", toggled, err)
	}
	publicServices, err = serviceRepo.ListByBusiness(ctx, businessA, true)
	if err != nil {
		t.Fatalf("list publik setelah toggle: %v", err)
	}
	for _, service := range publicServices {
		if service.ID == activeServiceA {
			t.Error("layanan nonaktif masih muncul di daftar publik")
		}
	}
	var bookedServiceName string
	if err := pool.QueryRow(ctx, `
		SELECT s.nama_layanan FROM bookings b
		JOIN services s ON s.id = b.service_id AND s.business_id = b.business_id
		WHERE b.kode_booking = 'INV-TEST01'`).Scan(&bookedServiceName); err != nil {
		t.Fatalf("booking historis tidak terbaca setelah soft disable: %v", err)
	}
	if bookedServiceName != "Potong Rambut" {
		t.Errorf("nama layanan booking historis = %q", bookedServiceName)
	}
}
