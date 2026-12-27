# PRD Backend — Sistem Reservasi & Antrean UMKM (MVP)

Dokumen ini adalah turunan backend dari `../Docs/prd.md` dan `../Docs/api-contract.md`. Fokus: perilaku server Go + PostgreSQL yang wajib dibangun, diuji, dan diamankan.

| Atribut | Detail |
|---|---|
| Versi | 1.0 (BE baseline, 23 Desember 2026) |
| Stack | Go 1.25+ (lokal 1.27.2), chi v5, pgx/v5, PostgreSQL 16+ (lokal 18.3) |
| Auth | JWT HS256 di cookie `HttpOnly`, password Argon2id |
| Status | Baseline dokumen; migrasi DB + scaffold Go selesai (issue #2, #3); fitur domain berjalan di issue #4+ |

## 1. Ringkasan Produk

Aplikasi reservasi & antrean untuk UMKM jasa. Pelanggan booking **tanpa login** (< 60 detik); admin mengelola antrean harian dari HP. Backend adalah **satu-satunya sumber kebenaran slot**: booking online dan walk-in memakai tabel `bookings`, transaksi atomik, dan constraint database untuk mencegah double-booking.

## 2. Scope MVP Backend

**Termasuk:**
- Profil usaha publik + daftar layanan aktif.
- Mesin slot kosong (libur, jam operasional, istirahat, buffer WIB, bentrok booking aktif).
- Booking online tanpa login (nama, WA, catatan opsional) dengan transaksi atomik & anti-hoarding.
- Tiket publik dengan status real-time, WA ter-masking, estimasi antrean.
- Auth admin (login, me, logout) + isolasi multi-tenant `business_id`.
- Dashboard admin: daftar antrean per tanggal, ringkasan, ubah status sesuai state machine.
- Input walk-in manual yang mengunci slot yang sama.
- CRUD layanan (soft disable) dan pengaturan usaha/jam/hari libur.
- Rate limiting, security headers, CORS ketat, structured logging, health check.
- Seed data demo idempotent.

**Tidak termasuk (fase berikutnya):** payment gateway, WA API berbayar, akun pelanggan, multi-staf penuh, analitik, WebSocket, mobile native.

## 3. Aktor & Otorisasi

| Aktor | Akses | Catatan |
|---|---|---|
| Publik | Tanpa auth | Profil usaha, slot, buat booking online, lihat tiket berdasarkan kode acak |
| Admin | Login wajib | Semua `/api/v1/admin/*`; `business_id` dari JWT context; resource tenant lain → 404 |
| Sistem | Internal | Transaksi, exclusion constraint, rate limiter, logging |

## 4. Aturan Bisnis Wajib (Invarian)

### 4.1 Slot & Anti-Bentrok
- Rentang waktu half-open `[jam_mulai, jam_selesai)`.
- Dua booking bentrok jika `mulai_A < selesai_B AND selesai_A > mulai_B` pada `(business_id, tanggal)` yang sama.
- Status yang mengunci slot: `menunggu`, `sedang_dilayani`. Status `batal` dan `selesai` tidak mengunci slot aktif (lihat catatan di §4.5).
- Jam selesai booking dihitung server: `jam_selesai = jam_mulai + layanan.durasi_menit`, tidak pernah dari client.
- Slot kandidat dibuat hingga `jam_tutup` dengan langkah **15 menit** (default `SLOT_GRANULARITY_MINUTES=15`) dan `jam_mulai` sejajar kelipatan granularitas sejak tengah malam (kandidat pertama kelipatan pertama >= `jam_buka`; issue #34), lalu difilter:
  1. tanggal bukan hari libur rutin mingguan (`business_weekly_holidays`, 0=Minggu..6=Sabtu) maupun tanggal libur khusus (`business_special_holidays`);
  2. seluruh rentang sesuai durasi layanan berada di dalam `[jam_buka, jam_tutup]`;
  3. tidak beririsan dengan `[jam_istirahat_mulai, jam_istirahat_selesai)` bila jam istirahat diisi, maupun jeda tambahan `jam_slot_terblokir` (`business_break_windows`);
  4. tidak beririsan dengan booking aktif (`menunggu`/`sedang_dilayani`) pada usaha & tanggal yang sama;
  5. untuk tanggal hari ini menurut zona waktu usaha (default `Asia/Jakarta`), `jam_mulai >= now + BOOKING_BUFFER_MINUTES` (default 15 menit);
  6. tanggal yang sudah lewat → tidak ada slot.
- Tanggal yang lolos syarat 1 → response slot `is_holiday: true`, `slots: []`.
- **Granularitas 15 menit** dipilih agar layanan 45 menit tetap akurat (lihat `decisions.md` ADR-004). Durasi layanan fleksibel 1..480 menit (issue #34): booking 09:15 berdurasi 13 menit selesai 09:28 dan slot berikutnya mulai 09:30.

### 4.2 Pembuatan Booking Online
Urutan validasi di backend (dalam satu transaksi DB):
1. Layanan ada, milik usaha yang dirujuk `business_slug`, dan `is_active=true` → jika gagal `400 SERVICE_INACTIVE` (atau `404` bila usaha/layanan tidak ditemukan).
2. Format input: `nama_pelanggan` 2–120 karakter setelah trim; `no_wa` valid setelah normalisasi; `catatan` ≤ 250 karakter (kosong → NULL); `tanggal`/`jam_mulai` format valid → jika gagal `400 VALIDATION_ERROR`.
3. Tanggal tidak lewat, bukan hari libur, `jam_selesai = jam_mulai + durasi` berada dalam jam operasional, tidak memotong istirahat, dan memenuhi buffer → jika gagal `400 OUTSIDE_OPERATIONAL_HOURS`.
4. Slot tidak beririsan dengan booking aktif lain → jika gagal `409 SLOT_ALREADY_BOOKED`.
5. Batas anti-hoarding: nomor WA yang sama maksimal **3 booking aktif** pada tanggal & usaha yang sama → jika terlampaui `429 RATE_LIMITED`.
6. Simpan booking: `sumber='online'`, `status='menunggu'`, `kode_booking` unik acak, `no_wa` sudah `628xxx`.
- Booking yang berhasil mengembalikan `201 Created`; response publik hanya memuat `no_wa_masked`.
- Error constraint PostgreSQL:
  - `23P01` (exclusion) → `409 SLOT_ALREADY_BOOKED`
  - `23505` pada `kode_booking` → retry generate kode (maks. 5×), bukan error ke client.

### 4.3 Walk-in
- Endpoint admin `POST /api/v1/admin/bookings/walk-in`; `business_id` dari JWT.
- Input: `service_id`, `tanggal`, `jam_mulai`, `nama_pelanggan` (wajib), `no_wa` (opsional; jika diisi wajib valid & dinormalisasi), `catatan` (opsional).
- Memakai **service booking guard yang sama** (validasi layanan aktif? ya, layanan harus aktif; jam operasional/libur/istirahat/buffer? ya; overlap? ya; anti-hoarding? hanya jika `no_wa` diisi).
- Disimpan `sumber='walk_in'`, `status='menunggu'`.
- Tidak ada booking dengan `sumber='online'` tanpa nomor WA (ditegakkan juga di DB).

### 4.4 Normalisasi & Masking Nomor WA
- Input diterima: `08xx`, `+628xx`, `628xx`, boleh spasi/`-`/`(`/`)`.
- Bersihkan non-digit; ubah `08...` → `628...`; `+628...` → `628...`; hasil akhir harus cocok `^628[0-9]{8,12}$`.
- Disimpan sebagai `628...` (tanpa `+`/spasi).
- Response publik hanya `no_wa_masked` format `0812-****-7890` (4 digit awal lokal setelah `628` → `0`, 4 digit terakhir; digit tengah dimasking). Nomor penuh hanya di response admin terautentikasi.
- `no_wa` NULL hanya boleh untuk `walk_in`; untuk `online` wajib.

### 4.5 State Machine Status Booking
| Dari | Ke valid | Efek slot |
|---|---|---|
| `menunggu` | `sedang_dilayani` | Tetap terkunci |
| `menunggu` | `batal` | Dilepas (tidak lagi aktif) |
| `sedang_dilayani` | `selesai` | Tidak lagi aktif (riwayat) |
| `sedang_dilayani` | `batal` | Dilepas |
| `selesai` | — (terminal) | Tidak dapat diubah |
| `batal` | — (terminal) | Tidak dapat diubah |

- Transisi tidak valid → `400 INVALID_STATUS_TRANSITION`.
- Perubahan status dilakukan dalam transaksi dengan row lock (`SELECT ... FOR UPDATE`) dan filter `business_id` dari JWT.
- **Catatan semantik:** `selesai` tidak mengunci constraint (karena layanan sudah selesai), tetapi booking `selesai` pada jam yang sama di masa depan secara praktis tidak terjadi karena slot tidak bisa dibooking bersamaan. Query ketersediaan hanya menganggap `menunggu`/`sedang_dilayani` sebagai pengunci sesuai PRD.

### 4.6 Estimasi Antrean Tiket
- Untuk booking berstatus aktif (`menunggu`/`sedang_dilayani`), `estimasi_antrean_ke` = posisi 1-based di antara booking aktif usaha & tanggal yang sama, diurutkan `jam_mulai ASC`.
- Untuk status terminal (`selesai`/`batal`), `estimasi_antrean_ke` = `null` (field nullable di JSON).
- Tidak ada perhitungan waktu tunggu prediktif di MVP.

### 4.7 Kode Booking
- Format final MVP: `INV-` + 6 karakter acak dari alfabet tanpa karakter ambigu `23456789ABCDEFGHJKMNPQRSTUVWXYZ` (32 karakter), contoh `INV-7K4M92`.
- Dibuat dengan `crypto/rand`, bukan berurutan; tampilan publik `#INV-7K4M92` ditambahkan `#` di FE.
- Kolom DB `kode_booking` unik; collision ditangani dengan retry insert (maks. 5 percobaan).
- Kode acak berfungsi sebagai capability token untuk halaman tiket publik; tetap dibatasi rate limit.

### 4.8 Layanan & Pengaturan Usaha
- Layanan: `nama_layanan` wajib 1–120, `harga` integer 0..100.000.000, `durasi_menit` 1..480 menit fleksibel (issue #34). Tidak ada endpoint hard delete di MVP; nonaktifkan via `is_active=false`.
- Pengubahan layanan tidak mengubah booking historis (booking menyimpan `service_id`, `jam_selesai`; nama/harga layanan diambil dari layanan saat ini — lihat open decision OD-02).
- Pengaturan usaha: `slug` tidak dapat diubah lewat API MVP (menghindari broken link); field yang diubah: nama, deskripsi, alamat, `link_gmaps` (HTTPS + host allowlist), `no_wa` usaha (normalisasi), jam buka/tutup, jam istirahat (keduanya diisi atau keduanya null), `hari_libur_rutin` (0–6 unik), `tanggal_libur_khusus` (format `YYYY-MM-DD` unik), `enable_staff_selection` (MVP hanya boleh `false`, lihat OD-01).
- Perubahan jam/hari libur **tidak membatalkan booking yang sudah ada**; booking lama tetap di dashboard, tetapi slot publik mengikuti pengaturan terbaru. Perilaku ini wajib ditampilkan apa adanya (tidak ada auto-cancel di MVP).
- `GET /businesses/:slug` publik hanya mengembalikan layanan aktif.

### 4.9 Auth Admin
- Login email + password; password diverifikasi Argon2id; pesan gagal generik `"Email atau password salah"` untuk email tidak dikenal maupun password salah.
- JWT HS256 ditandatangani secret ≥ 32 byte dari env; klaim minimal `sub` (user id), `bid` (business id), `iat`, `exp`, `iss`. Verifikasi wajib mengecek algoritma secara ketat, signature, `exp`, `iss`.
- Token disimpan di cookie `admin_session` dengan `HttpOnly`, `SameSite=Lax` (dev) / konfigurasi produksi, `Secure` saat produksi/HTTPS, `Path=/`, masa berlaku sesuai `JWT_EXPIRES_HOURS` (default 24 jam). `access_token` tidak dikembalikan di body response (lihat `decisions.md` ADR-003).
- Request mutasi (`POST`/`PUT`/`PATCH`/`DELETE`) dengan cookie auth wajib lolos pemeriksaan `Origin` terhadap `CORS_ALLOWED_ORIGINS` untuk mitigasi CSRF.
- Logout menghapus cookie (`MaxAge=-1`). Tidak ada refresh token/revocation list di MVP (open decision OD-04).
- Rate limit login: 5 percobaan/menit/IP → `429 RATE_LIMITED` + header `Retry-After`.
- Seed admin demo hanya untuk non-produksi; produksi wajib provisioning akun dengan password kuat di luar seed demo.

## 5. Endpoint Scope (Ringkas)

Detail kontrak di `api-contract.md`.

| Kelompok | Endpoint |
|---|---|
| Health | `GET /healthz` |
| Publik | `GET /api/v1/businesses/:slug`, `GET /api/v1/businesses/:slug/slots`, `POST /api/v1/bookings`, `GET /api/v1/bookings/:kode_booking` |
| Auth | `POST /api/v1/auth/login`, `GET /api/v1/auth/me`, `POST /api/v1/auth/logout` |
| Admin | `GET /api/v1/admin/bookings`, `POST /api/v1/admin/bookings/walk-in`, `PATCH /api/v1/admin/bookings/:id/status`, `GET/POST/PUT/PATCH /api/v1/admin/services...`, `GET/PUT /api/v1/admin/business` |

## 6. Non-Functional Requirements Backend

| Aspek | Target |
|---|---|
| Latensi | P95 endpoint baca slot & booking < 300 ms (lokal/benchmark wajar) |
| Integritas | 0 double-booking; dibuktikan exclusion constraint + concurrency test |
| Zona waktu | `Asia/Jakarta` per usaha (kolom `businesses.timezone`), semua perhitungan slot memakai location tersebut |
| Keamanan | OWASP Top 10:2025 + NIST CSF 2.0 sebagai checklist; semua temuan punya isu/mitigasi |
| Observability | JSON structured log `slog`, request ID per request, tanpa PII/secret |
| Reliability | Graceful shutdown, HTTP server timeouts, panic recovery, DB pool health check, `/healthz` |
| Test | Unit + integration PostgreSQL + concurrency + security regression; lihat `testing.md` |

## 7. Acceptance Criteria MVP Backend

- [ ] Semua endpoint di `api-contract.md` merespons sesuai envelope, status code, dan kode error.
- [ ] Booking online < 60 detik (didukung endpoint cepat) dan tidak pernah double-booking (tes 10 goroutine).
- [ ] Walk-in mengunci slot yang sama dan terlihat di dashboard admin.
- [ ] Perubahan status valid mengikuti state machine; `batal` membebaskan slot publik.
- [ ] Nonaktifkan layanan menyembunyikannya dari publik tanpa merusak booking historis.
- [ ] Perubahan jam/istirahat/hari libur langsung memengaruhi daftar slot dan validasi booking.
- [ ] Semua endpoint admin menolak akses tanpa token valid; resource tenant lain → 404 (tes IDOR).
- [ ] Response publik tidak pernah memuat nomor WA penuh; log tidak memuat PII/secret.
- [ ] Rate limiter, CORS allowlist, security headers, cookie flags, dan validasi input terverifikasi tes.
- [ ] `go vet`, `go test -race -p 1`, `go build`, `govulncheck` hijau; migrasi & DDL teruji di PostgreSQL; seed idempotent.
- [ ] Pentest akhir dijadwalkan & dilaksanakan setelah semua fitur selesai (issue #15).
