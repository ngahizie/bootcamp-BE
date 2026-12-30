// Command seed mengisi data demo SIRAM yang idempotent: aman dijalankan
// berulang, baris demo diperbarui berdasarkan email/slug/kode tetap.
// Hanya untuk demo/UAT lokal: menolak berjalan saat APP_ENV=production.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

const demoPassword = "demo123"

// errProductionEnv menolak seeder pada APP_ENV=production sebelum koneksi DB
// dibuka sehingga tidak ada baris yang tertulis.
var errProductionEnv = errors.New("seed ditolak: APP_ENV=production (seeder hanya untuk demo/UAT lokal)")

// wib adalah zona waktu hari-hari demo (UTC+7, tanpa DST).
var wib = time.FixedZone("WIB", 7*3600)

// closedWeekday adalah hari libur rutin semua toko demo (Senin).
const closedWeekday = time.Monday

type shop struct {
	slug, name, desc, addr, wa, category, area, foto string
	lat, lng, rating                                 float64
	reviews                                          int
	open, close, breakStart, breakEnd                string
	adminEmail                                       string
	services                                         []svc
}
type svc struct {
	name  string
	price int
	dur   int
}

var shops = []shop{
	{"demo-barber-cianjur", "Demo Barber Cianjur", "Barbershop demo untuk UAT SIRAM.", "Jl. Siliwangi No. 1, Cianjur", "6281200000001", "fashion-style", "Cianjur", "https://images.unsplash.com/photo-1503951914875-452162b0f3f1?w=800", -6.8174, 107.1425, 4.8, 128, "09:00", "21:00", "12:00", "13:00", "barber@demo.id", []svc{{"Potong Rambut", 35000, 30}, {"Potong + Keramas", 50000, 45}, {"Cukur Jenggot", 25000, 20}}},
	{"demo-klinik-sehat", "Demo Klinik Sehat Bandung", "Klinik demo untuk UAT SIRAM.", "Jl. Asia Afrika No. 2, Bandung", "6281200000002", "health", "Bandung", "https://images.unsplash.com/photo-1666214280557-f1b5022eb634?w=800", -6.9219, 107.6071, 4.9, 256, "08:00", "20:00", "12:00", "13:00", "klinik@demo.id", []svc{{"Konsultasi Umum", 75000, 30}, {"Pemeriksaan Gigi", 100000, 45}, {"Fisioterapi", 150000, 60}}},
	{"demo-kafe-senja", "Demo Kafe Senja Cianjur", "Kafe demo untuk UAT SIRAM.", "Jl. HOS Cokroaminoto No. 3, Cianjur", "6281200000003", "restaurant-cafe", "Cianjur", "https://images.unsplash.com/photo-1554118811-1e0d58224f24?w=800", -6.8220, 107.1400, 4.7, 89, "10:00", "22:00", "15:00", "16:00", "kafe@demo.id", []svc{{"Meja Reguler (2 orang)", 0, 60}, {"Meja Keluarga (6 orang)", 0, 90}, {"Ruang Meeting Kecil", 50000, 120}}},
}

// demoBookingCodes adalah kode booking contoh tetap; dihapus lalu disisipkan
// ulang setiap seed agar tanggal relatif (hari ini/besok) selalu segar dan
// jumlah baris tidak berlipat.
var demoBookingCodes = []string{"INV-DEM234", "INV-DEM235", "INV-DEM236", "INV-DEM237", "INV-DEM238"}

// isProductionEnv melaporkan apakah APP_ENV menunjuk production (trim,
// case-insensitive) sehingga seeder wajib menolak berjalan.
func isProductionEnv(value string) bool {
	return strings.EqualFold(strings.TrimSpace(value), "production")
}

func main() {
	_ = godotenv.Load()
	if err := run(context.Background(), os.Getenv); err != nil {
		log.Fatal(err)
	}
	fmt.Println("seed demo selesai: 3 toko, 3 admin, 2 pelanggan, 5 booking")
}

// run memvalidasi environment lalu menjalankan seedDemo terhadap DATABASE_URL.
// Dipisahkan dari main agar bisa diuji tanpa proses eksternal.
func run(ctx context.Context, getenv func(string) string) error {
	if isProductionEnv(getenv("APP_ENV")) {
		return errProductionEnv
	}
	url := strings.TrimSpace(getenv("DATABASE_URL"))
	if url == "" {
		return errors.New("DATABASE_URL is required")
	}
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return fmt.Errorf("parse database url: %w", err)
	}
	// Pooler transaksi Supabase tidak mendukung prepared statement.
	cfg.DefaultQueryExecMode = pgx.QueryExecModeExec
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer conn.Close(ctx)
	return seedDemo(ctx, conn, time.Now())
}

