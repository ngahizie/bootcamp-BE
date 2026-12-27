package database_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	bizAID  = "11111111-1111-1111-1111-111111111111"
	bizBID  = "22222222-2222-2222-2222-222222222222"
	svcAID  = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	svcBID  = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
	migUp   = "../../migrations/000001_init_schema.up.sql"
	migDown = "../../migrations/000001_init_schema.down.sql"
)

// requireTestDB membaca TEST_DATABASE_URL dan gagal/skip dengan pesan jelas bila tidak diset.
func requireTestDB(t *testing.T) string {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	return url
}

// openMigrationTx membuka koneksi tes, memastikan ekstensi tersedia, lalu membuat schema
// sementara di dalam transaksi. Semua perubahan di-rollback pada akhir tes sehingga
// tidak ada objek permanen yang tertinggal di database tes.
func openMigrationTx(t *testing.T, sqlPaths ...string) pgx.Tx {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, requireTestDB(t))
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })

	if _, err := conn.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS "pgcrypto"`); err != nil {
		t.Fatalf("ensure pgcrypto: %v", err)
	}
	if _, err := conn.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS "btree_gist"`); err != nil {
		t.Fatalf("ensure btree_gist: %v", err)
	}

	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin transaction: %v", err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })

	schema := fmt.Sprintf("test_mig_%d", time.Now().UnixNano())
	if _, err := tx.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create test schema: %v", err)
	}
	if _, err := tx.Exec(ctx, "SET LOCAL search_path TO "+schema+", public"); err != nil {
		t.Fatalf("set search_path: %v", err)
	}

	for _, path := range sqlPaths {
		execSQLFile(t, tx, path)
	}
	return tx
}

// execSQLFile menjalankan file SQL multi-statement melalui simple protocol pada koneksi transaksi aktif.
func execSQLFile(t *testing.T, tx pgx.Tx, path string) {
	t.Helper()
	content, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	ctx := context.Background()
	results, err := tx.Conn().PgConn().Exec(ctx, string(content)).ReadAll()
	if err != nil {
		t.Fatalf("execute %s: %v", path, err)
	}
	for _, result := range results {
		if result.Err != nil {
			t.Fatalf("execute %s: %v", path, result.Err)
		}
	}
}

// execOK menjalankan query yang diharapkan sukses di dalam transaksi tes.
func execOK(t *testing.T, tx pgx.Tx, sql string, args ...any) {
	t.Helper()
	if _, err := tx.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("expected success for %q: %v", sql, err)
	}
}

// expectSQLState menjalankan query di dalam savepoint dan memastikan gagal dengan SQLSTATE tertentu.
// Savepoint di-rollback sehingga transaksi luar tetap dapat dipakai untuk asersi berikutnya.
func expectSQLState(t *testing.T, tx pgx.Tx, wantCode string, sql string, args ...any) {
	t.Helper()
	ctx := context.Background()
	sp, err := tx.Begin(ctx)
	if err != nil {
		t.Fatalf("begin savepoint: %v", err)
	}
	_, execErr := sp.Exec(ctx, sql, args...)
	if execErr == nil {
		_ = sp.Rollback(ctx)
		t.Fatalf("expected SQLSTATE %s, but query succeeded: %s", wantCode, sql)
	}
	_ = sp.Rollback(ctx)

	var pgErr *pgconn.PgError
	if !errors.As(execErr, &pgErr) {
		t.Fatalf("expected PostgreSQL error %s, got %T: %v", wantCode, execErr, execErr)
	}
	if pgErr.Code != wantCode {
		t.Fatalf("SQLSTATE = %s (%s), want %s", pgErr.Code, pgErr.Message, wantCode)
	}
}

func seedReferenceRows(t *testing.T, tx pgx.Tx) {
	t.Helper()
	execOK(t, tx, `
		INSERT INTO businesses (id, slug, nama_usaha, alamat, no_wa, jam_buka, jam_tutup,
			jam_istirahat_mulai, jam_istirahat_selesai)
		VALUES
			($1, 'biz-a', 'Biz A', 'Alamat A', '6281234567890', '09:00', '20:00', '12:00', '13:00'),
			($2, 'biz-b', 'Biz B', 'Alamat B', '6281234567891', '09:00', '20:00', '12:00', '13:00')
	`, bizAID, bizBID)
	execOK(t, tx, `
		INSERT INTO services (id, business_id, nama_layanan, harga, durasi_menit)
		VALUES
			($1, $2, 'Potong Rambut', 35000, 30),
			($3, $4, 'Cukur Jenggot', 25000, 30)
	`, svcAID, bizAID, svcBID, bizBID)
}

