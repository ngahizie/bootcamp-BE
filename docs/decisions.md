# Architecture Decision Records & Open Decisions — Backend (`bootcamp-BE`)

Catat keputusan teknis yang mengikat di sini. Jangan diam-diam menyimpang dari keputusan yang sudah diterima; jika berubah, buat ADR baru yang menggantikan (supersede) yang lama.

## ADR (Accepted)

### ADR-001 — Stack Backend Go + chi + pgx + PostgreSQL
- **Status:** Accepted (23 Desember 2026)
- **Keputusan:** Go 1.25+ (lokal 1.27.2), router `chi v5`, DB `pgx/v5` (`pgxpool`) dengan SQL manual parameterized di repository (tanpa ORM), migrasi `golang-migrate`, logging `log/slog`, validasi `go-playground/validator/v10`.
- **Alasan:** sesuai keputusan proyek React + Go; ringan, idiomatik, transaksi/constraint PostgreSQL eksplisit, mudah diuji; CLI `migrate` & toolchain Go sudah tersedia lokal.
- **Konsekuensi:** SQL ditulis manual dan direview; tidak ada auto-migrate saat startup; dependency minimal.

### ADR-002 — Skema Database: Normalisasi Hari Libur, Composite FK, Exclusion Constraint
- **Status:** Accepted; DDL diverifikasi di PostgreSQL 18.3 lokal (transaksi rollback) 23 Desember 2026.
- **Keputusan:**
  1. Hari libur rutin → tabel `business_weekly_holidays(business_id, weekday)`; tanggal libur khusus → `business_special_holidays(business_id, holiday_date, reason)`, keduanya FK ke `businesses`.
  2. `services` punya `UNIQUE (id, business_id)`; `bookings` memakai composite FK `(service_id, business_id) → services(id, business_id)` agar booking tidak bisa merujuk layanan tenant lain.
  3. Anti double-booking: generated `slot_range INT4RANGE` half-open `[mulai, selesai)` (menit sejak 00:00) + `EXCLUDE USING GIST (business_id WITH =, tanggal WITH =, slot_range WITH &&) WHERE status IN ('menunggu','sedang_dilayani')`.
  4. Pembuatan booking juga memakai `pg_advisory_xact_lock(hashtextextended(business_id || ':' || tanggal, 0))` dan cek overlap/batas WA dalam satu transaksi.
