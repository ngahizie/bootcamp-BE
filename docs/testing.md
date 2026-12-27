# Strategi Pengujian Backend (`bootcamp-BE`)

Dokumen ini menjelaskan standar tes otomatis backend Go + PostgreSQL. Semua fitur wajib punya bukti tes sebelum dianggap selesai.

## 1. Piramida & Perintah

| Lapisan | Lokasi | Fokus | Perintah |
|---|---|---|---|
| Unit test | `internal/service/*_test.go`, `internal/pkg/*/*_test.go` | Slot engine, overlap formula, jam istirahat, libur, buffer WIB, normalisasi/masking WA, kode booking, state machine, validasi | `go test -race ./internal/service/... ./internal/pkg/...` |
| Integration test DB | `internal/repository/*_test.go`, `internal/handler/*_test.go` | Exclusion constraint, composite FK, transaksi booking, IDOR, status, handler HTTP, middleware | `TEST_DATABASE_URL=... go test -race -p 1 ./...` |
| Concurrency test | `internal/repository/booking_repo_test.go` / `internal/service/booking_service_test.go` | 10 goroutine slot sama, anti-hoarding WA | `TEST_DATABASE_URL=... go test -race -p 1 ./... -run Concurrency` |
| Static & build | seluruh repo | Compile, vet, vulnerability | `gofmt`, `go vet ./...`, `go build ./cmd/api`, `govulncheck ./...` |
| Security test | unit/integration + manual/DAST | OWASP Top 10:2025 & checklist `security.md` §9 | lihat `security.md` §9 |
| Pentest akhir | staging/lokal | WSTG/manual/fuzz | issue #15 |

Wajib:
```sh
gofmt -l .            # harus kosong (setelah gofmt -w .)
go vet ./...
TEST_DATABASE_URL='postgres://...' go test -race -p 1 ./...
go build ./cmd/api
govulncheck ./...
```
- `-p 1` dipakai agar paket tes DB tidak saling mengganggu (mengikuti kebiasaan proyek Go lain di mesin ini).
- Tes integrasi wajib memakai `TEST_DATABASE_URL` yang **terpisah** dari database dev/prod. Jika env tidak diset, helper tes integrasi harus gagal/skip dengan pesan jelas; jangan pernah menganggap skip sebagai lulus.
- Jangan mengklaim "semua tes lulus" bila perintah tidak dijalankan lengkap dengan output.

## 2. Matriks Tes Wajib per Fitur

Untuk setiap endpoint/use case baru, minimal:

1. **Happy path** — status code, envelope, isi field penting, efek samping DB.
2. **Input tidak valid** — format salah, field kosong/terlalu panjang, tipe salah, field tak dikenal, body > 1 MB (400/413 sesuai kontrak).
3. **Otorisasi negatif** — tanpa auth (401), token invalid/expired (401), tenant lain/IDOR (404), akses publik ke data admin ditolak.
4. **Jalur error** — not found, conflict (409), rate limit (429), error DB internal → 500 generik tanpa bocor detail.
5. **Business rule** — khusus fitur terkait (overlap, buffer, hari libur, status transition, masking WA, anti-hoarding).

Contoh pemetaan:

| Fitur | Tes minimal |
|---|---|
| `POST /auth/login` | sukses set-cookie flags; password salah & email tak ada → 401 pesan sama; rate limit 429; origin asing saat logout → 403 |
| `GET /businesses/:slug` | usaha ada → 200 + hanya layanan aktif; slug tidak ada → 404; field publik tidak membocorkan data admin |
| `GET /businesses/:slug/slots` | slot kosong sesuai aturan; hari libur rutin/khusus → `is_holiday`; layanan nonaktif/tenant lain → error; buffer hari ini; istirahat; tanggal lampau |
| `POST /bookings` | sukses 201 + slot hilang dari slots; validasi berurutan; bentrok 409; batas WA ke-4 429; field unknown 400; WA invalid 400 |
| `GET /bookings/:kode` | 200 + `no_wa_masked` tanpa nomor penuh; status berubah setelah admin update; kode tidak ada 404; `estimasi_antrean_ke` null untuk terminal |
| `GET /admin/bookings` | butuh cookie; hanya tenant sendiri; filter tanggal/status; urutan jam; summary benar |
| `POST /admin/bookings/walk-in` | sukses sumber walk_in & slot terkunci di publik; tanpa no_wa boleh; layanan tenant lain ditolak; bentrok 409; cookie required |
| `PATCH /admin/bookings/:id/status` | semua transisi valid; transisi invalid 400; tenant lain 404; batal membuka slot; row lock/race aman |
| CRUD services | create/update/toggle; validasi harga/durasi/nama; layanan nonaktif hilang dari publik; layanan tenant lain 404; riwayat booking tidak rusak |
| `GET/PUT /admin/business` | validasi jam/istirahat/libur/URL/WA; normalisasi WA; tenant isolation; `enable_staff_selection=true` → 400 |