const insertBookingSQL = `
	INSERT INTO bookings (business_id, service_id, kode_booking, nama_pelanggan, no_wa,
		tanggal, jam_mulai, jam_selesai, status, sumber)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
`

func TestMigration001_ConstraintsAndExclusion(t *testing.T) {
	tx := openMigrationTx(t, migUp)
	seedReferenceRows(t, tx)

	booking := func(businessID, serviceID, code, name string, wa any, date, start, end, status, source string) []any {
		return []any{businessID, serviceID, code, name, wa, date, start, end, status, source}
	}

	// Booking bersebelahan [10:00,10:30) dan [10:30,11:00) harus diterima.
	execOK(t, tx, insertBookingSQL, booking(bizAID, svcAID, "INV-AAAAAA", "Budi Santoso", "6281234567890", "2026-12-24", "10:00", "10:30", "menunggu", "online")...)
	execOK(t, tx, insertBookingSQL, booking(bizAID, svcAID, "INV-BBBBBB", "Siti Aminah", "6281234567891", "2026-12-24", "10:30", "11:00", "menunggu", "online")...)

	// Overlap pada tenant & tanggal sama harus ditolak exclusion constraint.
	expectSQLState(t, tx, "23P01", insertBookingSQL,
		booking(bizAID, svcAID, "INV-CCCCCC", "Overlap Test", "6281234567892", "2026-12-24", "10:15", "10:45", "menunggu", "online")...)

	// Tenant berbeda pada tanggal & jam yang sama boleh.
	execOK(t, tx, insertBookingSQL, booking(bizBID, svcBID, "INV-DDDDDD", "Tenant B", "6281234567893", "2026-12-24", "10:00", "10:30", "menunggu", "online")...)

	// Tenant sama, tanggal berbeda pada jam yang sama boleh.
	execOK(t, tx, insertBookingSQL, booking(bizAID, svcAID, "INV-EEEEEE", "Tanggal Beda", "6281234567894", "2026-12-25", "10:00", "10:30", "menunggu", "online")...)

	// Composite FK: booking tenant B memakai layanan tenant A ditolak.
	expectSQLState(t, tx, "23503", insertBookingSQL,
		booking(bizBID, svcAID, "INV-FFFFFF", "Cross Tenant", "6281234567895", "2026-12-24", "14:00", "14:30", "menunggu", "online")...)

	// Online tanpa no_wa ditolak; walk-in tanpa no_wa diterima.
	expectSQLState(t, tx, "23514", insertBookingSQL,
		booking(bizAID, svcAID, "INV-GGGGGG", "Online No WA", nil, "2026-12-24", "15:00", "15:30", "menunggu", "online")...)
	execOK(t, tx, insertBookingSQL, booking(bizAID, svcAID, "INV-HHHHHH", "Walk In", nil, "2026-12-24", "15:00", "15:30", "menunggu", "walk_in")...)

	// Format WA tidak valid, nama terlalu pendek, catatan terlalu panjang, jam terbalik, status/sumber invalid.
	expectSQLState(t, tx, "23514", insertBookingSQL,
		booking(bizAID, svcAID, "INV-IIIIII", "WA Invalid", "081234567890", "2026-12-24", "16:00", "16:30", "menunggu", "online")...)
	expectSQLState(t, tx, "23514", insertBookingSQL,
		booking(bizAID, svcAID, "INV-JJJJJJ", " A ", "6281234567896", "2026-12-24", "16:00", "16:30", "menunggu", "online")...)
	expectSQLState(t, tx, "23514", `
		INSERT INTO bookings (business_id, service_id, kode_booking, nama_pelanggan, no_wa,
			catatan, tanggal, jam_mulai, jam_selesai)
		VALUES ($1, $2, 'INV-KKKKKK', 'Catatan Panjang', '6281234567896', $3, '2026-12-24', '16:00', '16:30')
	`, bizAID, svcAID, strings.Repeat("a", 251))
	expectSQLState(t, tx, "23514", insertBookingSQL,
		booking(bizAID, svcAID, "INV-LLLLLL", "Jam Terbalik", "6281234567896", "2026-12-24", "16:30", "16:00", "menunggu", "online")...)
	expectSQLState(t, tx, "23514", insertBookingSQL,
		booking(bizAID, svcAID, "INV-MMMMMM", "Status Invalid", "6281234567896", "2026-12-24", "16:00", "16:30", "dibatalkan", "online")...)

	// Kode booking unik global.
	expectSQLState(t, tx, "23505", insertBookingSQL,
		booking(bizAID, svcAID, "INV-AAAAAA", "Duplikat Kode", "6281234567897", "2026-12-24", "16:00", "16:30", "menunggu", "online")...)

	// Hari libur rutin/khusus: duplikat & weekday di luar 0..6 ditolak.
	execOK(t, tx, `INSERT INTO business_weekly_holidays (business_id, weekday) VALUES ($1, 1)`, bizAID)
	expectSQLState(t, tx, "23505", `INSERT INTO business_weekly_holidays (business_id, weekday) VALUES ($1, 1)`, bizAID)
	expectSQLState(t, tx, "23514", `INSERT INTO business_weekly_holidays (business_id, weekday) VALUES ($1, 7)`, bizAID)
	execOK(t, tx, `INSERT INTO business_special_holidays (business_id, holiday_date) VALUES ($1, '2026-12-25')`, bizAID)
	expectSQLState(t, tx, "23505", `INSERT INTO business_special_holidays (business_id, holiday_date) VALUES ($1, '2026-12-25')`, bizAID)

	// Constraint jam usaha, istirahat, dan format WA usaha.
	const insertBusinessSQL = `
		INSERT INTO businesses (slug, nama_usaha, alamat, no_wa, jam_buka, jam_tutup, jam_istirahat_mulai, jam_istirahat_selesai)
		VALUES ($1, 'Usaha Uji', 'Alamat', $2, $3, $4, $5, $6)
	`
	expectSQLState(t, tx, "23514", insertBusinessSQL, "hours-bad", "6281234567890", "20:00", "09:00", nil, nil)
	expectSQLState(t, tx, "23514", insertBusinessSQL, "break-half", "6281234567890", "09:00", "20:00", "12:00", nil)
	expectSQLState(t, tx, "23514", insertBusinessSQL, "break-outside", "6281234567890", "09:00", "20:00", "19:30", "20:30")
	expectSQLState(t, tx, "23514", insertBusinessSQL, "wa-bad", "081234567890", "09:00", "20:00", nil, nil)

	// Constraint layanan.
	const insertServiceSQL = `
		INSERT INTO services (business_id, nama_layanan, harga, durasi_menit) VALUES ($1, 'Layanan', $2, $3)
	`
	expectSQLState(t, tx, "23514", insertServiceSQL, bizAID, -1, 30)
	expectSQLState(t, tx, "23514", insertServiceSQL, bizAID, 100000001, 30)
	expectSQLState(t, tx, "23514", insertServiceSQL, bizAID, 10000, 7)
	expectSQLState(t, tx, "23514", insertServiceSQL, bizAID, 10000, 481)

	// Pembatalan dan penyelesaian melepas slot (partial exclusion hanya status aktif).
	execOK(t, tx, `UPDATE bookings SET status = 'batal' WHERE kode_booking = 'INV-AAAAAA'`)
	execOK(t, tx, insertBookingSQL, booking(bizAID, svcAID, "INV-NNNNNN", "After Cancel", "6281234567898", "2026-12-24", "10:00", "10:30", "menunggu", "online")...)

	execOK(t, tx, `UPDATE bookings SET status = 'selesai' WHERE kode_booking = 'INV-BBBBBB'`)
	execOK(t, tx, insertBookingSQL, booking(bizAID, svcAID, "INV-OOOOOO", "After Done", "6281234567899", "2026-12-24", "10:30", "11:00", "menunggu", "online")...)

	// Dua booking non-aktif pada slot yang sama tetap boleh (riwayat).
	execOK(t, tx, insertBookingSQL, booking(bizAID, svcAID, "INV-PPPPPP", "History Selesai", "6281234567800", "2026-12-24", "17:00", "17:30", "selesai", "online")...)
	execOK(t, tx, insertBookingSQL, booking(bizAID, svcAID, "INV-QQQQQQ", "History Batal", "6281234567801", "2026-12-24", "17:00", "17:30", "batal", "online")...)

	var activeCount int
	if err := tx.QueryRow(context.Background(), `
		SELECT count(*) FROM bookings
		WHERE business_id = $1 AND tanggal = '2026-12-24'
			AND status IN ('menunggu', 'sedang_dilayani')
			AND slot_range && int4range(600, 630, '[)')
	`, bizAID).Scan(&activeCount); err != nil {
		t.Fatalf("count active slot: %v", err)
	}
	if activeCount != 1 {
		t.Fatalf("active bookings pada slot 10:00-10:30 = %d, want 1", activeCount)
	}
}

