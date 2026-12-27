// Command seed mengisi data demo SIRAM yang idempotent: aman dijalankan
// berulang, baris demo diperbarui berdasarkan email/slug/kode tetap.
// Hanya untuk demo/UAT, bukan data produksi sungguhan.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

const demoPassword = "DemoSIRAM123"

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
	{"demo-barber-cianjur", "Demo Barber Cianjur", "Barbershop demo untuk UAT SIRAM.", "Jl. Siliwangi No. 1, Cianjur", "6281200000001", "fashion-style", "Cianjur", "https://images.unsplash.com/photo-1503951914875-452162b0f3f1?w=800", -6.8174, 107.1425, 4.8, 128, "09:00", "21:00", "12:00", "13:00", "demo.barber@siram.demo", []svc{{"Potong Rambut", 35000, 30}, {"Potong + Keramas", 50000, 45}, {"Cukur Jenggot", 25000, 20}}},
	{"demo-klinik-sehat", "Demo Klinik Sehat Bandung", "Klinik demo untuk UAT SIRAM.", "Jl. Asia Afrika No. 2, Bandung", "6281200000002", "health", "Bandung", "https://images.unsplash.com/photo-1666214280557-f1b5022eb634?w=800", -6.9219, 107.6071, 4.9, 256, "08:00", "20:00", "12:00", "13:00", "demo.klinik@siram.demo", []svc{{"Konsultasi Umum", 75000, 30}, {"Pemeriksaan Gigi", 100000, 45}, {"Fisioterapi", 150000, 60}}},
	{"demo-kafe-senja", "Demo Kafe Senja Cianjur", "Kafe demo untuk UAT SIRAM.", "Jl. HOS Cokroaminoto No. 3, Cianjur", "6281200000003", "restaurant-cafe", "Cianjur", "https://images.unsplash.com/photo-1554118811-1e0d58224f24?w=800", -6.8220, 107.1400, 4.7, 89, "10:00", "22:00", "15:00", "16:00", "demo.kafe@siram.demo", []svc{{"Meja Reguler (2 orang)", 0, 60}, {"Meja Keluarga (6 orang)", 0, 90}, {"Ruang Meeting Kecil", 50000, 120}}},
}

// seedAllowed melaporkan apakah seeder demo boleh berjalan pada APP_ENV
// ini. Akun demo memakai password yang diketahui publik
// (docs/demo-accounts.md), jadi production selalu ditolak sebelum koneksi
// database dibuka (pentest #15, issue #57; docs/security.md §3.8).
func seedAllowed(appEnv string) bool {
	return !strings.EqualFold(strings.TrimSpace(appEnv), "production")
}