## 3. Tes Slot Engine (Unit, Wajib)

Gunakan clock & timezone ter-inject (deterministik, `Asia/Jakarta`), tanpa DB.

1. **Overlap dasar (half-open):**
   - Booking `10:00–10:30`; layanan 30 menit: `09:30–10:00` tersedia, `10:00–10:30` hilang, `10:30–11:00` tersedia.
   - Booking `10:00–10:30`; layanan 45 menit: `09:30–10:15` hilang (beririsan 15 menit), `09:00–09:45` tersedia, `10:30–11:15` tersedia.
2. **Granularitas 15 menit:** kandidat mulai `jam_buka` dan bertambah 15 menit; layanan 45/60 menit selesai tepat/valid; slot yang `jam_selesai > jam_tutup` hilang.
3. **Jam istirahat `12:00–13:00`:**
   - 60 menit: `11:30–12:30` hilang (memotong istirahat), `11:00–12:00` tersedia, `13:00–14:00` tersedia.
   - 30 menit: `11:30–12:00` tersedia, `11:45–12:15` hilang, `12:00–12:30` hilang, `13:00–13:30` tersedia.
4. **Batas jam tutup:** layanan 45 menit `19:30–20:15` hilang (tutup 20:00); `19:15–20:00` tersedia.
5. **Hari libur:** tanggal pada weekday libur rutin → `is_holiday` & `slots=[]`; tanggal di daftar libur khusus → sama; hari biasa → slot ada.
6. **Buffer hari ini (15 menit):** now `09:20` WIB → threshold `09:35`; slot `09:30` hilang, `09:45`/`10:00` tampil; untuk besok `09:00` tetap tampil. Uji now tepat di batas (threshold) dan sebelum/sesudah.
7. **Tanggal lampau:** `slots=[]`.
8. **Status pengunci:** `menunggu` & `sedang_dilayani` mengunci; `batal` & `selesai` tidak mengunci.
9. **Normalisasi & masking WA:** `0812-3456-7890` → `6281234567890`; `+62 812 3456 7890` → `6281234567890`; `0812`/huruf → error; masking `6281234567890` → `0812-****-7890` (4 digit awal lokal & 4 terakhir).
10. **Kode booking:** format `INV-[2-9A-HJKMNP-TV-Z]{6}` (alfabet 32 tanpa ambigu), panjang 10, acak/tidak berurutan; collision retry diuji (mock generator mengembalikan kode sama lalu baru).

## 4. Tes Integrasi Database (PostgreSQL Nyata, Wajib)

Wajib dijalankan terhadap PostgreSQL (lokal 18.3 / CI 16+ dengan `btree_gist` & `pgcrypto`):

- **Constraint:**
  - insert booking overlap pada tenant/tanggal sama → `23P01`, tidak ada baris tersimpan;
  - booking bersebelahan batas `[)` diterima;
  - booking tenant sama tanggal beda / tenant beda tanggal sama boleh overlap;
  - `UPDATE status` ke `batal`/`selesai` lalu insert slot sama → berhasil;
  - composite FK: booking tenant B dengan `service_id` tenant A → ditolak `23503`;
  - online tanpa `no_wa` → `23514`; walk-in tanpa `no_wa` diterima;
  - `no_wa` format salah → `23514`;
  - duplikat `(business_id, weekday)` dan `(business_id, holiday_date)` → `23505`;
  - `kode_booking` duplikat → `23505` (dan service retry kode).
- **Transaksi booking:**
  - booking online/walk-in menulis `business_id`, `service_id`, `jam_selesai` hasil hitung server, `status=menunggu`, `sumber` benar.
  - layanan nonaktif → ditolak; layanan tenant lain → ditolak; jam libur/di luar jam/istirahat/buffer → ditolak.
  - **anti-hoarding:** 3 booking aktif WA sama tanggal sama sukses; ke-4 gagal `ErrBookingLimit`; booking `batal` tidak dihitung.
- **Concurrency (wajib lulus):**
  1. Siapkan 1 usaha, 1 layanan aktif, tanggal valid, slot kosong.
  2. Jalankan **10 goroutine serentak** (`sync.WaitGroup` + barrier channel) memanggil service `CreateOnlineBooking` pada slot yang sama.
  3. Ekspektasi: tepat 1 sukses, 9 `ErrSlotConflict`; jumlah baris aktif slot itu = 1.
  4. Uji serupa untuk walk-in/online bersamaan.
  5. Uji serupa untuk 4 request WA sama (slot berbeda) serentak → maksimal 3 tersimpan (advisory lock).
- **Status & tenant:**
  - update status tenant lain → tidak ada baris berubah; repository mengembalikan not found.
  - semua transisi state machine diuji.

Gunakan helper test DB yang membuat data unik per test (UUID random/transaksi rollback) atau membersihkan hanya data tes; **jangan pernah** `TRUNCATE`/`DROP` database bersama tanpa izin.