// demoBooking adalah satu booking contoh relatif terhadap hari ini WIB.
type demoBooking struct {
	code, slug, svc, name, wa, status, source string
	date                                      string
	start, end                                string
	customer                                  *string
}

// openDayFrom mencari tanggal >= from (tengah malam WIB) yang bukan hari
// libur rutin (Senin) sehingga booking contoh tidak jatuh di hari tutup.
func openDayFrom(from time.Time) time.Time {
	day := from
	for day.Weekday() == closedWeekday {
		day = day.AddDate(0, 0, 1)
	}
	return day
}

// demoBookings menyusun 5 booking contoh: tanggal dihitung relatif terhadap
// hari ini WIB dan hari-hari buka berikutnya (bukan Senin), jam tidak
// beririsan dan tidak memotong istirahat toko. Booking "hari ini" memakai
// status menunggu/sedang_dilayani/selesai sesuai jam sekarang agar tidak
// mengklaim antrean yang sudah lewat.
func demoBookings(now time.Time, custLocal, custGoogle *string) []demoBooking {
	nowWIB := now.In(wib)
	today := time.Date(nowWIB.Year(), nowWIB.Month(), nowWIB.Day(), 0, 0, 0, 0, wib)
	day0 := openDayFrom(today)
	day1 := openDayFrom(day0.AddDate(0, 0, 1))
	day2 := openDayFrom(day1.AddDate(0, 0, 1))
	prevDay := today.AddDate(0, 0, -1)
	for prevDay.Weekday() == closedWeekday {
		prevDay = prevDay.AddDate(0, 0, -1)
	}

	todayStatus := "menunggu"
	if day0.Equal(today) {
		switch {
		case nowWIB.Before(time.Date(today.Year(), today.Month(), today.Day(), 14, 0, 0, 0, wib)):
			todayStatus = "menunggu"
		case nowWIB.Before(time.Date(today.Year(), today.Month(), today.Day(), 14, 45, 0, 0, wib)):
			todayStatus = "sedang_dilayani"
		default:
			todayStatus = "selesai"
		}
	}

	return []demoBooking{
		{"INV-DEM235", "demo-barber-cianjur", "Potong + Keramas", "Walk In Demo", "", todayStatus, "walk_in", day0.Format("2006-01-02"), "14:00", "14:45", nil},
		{"INV-DEM234", "demo-barber-cianjur", "Potong Rambut", "Pelanggan Demo", "6281200000010", "menunggu", "online", day1.Format("2006-01-02"), "10:00", "10:30", custLocal},
		{"INV-DEM238", "demo-klinik-sehat", "Pemeriksaan Gigi", "Batal Demo", "6281200000012", "batal", "online", day1.Format("2006-01-02"), "11:00", "11:45", nil},
		{"INV-DEM237", "demo-kafe-senja", "Meja Reguler (2 orang)", "Pelanggan Demo", "6281200000010", "menunggu", "online", day2.Format("2006-01-02"), "19:00", "20:00", custLocal},
		{"INV-DEM236", "demo-klinik-sehat", "Konsultasi Umum", "Pelanggan Google Demo", "6281200000011", "selesai", "online", prevDay.Format("2006-01-02"), "09:00", "09:30", custGoogle},
	}
}

// legacyDemoEmails memetakan email demo lama (panjang) ke email pendek yang
// dipakai live, agar seed ulang memigrasikan akun lama alih-alih membuat
// akun ganda yang berkonflik telepon/google_sub.
var legacyDemoAdminEmails = map[string]string{
	"demo.barber@siram.demo": "barber@demo.id",
	"demo.klinik@siram.demo": "klinik@demo.id",
	"demo.kafe@siram.demo":   "kafe@demo.id",
}

var legacyDemoCustomerEmails = map[string]string{
	"demo.pelanggan@siram.demo": "pelanggan@demo.id",
	"demo.google@siram.demo":    "google@demo.id",
}

