# Laporan UAT Backend SIRAM (Issue #14)

Tanggal: 2026-12-27 (WIB) · Lingkungan: Windows 11, Git Bash, PostgreSQL 18 lokal, Go 1.27
Database dummy: `bootcamp_be_uat` (lokal, bukan produksi) · Server: `APP_PORT=18080`

## 1. Persiapan DB dummy + migrasi

```sh
psql -h localhost -U postgres -d postgres -c "DROP DATABASE IF EXISTS bootcamp_be_uat" -c "CREATE DATABASE bootcamp_be_uat"
for f in $(ls migrations/*.up.sql | sort); do psql -h localhost -U postgres -d bootcamp_be_uat -v ON_ERROR_STOP=1 -q -f "$f"; done
```

## 2. Seeder idempotent (2× berturut-turut) + guard production

```sh
export DATABASE_URL='postgres://postgres:***@localhost:5432/bootcamp_be_uat?sslmode=disable'
APP_ENV=development go run ./cmd/seed   # run 1
APP_ENV=development go run ./cmd/seed   # run 2
APP_ENV=production  go run ./cmd/seed   # harus ditolak, tidak menulis apa pun
```

Output:

```text
--- seed run 1 ---
seed demo selesai: 3 toko, 3 admin, 2 pelanggan, 5 booking
exit=0
--- seed run 2 ---
seed demo selesai: 3 toko, 3 admin, 2 pelanggan, 5 booking
exit=0
--- production guard ---
2026/12/27 23:13:21 seed ditolak: APP_ENV=production (seeder hanya untuk demo/UAT lokal)
exit status 1
exit=1
```

Bukti idempotensi (jumlah baris `businesses users services business_photos customers bookings demo_booking`):

```text
setelah seed 2x + UAT (b,u,s,photo,cust,bookings,demo): 3 3 9 3 2 9 5
--- production attempt ---
2026/12/27 23:18:12 seed ditolak: APP_ENV=production (seeder hanya untuk demo/UAT lokal)
exit status 1
exit=1
setelah production attempt: 3 3 9 3 2 9 5
--- seed dev lagi (idempotent) ---
seed demo selesai: 3 toko, 3 admin, 2 pelanggan, 5 booking
setelah seed ke-3: 3 3 9 3 2 9 5
```

Booking demo hasil seed (tanggal relatif hari ini WIB & hari buka berikutnya, bukan Senin; jam tidak beririsan):

```text
INV-DEM234 | 2026-12-29 | 10:00:00 | 10:30:00 | menunggu
INV-DEM235 | 2026-12-27 | 14:00:00 | 14:45:00 | selesai
INV-DEM236 | 2026-12-26 | 09:00:00 | 09:30:00 | selesai
INV-DEM237 | 2026-12-30 | 19:00:00 | 20:00:00 | menunggu
INV-DEM238 | 2026-12-29 | 11:00:00 | 11:45:00 | batal
```

## 3. Server lokal + skrip UAT

```sh
APP_ENV=development APP_PORT=18080 DATABASE_URL='postgres://postgres:***@localhost:5432/bootcamp_be_uat?sslmode=disable' \
  JWT_SECRET='<32+ byte acak>' COOKIE_SECURE=false COOKIE_SAMESITE=Lax CORS_ALLOWED_ORIGINS='http://localhost:5173' \
  go run ./cmd/api

BASE_URL=http://localhost:18080 bash scripts/uat.sh   # atau: BASE_URL=http://localhost:18080 make uat
```

Output lengkap (45 pemeriksaan):

