# Deployment & Setup Lokal — Backend (`bootcamp-BE`)

Dokumen ini menjelaskan cara menjalankan backend secara lokal dan checklist rilis produksi. File aplikasi awal (`go.mod`, `Makefile`, `Dockerfile`, `docker-compose.yml`, `migrations/`) sudah tersedia dari issue #2/#3; seeder demo (`cmd/seed`) dan skrip UAT (`scripts/uat.sh`) tersedia dari issue #14.

## 1. Prasyarat

- Go 1.26.12+ (sesuai `go.mod`; lokal terverifikasi 1.27.2)
- PostgreSQL 16+ (lokal terverifikasi 18.3) dengan ekstensi `pgcrypto` dan `btree_gist` tersedia
- CLI `golang-migrate` (`migrate`) — terpasang di lokal; atau jalankan lewat container
- `govulncheck` (opsional tapi wajib dijalankan sebelum rilis bila tersedia)
- Docker + Docker Compose (opsional untuk PostgreSQL lokal)
- `TEST_DATABASE_URL` untuk integration test (database terpisah, mis. `reservasi_umkm_test`)

## 2. PostgreSQL Lokal

Rekomendasi `docker-compose.yml` (issue #3):
- image PostgreSQL 18 (atau 16+ dengan ekstensi tersedia), database `reservasi_umkm`, user dev;
- port 5432; volume data lokal;
- healthcheck `pg_isready`; jangan expose ke publik.

Atau pakai PostgreSQL lokal yang sudah berjalan (mesin ini: PostgreSQL 18.3 di `/var/run/postgresql:5432`). Buat database terpisah untuk dev dan test; **jangan pakai database produksi/bersama untuk tes**.

Contoh (jalankan sebagai user PostgreSQL yang berwenang):
```sh
createdb reservasi_umkm
createdb reservasi_umkm_test
```
(Jika role lokal belum ada, sesuaikan `DATABASE_URL` dengan user/password yang benar; jangan menaruh password asli di git.)

## 3. Konfigurasi `.env`

Salin `.env.example` → `.env` lalu isi nilai lokal. `.env` masuk `.gitignore` dan tidak boleh di-commit.

Variabel wajib lihat `structure.md` §7. Contoh lokal:
```env
APP_ENV=development
APP_PORT=8080
APP_TIMEZONE=Asia/Jakarta
DATABASE_URL=postgres://postgres:ganti-dengan-password@localhost:5432/reservasi_umkm?sslmode=disable
TEST_DATABASE_URL=postgres://postgres:ganti-dengan-password@localhost:5432/reservasi_umkm_test?sslmode=disable
JWT_SECRET=<minimal-32-byte-acak-untuk-lokal>
JWT_EXPIRES_HOURS=24
COOKIE_SECURE=false
COOKIE_SAME_SITE=Lax
CORS_ALLOWED_ORIGINS=http://localhost:5173
BOOKING_BUFFER_MINUTES=15
SLOT_GRANULARITY_MINUTES=15
RATE_LIMIT_BOOKING_PER_MIN=10
RATE_LIMIT_LOGIN_PER_MIN=5
RATE_LIMIT_SLOTS_PER_MIN=60
RATE_LIMIT_TICKET_PER_MIN=30
TRUSTED_PROXIES=
LOG_LEVEL=info
DB_MAX_CONNS=10
```
Buat secret acak dengan `openssl rand -hex 32` atau `openssl rand -base64 32`; jangan pakai contoh placeholder di produksi.

## 4. Alur Menjalankan

```sh
cd bootcamp-BE
cp .env.example .env        # sesuaikan nilai
make migrate-up             # menjalankan migrations/ ke DATABASE_URL
make run                    # go run ./cmd/api
```
Verifikasi:
```sh
curl http://localhost:8080/healthz
```
Ekspektasi: `{"status":"ok","database":"up","timezone":"Asia/Jakarta"}`.

`make seed` menjalankan `cmd/seed` (idempotent, menolak `APP_ENV=production`); akun demo lokal ada di `docs/demo-accounts.md` (`demo.barber@siram.demo` / `DemoSIRAM123`, hash Argon2id). **Jangan pakai kredensial demo di produksi.** Setelah server lokal jalan, `BASE_URL=http://localhost:8080 make uat` menjalankan skrip UAT backend (`scripts/uat.sh`); hasil UAT tercatat di `docs/uat-report.md`.

## 5. Menjalankan Tes

```sh
gofmt -l .
go vet ./...
TEST_DATABASE_URL='postgres://postgres:ganti-dengan-password@localhost:5432/reservasi_umkm_test?sslmode=disable' \
  go test -race -p 1 ./...
go build ./cmd/api
govulncheck ./...
```
- Pastikan database test sudah dimigrasi (helper test boleh menjalankan migrasi ke `TEST_DATABASE_URL` atau siapkan manual lewat `migrate`).
- Tes integrasi/concurrency tidak boleh dijalankan terhadap `DATABASE_URL` dev/prod.

## 6. Dockerfile (Issue #3)

- Multi-stage: build stage `golang:1.26.12-alpine` (pin patch exact, sinkron `go.mod` — ADR-010) → runtime minimal `distroless/static-debian12:nonroot`.
- Binary di-build dengan `CGO_ENABLED=0` bila memungkinkan; user non-root; expose port 8080.
- **Wajib `import _ "time/tzdata"` di `cmd/api/main.go`** atau sertakan paket `tzdata` di image, agar `time.LoadLocation("Asia/Jakarta")` tidak gagal di container minimal.
- Jangan bake `.env`/secret ke image; kirim lewat environment platform.
- Pin base image ke versi/digest; jalankan container read-only bila memungkinkan.

## 7. Hosting: Vercel + Supabase (Utama), Railway (Fallback)

Keputusan: ADR-008 di `decisions.md`. Backend Go di Vercel (preset Go, region `sin1` dari `vercel.json`), PostgreSQL di Supabase (Singapore `ap-southeast-1`).

### 7.1 Supabase

1. Buat project Supabase region Singapore; simpan password database di password manager, jangan di git/chat.
2. Jalankan migrasi `migrations/000001_init_schema.up.sql` sekali lewat SQL Editor atau `migrate` dengan DSN **session pooler / koneksi langsung (port 5432)**. Jangan migrasi lewat transaction pooler.
3. Migrasi mengaktifkan RLS tanpa policy di semua tabel publik dan mencabut grant `anon`/`authenticated`. Konsekuensinya `DATABASE_URL` runtime wajib role owner/`BYPASSRLS` (Supabase `postgres`); role non-owner tanpa policy membaca 0 baris secara senyap.
4. Cek Advisors → Security sampai 0 error (terutama `rls_disabled_in_public`).
5. Ambil connection string **transaction pooler (port 6543)** untuk runtime, tambahkan `sslmode=require`.

### 7.2 Vercel

1. Import repo / deploy dengan preset **Go**; `vercel.json` mengunci framework `go` dan region `sin1`. Entrypoint `cmd/api/main.go` terdeteksi otomatis; `Dockerfile`/`docker-compose.yml` tidak dipakai Vercel.
2. Set environment Production (+ Preview bila perlu): `APP_ENV=production`, `DATABASE_URL` transaction pooler 6543, `DB_MAX_CONNS=1`, `JWT_SECRET` acak ≥ 32 byte, `CORS_ALLOWED_ORIGINS` origin FE HTTPS, `COOKIE_SECURE=true`, `COOKIE_SAME_SITE` sesuai OD-05, dan `TRUSTED_PROXIES=vercel` (opt-in khusus Vercel agar rate limit memakai IP klien dari header yang ditimpa platform; jangan pakai nilai ini di Railway/lokal, dan jangan `0.0.0.0/0` — lihat `security.md` §6.1). `PORT` di-inject Vercel dan menang atas `APP_PORT`.
3. Kode memakai pgx `QueryExecModeExec` khusus port 6543 (transaction pooler tidak mendukung named prepared statement).
4. Verifikasi `GET /healthz` menjawab `200 {"status":"ok","database":"up",...}` dan route tidak dikenal menjawab 404 JSON aplikasi.
5. Ingat batasnya: runtime Go Vercel masih Beta/serverless, rate limit in-memory per instance, tidak ada background job persisten.
6. **Versi Go produksi = direktif `go` di `go.mod`** (Vercel membaca versi persis dari sana; direktif `toolchain` bila ada yang dipakai — dokumentasi Go runtime Vercel). Vercel **tidak** menaikkan patch sendiri, jadi patch keamanan Go wajib dibump manual: naikkan `go` di `go.mod` + tag `golang:<versi>-alpine` di `Dockerfile` dalam satu PR, merge, lalu verifikasi build log deployment produksi memuat `Using Go <versi> (from go.mod)` dan `GET /healthz` tetap 200. Keputusan pinning lengkap: ADR-010 di `decisions.md`.
   - Bukti verifikasi 28 Desember 2026 (issue #66): deployment produksi `dpl_9HWpRW5wQVDcZicxAob9B5XRK8Ck` (main `47af355`, alias `api.vii.web.id`, READY) build log-nya memuat `Using Go 1.25.0 (from go.mod)` — produksi saat itu memakai Go 1.25.0 persis seperti `go.mod`, **di bawah** patch aman (stdlib 1.25.x ditandai govulncheck; CI sudah di jalur 1.26). `GET https://api.vii.web.id/healthz` menjawab 200 `{"status":"ok","database":"up","timezone":"Asia/Jakarta"}` tetapi tidak memuat versi Go, jadi bukti versi hanya dari build log. Perbaikan issue #66 menaikkan `go.mod` ke 1.26.12 (patch 1.26 terbaru per 28 Desember 2026, govulncheck bersih menurut pentest #15); sesudah merge, build log deployment berikutnya wajib menunjukkan `Using Go 1.26.12 (from go.mod)` sebagai bukti penutup.

### 7.3 Fallback Railway

Jika Vercel tidak bisa dipakai: buat service Railway dari repo ini — `railway.json` memakai builder Dockerfile, healthcheck `/healthz`, restart `ON_FAILURE`. Set environment yang sama; `DATABASE_URL` boleh session pooler Supabase (5432) dengan `DB_MAX_CONNS` sekitar 5, database tidak berubah. `PORT` di-inject Railway.

## 8. Checklist Produksi (MVP)

1. **Environment**
   - `APP_ENV=production`
   - `JWT_SECRET` baru, acak ≥ 32 byte; aplikasi wajib gagal start jika masih default/lemah.
   - `CORS_ALLOWED_ORIGINS` tepat domain FE produksi (HTTPS, tanpa wildcard).
   - `COOKIE_SECURE=true`; `COOKIE_SAME_SITE` sesuai topologi domain (lihat OD-05 di `decisions.md`).
   - `DATABASE_URL` memakai role owner/`BYPASSRLS` (Supabase `postgres`) karena RLS tanpa policy; role non-owner membaca 0 baris senyap. Pertimbangkan `sslmode=verify-full` bila CA tersedia.
   - `TRUSTED_PROXIES`: di Vercel isi `vercel`; di belakang reverse proxy/load balancer sendiri isi CIDR proxy itu; direct/tanpa proxy biarkan kosong. Jangan pernah `0.0.0.0/0`/`::/0` (ditolak config).
2. **Database**
   - Migrasi `000001_init_schema.up.sql` sukses; ekstensi `pgcrypto` & `btree_gist` aktif.
   - Di Supabase: RLS aktif di semua tabel publik, tanpa grant `anon`/`authenticated`, Security Advisors bersih.
   - Backup rutin & uji restore (minimal prosedur manual terdokumentasi).
   - Seed demo **tidak** dijalankan di produksi; buat akun usaha pilot dengan password kuat di luar seeder demo.
3. **Keamanan**
   - HTTPS aktif di reverse proxy/platform; HSTS aktif; security headers & CORS diverifikasi.
   - Rate limiter aktif; jika multi-instance, catat batas in-memory dan rencanakan shared store (Redis) sebagai follow-up.
   - `govulncheck ./...` bersih; temuan pentest akhir sudah ditriase/diperbaiki.
   - Versi Go produksi terverifikasi dari build log deployment terakhir (`Using Go <versi> (from go.mod)`) dan patch-nya masih yang terbaru di jalurnya (lihat §7.2 butir 6, ADR-010).
   - Log tidak memuat PII/secret; `request_id` terlihat di response error.
4. **Operasional**
   - `GET /healthz` dipantau uptime monitor.
   - Structured JSON log (`slog`) ke stdout platform.
   - Graceful shutdown & HTTP server timeouts aktif.
   - Alert minimum: error 5xx, lonjakan 401/429, health check gagal.

## 9. Batas MVP Deploy

- Tidak perlu Kubernetes/microservices/message broker; satu binary Go + satu PostgreSQL cukup.
- Pentest hanya pada lingkungan staging/lokal dengan data dummy dan izin tertulis; jangan menyerang produksi.
