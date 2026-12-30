package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestIsProductionEnv(t *testing.T) {
	for _, value := range []string{"production", " Production ", "PRODUCTION"} {
		if !isProductionEnv(value) {
			t.Errorf("isProductionEnv(%q) = false, want true", value)
		}
	}
	for _, value := range []string{"", "development", "test", "staging", "productionx"} {
		if isProductionEnv(value) {
			t.Errorf("isProductionEnv(%q) = true, want false", value)
		}
	}
}

// TestRunRejectsProductionBeforeConnecting memastikan APP_ENV=production
// ditolak sebelum koneksi DB dibuka (DATABASE_URL sengaja tidak valid).
func TestRunRejectsProductionBeforeConnecting(t *testing.T) {
	env := map[string]string{
		"APP_ENV":      "production",
		"DATABASE_URL": "postgres://tidak-ada:tidak-ada@127.0.0.1:1/tidak_ada?sslmode=disable",
	}
	err := run(context.Background(), func(key string) string { return env[key] })
	if !errors.Is(err, errProductionEnv) {
		t.Fatalf("err = %v, want errProductionEnv", err)
	}
	if strings.Contains(err.Error(), "connect") {
		t.Errorf("error production tidak boleh mencoba koneksi: %v", err)
	}
}

func TestRunRequiresDatabaseURL(t *testing.T) {
	err := run(context.Background(), func(key string) string {
		if key == "APP_ENV" {
			return "development"
		}
		return ""
	})
	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("err = %v, want DATABASE_URL required", err)
	}
}

// TestDemoBookingsRespectHolidayAndClock memeriksa jadwal booking contoh:
// tidak pernah jatuh pada Senin (libur rutin), tanggal hari ini/besok/lusa
// berurutan, jam tidak beririsan untuk usaha & tanggal yang sama, tidak
// memotong jam istirahat, dan status booking hari ini mengikuti jam sekarang.
func TestDemoBookingsRespectHolidayAndClock(t *testing.T) {
	custLocal, custGoogle := "cust-local", "cust-google"
	cases := []struct {
		name          string
		now           time.Time
		wantToday     string // tanggal WIB hari ini
		wantStatus235 string
	}{
		{"Minggu pagi", time.Date(2026, 12, 27, 8, 0, 0, 0, wib), "2026-12-27", "menunggu"},
		{"Minggu siang", time.Date(2026, 12, 27, 14, 10, 0, 0, wib), "2026-12-27", "sedang_dilayani"},
		{"Minggu malam", time.Date(2026, 12, 27, 20, 0, 0, 0, wib), "2026-12-27", "selesai"},
		{"Senin (libur rutin)", time.Date(2026, 12, 28, 10, 0, 0, 0, wib), "2026-12-28", "menunggu"},
		{"UTC masih hari sebelumnya", time.Date(2026, 12, 27, 18, 30, 0, 0, time.UTC), "2026-12-28", "menunggu"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bookings := demoBookings(tc.now, &custLocal, &custGoogle)
			if len(bookings) != len(demoBookingCodes) {
				t.Fatalf("jumlah booking = %d, want %d", len(bookings), len(demoBookingCodes))
			}
			byCode := map[string]demoBooking{}
			for _, b := range bookings {
				byCode[b.code] = b
				parsed, err := time.ParseInLocation("2006-01-02", b.date, wib)
				if err != nil {
					t.Fatalf("tanggal booking %s invalid: %v", b.code, err)
				}
				if parsed.Weekday() == closedWeekday {
					t.Errorf("booking %s jatuh pada Senin (libur rutin): %s", b.code, b.date)
				}
			}
			if got := byCode["INV-DEM235"]; got.date != tc.wantToday && tc.wantToday != "2026-12-28" {
				t.Errorf("INV-DEM235 tanggal = %s, want hari ini %s", got.date, tc.wantToday)
			}
			if got := byCode["INV-DEM235"]; tc.now.In(wib).Format("2006-01-02") == tc.wantToday &&
				!strings.HasPrefix(tc.name, "Senin") && !strings.HasPrefix(tc.name, "UTC") {
				if got.status != tc.wantStatus235 {
					t.Errorf("INV-DEM235 status = %q, want %q", got.status, tc.wantStatus235)
				}
			}
			// Senin libur: booking "hari ini" bergeser ke Selasa dan berstatus menunggu.
			if tc.wantToday == "2026-12-28" {
				if got := byCode["INV-DEM235"]; got.date != "2026-12-29" || got.status != "menunggu" {
					t.Errorf("Senin: INV-DEM235 = %s/%s, want 2026-12-29/menunggu", got.date, got.status)
				}
			}
			// Tanggal hari ini < besok < lusa untuk booking utama.
			d0 := byCode["INV-DEM235"].date
			d1 := byCode["INV-DEM234"].date
			d2 := byCode["INV-DEM237"].date
			if !(d0 < d1 && d1 < d2) {
				t.Errorf("urutan tanggal demo harus naik: %s, %s, %s", d0, d1, d2)
			}
			if byCode["INV-DEM236"].date >= d0 {
				t.Errorf("INV-DEM236 (selesai) harus di tanggal lampau: %s >= %s", byCode["INV-DEM236"].date, d0)
			}
			// Tidak ada dua booking aktif yang beririsan pada usaha+tanggal sama.
			active := map[string][]demoBooking{}
			for _, b := range bookings {
				if b.status == "batal" || b.status == "selesai" {
					continue
				}
				key := b.slug + "|" + b.date
				for _, other := range active[key] {
					if other.start < b.end && b.start < other.end {
						t.Errorf("booking %s (%s-%s) beririsan dengan %s (%s-%s) pada %s",
							b.code, b.start, b.end, other.code, other.start, other.end, key)
					}
				}
				active[key] = append(active[key], b)
			}
		})
	}
}