func TestMigration001_DownRemovesTables(t *testing.T) {
	tx := openMigrationTx(t, migUp)
	execSQLFile(t, tx, migDown)

	for _, table := range []string{"bookings", "business_special_holidays", "business_weekly_holidays", "services", "users", "businesses"} {
		var exists *string
		if err := tx.QueryRow(context.Background(), `SELECT to_regclass(current_schema() || '.' || $1)::text`, table).Scan(&exists); err != nil {
			t.Fatalf("check table %s: %v", table, err)
		}
		if exists != nil {
			t.Fatalf("table %s masih ada setelah down migration", table)
		}
	}
}

// TestMigrationNormalization_UpDownUp membuktikan issue #40 sekaligus
// transisi database versi 4: baseline main 000001+000002+000004 diterapkan
// dulu (tanpa 000003), lalu 000005-000008 menyusul lurus, backfill
// image_url kosong/spasi, constraint negatif, lalu siklus down
// (000008..000004) dan up lagi dalam schema uji terpisah.
func TestMigrationNormalization_UpDownUp(t *testing.T) {
	ups := []string{
		migUp,
		"../../migrations/000002_business_directory.up.sql",
		"../../migrations/000004_customers.up.sql",
		"../../migrations/000005_business_photos_breaks_status_and_duration.up.sql",
		"../../migrations/000006_db_triggers_constraints_and_rls.up.sql",
		"../../migrations/000007_customers_hardening.up.sql",
		"../../migrations/000008_business_categories_and_directory_normalization.up.sql",
		"../../migrations/000009_table_capacity_and_auto_cancel.up.sql",
	}
	downs := []string{
		"../../migrations/000009_table_capacity_and_auto_cancel.down.sql",
		"../../migrations/000008_business_categories_and_directory_normalization.down.sql",
		"../../migrations/000007_customers_hardening.down.sql",
		"../../migrations/000006_db_triggers_constraints_and_rls.down.sql",
		"../../migrations/000005_business_photos_breaks_status_and_duration.down.sql",
		"../../migrations/000004_customers.down.sql",
	}
	// Baseline main versi 4 dulu (000001+000002+000004), seed image_url
	// kosong/spasi/valid, baru 000005-000008 menyusul.
	tx := openMigrationTx(t, ups[0], ups[1], ups[2])
	ctx := context.Background()
	execOK(t, tx, `
		INSERT INTO businesses (id, slug, nama_usaha, alamat, no_wa, jam_buka, jam_tutup,
			jam_istirahat_mulai, jam_istirahat_selesai, image_url)
		VALUES
			($1, 'biz-a', 'Biz A', 'Alamat A', '6281234567890', '09:00', '20:00', '12:00', '13:00', ''),
			($2, 'biz-b', 'Biz B', 'Alamat B', '6281234567891', '09:00', '20:00', '12:00', '13:00', '   ')
	`, bizAID, bizBID)
	execOK(t, tx, `
		INSERT INTO services (id, business_id, nama_layanan, harga, durasi_menit)
		VALUES
			($1, $2, 'Potong Rambut', 35000, 30),
			($3, $4, 'Cukur Jenggot', 25000, 30)
	`, svcAID, bizAID, svcBID, bizBID)
	for _, path := range ups[3:] {
		execSQLFile(t, tx, path)
	}
	// Backfill: kosong/spasi menjadi NULL, bukan gagal CHECK 23514.
	var fotoNull int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM businesses WHERE foto_utama IS NULL`).Scan(&fotoNull); err != nil || fotoNull != 2 {
		t.Fatalf("foto_utama NULL setelah backfill = %d, err %v; want 2", fotoNull, err)
	}

	// Seed kategori baku + FK menolak kategori bebas.
	var categories int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM business_categories`).Scan(&categories); err != nil || categories != 3 {
		t.Fatalf("business_categories = %d, err %v; want 3", categories, err)
	}
	execOK(t, tx, `UPDATE businesses SET category = 'health', foto_utama = 'https://img.example/a.jpg' WHERE id = $1`, bizAID)
	expectSQLState(t, tx, "23503", `UPDATE businesses SET category = 'kategori-ngawur' WHERE id = $1`, bizAID)

	// Foto maks urutan 6 dan unik per usaha.
	execOK(t, tx, `INSERT INTO business_photos (business_id, url, sort_order) VALUES ($1, 'https://img.example/1.jpg', 1)`, bizAID)
	expectSQLState(t, tx, "23514", `INSERT INTO business_photos (business_id, url, sort_order) VALUES ($1, 'https://img.example/7.jpg', 7)`, bizAID)
	expectSQLState(t, tx, "23505", `INSERT INTO business_photos (business_id, url, sort_order) VALUES ($1, 'https://img.example/dup.jpg', 1)`, bizAID)

	// Jeda tambahan tidak boleh tumpang tindih pada usaha yang sama.
	execOK(t, tx, `INSERT INTO business_break_windows (business_id, jam_mulai, jam_selesai) VALUES ($1, '15:00', '15:30')`, bizAID)
	expectSQLState(t, tx, "23P01", `INSERT INTO business_break_windows (business_id, jam_mulai, jam_selesai) VALUES ($1, '15:15', '15:45')`, bizAID)
	execOK(t, tx, `INSERT INTO business_break_windows (business_id, jam_mulai, jam_selesai) VALUES ($1, '15:15', '15:45')`, bizBID)

	// Durasi fleksibel 13 menit diterima, 0 ditolak.
	execOK(t, tx, `INSERT INTO services (business_id, nama_layanan, harga, durasi_menit) VALUES ($1, 'Express', 10000, 13)`, bizAID)
	expectSQLState(t, tx, "23514", `INSERT INTO services (business_id, nama_layanan, harga, durasi_menit) VALUES ($1, 'Nol', 10000, 0)`, bizAID)

	// Status open tidak boleh membawa tanggal tutup.
	expectSQLState(t, tx, "23514", `UPDATE businesses SET tutup_sampai_tanggal = '2026-12-31' WHERE id = $1`, bizAID)
	execOK(t, tx, `UPDATE businesses SET status_toko = 'closed', tutup_sampai_tanggal = '2026-12-31' WHERE id = $1`, bizAID)

	// Customers main (000004): local wajib password, telepon opsional;
	// google wajib google_sub; avatar_url dari 000007 tersedia.
	execOK(t, tx, `INSERT INTO customers (nama, email, telepon, password_hash) VALUES ('Budi Santoso', 'budi@example.com', '6281234567890', 'hash')`)
	execOK(t, tx, `INSERT INTO customers (nama, email, provider, google_sub, avatar_url) VALUES ('Siti Aminah', 'siti@example.com', 'google', 'sub-123', 'https://img.example/avatar.jpg')`)
	execOK(t, tx, `INSERT INTO customers (nama, email, password_hash) VALUES ('Tanpa Telepon', 'x@example.com', 'hash')`)
	expectSQLState(t, tx, "23514", `INSERT INTO customers (nama, email, provider) VALUES ('Tanpa Sub', 'y@example.com', 'google')`)
	expectSQLState(t, tx, "23514", `INSERT INTO customers (nama, email) VALUES ('Tanpa Password', 'z@example.com')`)

	// Trigger updated_at + RLS aktif di semua tabel.
	var rlsCount int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema() AND c.relrowsecurity`).Scan(&rlsCount); err != nil || rlsCount != 10 {
		t.Fatalf("tabel RLS = %d, err %v; want 10", rlsCount, err)
	}

	// Down 000008..000004 lalu up lagi harus bersih. Layanan 13 menit
	// dihapus dulu karena down 000005 memulihkan kelipatan 5.
	execOK(t, tx, `DELETE FROM services WHERE durasi_menit = 13`)
	for _, path := range downs {
		execSQLFile(t, tx, path)
	}
	// Up ulang dari 000004 (downs ikut menurunkan customers).
	for _, path := range ups[2:] {
		execSQLFile(t, tx, path)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM business_categories`).Scan(&categories); err != nil || categories != 3 {
		t.Fatalf("setelah up ulang business_categories = %d, err %v; want 3", categories, err)
	}
}
