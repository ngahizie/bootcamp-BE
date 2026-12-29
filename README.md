# bootcamp-BE

Backend **Sistem Reservasi & Antrean UMKM (MVP)** — Go + PostgreSQL.

> **Status saat ini:** fondasi proyek sudah jalan (migrasi database, config, router, middleware dasar, `GET /healthz`, Makefile, Docker). Endpoint fitur (auth, layanan, slot, booking, tiket, antrean) masih dikerjakan di issue #4–#16. Dokumentasi lengkap ada di [`docs/`](./docs/README.md), termasuk [`docs/deployment.md`](./docs/deployment.md).

## Teknologi

- Go 1.26.12+ (sesuai `toolchain` di `go.mod`; lokal terverifikasi 1.27.2)
- PostgreSQL 16+ (lokal terverifikasi 18.3), ekstensi `pgcrypto` dan `btree_gist`
- `chi/v5`, `pgx/v5` (`pgxpool`), `golang-migrate`, `log/slog`
- Docker multi-stage (`golang:1.26.12-alpine` → `distroless/static-debian12:nonroot`)

## Menjalankan di Lokal

### 1. Siapkan database

Pakai PostgreSQL lokal:

```sh
createdb reservasi_umkm
createdb reservasi_umkm_test
```

Atau jalankan PostgreSQL lewat Docker Compose (khusus dev):

```sh
docker compose up -d postgres
```

### 2. Isi environment

```sh
cp .env.example .env
```

Sesuaikan `DATABASE_URL` dan `TEST_DATABASE_URL` dengan PostgreSQL lokalmu, lalu isi `JWT_SECRET` dengan string acak minimal 32 byte:

```sh
openssl rand -hex 32
```

`.env` sudah masuk `.gitignore`; **jangan pernah commit secret atau `.env`**.

### 3. Migrasi dan jalankan

```sh
make migrate-up
make run
```

Cek health check:

```sh
curl http://localhost:8080/healthz
```

Respons saat database siap:

```json
{"status":"ok","database":"up","timezone":"Asia/Jakarta"}
```

Jika database mati, endpoint mengembalikan `503` dengan respons generik tanpa detail internal.

> `make seed` mengisi data demo (idempotent, menolak `APP_ENV=production`); `make uat` menjalankan UAT backend end-to-end terhadap server lokal. Laporan hasil UAT: `docs/uat-report.md`.

## Menjalankan Tes

```sh
make test    # go test -race -p 1 ./... (memuat .env lokal bila ada)
make vet
make build
```

Tes integrasi database memakai `TEST_DATABASE_URL` yang menunjuk database tes terpisah, bukan database dev/produksi. Jika `TEST_DATABASE_URL` tidak diset, tes integrasi PostgreSQL akan di-skip dengan pesan jelas.

## Deploy

Ringkasan langkah produksi (checklist lengkap: [`docs/deployment.md`](./docs/deployment.md)):

### Opsi A — Docker (disarankan untuk server/container platform)

1. Build image dari root repo:
   ```sh
   docker build -t bootcamp-be:latest .
   ```
2. Siapkan PostgreSQL produksi dan jalankan migrasi **sebelum** aplikasi start, memakai role/DSN yang punya hak migrasi:
   ```sh
   migrate -path migrations -database "$DATABASE_URL_MIGRATE" up
   ```
3. Jalankan container dengan environment produksi (jangan bake `.env` ke image):
   ```sh
   docker run -d --name bootcamp-be -p 127.0.0.1:8080:8080 \
     --env-file .env.production \
     bootcamp-be:latest
   ```
   `.env.production` diisi variabel yang sama dengan `.env.example`, tapi nilainya produksi (lihat di bawah).
4. Pasang reverse proxy (Nginx/Caddy) di depan container untuk HTTPS dan teruskan `Host`/`X-Forwarded-*` bila perlu.

### Opsi B — Binary + systemd

1. Build binary statis:
   ```sh
   CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/api ./cmd/api
   ```
2. Salin `bin/api` ke server, buat user sistem non-root, dan simpan environment di file dengan permission ketat (mis. `/etc/bootcamp-be/api.env`, mode `600`).
3. Jalankan migrasi sekali dari mesin/role migrasi:
   ```sh
   migrate -path migrations -database "$DATABASE_URL_MIGRATE" up
   ```
4. Jalankan service dengan `Restart=on-failure`, `ExecStart=/opt/bootcamp-be/api`, lalu arahkan reverse proxy HTTPS ke `127.0.0.1:8080`.
5. Kirim `SIGTERM` saat deploy/restart; aplikasi sudah menangani graceful shutdown.