func testDatabaseURL(t *testing.T) string {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("test_seed_%d", time.Now().UnixNano())
	poolCfg, err := pgxpool.ParseConfig(raw)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	poolCfg.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		t.Fatalf("connect test db: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	migrations, err := filepath.Glob("../../migrations/*.up.sql")
	if err != nil || len(migrations) == 0 {
		t.Fatalf("glob migrations: %v", err)
	}
	sort.Strings(migrations)
	for _, path := range migrations {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read migration %s: %v", path, err)
		}
		if _, err := pool.Exec(ctx, string(content)); err != nil {
			t.Fatalf("run migration %s: %v", path, err)
		}
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	query := parsed.Query()
	query.Set("options", "-csearch_path="+schema+",public")
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

// TestSeedDemoIdempotent menjalankan seeder dua kali terhadap PostgreSQL nyata
// (schema sementara berisi seluruh migrasi): tidak error, jumlah baris tiap
// tabel tidak berlipat, booking demo tetap 5 dan tidak melanggar exclusion,
// serta APP_ENV=production ditolak tanpa menulis apa pun.
func TestSeedDemoIdempotent(t *testing.T) {
	dsn := testDatabaseURL(t)
	ctx := context.Background()
	env := map[string]string{"APP_ENV": "development", "DATABASE_URL": dsn}
	getenv := func(key string) string { return env[key] }

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect schema: %v", err)
	}
	defer pool.Close()

	tables := []string{
		"businesses", "users", "services", "business_photos", "business_break_windows",
		"business_weekly_holidays", "customers", "bookings",
	}
	countAll := func() map[string]int {
		counts := map[string]int{}
		for _, table := range tables {
			var count int
			if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil {
				t.Fatalf("count %s: %v", table, err)
			}
			counts[table] = count
		}
		return counts
	}

	if err := run(ctx, getenv); err != nil {
		t.Fatalf("seed pertama: %v", err)
	}
	first := countAll()
	if first["businesses"] != 3 || first["users"] != 3 || first["customers"] != 2 ||
		first["bookings"] != 5 || first["business_photos"] != 3 || first["business_weekly_holidays"] != 3 {
		t.Fatalf("jumlah baris seed pertama tidak sesuai: %v", first)
	}

	if err := run(ctx, getenv); err != nil {
		t.Fatalf("seed kedua: %v", err)
	}
	second := countAll()
	for _, table := range tables {
		if first[table] != second[table] {
			t.Errorf("tabel %s berlipat: %d -> %d", table, first[table], second[table])
		}
	}

	// Booking demo: 5 kode tetap, tanggal tidak jatuh di Senin, status valid.
	rows, err := pool.Query(ctx, `
		SELECT kode_booking, tanggal::text, status FROM bookings
		WHERE kode_booking = ANY($1) ORDER BY kode_booking`, demoBookingCodes)
	if err != nil {
		t.Fatalf("query demo bookings: %v", err)
	}
	seen := 0
	for rows.Next() {
		var code, date, status string
		if err := rows.Scan(&code, &date, &status); err != nil {
			t.Fatalf("scan demo booking: %v", err)
		}
		seen++
		parsed, err := time.ParseInLocation("2006-01-02", date, wib)
		if err != nil || parsed.Weekday() == closedWeekday {
			t.Errorf("booking %s tanggal %s tidak valid/hari libur", code, date)
		}
		switch status {
		case "menunggu", "sedang_dilayani", "selesai", "batal":
		default:
			t.Errorf("booking %s status tidak dikenal: %q", code, status)
		}
	}
	rows.Close()
	if seen != len(demoBookingCodes) {
		t.Errorf("booking demo ditemukan %d, want %d", seen, len(demoBookingCodes))
	}

	// Password admin tersimpan sebagai hash Argon2id, bukan plaintext.
	var hash string
	if err := pool.QueryRow(ctx,
		`SELECT password_hash FROM users WHERE email = 'barber@demo.id'`).Scan(&hash); err != nil {
		t.Fatalf("query admin hash: %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$") || strings.Contains(hash, demoPassword) {
		t.Errorf("password admin harus hash Argon2id, dapat %q", hash)
	}

	// APP_ENV=production ditolak dan tidak menulis apa pun.
	env["APP_ENV"] = "production"
	if err := run(ctx, getenv); !errors.Is(err, errProductionEnv) {
		t.Fatalf("seed production err = %v, want errProductionEnv", err)
	}
	if after := countAll(); after["bookings"] != second["bookings"] || after["businesses"] != second["businesses"] {
		t.Errorf("seed production mengubah data: %v -> %v", second, after)
	}
}

// TestSeedDemoMigratesLegacyAccounts memastikan seed di atas data demo lama
// (email panjang) memigrasikan akun ke email pendek tanpa ganda dan tanpa
// konflik telepon/google_sub, termasuk saat akun pendek sudah ada.
func TestSeedDemoMigratesLegacyAccounts(t *testing.T) {
	dsn := testDatabaseURL(t)
	ctx := context.Background()
	env := map[string]string{"APP_ENV": "development", "DATABASE_URL": dsn}
	getenv := func(key string) string { return env[key] }
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect schema: %v", err)
	}
	defer pool.Close()

	if err := run(ctx, getenv); err != nil {
		t.Fatalf("seed awal: %v", err)
	}
	// Simulasikan database lama: kembalikan email ke versi panjang.
	for short, legacy := range map[string]string{
		"barber@demo.id": "demo.barber@siram.demo", "klinik@demo.id": "demo.klinik@siram.demo",
		"kafe@demo.id": "demo.kafe@siram.demo",
	} {
		if _, err := pool.Exec(ctx, `UPDATE users SET email=$2 WHERE email=$1`, short, legacy); err != nil {
			t.Fatalf("simulasi admin lama %s: %v", legacy, err)
		}
	}
	for short, legacy := range map[string]string{
		"pelanggan@demo.id": "demo.pelanggan@siram.demo", "google@demo.id": "demo.google@siram.demo",
	} {
		if _, err := pool.Exec(ctx, `UPDATE customers SET email=$2 WHERE email=$1`, short, legacy); err != nil {
			t.Fatalf("simulasi pelanggan lama %s: %v", legacy, err)
		}
	}
	// Akun pendek pelanggan juga sudah ada (kasus live) dengan telepon lain.
	if _, err := pool.Exec(ctx, `INSERT INTO customers (nama,email,telepon,kota,password_hash,provider,needs_profile_completion)
VALUES ('Pelanggan Demo','pelanggan@demo.id','6281200000099','Cianjur','x','local',FALSE)`); err != nil {
		t.Fatalf("simulasi akun pendek: %v", err)
	}

	if err := run(ctx, getenv); err != nil {
		t.Fatalf("seed migrasi: %v", err)
	}
	if err := run(ctx, getenv); err != nil {
		t.Fatalf("seed ulang setelah migrasi: %v", err)
	}
	var legacyUsers, legacyCustomers, users, customers int
	for query, dest := range map[string]*int{
		`SELECT count(*) FROM users WHERE email LIKE '%@siram.demo'`:     &legacyUsers,
		`SELECT count(*) FROM customers WHERE email LIKE '%@siram.demo'`: &legacyCustomers,
		`SELECT count(*) FROM users`:                                     &users,
		`SELECT count(*) FROM customers`:                                 &customers,
	} {
		if err := pool.QueryRow(ctx, query).Scan(dest); err != nil {
			t.Fatalf("count %q: %v", query, err)
		}
	}
	if legacyUsers != 0 || legacyCustomers != 0 || users != 3 || customers != 2 {
		t.Errorf("migrasi tidak bersih: legacyUsers=%d legacyCustomers=%d users=%d customers=%d",
			legacyUsers, legacyCustomers, users, customers)
	}
}