// migrateLegacyDemoAccounts memindahkan akun demo lama ke email pendek.
// Bila akun pendek sudah ada, booking pelanggan lama diarahkan ke akun
// pendek lalu akun lama dihapus; bila belum, email lama diganti di tempat
// (id dipertahankan). Idempotent: tanpa akun lama, tidak ada perubahan.
func migrateLegacyDemoAccounts(ctx context.Context, tx pgx.Tx) error {
	for legacy, short := range legacyDemoAdminEmails {
		if _, err := tx.Exec(ctx, `DELETE FROM users WHERE email=$1
AND EXISTS (SELECT 1 FROM users WHERE email=$2)`, legacy, short); err != nil {
			return fmt.Errorf("hapus admin demo lama %s: %w", legacy, err)
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET email=$2 WHERE email=$1`, legacy, short); err != nil {
			return fmt.Errorf("migrasi admin demo %s: %w", legacy, err)
		}
	}
	for legacy, short := range legacyDemoCustomerEmails {
		if _, err := tx.Exec(ctx, `UPDATE bookings SET customer_id=(SELECT id FROM customers WHERE email=$2)
WHERE customer_id=(SELECT id FROM customers WHERE email=$1)
AND EXISTS (SELECT 1 FROM customers WHERE email=$2)`, legacy, short); err != nil {
			return fmt.Errorf("arahkan booking pelanggan demo lama %s: %w", legacy, err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM customers WHERE email=$1
AND EXISTS (SELECT 1 FROM customers WHERE email=$2)`, legacy, short); err != nil {
			return fmt.Errorf("hapus pelanggan demo lama %s: %w", legacy, err)
		}
		if _, err := tx.Exec(ctx, `UPDATE customers SET email=$2 WHERE email=$1`, legacy, short); err != nil {
			return fmt.Errorf("migrasi pelanggan demo %s: %w", legacy, err)
		}
	}
	return nil
}