### Hosting: Vercel (Go) + Supabase — utama, Railway — fallback

Keputusan hosting saat ini (ADR-008 di `docs/decisions.md`): backend Go di **Vercel** (preset Go, region Singapore `sin1`, lihat `vercel.json`), database PostgreSQL di **Supabase** (region Singapore `ap-southeast-1`). Jika Vercel tidak bisa dipakai, fallback-nya **Railway** memakai `Dockerfile` + `railway.json` yang sudah ada, dengan database Supabase yang sama — tidak perlu migrasi data.

Aturan koneksi Supabase:

- **Runtime di Vercel** memakai **transaction pooler** (port `6543`, `sslmode=require`) dengan `DB_MAX_CONNS=1` per instance. Kode otomatis memakai pgx `QueryExecModeExec` untuk port 6543 karena transaction pooler tidak mendukung named prepared statement.
- **Migrasi** dijalankan terpisah lewat **session pooler / koneksi langsung** (port `5432`), tidak pernah lewat transaction pooler, dan tidak otomatis saat aplikasi start.
- Hanya backend Go yang boleh mengakses database: jangan beri grant tabel ke role `anon`/`authenticated` Supabase, aktifkan **RLS di semua tabel publik**, dan cek Security Advisors sampai bersih.
- Aplikasi membaca `PORT` dari platform (Vercel/Railway) dan nilai itu menang atas `APP_PORT`.
- Di Railway, session pooler (5432) boleh dipakai untuk runtime; `DB_MAX_CONNS` sekitar 5.

Batasan yang harus diantisipasi:

- Runtime Go di Vercel masih **Beta** dan bersifat serverless: cocok untuk demo/UAT/MVP, bukan satu-satunya tumpuan produksi kritis. Rate limit in-memory hanya berlaku per instance.
- Database free tier dibatasi storage/koneksi dan bisa pause. Jangan pakai untuk data pelanggan asli tanpa backup.
- Jika FE dan BE berbeda domain, cookie login bisa tidak terkirim. Gunakan `COOKIE_SAME_SITE=None` + `COOKIE_SECURE=true` dengan cek Origin yang benar, atau satukan domain (lihat OD-05 di `docs/decisions.md`).
- `APP_ENV=production` tetap mewajibkan `JWT_SECRET` acak, CORS HTTPS, dan `DATABASE_URL` dengan SSL.

Kalau nanti dipakai UMKM beneran (butuh proses persisten, WebSocket, atau background job), pindah ke Railway/paket berbayar — jalurnya sudah disiapkan di atas.

### Environment produksi minimum

```env
APP_ENV=production
# PORT di-inject platform (Vercel/Railway) dan menang atas APP_PORT
APP_PORT=8080
APP_TIMEZONE=Asia/Jakarta
DATABASE_URL=postgres://app_user:password_kuat@db-host:5432/reservasi_umkm?sslmode=require
JWT_SECRET=<acak-minimal-32-byte>
JWT_EXPIRES_HOURS=24
COOKIE_SECURE=true
COOKIE_SAME_SITE=Lax
CORS_ALLOWED_ORIGINS=https://domain-fe-kamu
LOG_LEVEL=info
DB_MAX_CONNS=1
```

Catatan penting:

- `APP_ENV=production` mewajibkan `JWT_SECRET` kuat dan `CORS_ALLOWED_ORIGINS` berisi origin HTTPS yang valid (tanpa `*`).
- `COOKIE_SECURE=true` wajib di produksi. Jika FE dan BE beda site, sesuaikan `COOKIE_SAME_SITE` (lihat OD-05 di `docs/decisions.md`).
- Gunakan role database aplikasi yang **bukan superuser dan tanpa hak DDL**; role migrasi dipisah.
- Jangan jalankan migrasi otomatis dari aplikasi; aplikasi tidak auto-migrate saat start.
- Jangan jalankan seed demo di produksi.
- Pantau `GET /healthz`, log JSON di stdout, dan aktifkan HTTPS/HSTS di reverse proxy.
- `docker-compose.yml` di repo ini hanya untuk PostgreSQL lokal (dev), bukan deployment produksi.

## Dokumentasi

- [`docs/README.md`](./docs/README.md) — indeks dokumentasi backend
- [`docs/deployment.md`](./docs/deployment.md) — setup lokal & checklist rilis
- [`docs/prd.md`](./docs/prd.md), [`docs/api-contract.md`](./docs/api-contract.md), [`docs/database.md`](./docs/database.md), [`docs/security.md`](./docs/security.md), [`docs/testing.md`](./docs/testing.md)
