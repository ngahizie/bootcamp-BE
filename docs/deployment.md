# Deployment & Setup Lokal — Backend (`bootcamp-BE`)

Dokumen ini menjelaskan cara menjalankan backend secara lokal dan checklist rilis produksi. File aplikasi awal (`go.mod`, `Makefile`, `Dockerfile`, `docker-compose.yml`, `migrations/`) sudah tersedia dari issue #2/#3; seeder (`cmd/seed`) menyusul di issue #14.

## 1. Prasyarat

- Go 1.25+ (lokal terverifikasi 1.27.2)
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
DATABASE_URL=postgres://postgres:postgres@localhost:5432/reservasi_umkm?sslmode=disable
TEST_DATABASE_URL=postgres://postgres:postgres@localhost:5432/reservasi_umkm_test?sslmode=disable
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
make seed                   # idempotent; menolak APP_ENV=production
make run                    # go run ./cmd/api
```
Verifikasi:
```sh
curl http://localhost:8080/healthz
```
Ekspektasi: `{"status":"ok","database":"up","timezone":"Asia/Jakarta"}`.

Seed admin demo (lokal saja): `owner@pangkasrapi.test` / `demo12345`. Password di-hash Argon2id saat seeding. **Jangan pakai kredensial demo di produksi.**

## 5. Menjalankan Tes

```sh
gofmt -l .
go vet ./...
TEST_DATABASE_URL='postgres://postgres:postgres@localhost:5432/reservasi_umkm_test?sslmode=disable' \
  go test -race -p 1 ./...
go build ./cmd/api
govulncheck ./...
```
- Pastikan database test sudah dimigrasi (helper test boleh menjalankan migrasi ke `TEST_DATABASE_URL` atau siapkan manual lewat `migrate`).
- Tes integrasi/concurrency tidak boleh dijalankan terhadap `DATABASE_URL` dev/prod.

## 6. Dockerfile (Issue #3)

- Multi-stage: build stage `golang:1.25-alpine` → runtime minimal `distroless/static-debian12:nonroot`.
- Binary di-build dengan `CGO_ENABLED=0` bila memungkinkan; user non-root; expose port 8080.
- **Wajib `import _ "time/tzdata"` di `cmd/api/main.go`** atau sertakan paket `tzdata` di image, agar `time.LoadLocation("Asia/Jakarta")` tidak gagal di container minimal.
- Jangan bake `.env`/secret ke image; kirim lewat environment platform.
- Pin base image ke versi/digest; jalankan container read-only bila memungkinkan.

## 7. Checklist Produksi (MVP)

1. **Environment**
   - `APP_ENV=production`
   - `JWT_SECRET` baru, acak ≥ 32 byte; aplikasi wajib gagal start jika masih default/lemah.
   - `CORS_ALLOWED_ORIGINS` tepat domain FE produksi (HTTPS, tanpa wildcard).
   - `COOKIE_SECURE=true`; `COOKIE_SAME_SITE` sesuai topologi domain (lihat OD-05 di `decisions.md`).
   - `DATABASE_URL` memakai role aplikasi non-superuser tanpa hak DDL; pertimbangkan `sslmode=require`.
   - `TRUSTED_PROXIES` diisi CIDR reverse proxy/load balancer jika ada; jika tidak, biarkan kosong.
2. **Database**
   - Migrasi `000001_init_schema.up.sql` sukses; ekstensi `pgcrypto` & `btree_gist` aktif.
   - Backup rutin & uji restore (minimal prosedur manual terdokumentasi).
   - Seed demo **tidak** dijalankan di produksi; buat akun usaha pilot dengan password kuat di luar seeder demo.
3. **Keamanan**
   - HTTPS aktif di reverse proxy/platform; HSTS aktif; security headers & CORS diverifikasi.
   - Rate limiter aktif; jika multi-instance, catat batas in-memory dan rencanakan shared store (Redis) sebagai follow-up.
   - `govulncheck ./...` bersih; temuan pentest akhir sudah ditriase/diperbaiki.
   - Log tidak memuat PII/secret; `request_id` terlihat di response error.
4. **Operasional**
   - `GET /healthz` dipantau uptime monitor.
   - Structured JSON log (`slog`) ke stdout platform.
   - Graceful shutdown & HTTP server timeouts aktif.
   - Alert minimum: error 5xx, lonjakan 401/429, health check gagal.

## 8. Batas MVP Deploy

- Tidak perlu Kubernetes/microservices/message broker; satu binary Go + satu PostgreSQL cukup.
- Pentest hanya pada lingkungan staging/lokal dengan data dummy dan izin tertulis; jangan menyerang produksi.
