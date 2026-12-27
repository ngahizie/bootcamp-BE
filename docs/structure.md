# Arsitektur & Struktur Backend (`bootcamp-BE`)

Dokumen ini menetapkan struktur folder, batas layer, konvensi, konfigurasi, dan mekanisme wiring backend. Ini adalah acuan bila berbeda dengan `../Docs/structure.md` untuk hal teknis backend.

## 1. Diagram Arsitektur

```text
[Browser / FE React]
      │ HTTPS JSON /api/v1/*  (cookie HttpOnly untuk admin)
      ▼
┌─────────────────────────────────────────────────────────┐
│ bootcamp-BE (Go, chi v5)                                │
│  router → middleware chain → handler → service → repo   │
│                                     │                   │
│                                     ▼                   │
│                        domain (struct, constants, error)│
│  internal/pkg: phone, bookingcode, timeutil, validator  │
└──────────────────────────┬──────────────────────────────┘
                           │ pgx/v5 pgxpool (parameterized SQL, tx)
                           ▼
              PostgreSQL 16+ (lokal: 18.3)
              • businesses, users, services, bookings
              • business_weekly_holidays, business_special_holidays
              • exclusion constraint anti double-booking
```

## 2. Tech Stack Final

| Komponen | Pilihan | Alasan |
|---|---|---|
| Bahasa | Go 1.25+ (lokal 1.27.2) | Idiomatik, stdlib kuat, mudah di-test |
| HTTP router | `github.com/go-chi/chi/v5` | Ringan, idiomatik `net/http`, middleware mudah, tanpa lock-in |
| DB driver | `github.com/jackc/pgx/v5` (`pgxpool`) | Native PostgreSQL, parameterized query, tx/locking jelas |
| Akses DB | SQL manual parameterized di `repository/` | Transparan, mudah audit; tanpa ORM |
| Migrasi | `golang-migrate` CLI (`migrate`) | File SQL berurutan, down migration lokal; CLI sudah terpasang |
| Auth | `github.com/golang-jwt/jwt/v5` + `golang.org/x/crypto/argon2` | JWT standar + Argon2id (rekomendasi OWASP) |
| Validasi | `github.com/go-playground/validator/v10` + validasi domain eksplisit | Tag format di handler/DTO, aturan bisnis di service |
| Logging | `log/slog` JSON | Stdlib, structured |
| Config | Env vars + `godotenv` hanya untuk dev lokal | 12-factor; secret tidak di kode |
| Testing | `testing` stdlib + PostgreSQL nyata (`TEST_DATABASE_URL`) | Tanpa mock DB untuk constraint/tx |
| CLI/Dev | `Makefile`, `docker-compose.yml`, `Dockerfile` multi-stage | Reproducible lokal & deploy |

> Catatan: `time/tzdata` di-import di `cmd/api/main.go` (`import _ "time/tzdata"`) agar `Asia/Jakarta` tersedia di image minimal.

## 3. Struktur Folder