```text
== UAT SIRAM backend ==
BASE_URL=http://localhost:18080 SLUG=demo-barber-cianjur ADMIN=demo.barber@siram.demo

PASS  healthz 200
PASS  healthz status ok
PASS  healthz database up
PASS  GET profil publik 200
PASS  profil publik success
PASS  profil publik memuat layanan aktif (Cukur Jenggot)
tanggal uji: 2026-12-29 (layanan Cukur Jenggot)
PASS  GET slots 200
PASS  slots bukan hari libur
PASS  slots berisi minimal satu jam (09:00)
PASS  POST booking online 201
PASS  booking no_wa_masked terformat
PASS  response booking tidak memuat WA penuh (masked 0812-****-8255)
kode booking: INV-8JUY88
PASS  GET tiket publik 200
PASS  tiket status menunggu
PASS  tiket no_wa_masked sama
PASS  tiket publik tidak memuat WA penuh
PASS  slot 09:00 hilang setelah booking
PASS  POST login admin 200
PASS  cookie admin_session tersimpan di cookie jar
PASS  GET antrean admin 200
PASS  booking INV-8JUY88 tampil di antrean admin
PASS  PATCH status -> sedang_dilayani 200
PASS  status booking menjadi sedang_dilayani
PASS  PATCH status -> batal 200
PASS  status booking menjadi batal
PASS  slot 09:00 kembali setelah batal
PASS  POST walk-in tanpa WA 201
PASS  walk-in no_wa null
PASS  walk-in sumber walk_in
PASS  slot 09:00 hilang setelah walk-in
PASS  walk-in dibatalkan untuk membersihkan data uji
PASS  GET admin business 200
PASS  PUT tambah tanggal libur khusus 2026-12-30 200
PASS  profil publik memuat tanggal libur 2026-12-30
PASS  slots 2026-12-30 menjadi hari libur
PASS  slots hari libur kosong
PASS  PUT kembalikan daftar libur semula 200
PASS  PATCH toggle layanan 200
PASS  layanan menjadi nonaktif
PASS  layanan nonaktif hilang dari profil publik
PASS  PATCH toggle layanan kembali 200
PASS  layanan aktif kembali
PASS  layanan aktif tampil lagi di profil publik
PASS  GET admin tanpa cookie 401
PASS  error code UNAUTHORIZED

UAT SIRAM: 45 lulus, 0 gagal
```

## 4. Cakupan alur UAT (`scripts/uat.sh`)

1. `GET /healthz` → status ok, database up.
2. `GET /api/v1/businesses/:slug` → profil publik + layanan aktif.
3. `GET /api/v1/businesses/:slug/slots` → slot kosong pada tanggal uji (>= hari ini+2 WIB, bukan Senin/libur khusus).
4. `POST /api/v1/bookings` → `201`, `no_wa_masked` terformat, nomor WA penuh tidak ada di response.
5. `GET /api/v1/bookings/:kode_booking` → status `menunggu`, masking sama, WA penuh tidak bocor.
6. Slot yang dipesan hilang dari daftar slot.
7. `POST /api/v1/auth/login` → cookie `admin_session` tersimpan di cookie jar.
8. `GET /api/v1/admin/bookings?date=` → booking tampil di antrean admin.
9. `PATCH /api/v1/admin/bookings/:id/status` → `sedang_dilayani` lalu `batal`.
10. Slot kembali tersedia setelah booking dibatalkan.
11. `POST /api/v1/admin/bookings/walk-in` tanpa `no_wa` → `201`, `no_wa: null`, slot hilang; booking uji dibatalkan lagi.
12. `PUT /api/v1/admin/business` menambah `tanggal_libur_khusus` → profil publik memuat tanggal itu, `/slots` menjadi `is_holiday=true` dengan `slots: []`, lalu daftar libur dikembalikan.
13. `PATCH /api/v1/admin/services/:id/toggle` → layanan hilang dari profil publik, lalu diaktifkan kembali.
14. `GET /api/v1/admin/business` tanpa cookie → `401 UNAUTHORIZED`.

Skrip aman dijalankan ulang: memilih tanggal uji yang bukan libur, memakai nomor WA unik per run,
membatalkan booking uji, mengembalikan daftar libur khusus, dan mengaktifkan kembali layanan yang diuji.

## 5. Catatan

- Kredensial demo mengikuti seeder yang sudah merge (`docs/demo-accounts.md`): `demo.barber@siram.demo` / `DemoSIRAM123` (bukan `owner@pangkasrapi.test` / `demo12345` seperti teks awal issue).
- UAT hanya dijalankan terhadap DB dummy lokal; seeder menolak `APP_ENV=production` dan tidak menulis apa pun.