// seedDemo menulis seluruh data demo dalam satu transaksi idempotent.
// Semua error dikembalikan (bukan log.Fatal) sehingga transaksi di-rollback
// dan pemanggil (main/test) bisa memutuskan.
func seedDemo(ctx context.Context, conn *pgx.Conn, now time.Time) error {
	hash, err := service.HashPassword(demoPassword)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := migrateLegacyDemoAccounts(ctx, tx); err != nil {
		return err
	}

	bizIDs := map[string]string{}
	svcIDs := map[string]string{}
	for _, s := range shops {
		var id string
		err := tx.QueryRow(ctx, `
INSERT INTO businesses (slug,nama_usaha,deskripsi,alamat,no_wa,jam_buka,jam_tutup,jam_istirahat_mulai,jam_istirahat_selesai,category,area,lat,lng,rating,review_count,foto_utama,starting_price,status_toko)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,'open')
ON CONFLICT (slug) DO UPDATE SET nama_usaha=EXCLUDED.nama_usaha,deskripsi=EXCLUDED.deskripsi,alamat=EXCLUDED.alamat,no_wa=EXCLUDED.no_wa,jam_buka=EXCLUDED.jam_buka,jam_tutup=EXCLUDED.jam_tutup,jam_istirahat_mulai=EXCLUDED.jam_istirahat_mulai,jam_istirahat_selesai=EXCLUDED.jam_istirahat_selesai,category=EXCLUDED.category,area=EXCLUDED.area,lat=EXCLUDED.lat,lng=EXCLUDED.lng,rating=EXCLUDED.rating,review_count=EXCLUDED.review_count,foto_utama=EXCLUDED.foto_utama,starting_price=EXCLUDED.starting_price,status_toko='open',tutup_sampai_tanggal=NULL
RETURNING id`, s.slug, s.name, s.desc, s.addr, s.wa, s.open, s.close, s.breakStart, s.breakEnd, s.category, s.area, s.lat, s.lng, s.rating, s.reviews, s.foto, s.services[0].price).Scan(&id)
		if err != nil {
			return fmt.Errorf("business %s: %w", s.slug, err)
		}
		bizIDs[s.slug] = id
		if _, err := tx.Exec(ctx, `INSERT INTO users (business_id,email,password_hash) VALUES ($1,$2,$3)
ON CONFLICT (email) DO UPDATE SET business_id=EXCLUDED.business_id,password_hash=EXCLUDED.password_hash`, id, s.adminEmail, hash); err != nil {
			return fmt.Errorf("admin %s: %w", s.adminEmail, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO business_photos (business_id,url,sort_order) VALUES ($1,$2,1)
ON CONFLICT (business_id,sort_order) DO UPDATE SET url=EXCLUDED.url`, id, s.foto); err != nil {
			return fmt.Errorf("photo %s: %w", s.slug, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO business_break_windows (business_id,label,jam_mulai,jam_selesai)
SELECT $1,'Istirahat',$2,$3 WHERE NOT EXISTS (SELECT 1 FROM business_break_windows WHERE business_id=$1 AND label='Istirahat')`, id, s.breakStart, s.breakEnd); err != nil {
			return fmt.Errorf("break window %s: %w", s.slug, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO business_weekly_holidays (business_id,weekday) VALUES ($1,$2) ON CONFLICT DO NOTHING`, id, int(closedWeekday)); err != nil {
			return fmt.Errorf("weekly holiday %s: %w", s.slug, err)
		}
		for _, v := range s.services {
			var sid string
			err := tx.QueryRow(ctx, `SELECT id FROM services WHERE business_id=$1 AND nama_layanan=$2`, id, v.name).Scan(&sid)
			if errors.Is(err, pgx.ErrNoRows) {
				err = tx.QueryRow(ctx, `INSERT INTO services (business_id,nama_layanan,harga,durasi_menit) VALUES ($1,$2,$3,$4) RETURNING id`, id, v.name, v.price, v.dur).Scan(&sid)
			} else if err == nil {
				_, err = tx.Exec(ctx, `UPDATE services SET harga=$2,durasi_menit=$3,is_active=TRUE WHERE id=$1`, sid, v.price, v.dur)
			}
			if err != nil {
				return fmt.Errorf("service %s/%s: %w", s.slug, v.name, err)
			}
			svcIDs[s.slug+"/"+v.name] = sid
		}
	}

	var custLocal, custGoogle string
	if err := tx.QueryRow(ctx, `INSERT INTO customers (nama,email,telepon,kota,password_hash,provider,needs_profile_completion)
VALUES ('Pelanggan Demo','pelanggan@demo.id','6281200000010','Cianjur',$1,'local',FALSE)
ON CONFLICT (email) DO UPDATE SET nama=EXCLUDED.nama,telepon=EXCLUDED.telepon,kota=EXCLUDED.kota,password_hash=EXCLUDED.password_hash,provider='local',google_sub=NULL,needs_profile_completion=FALSE RETURNING id`, hash).Scan(&custLocal); err != nil {
		return fmt.Errorf("customer lokal: %w", err)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO customers (nama,email,telepon,kota,provider,google_sub,needs_profile_completion)
VALUES ('Pelanggan Google Demo','google@demo.id','6281200000011','Bandung','google','demo-google-sub-001',FALSE)
ON CONFLICT (email) DO UPDATE SET nama=EXCLUDED.nama,telepon=EXCLUDED.telepon,kota=EXCLUDED.kota,password_hash=NULL,provider='google',google_sub=EXCLUDED.google_sub,needs_profile_completion=FALSE RETURNING id`).Scan(&custGoogle); err != nil {
		return fmt.Errorf("customer google: %w", err)
	}

	// Hapus booking demo lama lebih dulu agar tanggal relatif selalu segar
	// dan tidak ada konflik exclusion sementara saat baris dipindah tanggal.
	if _, err := tx.Exec(ctx, `DELETE FROM bookings WHERE kode_booking = ANY($1)`, demoBookingCodes); err != nil {
		return fmt.Errorf("delete demo bookings: %w", err)
	}
	for _, b := range demoBookings(now, &custLocal, &custGoogle) {
		var wa any
		if b.wa != "" {
			wa = b.wa
		}
		if _, err := tx.Exec(ctx, `INSERT INTO bookings (business_id,service_id,customer_id,kode_booking,nama_pelanggan,no_wa,tanggal,jam_mulai,jam_selesai,status,sumber)
VALUES ($1,$2,$3,$4,$5,$6,$7::date,$8::time,$9::time,$10,$11)`,
			bizIDs[b.slug], svcIDs[b.slug+"/"+b.svc], b.customer, b.code, b.name, wa, b.date, b.start, b.end, b.status, b.source); err != nil {
			return fmt.Errorf("booking %s: %w", b.code, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