```text
bootcamp-BE/
├── cmd/
│   ├── api/
│   │   └── main.go                  # entrypoint HTTP, wiring, graceful shutdown
│   └── seed/
│       └── main.go                  # seeder idempotent data demo (non-produksi)
├── internal/
│   ├── config/
│   │   ├── config.go                # load & validasi env, fail-fast
│   │   ├── env.go                   # helper baca env
│   │   └── config_test.go
│   ├── database/
│   │   ├── postgres.go              # pgxpool init, ping
│   │   ├── tx.go                    # BeginTx/commit/rollback helper + error mapping
│   │   └── migration_test.go        # integration test constraint (TEST_DATABASE_URL)
│   ├── domain/
│   │   ├── business.go              # Business, WeeklyHoliday, SpecialHoliday
│   │   ├── service.go               # Service
│   │   ├── booking.go               # Booking, Status, Source, Slot
│   │   ├── user.go                  # User (tanpa password hash keluar domain publik)
│   │   └── errors.go                # sentinel error: ErrSlotConflict, ErrNotFound, ...
│   ├── repository/
│   │   ├── business_repo.go
│   │   ├── service_repo.go
│   │   ├── booking_repo.go          # overlap query, tx insert, status update, locks
│   │   └── user_repo.go
│   ├── service/
│   │   ├── slot_engine.go           # kalkulasi slot (pure, mudah di-test)
│   │   ├── slot_engine_test.go
│   │   ├── booking_service.go       # create online/walk-in, status, estimasi, masking
│   │   ├── business_service.go      # profil & pengaturan usaha
│   │   ├── service_service.go       # CRUD layanan
│   │   └── auth_service.go          # login, verifikasi password Argon2id, JWT
│   ├── handler/
│   │   ├── response.go              # envelope sukses/error + mapping error domain
│   │   ├── decode.go                # JSON decode ketat (MaxBytesReader, unknown field)
│   │   ├── health_handler.go        # GET /healthz
│   │   ├── public_handler.go
│   │   ├── auth_handler.go
│   │   └── admin_handler.go
│   ├── middleware/
│   │   ├── request_id.go
│   │   ├── logger.go
│   │   ├── recovery.go
│   │   ├── security_headers.go
│   │   ├── cors.go
│   │   ├── ratelimit.go
│   │   ├── auth.go
│   │   └── csrf_origin.go           # validasi Origin untuk mutasi cookie-auth
│   ├── router/
│   │   └── router.go                # registrasi route & urutan middleware
│   └── pkg/
│       ├── apiresponse/             # envelope sukses/error JSON
│       ├── reqctx/                  # request ID di context
│       ├── phone/                   # normalize + mask WA (issue #7)
│       ├── bookingcode/             # generator kode acak crypto/rand (issue #7)
│       ├── timeutil/                # load location, parse date/time, now provider (issue #7)
│       └── validate/                # helper validasi URL, tanggal, pagination (issue #7)
├── migrations/
│   ├── 000001_init_schema.up.sql
│   └── 000001_init_schema.down.sql  # (opsional untuk lokal; jangan dijalankan di prod)
├── docs/                            # dokumen ini (single source of truth BE)
├── .github/
│   └── ISSUE_TEMPLATE/              # feature.md, bug.md, security.md, task.md
├── docker-compose.yml               # PostgreSQL lokal (dev)
├── Dockerfile                       # multi-stage, non-root, tzdata
├── Makefile
├── .env.example
├── .gitignore
├── .dockerignore                  # kecualikan .env, bin/, tmp/ dari build context
├── go.mod
└── go.sum
```

### 3.1 Aturan Folder
- Tidak ada kode aplikasi di root repo kecuali file konfigurasi/build.
- Dilarang package `utils`, `common`, `helpers` global. Utilitas murni ke `internal/pkg/<domain>`.
- Test diletakkan di samping file yang diuji (`*_test.go`); integration test DB di `internal/repository/` dan boleh memakai build tag atau helper `testdb`.
- File sementara/scratch ke `tmp/` (masuk `.gitignore`), bukan root repo.

## 4. Batas Dependency Layer

```text
router ──► middleware ──► handler ──► service ──► repository ──► database/PostgreSQL
   │                          │            │
   └──────────────────────────┴────────────┴──► domain
```

| Layer | Boleh import | Dilarang |
|---|---|---|
| `domain` | stdlib | `pgx`, `net/http`, package internal lain |
| `repository` | `pgx`, `domain`, `database` | `net/http`, `handler`, `service` |
| `service` | `domain`, `repository` (interface/impl), `pkg/*`, stdlib | `pgx` langsung, `net/http` |
| `handler` | `service`, `domain`, `pkg/validate`, `net/http`, chi | `pgx`, SQL, aturan bisnis |
| `middleware` | `net/http`, `service` (mis. JWT verifier), `domain` | SQL |
| `router` | chi, `handler`, `middleware`, `config` | SQL, aturan bisnis |
| `pkg/*` | stdlib | package internal aplikasi (kecuali util murni) |