## 5. Tes Handler & Middleware (httptest)

- Envelope sukses/error persis `api-contract.md`; status code & `error.code` benar.
- JSON ketat: field tidak dikenal → 400; body > 1 MB → 400/413; JSON ganda/trailing → 400; Content-Type salah → 400/415 sesuai kontrak.
- Auth: tanpa cookie → 401; cookie token invalid/expired/alg salah → 401; cookie valid → lolos; `business_id` dari context tidak bisa ditimpa body.
- CSRF: mutasi admin dengan `Origin` asing/tidak ada → 403; origin whitelist → lolos.
- Regresi keamanan §9: peta kategori → file tes ada di `security.md` §9.1 (termasuk `security_regression_integration_test.go` untuk IDOR 2 tenant/2 admin dan payload SQLi/XSS); jangan menduplikasi tes yang sudah ada di sana.
- Rate limit: request ke-N → 429 + `Retry-After`; spoof `X-Forwarded-For` tanpa `TRUSTED_PROXIES` tidak melewati limit; rantai proxy tepercaya mengambil hop kanan non-tepercaya; mode `vercel` hanya dengan opt-in. Login: kegagalan per IP+identifier, sukses tidak mengonsumsi/me-reset kuota, IP bersama tidak saling memblokir, agregat IP memotong spraying (#48).
- Security headers ada di response; CORS preflight origin asing ditolak, origin whitelist diterima dengan `Allow-Credentials`.
- Panic di handler → 500 generik + `request_id`, server tidak crash.
- Error internal → body tidak memuat detail SQL/stack/path.
- Response publik tidak boleh mengandung `no_wa` penuh (assert regex/field).

## 6. Tes Keamanan (Ringkasan)

Ikuti checklist `security.md` §9. Tambahkan tes regresi setiap kali bug keamanan diperbaiki. Minimal sebelum rilis:
- auth/session/cookie/CSRF,
- IDOR semua endpoint admin,
- input jahat/injection/URL allowlist/WA,
- race condition & anti-hoarding,
- kebocoran PII di response & log,
- rate limit & security headers,
- `govulncheck`, `go vet`, SAST (semgrep/CodeQL) bila tersedia.

## 7. UAT Backend (Pendukung Demo End-to-End)

Checklist UAT dari `../Docs/testing.md` tetap berlaku untuk FE+BE; backend wajib menyediakan bukti API:
- `UAT-01`: booking online via API → 201, tiket, slot hilang;
- `UAT-02`: update status admin → GET tiket berubah;
- `UAT-03`: dua submit slot sama (paralel) → 1 sukses, 1 409;
- `UAT-04`: login admin & GET daily queue → urutan/KPI benar;
- `UAT-06`: walk-in tanpa WA → slot hilang dari slots publik;
- `UAT-07`: transisi status valid & cancel membuka slot;
- `UAT-08`: nonaktif layanan & tambah tanggal libur → publik berubah;
- `UAT-09`: tanpa token → 401.

## 8. Kebersihan Tes

- Tes deterministik: inject clock, jangan bergantung jam dinding nyata kecuali tes integration dengan data relatif yang aman.
- Jangan berbagi state antar tes; isolasi tenant/data dengan ID unik atau transaksi rollback.
- Jangan mengubah production code hanya agar tes lulus tanpa alasan benar.
- Setiap bugfix wajib menambah tes reproduksi yang gagal sebelum fix (jika memungkinkan) dan lulus sesudahnya.
- Laporkan hasil tes apa adanya (termasuk skip/kegagalan).

## 9. CI (GitHub Actions)

Workflow `.github/workflows/ci.yml` berjalan pada push ke `main` dan setiap PR:

- Job **Go**: `gofmt -l .` (gagal bila ada output), `go mod verify`, `go vet ./...`,
  migrasi `migrations/*.up.sql` ke service PostgreSQL 16, lalu
  `go test -race -p 1 -count=1 ./...` dengan `TEST_DATABASE_URL` menunjuk database
  tes CI (tes integrasi benar-benar jalan, bukan skip), `go build ./cmd/api`,
  dan `govulncheck ./...` (versi tool dipin). CI memakai Go 1.26 terbaru, bukan
  versi persis `go.mod`, karena stdlib Go 1.25.x ditandai govulncheck.
- Job **Secret scan**: CLI gitleaks (image resmi terpin) atas seluruh riwayat
  commit; placeholder contoh dan secret uji lama di-allowlist lewat
  `.gitleaks.toml`/`.gitleaksignore`.

Dependency review belum dipasang karena dependency graph repo belum aktif;
tambahkan lagi setelah graph diaktifkan di Settings → Security.

Kredensial database di workflow adalah kredensial service CI sekali pakai,
bukan secret production; jangan pernah menaruh secret asli di workflow.
Menjalankan padanan lokalnya: perintah wajib di §1 dengan `TEST_DATABASE_URL`
menunjuk database tes lokal yang sudah dimigrasikan.
