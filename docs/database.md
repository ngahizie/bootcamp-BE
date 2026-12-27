# Desain Database PostgreSQL — Backend (`bootcamp-BE`)

Dokumen ini adalah rancangan database detail untuk backend. Semua tabel, relasi, foreign key, constraint, indeks, dan protokol transaksi di sini **mengikat implementasi**.

| Atribut | Detail |
|---|---|
| Target | PostgreSQL 16+ (diverifikasi di PostgreSQL 18.3 lokal) |
| Ekstensi | `pgcrypto` (kompatibilitas `gen_random_uuid`), `btree_gist` (exclusion constraint) |
| Status | Migration file `migrations/000001_init_schema.{up,down}.sql` sudah dibuat dan diuji di PostgreSQL 18.3 pada 2026-12-23 (issue #2) |
| Acuan | `../Docs/database.md` + koreksi integritas yang dicatat di §7 |

> **Perbedaan penting dari `../Docs/database.md`:** daftar hari libur dinormalisasi menjadi dua tabel ber-FK (`business_weekly_holidays`, `business_special_holidays`), dan `bookings` memakai **composite FK** `(service_id, business_id) → services(id, business_id)` agar booking tidak bisa merujuk layanan milik usaha lain. Detail di `decisions.md` ADR-002.

## 1. Prinsip Desain

1. **Integritas dijaga di database, bukan hanya di aplikasi.** Foreign key, check constraint, unique, dan exclusion constraint memastikan data tetap benar walau ada bug service atau jalur tulis lain.
2. **Satu sumber kebenaran slot:** semua booking (online/walk-in) di tabel `bookings`; status aktif (`menunggu`, `sedang_dilayani`) dikunci exclusion constraint.
3. **Multi-tenant eksplisit:** `business_id` ada di `users`, `services`, `bookings`, dan tabel child businesses. Booking tidak boleh memakai layanan tenant lain (dijaga composite FK).
4. **Waktu lokal usaha disimpan sebagai `DATE` + `TIME`** (tanpa timezone) untuk `tanggal`, `jam_mulai`, `jam_selesai`, karena slot adalah jam dinding di timezone usaha (`businesses.timezone`, default `Asia/Jakarta`). Audit memakai `TIMESTAMPTZ`.
5. **Uang integer rupiah** (`INTEGER` cukup untuk MVP, dibatasi ≤ 100.000.000).
6. **Normalisasi data berulang:** hari libur rutin (0–6) dan tanggal libur khusus menjadi baris tabel dengan PK komposit, bukan JSONB bebas yang sulit divalidasi.
7. **Riwayat tidak dihapus paksa:** layanan dinonaktifkan (`is_active=false`), bukan dihapus; booking merujuk layanan dengan `ON DELETE RESTRICT`.

## 2. ERD

```mermaid
erDiagram
    businesses ||--o{ users : "has admin"
    businesses ||--o{ services : "offers"
    businesses ||--o{ bookings : "owns"
    services ||--o{ bookings : "booked for"
    businesses ||--o{ business_weekly_holidays : "closed weekly on"
    businesses ||--o{ business_special_holidays : "closed on date"

    businesses {
        uuid id PK
        varchar slug UK
        varchar nama_usaha
        text deskripsi
        text alamat
        text link_gmaps "nullable"
        varchar no_wa
        time jam_buka
        time jam_tutup
        time jam_istirahat_mulai "nullable"
        time jam_istirahat_selesai "nullable"
        boolean enable_staff_selection
        varchar timezone
        timestamptz created_at
        timestamptz updated_at
    }

    business_weekly_holidays {
        uuid business_id PK,FK
        smallint weekday PK "0=Minggu..6=Sabtu"
    }

    business_special_holidays {
        uuid business_id PK,FK
        date holiday_date PK
        varchar reason "nullable"
    }

    users {
        uuid id PK
        uuid business_id FK
        varchar email UK
        varchar password_hash
        timestamptz created_at
        timestamptz updated_at
    }

    services {
        uuid id PK
        uuid business_id FK
        varchar nama_layanan
        integer harga
        integer durasi_menit
        boolean is_active
        timestamptz created_at
        timestamptz updated_at
    }

    bookings {
        uuid id PK
        uuid business_id FK
        uuid service_id FK "composite dengan business_id"
        varchar kode_booking UK
        varchar nama_pelanggan
        varchar no_wa "nullable untuk walk_in"
        text catatan "nullable"
        date tanggal
        time jam_mulai
        time jam_selesai
        varchar status
        varchar sumber
        int4range slot_range "generated, [mulai,selesai) menit"
        timestamptz created_at
        timestamptz updated_at
    }
```

### Kardinalitas & Makna Relasi
- `businesses (1) ── (N) users`: satu usaha bisa punya satu/lebih akun admin; setiap user wajib terikat satu usaha.
- `businesses (1) ── (N) services`: layanan hanya milik satu usaha.
- `businesses (1) ── (N) bookings`: booking milik satu usaha (denormalisasi terukur untuk query tenant & exclusion constraint).
- `services (1) ── (N) bookings`: booking merujuk layanan; layanan tidak boleh dihapus jika punya booking (`RESTRICT`).
- `businesses (1) ── (N) business_weekly_holidays`: hari libur rutin per minggu (0–6).
- `businesses (1) ── (N) business_special_holidays`: tanggal libur khusus per usaha.

## 3. Kamus Tabel

### 3.1 `businesses`
Profil dan pengaturan operasional satu UMKM.

| Kolom | Tipe | Null | Default | Constraint/Catatan |
|---|---|---|---|---|
| `id` | UUID | no | `gen_random_uuid()` | PK |
| `slug` | VARCHAR(80) | no | — | UNIQUE; dipakai URL publik `/businesses/:slug` |
| `nama_usaha` | VARCHAR(150) | no | — | |
| `deskripsi` | TEXT | no | `''` | |
| `alamat` | TEXT | no | — | |
| `link_gmaps` | TEXT | yes | — | Validasi HTTPS + host allowlist di service/DB tidak dicek CHECK (regex URL di DB rapuh) |
| `no_wa` | VARCHAR(20) | no | — | `chk_business_wa_format`: CHECK `~ '^628[0-9]{8,12}$'` (sudah ada di migrasi & teruji); normalisasi `628xxx` di service |
| `jam_buka` | TIME | no | — | |
| `jam_tutup` | TIME | no | — | `chk_business_hours`: `jam_tutup > jam_buka` |
| `jam_istirahat_mulai` | TIME | yes | — | `chk_business_break`: keduanya NULL atau keduanya terisi dengan `jam_buka <= mulai < selesai <= jam_tutup` |
| `jam_istirahat_selesai` | TIME | yes | — | lihat di atas |
| `enable_staff_selection` | BOOLEAN | no | `FALSE` | MVP hanya `FALSE` (OD-01); disimpan untuk kompatibilitas kontrak |
| `timezone` | VARCHAR(64) | no | `'Asia/Jakarta'` | IANA timezone; validasi di service |
| `booking_mode` | VARCHAR(20) | no | default `'time_slot'`; CHECK in (`time_slot`,`table_capacity`); trigger menyinkronkan dari `category` (`restaurant-cafe` → `table_capacity`) (migrasi `000009`, issue #43) |
| `category` | VARCHAR(50) | yes | — | FK → `business_categories(slug)` (000008, issue #40); hanya `fashion-style`, `health`, `restaurant-cafe` |
| `area` | VARCHAR(100) | yes | — | Nama area/wilayah untuk pencarian direktori |
| `lat` | DOUBLE PRECISION | yes | — | `chk_business_lat`: NULL atau -90..90 |
| `lng` | DOUBLE PRECISION | yes | — | `chk_business_lng`: NULL atau -180..180; `chk_business_latlng_pair`: `(lat IS NULL) = (lng IS NULL)` (koordinat wajib berpasangan) |
| `rating` | NUMERIC(2,1) | no | `0` | `chk_business_rating`: 0..5; nilai `0` berarti belum ada rating |
| `foto_utama` | TEXT | yes | — | Foto utama kanonik (000008 menggantikan `image_url`); API direktori tetap mengembalikan alias `image_url` |
| `review_count` | INTEGER | no | `0` | CHECK ≥ 0 (000008) |
| `status_toko` | VARCHAR(30) | no | `'open'` | `open`/`closing_after_queue`/`closed` (000005) |
| `tutup_sampai_tanggal` | DATE | yes | — | Wajib NULL saat `status_toko='open'` (000005) |
| `starting_price` | BIGINT | yes | — | `chk_business_starting_price`: NULL atau ≥ 0 (rupiah) |
| `created_at` | TIMESTAMPTZ | no | `NOW()` | |
| `updated_at` | TIMESTAMPTZ | no | `NOW()` | Trigger `set_updated_at()` (000006) |

> Kolom direktori (`category` … `starting_price`) ditambahkan migrasi `000002_business_directory` (issue #26). Semua nullable kecuali `rating` (default 0) sehingga baris `businesses` lama tetap valid tanpa backfill. Atribut direktori belum dapat diubah lewat `PUT /api/v1/admin/business`.

### 3.2 `business_weekly_holidays`
Hari tutup rutin mingguan.

| Kolom | Tipe | Null | Constraint |
|---|---|---|---|
| `business_id` | UUID | no | FK → `businesses(id)` ON DELETE CASCADE |
| `weekday` | SMALLINT | no | CHECK `BETWEEN 0 AND 6`; 0=Minggu, 1=Senin, ..., 6=Sabtu (sesuai `time.Weekday` Go & `Date.getDay()` JS) |

PK komposit: `(business_id, weekday)` → hari yang sama tidak bisa diduplikasi.

### 3.3 `business_special_holidays`
Tanggal libur khusus (mis. cuti bersama).

| Kolom | Tipe | Null | Constraint |
|---|---|---|---|
| `business_id` | UUID | no | FK → `businesses(id)` ON DELETE CASCADE |
| `holiday_date` | DATE | no | PK bersama `business_id` |
| `reason` | VARCHAR(150) | yes | Opsional |

PK komposit: `(business_id, holiday_date)`.

### 3.4 `users`
Akun admin/pemilik usaha. **Bukan** akun pelanggan.

| Kolom | Tipe | Null | Constraint/Catatan |
|---|---|---|---|
| `id` | UUID | no | PK |
| `business_id` | UUID | no | FK → `businesses(id)` ON DELETE CASCADE |
| `email` | VARCHAR(150) | no | UNIQUE (login global); service menormalkan trim + lowercase |
| `password_hash` | VARCHAR(255) | no | Argon2id PHC string; tidak pernah keluar dari repository/service auth |
| `created_at` | TIMESTAMPTZ | no | `NOW()` |
| `updated_at` | TIMESTAMPTZ | no | `NOW()` |

### 3.5 `services`
Layanan yang dapat dibooking.

| Kolom | Tipe | Null | Constraint/Catatan |
|---|---|---|---|
| `id` | UUID | no | PK |
| `business_id` | UUID | no | FK → `businesses(id)` ON DELETE CASCADE |
| `nama_layanan` | VARCHAR(120) | no | Validasi 1–120 karakter setelah trim di service |
| `harga` | INTEGER | no | CHECK `>= 0 AND <= 100000000` (integer rupiah) |
| `durasi_menit` | INTEGER | no | CHECK `>= 5 AND <= 480 AND durasi_menit % 5 = 0` |
| `is_active` | BOOLEAN | no | `TRUE`; soft disable |
| `total_tables` | INTEGER | no | default `1`; CHECK `1..500`; jumlah meja mode `table_capacity` (migrasi `000009`, issue #43) |
| `max_guests` | SMALLINT | yes | CHECK `NULL` atau `1..50`; kapasitas orang per meja |
| `created_at` | TIMESTAMPTZ | no | `NOW()` |
| `updated_at` | TIMESTAMPTZ | no | `NOW()` |

Tambahan: **UNIQUE `(id, business_id)`** (`uq_services_id_business`) wajib agar bisa menjadi target composite FK dari `bookings`.

### 3.6 `bookings`
Sumber tunggal reservasi online & walk-in.

| Kolom | Tipe | Null | Constraint/Catatan |
|---|---|---|---|
| `id` | UUID | no | PK |
| `business_id` | UUID | no | FK → `businesses(id)` ON DELETE RESTRICT |
| `service_id` | UUID | no | bagian composite FK `(service_id, business_id)` → `services(id, business_id)` ON DELETE RESTRICT |
| `kode_booking` | VARCHAR(20) | no | UNIQUE; format `INV-` + 6 char alfabet acak (panjang 10) |
| `nama_pelanggan` | VARCHAR(120) | no | CHECK `char_length(btrim(nama_pelanggan)) BETWEEN 2 AND 120` |
| `no_wa` | VARCHAR(20) | yes | CHECK `NULL` atau `~ '^628[0-9]{8,12}$'`; untuk `online` wajib NOT NULL (CHECK `sumber = 'walk_in' OR no_wa IS NOT NULL`) |
| `catatan` | TEXT | yes | CHECK `NULL` atau panjang ≤ 250; string kosong dinormalkan ke NULL di service |
| `tanggal` | DATE | no | tanggal lokal usaha |
| `jam_mulai` | TIME | no | jam lokal usaha, presisi menit |
| `jam_selesai` | TIME | no | dihitung server = `jam_mulai + durasi_menit` |
| `status` | VARCHAR(20) | no | default `'menunggu'`; CHECK in (`menunggu`,`sedang_dilayani`,`selesai`,`batal`) |
| `sumber` | VARCHAR(20) | no | default `'online'`; CHECK in (`online`,`walk_in`) |
| `slot_range` | INT4RANGE | generated | `GENERATED ALWAYS AS (CASE WHEN jam_selesai > jam_mulai THEN int4range(menit(jam_mulai), menit(jam_selesai), '[)') ELSE NULL END) STORED` |
| `customer_id` | UUID | yes | FK → `customers(id)` ON DELETE SET NULL (migrasi `000004_customers`); NULL untuk booking tamu/walk-in |
| `booking_mode` | VARCHAR(20) | no | default `'time_slot'`; CHECK in (`time_slot`,`table_capacity`); disalin dari usaha saat booking dibuat (migrasi `000009`) |
| `jumlah_tamu` | SMALLINT | yes | CHECK `NULL` atau `1..50`; ditolak service bila melebihi `services.max_guests` |
| `expires_at` | TIMESTAMPTZ | yes | batas auto-cancel booking `menunggu`: kedatangan + 15 menit (semua kategori) |
| `cancel_reason` | VARCHAR(40) | yes | CHECK `NULL` atau in (`customer_cancel`,`owner_cancel`,`auto_expired_15m`,`store_closed`) |
| `created_at` | TIMESTAMPTZ | no | `NOW()` |
| `updated_at` | TIMESTAMPTZ | no | `NOW()` |
| — | CHECK | — | `chk_booking_time`: `jam_selesai > jam_mulai` |
| — | EXCLUDE | — | `excl_bookings_no_overlap`: `USING GIST (business_id WITH =, tanggal WITH =, slot_range WITH &&) WHERE booking_mode = 'time_slot' AND status IN ('menunggu','sedang_dilayani')` (issue #43) |

> **Kenapa `slot_range` memakai menit?** `jam_mulai`/`jam_selesai` adalah `TIME` lokal tanpa tanggal; mengubahnya ke `int4range` menit sejak 00:00 membuat operator overlap `&&` bekerja pada rentang half-open `[mulai, selesai)`. Booking `09:00–09:30` (`[540,570)`) dan `09:30–10:00` (`[570,600)`) tidak bentrok, sedangkan `09:15–09:45` (`[555,585)`) bentrok dan ditolak PostgreSQL dengan SQLSTATE `23P01`.

### 3.7 `customers` (migrasi `000004_customers`, issue #33)
Akun pelanggan SIRAM, terpisah dari `users` admin. Login lokal
(email/telepon + password Argon2id) atau Google OAuth.

| Kolom | Tipe | Null | Constraint/Catatan |
|---|---|---|---|
| `id` | UUID | no | PK |
| `nama` | VARCHAR(120) | no | CHECK panjang trim 2–120 |
| `email` | VARCHAR(150) | no | UNIQUE, lowercase |
| `telepon` | VARCHAR(20) | yes | UNIQUE, format `628…` |
| `kota` | VARCHAR(100) | no | default `''` |
| `password_hash` | VARCHAR(255) | yes | Argon2id; NULL untuk akun google-only |
| `provider` | VARCHAR(20) | no | `local` \| `google`; local wajib password, google wajib `google_sub` |
| `google_sub` | VARCHAR(255) | yes | UNIQUE, subject Google |
| `needs_profile_completion` | BOOLEAN | no | true bila telepon/kota belum lengkap |
| `created_at`/`updated_at` | TIMESTAMPTZ | no | `NOW()` |

RLS aktif tanpa policy + `REVOKE ALL` dari `anon`/`authenticated`
(Supabase); hanya backend Go yang mengakses. Linking Google ke akun
lokal menginvalidasi password lama (lihat `security.md` §6.5).
`avatar_url` dan index riwayat komposit ditambahkan migrasi
`000007_customers_hardening` (issue #40).

## 4. DDL Referensi (Terverifikasi)

DDL di bawah ini adalah isi `migrations/000001_init_schema.up.sql`. Sudah diuji di PostgreSQL 18.3 lokal lewat integration test `internal/database/migration_test.go` (setiap tes berjalan dalam transaksi yang di-rollback) dan sudah diterapkan ke database dev lokal `reservasi_umkm` lewat `make migrate-up` (issue #2).

```sql
CREATE EXTENSION IF NOT EXISTS "pgcrypto";
CREATE EXTENSION IF NOT EXISTS "btree_gist";

CREATE TABLE businesses (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    slug VARCHAR(80) UNIQUE NOT NULL,
    nama_usaha VARCHAR(150) NOT NULL,
    deskripsi TEXT NOT NULL DEFAULT '',
    alamat TEXT NOT NULL,
    link_gmaps TEXT,
    no_wa VARCHAR(20) NOT NULL,
    jam_buka TIME NOT NULL,
    jam_tutup TIME NOT NULL,
    jam_istirahat_mulai TIME,
    jam_istirahat_selesai TIME,
    enable_staff_selection BOOLEAN NOT NULL DEFAULT FALSE,
    timezone VARCHAR(64) NOT NULL DEFAULT 'Asia/Jakarta',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_business_hours CHECK (jam_tutup > jam_buka),
    CONSTRAINT chk_business_break CHECK (
        (jam_istirahat_mulai IS NULL AND jam_istirahat_selesai IS NULL)
        OR (
            jam_istirahat_mulai IS NOT NULL
            AND jam_istirahat_selesai IS NOT NULL
            AND jam_istirahat_mulai >= jam_buka
            AND jam_istirahat_selesai > jam_istirahat_mulai
            AND jam_istirahat_selesai <= jam_tutup
        )
    ),
    CONSTRAINT chk_business_wa_format CHECK (no_wa ~ '^628[0-9]{8,12}$')
);

CREATE TABLE business_weekly_holidays (
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE CASCADE,
    weekday SMALLINT NOT NULL CHECK (weekday BETWEEN 0 AND 6),
    PRIMARY KEY (business_id, weekday)
);

CREATE TABLE business_special_holidays (
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE CASCADE,
    holiday_date DATE NOT NULL,
    reason VARCHAR(150),
    PRIMARY KEY (business_id, holiday_date)
);

CREATE TABLE users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE CASCADE,
    email VARCHAR(150) UNIQUE NOT NULL,
    password_hash VARCHAR(255) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE services (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE CASCADE,
    nama_layanan VARCHAR(120) NOT NULL,
    harga INTEGER NOT NULL CHECK (harga >= 0 AND harga <= 100000000),
    durasi_menit INTEGER NOT NULL
        CHECK (durasi_menit >= 5 AND durasi_menit <= 480 AND durasi_menit % 5 = 0),
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_services_id_business UNIQUE (id, business_id)
);

CREATE TABLE bookings (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE RESTRICT,
    service_id UUID NOT NULL,
    kode_booking VARCHAR(20) UNIQUE NOT NULL,
    nama_pelanggan VARCHAR(120) NOT NULL,
    no_wa VARCHAR(20),
    catatan TEXT,
    tanggal DATE NOT NULL,
    jam_mulai TIME NOT NULL,
    jam_selesai TIME NOT NULL,
    status VARCHAR(20) NOT NULL DEFAULT 'menunggu'
        CHECK (status IN ('menunggu', 'sedang_dilayani', 'selesai', 'batal')),
    sumber VARCHAR(20) NOT NULL DEFAULT 'online'
        CHECK (sumber IN ('online', 'walk_in')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    slot_range INT4RANGE GENERATED ALWAYS AS (
        CASE
            WHEN jam_selesai > jam_mulai THEN int4range(
                (EXTRACT(HOUR FROM jam_mulai)::int * 60 + EXTRACT(MINUTE FROM jam_mulai)::int),
                (EXTRACT(HOUR FROM jam_selesai)::int * 60 + EXTRACT(MINUTE FROM jam_selesai)::int),
                '[)'
            )
            ELSE NULL
        END
    ) STORED,
    CONSTRAINT chk_booking_time CHECK (jam_selesai > jam_mulai),
    CONSTRAINT chk_booking_customer_name
        CHECK (char_length(btrim(nama_pelanggan)) BETWEEN 2 AND 120),
    CONSTRAINT chk_booking_note CHECK (catatan IS NULL OR char_length(catatan) <= 250),
    CONSTRAINT chk_booking_wa_format CHECK (no_wa IS NULL OR no_wa ~ '^628[0-9]{8,12}$'),
    CONSTRAINT chk_booking_online_wa CHECK (sumber = 'walk_in' OR no_wa IS NOT NULL),
    CONSTRAINT fk_bookings_service_business FOREIGN KEY (service_id, business_id)
        REFERENCES services(id, business_id) ON DELETE RESTRICT
);

ALTER TABLE bookings
    ADD CONSTRAINT excl_bookings_no_overlap
    EXCLUDE USING GIST (
        business_id WITH =,
        tanggal WITH =,
        slot_range WITH &&
    )
    WHERE (status IN ('menunggu', 'sedang_dilayani'));

CREATE INDEX idx_users_business_id ON users (business_id);
CREATE INDEX idx_services_business_active ON services (business_id, is_active);
CREATE INDEX idx_bookings_business_date_status ON bookings (business_id, tanggal, status);
CREATE INDEX idx_bookings_business_date_time ON bookings (business_id, tanggal, jam_mulai);
CREATE INDEX idx_bookings_business_date_wa_active
    ON bookings (business_id, tanggal, no_wa)
    WHERE status IN ('menunggu', 'sedang_dilayani');
```

> Catatan: bisnis hanya buka dalam satu hari kalender (`jam_tutup > jam_buka`), sehingga slot tidak melewati tengah malam. Jika suatu saat butuh jam operasional lintas malam, desain `DATE`/`TIME` + `int4range` harus ditinjau ulang (bukan scope MVP).

## 5. Indeks & Alasan

| Indeks/Constraint | Query yang dilayani |
|---|---|
| `businesses.slug UNIQUE` | Profil publik & lookup slug booking |
| `users.email UNIQUE` | Login admin |
| `idx_users_business_id` | Daftar user per tenant (admin/audit) |
| `idx_services_business_active` | Profil publik & pilihan layanan aktif per usaha |
| `idx_businesses_category_lower` (`lower(category)`) | Filter `category` direktori publik (`GET /api/v1/public/businesses`) |
| `bookings.kode_booking UNIQUE` | Halaman tiket publik & lookup kode |
| `idx_bookings_business_date_status` | Daftar antrean admin per tanggal/status |
| `idx_bookings_business_date_time` | Urutan antrean `jam_mulai ASC` |
| `idx_bookings_business_date_wa_active` | Hitung booking aktif per WA per tanggal (anti-hoarding ≤ 3) |
| `excl_bookings_no_overlap` (GiST) | Jaminan keras anti double-booking aktif + pencarian overlap |
| PK `(business_id, weekday)` | Cek hari libur rutin |
| PK `(business_id, holiday_date)` | Cek tanggal libur khusus |
| `uq_services_id_business` | Target composite FK `bookings(service_id, business_id)` |

## 6. Protokol Transaksi Booking (Wajib)

Berlaku sama untuk `POST /api/v1/bookings` (online) dan `POST /api/v1/admin/bookings/walk-in`.

```text
1. BeginTx(ctx) — semua langkah berikut di transaksi yang sama.
2. Load business by slug / id JWT (validasi ada).
3. Load service by service_id + business_id (composite) → validasi ada & is_active=true.
   → gagal: ErrServiceInactive / ErrNotFound.
4. Tentukan tanggal & jam dalam timezone usaha (bukan time.Local).
5. Validasi aturan waktu:
   - tanggal tidak di masa lalu (menurut tanggal lokal usaha);
   - bukan hari libur rutin/khusus;
   - jam_mulai + durasi_menit ≤ jam_tutup dan jam_mulai ≥ jam_buka;
   - tidak overlap jam istirahat (jika ada);
   - jika tanggal = hari ini: jam_mulai ≥ now + buffer_menit.
   → gagal: ErrOutsideHours / ErrHoliday.
6. Validasi input identitas & normalisasi WA (di service, sebelum/saat transaksi).
7. Acquire advisory transaction lock:
   SELECT pg_advisory_xact_lock(
       hashtextextended($business_id::text || ':' || $tanggal::text, 0)
   );
8. Cek overlap aktif dalam transaksi:
   SELECT EXISTS (
     SELECT 1 FROM bookings
     WHERE business_id = $1 AND tanggal = $2
       AND status IN ('menunggu','sedang_dilayani')
       AND slot_range && int4range($mulai, $selesai, '[)')
   );
   → true: ErrSlotConflict (409).
9. Jika no_wa tidak null (online selalu; walk-in opsional):
   SELECT count(*) FROM bookings
   WHERE business_id=$1 AND tanggal=$2 AND no_wa=$3
     AND status IN ('menunggu','sedang_dilayani');
   → count >= 3: ErrBookingLimit (429 RATE_LIMITED).
10. Generate kode_booking (crypto/rand, alfabet tanpa ambigu, 6 char).
    INSERT INTO bookings (...) VALUES (...)
    RETURNING ...
    - error 23505 pada kode_booking → ulangi generate (maks. 5×);
    - error 23P01 (exclusion) → rollback → ErrSlotConflict.
11. Commit. Return booking + data layanan/usaha untuk response.
```

- **Advisory lock** menyerialkan booking per `(business_id, tanggal)` sehingga cek batas WA dan overlap konsisten, termasuk mencegah dua request WA sama lolos hitungan 3.
- **Exclusion constraint** tetap jaminan terakhir jika ada jalur tulis yang lupa lock / bug. Error `23P01` wajib dipetakan ke `ErrSlotConflict` → `409 SLOT_ALREADY_BOOKED`.
- Semua query memakai parameterized placeholder `$1, $2, ...`; dilarang concatenation input user.

### 6.1 Perubahan Status Booking
```text
1. BeginTx.
2. SELECT ... FROM bookings WHERE id=$1 AND business_id=$2 FOR UPDATE.
   → tidak ada baris: ErrNotFound (404).
3. Validasi transisi sesuai state machine (prd.md §4.5).
   → tidak valid: ErrInvalidStatusTransition (400).
4. UPDATE bookings SET status=$status, updated_at=NOW()
   WHERE id=$1 AND business_id=$2 RETURNING ...;
5. Commit.
```
- `business_id` wajib dari context JWT.
- Karena exclusion constraint parsial hanya untuk status aktif, `UPDATE` ke `batal` otomatis melepas slot tanpa delete.
- Row lock mencegah dua admin mengubah status bersamaan secara tidak konsisten.

### 6.2 Query Slot Kosong
- Service mengambil business + service aktif + hari libur + booking aktif pada `(business_id, tanggal)`.
- Kandidat slot dihasilkan dari `jam_buka` step `SLOT_GRANULARITY_MINUTES` (default 15) sampai `jam_buka + n*step + durasi_menit <= jam_tutup`.
- Filter overlap memakai rumus `mulai_A < selesai_B && selesai_A > mulai_B` (half-open) baik di Go (unit test) maupun dicek ulang saat submit booking di transaksi.

## 7. Keputusan Integritas Penting

1. **Composite FK layanan–usaha.** `bookings.business_id` dan `bookings.service_id` tidak cukup dicek terpisah; tanpa composite FK, booking tenant A bisa merujuk layanan tenant B. Dibuktikan: insert booking `business_id=B` dengan `service_id` milik A ditolak `23503` (lihat §9).
2. **Hari libur dinormalisasi.** `JSONB` array tidak bisa menjamin tipe, duplikasi, atau nilai 0–6. Dua tabel child dengan PK komposit + CHECK lebih ketat dan tetap mudah dikembalikan sebagai array di API.
3. **`no_wa` online wajib, walk-in opsional.** Ditegakkan CHECK `sumber = 'walk_in' OR no_wa IS NOT NULL`, bukan hanya validasi aplikasi.
4. **`no_wa` tersimpan `628xxx`.** Format dicek CHECK regex; normalisasi `08/+62` dilakukan service sebelum insert.
5. **`selesai`/`batal` tidak masuk exclusion constraint.** Partial exclusion `WHERE status IN ('menunggu','sedang_dilayani')` membuat slot bebas kembali saat batal dan menjaga riwayat status final tetap ada.
6. **Tanggal/ jam lokal.** Tidak memakai `TIMESTAMPTZ` untuk slot agar perbandingan jam dinding per usaha konsisten; konversi "sekarang" memakai timezone usaha.

## 8. Seed Data (`cmd/seed`)

Seeder wajib:
- **Idempotent**: aman dijalankan berulang (`ON CONFLICT DO NOTHING` atau upsert deterministik, ID tetap/deterministik untuk data seed).
- **Menolak berjalan saat `APP_ENV=production`** (mencegah kredensial demo di produksi).
- Menggunakan hash Argon2id untuk password admin demo (bukan plaintext; bukan bcrypt kecuali diputuskan lain di ADR-003), password demo `demo12345` hanya untuk lokal.
- Dataset awal:
  - Usaha: `slug=pangkas-rapi-studio`, `nama_usaha=Pangkas Rapi Studio`, alamat Bandung, `no_wa=6281234567890`, `jam_buka=09:00`, `jam_tutup=20:00`, istirahat `12:00–13:00`, `hari_libur_rutin=[1]` (Senin), `timezone=Asia/Jakarta`.
  - Admin: `owner@pangkasrapi.test` / `demo12345`.
  - 6 layanan bervariasi durasi 30/45/60 menit dengan harga integer rupiah (Potong Rambut Reguler 35000/30, Potong + Cuci + Styling 50000/45, Cukur & Rapikan Jenggot 25000/30, Paket Lengkap 70000/60, Kids Haircut 30000/30, Hair Coloring 150000/60).
  - 8–10 booking contoh (online + walk_in, status bervariasi) untuk **hari ini** (jika buka) dan **besok**, dihitung relatif terhadap tanggal lokal saat seed dijalankan, **tidak saling beririsan**, dan tidak melanggar exclusion constraint. Untuk hari ini, jangan membuat booking aktif pada slot yang sudah lewat buffer; lebih aman taruh booking hari ini setelah jam sekarang + buffer atau gunakan status `selesai`/`batal` untuk jam yang sudah lewat.
- Karena seed memakai exclusion constraint, seeder wajib menghasilkan jadwal unik (atau menangani konflik dengan melewati item yang bentrok saat dijalankan ulang).

## 9. Bukti Verifikasi Lokal (2026-12-23)

Lingkungan: `psql (PostgreSQL) 18.3`, database tes terpisah `reservasi_umkm_test`, database dev `reservasi_umkm`.

- Awalnya DDL diuji di `postgres` lewat `BEGIN ... ROLLBACK` (schema `probe`), lalu migration file nyata dibuat dan diterapkan ke database dev dengan `make migrate-up` (`1/u init_schema` sukses; 6 tabel + `schema_migrations` ada).
- Integration test `internal/database/migration_test.go` dijalankan dengan `TEST_DATABASE_URL=... go test -race -p 1 ./internal/database/...`; setiap tes membuat schema sementara di dalam transaksi dan me-rollback seluruh perubahan, jadi tidak ada objek tes permanen.
- Temuan saat tes: tanpa guard, `jam_selesai <= jam_mulai` memicu error generated column `22000` (range lower > upper) sebelum CHECK `chk_booking_time` terbaca. Kolom `slot_range` diubah memakai `CASE WHEN jam_selesai > jam_mulai THEN int4range(...) ELSE NULL END` sehingga CHECK `23514` yang muncul; perilaku ini tercakup tes.

| Uji (otomatis di `migration_test.go` kecuali disebut lain) | Hasil |
|---|---|
| Ekstensi `pgcrypto` & `btree_gist` tersedia/dibuat | PASS (tersedia versi 1.4 / 1.8) |
| Generated column `slot_range` dengan `CASE` guard untuk jam terbalik | PASS |
| Exclusion constraint `excl_bookings_no_overlap` dibuat | PASS |
| Booking bersebelahan `10:00–10:30` dan `10:30–11:00` | PASS (keduanya diterima) |
| Booking overlap `10:15–10:45` di slot yang sama | PASS (ditolak `23P01`) |
| Booking tenant beda pada tanggal & jam sama; tenant sama tanggal beda | PASS (diterima) |
| Composite FK: booking tenant B memakai layanan tenant A | PASS (ditolak `23503`) |
| Walk-in tanpa `no_wa` | PASS (diterima) |
| Online tanpa `no_wa` | PASS (ditolak `23514`) |
| Format `no_wa` invalid (booking & businesses) | PASS (ditolak `23514`) |
| Nama pelanggan terlalu pendek & catatan > 250 karakter | PASS (ditolak `23514`) |
| `jam_selesai <= jam_mulai` | PASS (ditolak `23514` setelah guard `CASE`) |
| Status/sumber booking invalid | PASS (ditolak `23514`) |
| Duplikat `kode_booking` global | PASS (ditolak `23505`) |
| Constraint jam usaha, istirahat separuh/terbalik, format WA usaha | PASS (ditolak `23514`) |
| Constraint layanan (harga negatif/>100jt, durasi 7/481) | PASS (ditolak `23514`) |
| Duplikat hari libur rutin & hari libur khusus | PASS (ditolak `23505`); weekday di luar 0–6 ditolak `23514` |
| Update status ke `batal` lalu insert booking baru di slot sama | PASS (slot dapat dipakai lagi) |
| Update status ke `selesai` lalu insert booking baru di slot sama | PASS (slot dapat dipakai lagi) |
| Riwayat `selesai` dan `batal` pada slot sama | PASS (keduanya boleh, partial exclusion hanya status aktif) |
| Down migration menghapus 6 tabel di schema tes | PASS |
| `make migrate-up` ke database dev lokal | PASS (`1/u init_schema`) |
| **Concurrency test 10 goroutine via Go/pgx** | **BELUM dijalankan** — issue #9 |
| **Seed idempotent test** | **BELUM dibuat/diuji** — issue #14 |

## 10. Aturan Migrasi

- Semua perubahan skema wajib lewat file migrasi baru di `migrations/`; jangan mengubah migrasi yang sudah diterapkan di lingkungan bersama.
- Migrasi produksi bersifat forward-only; file `.down.sql` disediakan untuk lokal/tes tetapi **jangan menjalankan down yang menghapus data di produksi** tanpa backup & izin eksplisit.
- RLS aktif **tanpa policy** di semua tabel: role non-owner tanpa
  `BYPASSRLS` akan membaca **0 baris secara senyap**. Karena hanya backend
  Go yang mengakses DB, `DATABASE_URL` runtime **wajib** memakai role
  owner/`BYPASSRLS` (di Supabase: role `postgres` lewat pooler). Jangan
  memakai role aplikasi non-owner tanpa policy; bila kelak perlu role
  least-privilege, tambahkan policy eksplisit per tabel lebih dulu.
  Migrasi memakai DSN session pooler/direct (5432), bukan transaction pooler.
- Setiap migrasi skema wajib punya tes constraint di PostgreSQL nyata (lihat `testing.md`).
- Jangan menjalankan `DROP`/`TRUNCATE` database pengembangan bersama tanpa izin.

## 11. Open Design Decisions (lihat `decisions.md`)

- **OD-01:** Multi-staf/pilihan staf ditunda; skema `staff`/`bookings.staff_id` belum ada.
- **OD-02:** Apakah harga/nama layanan perlu di-snapshot di booking untuk riwayat transaksi (saat ini join layanan terkini).
- **OD-03:** SELESAI (issue #40): RLS aktif tanpa policy di semua tabel sebagai deny-all untuk `anon`/`authenticated`; isolasi tenant tetap lewat query + tes IDOR, backend wajib owner/`BYPASSRLS` (lihat §10).
- **OD-04:** Revocation/refresh token admin (saat ini JWT stateless 24 jam di cookie HttpOnly).


## 12. Normalisasi Issue #40 (migrasi 000005–000008)

`000002_business_directory` (PR #32) dan `000004_customers` (PR #36) sudah
ter-merge dan ter-apply di main tanpa `000003`. Agar database versi 4 bisa
migrate up lurus tanpa melewatkan versi di bawahnya, normalisasi kategori
dinomori `000008`, sesudah 000005–000007. Urutan akhir tanpa duplikasi:
000001, 000002, 000004, 000005, 000006, 000007, 000008.

- `000004_customers` — sudah ter-merge lewat PR #36 (`customers` local/Google,
  `bookings.customer_id` ON DELETE SET NULL); PR ini tidak mengubahnya.
- `000005_business_photos_breaks_status_and_duration` — `business_photos`
  (urutan 1–6 unik per usaha, API mengembalikan `galeri_foto` terurut),
  `business_break_windows` (exclusion GIST anti-overlap), `status_toko` +
  `tutup_sampai_tanggal`, durasi layanan fleksibel 1–480 menit.
  Menggantikan migrasi PR #39 (galeri JSONB).
- `000006_db_triggers_constraints_and_rls` — `users.nama`/`role`/cek email,
  trigger `set_updated_at()` di businesses/users/customers/services/bookings,
  RLS + `REVOKE ALL FROM anon, authenticated` di 9 tabel yang sudah ada
  pada versi ini (`business_categories` menyusul di 000008).
  **Preflight wajib sebelum 000006:** email `users` yang duplikat beda
  kapital atau tanpa `@` membuat migrasi gagal (normalisasi lowercase lalu
  CHECK/UNIQUE); bersihkan duplikat dan email invalid lebih dulu.
- `000007_customers_hardening` — `customers.avatar_url` + index riwayat
  komposit `bookings(customer_id, created_at DESC)`.
- `000008_business_categories_and_directory_normalization` — lookup
  `business_categories` (seed `fashion-style`, `health`, `restaurant-cafe`),
  FK `businesses.category`, `review_count`, `foto_utama` kanonik
  (`image_url` di-backfill lalu di-drop; alias API dipertahankan di query),
  RLS + `REVOKE ALL FROM anon, authenticated` untuk `business_categories`
  (total 10 tabel ber-RLS setelah versi ini).

Keadaan Supabase bersama per 2026-12-27: baru `000001` + `000002` +
`000004` yang diterapkan manual via psql session pooler (belum ada tabel
`schema_migrations`); `000005`–`000008` belum diterapkan. Penerapan
berikutnya menjalankan 000005→000008 berurutan setelah PR ini merge,
dengan preflight email `users` di atas.

Catatan `business_break_windows.break_range`: dihitung dari jam+menit saja,
**detik diabaikan** (mis. 15:00:45 dianggap 15:00). API/jadwal memakai
presisi menit; jangan mengandalkan detik pada jam jeda.

Seeder demo (#14) belum ada di repo; saat dibuat, seeder wajib idempotent dan
mengisi kategori baku di atas sebelum `businesses.category`.