- `handler` **tidak boleh** melakukan query atau keputusan bisnis; hanya decode/validasi format, memanggil service, menulis response.
- `service` **tidak boleh** menulis SQL; semua akses data lewat repository.
- `repository` **tidak boleh** mengembalikan error HTTP; gunakan sentinel/domain error.
- Semua method yang menyentuh DB menerima `ctx context.Context` parameter pertama dan diteruskan sampai query.

## 5. Routing & Middleware

### 5.1 Urutan Middleware (luar → dalam)
1. `RequestID` — buat `request_id` (UUID/random) masuk context & response header `X-Request-ID`.
2. `Logger` — log setelah response selesai: method, path, status, durasi, request_id, user_id/business_id bila ada (tanpa PII/body).
3. `Recovery` — tangkap panic, log stack (server-only), response `500 INTERNAL_ERROR` generik + request_id.
4. `SecurityHeaders` — `X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`, `Permissions-Policy`, HSTS (jika produksi/HTTPS).
5. `CORS` — whitelist `CORS_ALLOWED_ORIGINS`, `Allow-Credentials: true`, method/header eksplisit; preflight `OPTIONS` short-circuit.
6. Route group `/healthz` (tanpa rate limit ketat).
7. Route group `/api/v1`:
   - Publik: rate limit per endpoint (`POST /bookings`, `GET slots`, `GET ticket`) atau global limiter.
   - Auth: `POST /auth/login` dengan limiter login khusus.
   - Admin: `Auth` middleware (verifikasi JWT dari cookie `admin_session`, inject `user_id`, `business_id` ke context) → `CSRFOrigin` untuk method mutasi → handler.

### 5.2 Daftar Route
```text
GET    /healthz
GET    /api/v1/businesses/{slug}
GET    /api/v1/businesses/{slug}/slots
POST   /api/v1/bookings
GET    /api/v1/bookings/{kode_booking}
POST   /api/v1/auth/login
GET    /api/v1/auth/me
POST   /api/v1/auth/logout
GET    /api/v1/admin/bookings
POST   /api/v1/admin/bookings/walk-in
PATCH  /api/v1/admin/bookings/{id}/status
GET    /api/v1/admin/services
POST   /api/v1/admin/services
PUT    /api/v1/admin/services/{id}
PATCH  /api/v1/admin/services/{id}/toggle
GET    /api/v1/admin/business
PUT    /api/v1/admin/business
```
- Path param & query divalidasi ketat (UUID, format tanggal `YYYY-MM-DD`, jam `HH:MM` 24-jam).
- Method tidak dikenal → `405` envelope error (konsisten).
- Tidak ada endpoint hard delete layanan di MVP.

## 6. Error Handling & Envelope

Format sukses:
```json
{ "success": true, "data": {}, "meta": {} }
```
`meta` opsional; error:
```json
{
  "success": false,
  "error": {
    "code": "SLOT_ALREADY_BOOKED",
    "message": "Maaf, slot jam ini baru saja terisi. Silakan pilih jam lain",
    "details": {}
  }
}
```
- Mapping sentinel error → HTTP ada di satu tempat (`handler/response.go`), bukan tersebar di tiap handler.
- `500` tidak pernah menampilkan `err.Error()` mentah, SQL, stack trace, atau path file; hanya pesan generik + `request_id`.
- `details` hanya untuk error validasi field yang aman (tidak membocorkan data tenant lain).
- Semua unknown error di-log lengkap di server (tanpa PII), response tetap generik.

## 7. Konfigurasi & Environment Variables

Semua env dibaca & divalidasi di `internal/config` saat startup; aplikasi gagal start jika wajib tidak ada/tidak valid.