- **Alasan:** integritas lintas tabel tidak bisa dijaga validasi aplikasi saja; JSONB tidak bisa menjaga tipe/duplikasi; exclusion constraint menjamin 0 double-booking di level DB bahkan saat ada race.
- **Bukti:** lihat `database.md` §9 (overlap `23P01`, composite FK `23503`, online tanpa WA `23514`, duplikat holiday `23505`, cancel releases slot). Concurrency test Go belum dijalankan (issue #9).

### ADR-003 — Auth Admin: JWT HS256 di Cookie HttpOnly + Argon2id
- **Status:** Accepted (23 Desember 2026); menyesuaikan `../Docs/security.md` dan catatan `../Docs/api-contract.md`.
- **Keputusan:** JWT HS256 (`golang-jwt/jwt/v5`) disimpan di cookie `admin_session` (`HttpOnly`, `Secure` di production, `SameSite=Lax` default, `Path=/`, umur default 24 jam). Login **tidak** mengembalikan `access_token` di body. Password disimpan dengan **Argon2id** (PHC string; parameter minimum OWASP 2025: m=19456 KiB, t=2, p=1; salt 16 byte, hash 32 byte). Mutasi cookie-auth wajib cek `Origin`/`Referer` terhadap `CORS_ALLOWED_ORIGINS`.
- **Alasan:** cookie HttpOnly melindungi token dari pencurian via XSS; Argon2id lebih disarankan OWASP saat ini dibanding bcrypt legacy; cek Origin menutup CSRF.
- **Konsekuensi:** FE wajib `credentials: 'include'`; jika FE & BE beda site di produksi, `SameSite=None; Secure` + domain yang benar harus dikonfigurasi (tetap dengan cek Origin). Dev lokal `localhost:5173` → `localhost:8080` same-site. Tanpa revocation list (lihat OD-04).

### ADR-004 — Granularitas Slot 15 Menit
- **Status:** Accepted (23 Desember 2026)
- **Keputusan:** kandidat slot dimulai dari `jam_buka` dengan langkah `SLOT_GRANULARITY_MINUTES` default **15 menit**; durasi layanan tetap 5..480 kelipatan 5. Pelanggan memilih slot kandidat (tidak ada input jam bebas).
- **Pembaruan issue #34 (27 Desember 2026):** durasi layanan fleksibel 1..480 menit dan `jam_mulai` kandidat sejajar kelipatan granularitas sejak tengah malam (kandidat pertama kelipatan pertama >= `jam_buka`), sehingga booking 09:15 berdurasi 13 menit (selesai 09:28) membuat slot berikutnya mulai 09:30. Jeda tambahan `jam_slot_terblokir` disimpan di `business_break_windows`.
- **Alasan:** mendukung durasi 45 menit tanpa lubang/salah hitung; PRD memberi opsi 15/30 dengan catatan 15 agar 45 menit akurat.

### ADR-005 — Kode Booking Acak (`INV-` + 6 Karakter)
- **Status:** Accepted (23 Desember 2026)
- **Keputusan:** `kode_booking = "INV-" + 6 char` dari alfabet 32 karakter `23456789ABCDEFGHJKMNPQRSTUVWXYZ` (tanpa `0/O/1/I`), dibuat `crypto/rand`; collision retry maks 5×; unik di DB.
- **Alasan:** PRD contoh `INV-042` sekuensial mudah dienumerasi dan terbatas 999; kode acak berfungsi sebagai capability token tiket publik. Prd §4.7 mencatat format tampilan `#INV-7K4M92`.

### ADR-006 — Tidak Ada Hard Delete Layanan
- **Status:** Accepted (23 Desember 2026)
- **Keputusan:** endpoint layanan hanya create/update/toggle; tidak ada `DELETE` di MVP. Booking merujuk layanan `ON DELETE RESTRICT`.
- **Alasan:** menjaga riwayat booking; PRD meminta soft disable.

### ADR-007 — Tes Integrasi Memakai PostgreSQL Nyata
- **Status:** Accepted (23 Desember 2026)
- **Keputusan:** constraint/transaksi diuji dengan `TEST_DATABASE_URL` pada PostgreSQL nyata (bukan mock), dijalankan `go test -race -p 1 ./...`. Tes integrasi wajib jelas jika env tidak ada.
- **Alasan:** exclusion constraint, composite FK, advisory lock, dan race hanya bisa dibuktikan di PostgreSQL.

### ADR-008 — Hosting Vercel (Go) + Supabase, Fallback Railway
- **Status:** Accepted (23 Desember 2026)
- **Keputusan:** backend di-hosting di Vercel memakai preset Go region Singapore (`sin1`, `vercel.json`), database PostgreSQL di Supabase region Singapore (`ap-southeast-1`). Runtime memakai transaction pooler (6543, `DB_MAX_CONNS=1`, pgx `QueryExecModeExec`); migrasi lewat session pooler/koneksi langsung (5432). RLS aktif di semua tabel publik dan role `anon`/`authenticated` tidak diberi grant. Jika Vercel tidak bisa dipakai, fallback ke Railway (Dockerfile + `railway.json`, healthcheck `/healthz`) dengan database Supabase yang sama.
- **Alasan:** free tier cukup untuk demo/UAT/MVP dan region Singapore dekat pengguna; Railway disiapkan sebagai jalan keluar karena runtime Go Vercel masih Beta/serverless (rate limit per instance, tanpa proses persisten). Aplikasi membaca `PORT` platform agar bisa jalan di keduanya tanpa perubahan kode.

### ADR-009 — Rate Limit In-Memory per Instance, Login per IP+Identifier, Trusted Proxy Vercel
- **Status:** Accepted (issue #13 + #48).
- **Keputusan:**
  1. Rate limiter memakai token bucket in-memory `golang.org/x/time/rate` per endpoint (burst = batas §6.1 `security.md`, refill per menit), map berkunci mutex dibatasi 10.000 entry/endpoint dengan cleanup entry idle dan bucket overflow.
  2. Login admin/pelanggan/Google dibatasi per **IP+identifier** untuk kegagalan saja (default 5/menit): sukses tidak mengonsumsi kuota dan me-reset kegagalan identifier itu; batas agregat kegagalan per IP 6× (default 30/menit) memotong password spraying. Register tetap per IP.
  3. `TRUSTED_PROXIES` berisi CIDR reverse proxy milik sendiri, atau token opt-in `vercel` khusus deployment Vercel (platform menimpa header forwarded; CIDR edge-nya tidak stabil). CIDR `/0` ditolak. Di luar Vercel token itu tidak boleh diset.
- **Alasan:** IP bersama (NAT/UAT satu jaringan) membuat batas login per IP murni cepat `429` untuk pengguna sah (#48), sementara batas per identifier saja membuka password spraying; kombinasi keduanya menyeimbangkan anti-brute-force dan UAT. Redis/shared store belum sepadan untuk MVP satu instance/demo.
- **Konsekuensi/batas:** kuota hanya per instance proses — restart mengosongkan kuota, instance paralel (termasuk instance serverless Vercel) masing-masing punya kuota sendiri sehingga batas efektif bisa berlipat. **Follow-up:** bila deployment menjadi multi-instance persisten atau ada serangan terdistribusi, pindahkan limiter ke Redis/shared store (kunci dan semantik token bucket yang sama), dan pertimbangkan CAPTCHA/lockout per akun. Sampai saat itu jangan mengklaim batas ini sebagai batas global.

### ADR-010 — Pinning Versi Go: `go.mod` Exact untuk Vercel, Docker Exact, CI Floating Minor
- **Status:** Accepted (28 Desember 2026, issue #66).
- **Bukti verifikasi:** deployment produksi Vercel `dpl_9HWpRW5wQVDcZicxAob9B5XRK8Ck` (main `47af355`, alias `api.vii.web.id`, READY, 28 Desember 2026 13:14 WIB) build log-nya memuat `Using Go 1.25.0 (from go.mod)`. Jadi runtime produksi saat itu Go **1.25.0** — persis direktif `go` lama, tetapi di bawah patch aman: govulncheck menandai stdlib Go 1.25.x dan pentest #15 menemukan 6 kerentanan stdlib terjangkau pada Go 1.27.2 (fixed 1.27.3–1.27.5), sedangkan Go 1.26.12 bersih. `GET /healthz` produksi 200 tetapi tidak memuat versi Go. Dokumentasi Go runtime Vercel: versi dibaca dari direktif `go` di `go.mod` (direktif `toolchain` bila ada yang menang) dan toolchain diunduh persis versi itu — Vercel tidak menaikkan patch sendiri.
- **Keputusan:**
  1. `go.mod` dipin patch exact `go 1.26.12` (patch 1.26 terbaru per 28 Desember 2026, jalur yang sama dengan CI `setup-go "1.26"` dan terverifikasi govulncheck bersih di pentest #15). Ini yang menentukan versi Go produksi Vercel. Naik ke jalur 1.27 (patch terbaru 1.27.5) adalah keputusan minor terpisah bersama CI, bukan bagian issue ini.
  2. `Dockerfile` dipin patch exact `golang:1.26.12-alpine`, sinkron dengan `go.mod`; bump keduanya dalam satu PR. Tag floating minor (`1.26-alpine`) ditolak: rebuild diam-diam bisa memakai patch berbeda dari produksi Vercel dan dari yang teruji CI, sedangkan exact pin membuat selisih versi terlihat di diff. Konsekuensinya patch keamanan tidak masuk sendiri — wajib bump manual (prosedur di `deployment.md` §7.2 butir 6) dan verifikasi build log sesudah deploy.
  3. CI tetap `setup-go "1.26"` (floating patch terbaru di jalur yang sama) agar patch baru teruji lebih dulu di CI sebelum dibump ke `go.mod`/Docker.
  4. Pin `govulncheck` CI dinaikkan `v1.1.4` → `v1.11.0` (rilis terbaru per 28 Desember 2026; `v1.1.4` panic di Go 1.27, `v1.11.0` terverifikasi jalan di Go 1.26.12 dan 1.27.2 pada pentest #15). Pin tetap exact, dinaikkan secara sadar. **Status penerapan:** perubahan satu baris di `.github/workflows/ci.yml` belum masuk PR issue #66 karena GitHub App yang dipakai tidak punya permission `workflows` (403 saat mencoba); pemilik repo perlu commit manual baris `go install golang.org/x/vuln/cmd/govulncheck@v1.11.0` — sampai itu dilakukan, CI masih memakai `v1.1.4` (aman di jalur Go 1.26, panic hanya di Go 1.27).
- **Konsekuensi:** developer lokal butuh Go ≥ 1.26.12 (atau toolchain terunduh otomatis). Setiap rilis patch keamanan Go: PR bump `go.mod` + `Dockerfile`, CI hijau (termasuk `go test -race` dan govulncheck), merge, lalu catat baris `Using Go <versi> (from go.mod)` dari build log deployment produksi sebagai bukti. Sampai build log sesudah merge menunjukkan 1.26.12, klaim "produksi di patch aman" belum tertutup.

## Open Decisions (Butuh Konfirmasi Pemilik Proyek)

| ID | Topik | Usulan default | Status | Dampak bila salah |
|---|---|---|---|---|
| **OD-01** | Pilihan staf opsional di MVP | **Ditunda/disabled**: backend single-capacity; `staff` table tidak dibuat; `enable_staff_selection` disimpan false dan nilai `true` ditolak 400. FE sebaiknya menyembunyikan pilihan staf. | Perlu konfirmasi | Jika staf harus aktif di MVP, perlu migrasi `staff`, `bookings.staff_id`, endpoint staf, dan exclusion constraint per staf (bukan per usaha) |
| **OD-02** | Snapshot nama/harga layanan di booking | Belum di-snapshot; ticket/booking menampilkan data layanan terkini via join. | Usulan default | Jika pemilik ubah harga/nama, riwayat booking lama ikut berubah tampilan/estimasi harga |
| **OD-03** | RLS PostgreSQL defense-in-depth | Dipakai sebagai deny-all `anon`/`authenticated` (RLS tanpa policy, issue #40); isolasi tenant lewat JWT + query `WHERE business_id` + tes IDOR; backend wajib owner/`BYPASSRLS` | Selesai | Role least-privilege hanya bila policy per tabel ditambahkan lebih dulu |
| **OD-04** | Revocation / refresh token admin | JWT stateless 24 jam; logout hanya hapus cookie | Usulan default | Token yang dicuri tetap valid sampai kedaluwarsa |
| **OD-05** | Domain deployment FE/BE & SameSite cookie | Dev `SameSite=Lax`; produksi disarankan FE & BE di subdomain same-site (mis. `app.` & `api.`) atau `SameSite=None; Secure` + cek Origin | Perlu diputuskan saat deploy | Cookie tidak terkirim di FE (CORS/credentials salah) atau CSRF risk jika config salah |
| **OD-06** | `enable_staff_selection` di kontrak global | Dipertahankan sebagai field response `false` & diterima di PUT hanya `false` untuk kompatibilitas FE | Mengikuti OD-01 | Jika field dihapus total, FE perlu update tipe |
| **OD-07** | Harga/nama layanan: apakah `no_wa` walk-in yang kosong boleh dibooking berulang tanpa batas? | Anti-hoarding hanya berlaku jika `no_wa` terisi; walk-in dikendalikan admin | Usulan default | Admin bisa membuat banyak walk-in tanpa WA (tetap dibatasi overlap) |

Jika OD-01 dijawab "staf harus ada di MVP", **berhenti dan perbarui `database.md`, `api-contract.md`, `prd.md`, `structure.md` sebelum implementasi**.