func main() {
	_ = godotenv.Load()
	if !seedAllowed(os.Getenv("APP_ENV")) {
		log.Fatal("seed demo ditolak di APP_ENV=production: akun demo memakai password yang diketahui publik")
	}
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		log.Fatal("DATABASE_URL is required")
	}
	ctx := context.Background()
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		log.Fatalf("parse database url: %v", err)
	}
	// Pooler transaksi Supabase tidak mendukung prepared statement.
	cfg.DefaultQueryExecMode = pgx.QueryExecModeExec
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		log.Fatalf("connect: %v", err)
	}
	defer conn.Close(ctx)
	hash, err := service.HashPassword(demoPassword)
	if err != nil {
		log.Fatalf("hash: %v", err)
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer tx.Rollback(ctx)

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
			log.Fatalf("business %s: %v", s.slug, err)
		}
		bizIDs[s.slug] = id
		if _, err := tx.Exec(ctx, `INSERT INTO users (business_id,email,password_hash) VALUES ($1,$2,$3)
ON CONFLICT (email) DO UPDATE SET business_id=EXCLUDED.business_id,password_hash=EXCLUDED.password_hash`, id, s.adminEmail, hash); err != nil {
			log.Fatalf("admin %s: %v", s.adminEmail, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO business_photos (business_id,url,sort_order) VALUES ($1,$2,1)
ON CONFLICT (business_id,sort_order) DO UPDATE SET url=EXCLUDED.url`, id, s.foto); err != nil {
			log.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO business_break_windows (business_id,label,jam_mulai,jam_selesai)
SELECT $1,'Istirahat',$2,$3 WHERE NOT EXISTS (SELECT 1 FROM business_break_windows WHERE business_id=$1 AND label='Istirahat')`, id, s.breakStart, s.breakEnd); err != nil {
			log.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO business_weekly_holidays (business_id,weekday) VALUES ($1,1) ON CONFLICT DO NOTHING`, id); err != nil {
			log.Fatal(err)
		}
		for _, v := range s.services {
			var sid string
			err := tx.QueryRow(ctx, `SELECT id FROM services WHERE business_id=$1 AND nama_layanan=$2`, id, v.name).Scan(&sid)
			if err == pgx.ErrNoRows {
				err = tx.QueryRow(ctx, `INSERT INTO services (business_id,nama_layanan,harga,durasi_menit) VALUES ($1,$2,$3,$4) RETURNING id`, id, v.name, v.price, v.dur).Scan(&sid)
			} else if err == nil {
				_, err = tx.Exec(ctx, `UPDATE services SET harga=$2,durasi_menit=$3,is_active=TRUE WHERE id=$1`, sid, v.price, v.dur)
			}
			if err != nil {
				log.Fatalf("service %s: %v", v.name, err)
			}
			svcIDs[s.slug+"/"+v.name] = sid
		}
	}

	var custLocal, custGoogle string
	if err := tx.QueryRow(ctx, `INSERT INTO customers (nama,email,telepon,kota,password_hash,provider,needs_profile_completion)
VALUES ('Pelanggan Demo','demo.pelanggan@siram.demo','6281200000010','Cianjur',$1,'local',FALSE)
ON CONFLICT (email) DO UPDATE SET nama=EXCLUDED.nama,telepon=EXCLUDED.telepon,kota=EXCLUDED.kota,password_hash=EXCLUDED.password_hash,provider='local',google_sub=NULL,needs_profile_completion=FALSE RETURNING id`, hash).Scan(&custLocal); err != nil {
		log.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO customers (nama,email,telepon,kota,provider,google_sub,needs_profile_completion)
VALUES ('Pelanggan Google Demo','demo.google@siram.demo','6281200000011','Bandung','google','demo-google-sub-001',FALSE)
ON CONFLICT (email) DO UPDATE SET nama=EXCLUDED.nama,telepon=EXCLUDED.telepon,kota=EXCLUDED.kota,password_hash=NULL,provider='google',google_sub=EXCLUDED.google_sub,needs_profile_completion=FALSE RETURNING id`).Scan(&custGoogle); err != nil {
		log.Fatal(err)
	}

	if _, err := tx.Exec(ctx, `DELETE FROM bookings WHERE kode_booking LIKE 'INV-DEMO%'`); err != nil {
		log.Fatal(err)
	}
	now := time.Now().In(time.FixedZone("WIB", 7*3600))
	type booking struct {
		code, slug, svc, name, wa, status, source string
		days                                      int
		start, end                                string
		customer                                  *string
	}
	bookings := []booking{
		{"INV-DEM234", "demo-barber-cianjur", "Potong Rambut", "Pelanggan Demo", "6281200000010", "menunggu", "online", 1, "10:00", "10:30", &custLocal},
		{"INV-DEM235", "demo-barber-cianjur", "Potong + Keramas", "Walk In Demo", "", "sedang_dilayani", "walk_in", 0, "14:00", "14:45", nil},
		{"INV-DEM236", "demo-klinik-sehat", "Konsultasi Umum", "Pelanggan Google Demo", "6281200000011", "selesai", "online", -1, "09:00", "09:30", &custGoogle},
		{"INV-DEM237", "demo-kafe-senja", "Meja Reguler (2 orang)", "Pelanggan Demo", "6281200000010", "menunggu", "online", 2, "19:00", "20:00", &custLocal},
		{"INV-DEM238", "demo-klinik-sehat", "Pemeriksaan Gigi", "Batal Demo", "6281200000012", "batal", "online", 1, "11:00", "11:45", nil},
	}
	for _, b := range bookings {
		var wa any
		if b.wa != "" {
			wa = b.wa
		}
		date := now.AddDate(0, 0, b.days).Format("2006-01-02")
		if _, err := tx.Exec(ctx, `INSERT INTO bookings (business_id,service_id,customer_id,kode_booking,nama_pelanggan,no_wa,tanggal,jam_mulai,jam_selesai,status,sumber)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
ON CONFLICT (kode_booking) DO UPDATE SET business_id=EXCLUDED.business_id,service_id=EXCLUDED.service_id,customer_id=EXCLUDED.customer_id,nama_pelanggan=EXCLUDED.nama_pelanggan,no_wa=EXCLUDED.no_wa,tanggal=EXCLUDED.tanggal,jam_mulai=EXCLUDED.jam_mulai,jam_selesai=EXCLUDED.jam_selesai,status=EXCLUDED.status,sumber=EXCLUDED.sumber`,
			bizIDs[b.slug], svcIDs[b.slug+"/"+b.svc], b.customer, b.code, b.name, wa, date, b.start, b.end, b.status, b.source); err != nil {
			log.Fatalf("booking %s: %v", b.code, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		log.Fatal(err)
	}
	fmt.Println("seed demo selesai: 3 toko, 3 admin, 2 pelanggan, 5 booking")
}