| Variable | Wajib | Default | Keterangan |
|---|---|---|---|
| `APP_ENV` | ya | `development` | `development`/`test`/`production`; `production` mematikan detail error & seed demo |
| `PORT` | platform | — | Port dari platform hosting (Vercel/Railway); bila terisi, menang atas `APP_PORT` |
| `APP_PORT` | tidak | `8080` | Port HTTP lokal/Docker bila `PORT` tidak terisi |
| `APP_TIMEZONE` | tidak | `Asia/Jakarta` | Fallback timezone; lokasi IANA valid |
| `DATABASE_URL` | ya | — | DSN PostgreSQL (`postgres://...`), role owner/`BYPASSRLS` (Supabase `postgres`) karena RLS tanpa policy |
| `TEST_DATABASE_URL` | tes | — | DSN DB tes terpisah; wajib untuk integration test |
| `JWT_SECRET` | ya | — | ≥ 32 byte acak; **wajib gagal startup jika kurang/default di production** |
| `JWT_EXPIRES_HOURS` | tidak | `24` | Masa berlaku token admin (1..168) |
| `COOKIE_SECURE` | tidak | `true` di production, `false` di dev | Set `Secure` pada cookie sesi |
| `COOKIE_SAME_SITE` | tidak | `Lax` | `Lax`/`Strict`/`None`; `None` wajib `COOKIE_SECURE=true` |
| `CORS_ALLOWED_ORIGINS` | ya | — (dev: `http://localhost:5173`) | Comma-separated origin eksplisit, tanpa wildcard |
| `BOOKING_BUFFER_MINUTES` | tidak | `15` | Buffer minimal sebelum slot hari ini |
| `SLOT_GRANULARITY_MINUTES` | tidak | `15` | Langkah kandidat slot (kelipatan 5, 5..60) |
| `RATE_LIMIT_BOOKING_PER_MIN` | tidak | `10` | Per IP untuk `POST /bookings` |
| `RATE_LIMIT_LOGIN_PER_MIN` | tidak | `5` | Kegagalan login per IP+identifier (admin/pelanggan/Google) + register per IP; agregat kegagalan per IP 6× nilai ini |
| `RATE_LIMIT_SLOTS_PER_MIN` | tidak | `60` | Per IP untuk `GET slots` |
| `RATE_LIMIT_TICKET_PER_MIN` | tidak | `30` | Per IP untuk `GET ticket` |
feat/38-pagination-rate-limit
| `RATE_LIMIT_DIRECTORY_PER_MIN` | tidak | `60` | Per IP untuk `GET /api/v1/public/businesses` (direktori UMKM) |
| `TRUSTED_PROXIES` | tidak | kosong | CIDR proxy tepercaya untuk `X-Forwarded-For`; kosong = pakai RemoteAddr |
| `TRUSTED_PROXIES` | tidak | kosong | CIDR reverse proxy sendiri untuk `X-Forwarded-For`, atau token `vercel` khusus deployment Vercel; kosong = pakai RemoteAddr; `/0` ditolak |
main
| `LOG_LEVEL` | tidak | `info` | `debug`/`info`/`warn`/`error` |
| `DB_MAX_CONNS` | tidak | `10` | Ukuran pool pgx; Vercel `1` (transaction pooler Supabase 6543), Railway ±`5`, lokal `10` |

`.env.example` hanya berisi placeholder; `.env` masuk `.gitignore`. `godotenv` hanya dimuat di `APP_ENV!=production` atau saat dev/test bila file ada.

## 8. Komponen Penting

### 8.1 Database & Transaksi
- `pgxpool.Pool` dibuat sekali di `cmd/api/main.go`, di-inject ke repository.
- Helper transaksi menjalankan `BeginTx` (default isolation, atau sesuai kebutuhan), rollback otomatis saat error/panic, commit sukses.
- Booking creation mengikuti protokol `database.md` §6 (advisory xact lock + exclusion constraint).
- Error PostgreSQL diperiksa dengan `errors.As(err, *pgconn.PgError)` lalu dipetakan sentinel error.

### 8.2 Auth Middleware
- Membaca token dari cookie `admin_session` (primary). Tidak menerima `business_id` dari request.
- Memverifikasi dengan `jwt.WithValidMethods([]string{"HS256"})`, cek `exp`/`iat`/`iss`, ekstrak `sub` & `bid` → context key typed.
- Gagal → `401 UNAUTHORIZED`, tanpa detail alasan internal.
- `CSRFOrigin` memeriksa `Origin`/`Referer` untuk request mutasi yang memakai cookie terhadap daftar `CORS_ALLOWED_ORIGINS`; gagal → `403` (kode error ditetapkan di `api-contract.md` saat implementasi, jangan mengarang tanpa update dokumen).

### 8.3 Logging
- `slog` JSON handler; semua log punya `request_id`, `method`, `path`, `status`, `duration_ms`.
- Field terlarang di log: `password`, `password_hash`, `Authorization`, `Cookie`, `Set-Cookie`, `JWT_SECRET`, nomor WA penuh, nama pelanggan penuh (jika tidak diperlukan), catatan pelanggan.
- Event keamanan yang dicatat: login sukses/gagal (tanpa email mentah? boleh hash/ID), authz ditolak, rate limit kena, transisi status booking (booking id, status, actor user id), konflik slot.

### 8.4 Time & Uang
- `timeutil.Now`/provider clock di-inject agar slot engine & tes deterministik.
- Tidak pernah memakai `time.Local`; semua perhitungan slot memakai location `businesses.timezone`.
- Harga `int64` rupiah; format tampilan uang dilakukan FE.

## 9. Migrasi & Seeder

- Migrasi SQL ada di `migrations/`, penamaan `000001_nama.up.sql` / `.down.sql`.
- Aplikasi **tidak** menjalankan migrasi otomatis saat start; gunakan `make migrate-up` / CLI `migrate` dengan `DATABASE_URL`.
- Seeder `cmd/seed` idempotent (`ON CONFLICT DO NOTHING` / upsert deterministik), menolak berjalan jika `APP_ENV=production`.
- Seed booking dibuat relatif terhadap tanggal hari ini WIB, bebas bentrok, dan mencakup variasi status; tanggal libur seed (Senin) tidak boleh membuat data bentrok.
- Skrip UAT backend `scripts/uat.sh` (target `make uat`) menjalankan alur end-to-end terhadap server lokal ber-DB dummy: healthz, profil publik, slot, booking online, tiket (WA masked), login admin + cookie, antrean, PATCH status, cancel → slot kembali, walk-in tanpa WA, libur khusus, toggle layanan, dan 401 tanpa cookie. Hasil UAT dicatat di `docs/uat-report.md`.
- Detail data seed ada di `database.md` §8.

## 10. Makefile Target

File `Makefile` sudah tersedia (issue #3). Target `test` dan `migrate-*` memuat `.env` lokal bila ada, lalu memakai `TEST_DATABASE_URL`/`DATABASE_URL`. Target `seed` menjalankan seeder demo (`cmd/seed`), target `uat` menjalankan `scripts/uat.sh` terhadap server lokal, dan `vuln` butuh `govulncheck` terpasang. Lihat isi `Makefile` untuk perintah persisnya.

## 11. Konvensi Penamaan File & Kode

| Konteks | Konvensi | Contoh |
|---|---|---|
| File Go | `snake_case.go` Inggris | `slot_engine.go`, `booking_repo.go`, `auth_handler.go` |
| Package | lowercase Inggris | `repository`, `service`, `handler` |
| Tipe/interface | PascalCase Inggris | `BookingService`, `BookingRepository` |
| Fungsi/method | PascalCase exported, camelCase unexported, Inggris | `CreateOnlineBooking`, `normalizeWhatsApp` |
| Konstanta | PascalCase atau UPPER untuk konstanta domain | `StatusPending`, `DefaultSlotGranularity` |
| JSON field | snake_case Indonesia sesuai kontrak | `kode_booking`, `jam_mulai` |
| Tabel/kolom DB | snake_case; tabel jamak | `bookings`, `jam_selesai` |
| Error sentinel | `Err...` Inggris | `ErrSlotConflict`, `ErrServiceInactive` |
| Migration | `NNNNNN_snake_case.up.sql` | `000001_init_schema.up.sql` |
| Env | `UPPER_SNAKE_CASE` | `DATABASE_URL` |
| Test | `Test<Subject>_<Scenario>` | `TestSlotEngine_HidesBreakOverlap` |

Aturan lengkap konvensi kode & komentar ada di `agent.md` §3.
