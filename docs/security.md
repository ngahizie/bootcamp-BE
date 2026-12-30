# Security Architecture & Checklist — Backend (`bootcamp-BE`)

Dokumen ini adalah baseline keamanan wajib untuk backend Go + PostgreSQL. Semua fitur wajib memetakan kontrolnya ke daftar ini dan membuktikannya dengan tes; pentest menyeluruh dilakukan di akhir setelah fitur & tes keamanan selesai.

Referensi standar terbaru yang dirujuk (dicek 23 Desember 2026):
- **OWASP Top 10:2025** — https://owasp.org/Top10/2025/
- **OWASP ASVS 5.0.0** (rilis 30 Mei 2025) — https://owasp.org/www-project-application-security-verification-standard/
- **OWASP Password Storage Cheat Sheet** — rekomendasi Argon2id (m=19456 KiB, t=2, p=1) atau minimum m=47104/t=1/p=1, bcrypt hanya legacy cost ≥ 10, maks 72 byte.
- **OWASP Multi-Tenant Security Cheat Sheet** — tenant context dari identitas server-verified, scoping query, uji lintas tenant, RLS/role least privilege.
- **NIST CSF 2.0** (CSWP 29) — fungsi **Govern, Identify, Protect, Detect, Respond, Recover** — https://www.nist.gov/cyberframework

> Status: kontrol di dokumen ini adalah **desain & kewajiban**; belum semua diimplementasikan/diuji. Gunakan status aktual di issue/PR, jangan mengklaim "aman" tanpa bukti.

## 1. Threat Model Singkat

| ID | Ancaman | Dampak | Mitigasi Wajib | Verifikasi |
|---|---|---|---|---|
| T1 | Spam/slot hoarding (bot membooking semua slot) | UMKM kehilangan pelanggan asli | Rate limit per IP `POST /bookings` (10/menit) + maks 3 booking aktif per WA per tanggal/usaha + validasi input | Unit/integration + test rate limit; issue #9/#13 |
| T2 | Race condition / double-booking | Jadwal bentrok | Satu transaksi DB: advisory xact lock per `(business_id, tanggal)` + cek overlap + exclusion constraint GiST (`23P01` → 409) | Tes konkurensi 10 goroutine (issue #9) |
| T3 | Kebocoran PII WA di endpoint publik/log | Spam/scraping nomor pelanggan | Masking di backend (`no_wa_masked`), kode booking acak non-sekuensial, rate limit tiket, redaksi log | Unit test masking + integration test response + log audit |
| T4 | IDOR / cross-tenant access | Admin A baca/ubah data usaha B | `business_id` hanya dari JWT context; semua query admin ber-`WHERE business_id = $ctx`; resource tenant lain → 404; tes negatif lintas tenant | Integration test IDOR untuk semua endpoint admin |
| T5 | Brute-force / credential stuffing login admin | Pengambilalihan dashboard | Argon2id, pesan error generik, rate limit login 5/menit/IP, cookie HttpOnly/Secure/SameSite, secret JWT ≥32 byte, fail-fast config | Test login gagal/limit; security test |
| T6 | Injection (SQLi, XSS via tersimpan, URL berbahaya) | Bocor/rusak data | Parameterized query pgx 100%, validasi & pembatasan input, `link_gmaps` HTTPS + allowlist host, JSON ketat; FE wajib render teks aman | Review query + test input jahat + SAST; pentest |
| T7 | Kebocoran secret / error internal | Akses tidak sah / info disclosure | Secret dari env (fail-fast), `.env` tidak commit, error 500 generik + request_id, log tanpa secret/PII | Config test, log review, gitleaks/secret scan |
| T8 | Abuse resource / DoS aplikasi | Layanan mati | Batas body 1 MB, HTTP server timeouts, rate limit, context timeout DB, batas panjang string, recovery panic | Test body besar/timeout/panic; pentest |
| T9 | Supply chain / dependency rentan | RCE/data leak | Dependency minimal & terpin, `govulncheck`, `go mod verify`, CI, review dependensi baru | CI + laporan govulncheck |
| T10 | CSRF pada cookie auth admin | Aksi admin tidak sah dari situs lain | `SameSite=Lax` default (produksi sesuaikan), `Secure`, validasi `Origin`/`Referer` pada semua mutasi, CORS allowlist ketat | Test preflight, origin asing → 403 |
| T11 | Enumerasi data publik | Scraping daftar pelanggan | Kode booking acak 6 char (32^6), rate limit tiket, response publik minimal (tanpa WA penuh), 404 seragam | Test format kode + rate limit |

## 2. Pemetaan OWASP Top 10:2025 → Kontrol Backend

| Kategori 2025 | Kontrol Wajib | Tes/Issue |
|---|---|---|
| **A01 Broken Access Control** | Auth middleware di semua `/admin/*`; `business_id` dari JWT; tidak pernah dari payload; query tenant-scoped; 404 untuk tenant lain; endpoint publik hanya data publik; tidak ada ID internal berurutan yang menjadi capability tanpa proteksi (kode tiket acak) | Integration IDOR semua endpoint admin; test tanpa token/invalid; `security.md` §9 |
| **A02 Security Misconfiguration** | Config env tervalidasi fail-fast (JWT_SECRET wajib kuat di prod, CORS allowlist tanpa `*`, `APP_ENV=production` mematikan detail error & seed demo); security headers; CORS credentials hanya origin eksplisit; server timeouts; DB role least privilege; Docker non-root & tzdata | Config tests, header tests, deployment checklist |
| **A03 Software Supply Chain Failures** | `go.mod`/`go.sum` commit; versi dependency dipin; minimal dependency; `govulncheck ./...`; `go mod verify`; review dependency baru di issue; Docker base image dipin; secret scan; tidak ada `curl | sh` di CI | CI pipeline + laporan audit dependensi |
| **A04 Cryptographic Failures** | HTTPS produksi; Argon2id (salt 16 byte, hash 32 byte, m=19456 KiB, t=2, p=1 minimum; encode PHC string); JWT HS256 secret ≥32 byte acak; cookie Secure/HttpOnly; tanpa data sensitif di log; masking WA | Unit test Argon2id verify; config test secret lemah ditolak; review log |
| **A05 Injection** | 100% query pgx parameterized (`$1..`); dilarang `fmt.Sprintf` SQL; strict JSON decode (`MaxBytesReader` 1 MB, `DisallowUnknownFields`, single JSON value, Content-Type check); validasi tipe/range/enum; URL allowlist; tanpa shell/template eksekusi | Handler validation tests, malicious input suite, SAST (semgrep) |
| **A06 Insecure Design** | Invarian domain eksplisit (overlap half-open, state machine, anti-hoarding, buffer WIB, transaksi atomik + constraint DB); open decisions dicatat; threat model ini | Review desain + test business logic + concurrency test |
| **A07 Authentication Failures** | Argon2id; pesan login generik; rate limit login; JWT verifikasi ketat alg/exp/iss/signature; cookie HttpOnly/Secure/SameSite; logout expire cookie; tidak ada password default di produksi; seed demo ditolak di production | Auth tests (wrong password, unknown email, expired/tampered token, alg confusion) |
| **A08 Software or Data Integrity Failures** | Migrasi SQL terurut & tidak diedit setelah diterapkan; seed idempotent; constraint DB (FK/CHECK/UNIQUE/EXCLUDE); JSON ketat; CI wajib tes; lockfile Go; tanpa deserialisasi tidak aman | Migration tests, constraint tests, CI |
| **A09 Security Logging & Alerting Failures** | `slog` JSON + `request_id`; event keamanan (login sukses/gagal, authz gagal, rate limit, konflik booking, ubah status); tanpa PII/secret; `500` dicatat lengkap di server, generik ke client; health check; rencana alert | Log redaction test/review; event checklist; monitoring deploy |
| **A10 Mishandling of Exceptional Conditions** | Panic recovery; error mapping terpusat; fail-closed (config invalid → gagal start; DB error → 500 generik; auth error → 401); batas body/ukuran input; HTTP timeouts; context cancel/timeout; error DB tidak bocor; transaksi rollback | Handler error-path tests, panic test, body limit test, timeout config test |

Status issue #13/#48: rate limiting §6.1 (termasuk login per IP+identifier dan resolusi trusted proxy/Vercel) terimplementasi dan teruji regresi §9; pemetaan A01–A10 di atas dan NIST CSF 2.0 §10 adalah kontrol yang sudah berjalan di kode, bukan klaim "aman" — batas in-memory multi-instance dicatat di ADR-009. Pentest akhir issue #15 selesai di lingkungan lokal data dummy: 1 High, 2 Medium, 7 Low; yang high/medium/mudah diperbaiki + retest, sisanya menunggu keputusan pemilik. Laporan lengkap: `docs/pentest-report.md` (issue remediation #57–#66).

## 3. Autentikasi & Sesi Admin

1. **Password hashing:** Argon2id via `golang.org/x/crypto/argon2`; parameter minimum OWASP m=19456 (19 MiB), t=2, p=1; salt acak 16 byte (`crypto/rand`), hash 32 byte; simpan sebagai PHC string `$argon2id$v=19$m=19456,t=2,p=1$<salt-b64>$<hash-b64>` di `users.password_hash`; verifikasi constant-time (`subtle.ConstantTimeCompare`). Password minimal 8 karakter, maks 128 byte; tolak password > batas sebelum hashing.
2. **User enumeration:** email tidak dikenal dan password salah harus memberi response & waktu serupa (gunakan dummy Argon2id verify atau pesan generik; rate limit tetap).
3. **JWT:** `golang-jwt/jwt/v5`; signing HS256; `JWT_SECRET` dari env minimal 32 byte acak; wajib gagal start jika kosong/lemah atau masih placeholder di production. Verifikasi wajib `jwt.WithValidMethods([]string{"HS256"})`, cek `exp`, `iss` (`reservasi-umkm-be`), dan klaim `sub`/`bid` ada & valid (UUID).
4. **Cookie sesi:** nama `admin_session`; `HttpOnly`; `Secure` di production/HTTPS; `SameSite=Lax` default (ubah ke `None` hanya jika FE/BE beda site dan `Secure=true`); `Path=/`; `MaxAge` = `JWT_EXPIRES_HOURS`. Jangan taruh token di localStorage/sessionStorage (keputusan ADR-003).
5. **CSRF:** untuk semua request mutasi dengan cookie auth, middleware `CSRFOrigin` wajib membandingkan `Origin` (fallback `Referer`) dengan `CORS_ALLOWED_ORIGINS`; tolak `403 FORBIDDEN` jika tidak cocok/tidak ada. `SameSite` adalah defense-in-depth, bukan pengganti.
6. **Logout:** expire cookie (`MaxAge=-1`, `Expires` lampau). Karena JWT stateless, token tetap valid sampai exp jika dicuri; revocation list/refresh token adalah OD-04 (belum MVP).
7. **Rate limit login:** 5 kegagalan/menit per IP+identifier (issue #48, §6.1) → `429 RATE_LIMITED` + `Retry-After`; login sukses tidak mengonsumsi kuota dan me-reset kegagalan identifier itu.
8. **Akun demo:** hanya di seeder non-production; `cmd/seed` wajib menolak `APP_ENV=production`.

## 4. Otorisasi & Isolasi Multi-Tenant

- Semua endpoint `/api/v1/admin/*` berada di group middleware `Auth` (fail-closed: tanpa cookie valid → 401).
- Context key typed menyimpan `UserID` dan `BusinessID` dari JWT terverifikasi; handler/service/repository admin wajib memakai `BusinessID` dari context.
- **Dilarang** menerima `business_id` dari body, query, atau path param.
- Setiap query admin memakai filter tenant, contoh:
  ```sql
  UPDATE bookings
  SET status = $1, updated_at = NOW()
  WHERE id = $2 AND business_id = $3
  RETURNING ...;
  ```
  Untuk tabel turunan (mis. booking + service join), filter tetap pada `business_id` pemilik resource.
- Resource yang tidak ditemukan **atau** milik tenant lain → `404 NOT_FOUND` seragam (tidak membedakan).
- Public endpoint:
  - `GET /businesses/:slug` hanya layanan aktif + data publik yang memang ditampilkan.
  - `GET /bookings/:kode_booking` hanya ringkasan tiket + WA masked; kode acak 6 char dari 32 alfabet (≈ 1 miliar kombinasi) + rate limit.
- Uji negatif wajib: buat 2 tenant + admin masing-masing; setiap endpoint admin diuji dengan token tenant B untuk resource tenant A → 404/tidak berubah.
- **RLS PostgreSQL** aktif tanpa policy di semua tabel (OD-03 selesai, issue #40) sebagai deny-all untuk role Supabase `anon`/`authenticated`. Konsekuensinya backend wajib memakai role owner/`BYPASSRLS` (Supabase `postgres`); role non-owner tanpa policy membaca 0 baris secara senyap. Isolasi tenant tetap ditegakkan query + tes IDOR di aplikasi.
- **Catatan OWASP Multi-Tenant:** `business_id` dari JWT adalah identitas server-verified (ditandatangani); jangan pernah menerima tenant dari header/query mentah. Bila kelak ingin role least-privilege non-`BYPASSRLS`, tambahkan policy RLS eksplisit per tabel lebih dulu (mis. `SET LOCAL` tenant dalam transaksi), jangan hanya mengganti role runtime.

## 5. Validasi Input & Anti-Injection

- Semua handler JSON:
  - `http.MaxBytesReader(w, r.Body, 1<<20)` (1 MB).
  - `json.NewDecoder`; `DisallowUnknownFields()`; pastikan hanya satu nilai JSON (cek EOF setelah decode); tolak Content-Type selain `application/json` untuk body JSON.
  - Validasi format di DTO (`validator/v10` tag) + validasi domain di service.
- Aturan field:
  - `nama_pelanggan`: trim, 2–120 karakter, wajib.
  - `no_wa`: normalisasi & regex `^628[0-9]{8,12}$`; wajib online, opsional walk-in.
  - `catatan`: opsional, maks 250 karakter; trim; kosong → NULL.
  - `nama_layanan`: trim, 1–120.
  - `harga`: integer 0..100.000.000; tolak desimal/string.
  - `durasi_menit`: integer 1..480 (fleksibel, issue #34).
  - `link_gmaps`: null atau `https://` + host allowlist (`maps.google.com`, `www.google.com`, `google.com`, `maps.app.goo.gl`, `goo.gl`); tolak `javascript:`, `data:`, `file:`, host lain, userinfo (`@`).
  - `hari_libur_rutin`: array integer unik 0..6 maks 7; `tanggal_libur_khusus`: array string `YYYY-MM-DD` valid unik (parse ketat; tolak tanggal tidak valid).
  - `tanggal` & `jam_mulai`: parse format ketat; tolak tanggal lampau/format aneh.
  - `status`: enum valid; transisi dicek service.
  - `service_id`, `id`, path param UUID: parse ketat; invalid → 400/404 sesuai konteks.
- SQL: **100% parameterized query** via pgx; tidak ada string concat `fmt.Sprintf` dengan input user; `ORDER BY`/kolom dinamis tidak diterima dari user (gunakan allowlist map bila perlu).
- Tidak ada eksekusi shell, template engine, deserialisasi object, eval, atau file upload di MVP.
- Output JSON disusun dari struct; error internal tidak memuat SQL/stack.

## 6. Rate Limiting, Header, CORS, Cookie, Proxy

### 6.1 Rate Limit Default
| Endpoint | Batas | Response |
|---|---|---|
| `POST /api/v1/bookings` | 10 req/menit/IP | 429 `RATE_LIMITED` + `Retry-After` |
| `POST /api/v1/auth/login` (admin) | 5 kegagalan/menit per IP+email | 429 + `Retry-After` |
| `POST /api/v1/public/customers/login` | 5 kegagalan/menit per IP+identifier | 429 + `Retry-After` |
| `POST /api/v1/public/customers/google` | 5 kegagalan/menit/IP (tanpa identifier di body) | 429 + `Retry-After` |
| `POST /api/v1/public/customers/register` | 5 req/menit/IP | 429 + `Retry-After` |
| `GET /api/v1/businesses/:slug/slots` | 60 req/menit/IP | 429 + `Retry-After` |
| `GET /api/v1/bookings/:kode` | 30 req/menit/IP | 429 + `Retry-After` |
| `GET /healthz`, `GET /api/v1/businesses/:slug`, `GET /api/v1/public/businesses` | 60 req/menit/IP (batas slot; pentest #15) | 429 + `Retry-After` |
| `PATCH /api/v1/public/customers/me` (kegagalan `current_password`) | 5 kegagalan/menit per sesi pelanggan (pentest #15) | 429 + `Retry-After` |
| Batas domain | maks 3 booking aktif per `(business_id, tanggal, no_wa)` | 429 `RATE_LIMITED` |
- Implementasi: token bucket in-memory (`golang.org/x/time/rate`, burst = batas, refill batas token/menit) + map berkunci dengan mutex, satu limiter per endpoint. Map dibatasi 10.000 entry per endpoint (kunci baru di atas batas berbagi bucket overflow) dan entry idle yang tokennya penuh dibersihkan berkala, agar spoof IP/identifier acak tidak menjadi vektor memory exhaustion. Batas: **hanya per instance proses** — restart mengosongkan kuota dan instance paralel masing-masing punya kuota sendiri; multi-instance butuh shared store (follow-up Redis, ADR-009 di `decisions.md`).
- **Login per IP+identifier (issue #48):** kunci utama adalah IP + identifier ternormalisasi (email lowercase; telepon `08`/`+62`/`628` menjadi satu; identifier di-hash SHA-256 sebelum jadi kunci map agar PII tidak tersimpan). Hanya respons `401` yang mengonsumsi token; login sukses tidak mengonsumsi kuota dan me-reset kegagalan identifier itu, sehingga pengguna berbeda di IP bersama (NAT kampus/kantor, UAT satu jaringan) tidak saling memblokir dan salah ketik berkala tidak menumpuk. Keseimbangan anti-brute-force: batas agregat kegagalan per IP sebesar 6× batas identifier (default 30 kegagalan/menit/IP) tetap memotong password spraying lintas akun dari satu IP, dan percobaan konkuren menahan slot sehingga tidak bisa melewati batas bersama-sama. Respons `400`/`413`/`415` (ditolak sebelum cek kredensial) hanya mengonsumsi batas agregat; `5xx` tidak mengonsumsi apa pun. Residual: identifier email dan telepon untuk akun yang sama adalah kunci berbeda (jatah efektif 2× per akun, tetap di bawah batas agregat IP), dan penyerang terdistribusi banyak IP tidak tertahan limiter ini (butuh CAPTCHA/lockout akun/shared store di luar MVP).
- **IP klien:** jangan pernah percaya `X-Forwarded-For` mentah. Hanya pakai header itu jika `RemoteAddr` termasuk `TRUSTED_PROXIES` (CIDR reverse proxy milik sendiri); ambil hop paling kanan yang bukan proxy tepercaya, dan hop rusak di posisi itu gagal tertutup ke `RemoteAddr`. Jika `TRUSTED_PROXIES` kosong → pakai `RemoteAddr`. CIDR `/0` (percaya semua) ditolak config.
- **Vercel:** CIDR edge Vercel tidak stabil untuk didaftar, dan Vercel menimpa `X-Forwarded-For`/`x-real-ip` dengan IP klien serta tidak meneruskan nilai eksternal (fungsi hanya bisa dicapai lewat proxy Vercel). Konfigurasi yang benar di Vercel adalah opt-in eksplisit `TRUSTED_PROXIES=vercel` — bukan `0.0.0.0/0` dan bukan kosong (kosong membuat semua klien berbagi bucket `RemoteAddr` internal). Token `vercel` **hanya** boleh diset di deployment Vercel; di Railway/lokal/direct header yang sama bisa dipalsukan, jadi di sana pakai CIDR proxy sendiri atau kosongkan. Tanpa opt-in ini header platform diabaikan total.

### 6.2 Security Headers (semua response)
- `X-Content-Type-Options: nosniff`
- `X-Frame-Options: DENY`
- `Referrer-Policy: strict-origin-when-cross-origin`
- `Permissions-Policy: camera=(), microphone=(), geolocation=()`
- `Strict-Transport-Security: max-age=31536000; includeSubDomains` — hanya saat HTTPS/produksi
- `Cache-Control: no-store` untuk response berisi data sensitif/auth (mis. tiket? jika tidak di-cache; minimal endpoint auth & admin)
- Jangan kirim `Server`/framework version jika bisa dihindari.

### 6.3 CORS
- `CORS_ALLOWED_ORIGINS` whitelist eksplisit; **dilarang `*`**; jika credentials/cookie dipakai, origin tidak boleh wildcard.
- `Access-Control-Allow-Credentials: true` hanya untuk origin whitelist.
- Allow methods: `GET, POST, PUT, PATCH, DELETE, OPTIONS` (sesuai kebutuhan); allow headers eksplisit (`Content-Type`); preflight cache wajar.
- Tolak preflight origin asing tanpa membocorkan konfigurasi.
- **Pengecualian loopback (pengembangan tim):** origin `http://localhost`, `http://127.0.0.0/8`, dan `http://[::1]` (port berapa pun) boleh masuk `CORS_ALLOWED_ORIGINS` production dan lolos CORS/CSRF, **hanya bila** allowlist secara eksplisit memuat minimal satu origin loopback (opt-in per deployment). Alasan: FE lokal tim perlu mengakses BE hosting; browser tidak bisa memalsukan header `Origin` situs publik menjadi loopback, jadi pengecualian ini tidak menambah risiko CSRF dari web publik. Batasnya: `http` non-loopback (termasuk `*.localhost` dan IP LAN) tetap ditolak validasi config production; tanpa opt-in loopback di allowlist, origin localhost tetap 403; proses lokal jahat di mesin pengembang berada di luar model ancaman ini (mesin itu sudah memegang sesi browsernya). Cookie `SameSite=None; Secure` tetap wajib agar cookie terkirim dari origin localhost ke API https.

### 6.4 HTTP Server Hardening
- `http.Server` wajib set `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout` (nilai wajar, mis. 5s/15s/15s/60s); `MaxHeaderBytes` wajar.
- Graceful shutdown dengan `signal.NotifyContext` + `Shutdown` timeout + tutup pool DB.
- Timeout query DB dari context request (`context.WithTimeout` wajar) agar request tidak menggantung.

### 6.5 Auth Pelanggan & Account Linking (Issue #33)

- Register lokal **tidak** memverifikasi kepemilikan email/telepon, jadi
  register saja bukan bukti kepemilikan. Email Google dengan
  `email_verified=true` adalah bukti kepemilikan yang lebih kuat: login
  Google dengan email yang sama dengan akun lokal **menautkan** akun itu
  ke subject Google (bukan 409 permanen). Ini jalur pemulihan korban
  squatting email — pemilik email asli selalu bisa masuk lewat Google.
  Saat linking, password lokal lama **diinvalidasi**
  (`password_hash = NULL`, `provider = 'google'`) agar squatter tidak bisa
  login lagi dengan password hasil squatting dan korban bisa mengganti
  telepon hasil squatting tanpa `current_password` penyerang.
  Konsekuensinya: pemilik asli yang register lokal lalu login Google
  kehilangan login password dan menjadi google-only. Subject Google lain
  dengan email sama ditolak konflik. Residual: sesi JWT penyerang yang
  sudah terbit sebelum linking tetap hidup sampai `exp` (JWT stateless,
  OD-04); squatting telepon tanpa OTP diterima sebagai residual MVP
  selama telepon bukan bukti kepemilikan.
- Residual risk telepon: nomor telepon bisa di-squatting lewat register
  karena belum ada verifikasi OTP (di luar scope MVP). Mitigasi saat ini:
  rate limit register per IP, kegagalan login per IP+identifier (§6.1), dan login Google tidak bergantung
  telepon. Verifikasi OTP adalah follow-up sebelum telepon dipakai
  sebagai bukti kepemilikan apa pun.
- **Register anti-enumerasi (issue #63, pentest P15-08):** respons
  register tidak membedakan akun baru dari email/telepon yang sudah
  terdaftar — keduanya `202` dengan body generik yang persis sama,
  tanpa cookie sesi dan tanpa objek customer. Password selalu di-hash
  Argon2id sebelum percobaan insert (termasuk duplikat) agar biaya
  waktu kedua jalur setara; tidak ada cek keberadaan yang shortcut
  sebelum hashing. Percobaan duplikat tidak mengubah akun existing.
  Validasi format tetap `400` per field karena format adalah properti
  input pengirim, bukan keberadaan akun. Rate limit register yang ada
  (5 req/menit/IP, §6.1) tetap berlaku untuk semua percobaan dan
  membatasi probing; batas in-memory per instance (ADR-009) berarti
  penyerang terdistribusi banyak IP tidak tertahan limiter saja —
  residual yang sama seperti login, mitigasi lanjutan CAPTCHA/shared
  store/verifikasi identifier di luar MVP.
  **Trade-off UX (disengaja, ADR-011):** register tidak lagi
  auto-login dan tidak lagi memberi tahu "sudah terdaftar", karena
  sesi/pesan khusus akun baru adalah pembeda yang membocorkan
  keberadaan identifier. Pengguna baru satu langkah ekstra (login
  setelah register); pengguna lama yang lupa sudah terdaftar diarahkan
  pesan generik untuk masuk dengan password lama/login Google, bukan
  membuat akun kedua. FE wajib menyesuaikan alur register → halaman
  login + menampilkan `message` sebelum perubahan ini di-deploy;
  tanpa penyesuaian FE, pengguna baru akan terlihat "berhasil" tetapi
  belum login. Alternatif yang ditolak: sesi/pesan palsu untuk
  duplikat (terbedakan lewat `/me` berikutnya dan menyesatkan
  pengguna sah), dan mempertahankan `409` (enumerasi tetap terbuka).
  Perbaikan penuh jangka panjang tetap verifikasi email/telepon
  (tautan/OTP) sebelum akun aktif.
- Ganti email/telepon lewat `PATCH /customers/me` wajib re-auth
  `current_password` untuk akun berpassword. Email akun tertaut Google
  tidak bisa diganti di API (terikat identitas Google). Telepon akun
  Google-only boleh diganti dengan sesi saja (tidak ada password untuk
  re-auth; residual risk cookie curian tercatat di sini).
- `id_token` Google dikirim ke tokeninfo lewat body POST, tidak pernah
  di query string, dan error upstream tidak membungkus URL, agar token
  tidak bocor ke log (§7). Nama profil Google dinormalisasi ke
  constraint nama 2-120 karakter sebelum disimpan.

## 7. Logging, Monitoring & Privasi

- Structured JSON `slog`; field minimum: `time`, `level`, `msg`, `request_id`, `method`, `path`, `status`, `duration_ms`.
- **Dilarang di log:** `Authorization`, `Cookie`, `Set-Cookie`, `password`, `password_hash`, `JWT_SECRET`, DSN database berisi password, nomor WA penuh, nama pelanggan penuh (jika tidak perlu), catatan pelanggan, token/JWT, `id_token`, `client_secret`, authorization code.
- Event yang wajib dicatat (dengan ID, tanpa PII):
  - login sukses/gagal (email di-hash atau user_id bila ada; jangan log password),
  - akses admin ditolak (401/403/404 cross-tenant), rate limit kena,
  - pembuatan booking sukses/conflict, perubahan status booking (booking_id, from, to, actor user_id, business_id),
  - perubahan layanan/pengaturan usaha.
- `request_id` dikembalikan di header `X-Request-ID` & body error 500 untuk korelasi.
- Health check `/healthz` tidak boleh membocorkan versi DB, DSN, atau detail internal.
- Alerting (minimum rencana): lonjakan 401/429, error 5xx, kegagalan health check; implementasi alert mengikuti platform deploy.
- Log retention & akses mengikuti kebijakan hosting; jangan mengirim PII ke layanan log pihak ketiga tanpa persetujuan.

## 8. Supply Chain, Secrets, Database Hardening

- `go.mod` + `go.sum` di-commit; dependency versi tetap; review setiap dependency baru (lisensi, maintenance, CVE) di issue.
- Perintah wajib CI/pre-release: `go vet ./...`, `go test -race -p 1 ./...`, `go build ./cmd/api`, `govulncheck ./...`, `go mod verify`, secret scan (gitleaks/trufflehog) jika tersedia.
- `.env`, `.env.*` (kecuali `.env.example`), `bin/`, `tmp/`, backup/dump masuk `.gitignore`.
- PostgreSQL:
  - role runtime backend wajib owner/`BYPASSRLS` (Supabase `postgres` lewat pooler) karena RLS tanpa policy; role DML-only non-owner (`app_runtime`) akan membaca 0 baris secara senyap dan tidak boleh dipakai sebelum policy eksplisit ada.
  - migrasi memakai DSN session pooler/direct (5432) role yang sama; jangan commit DSN berpassword.
  - koneksi pakai TLS di produksi bila penyedia mendukung (`sslmode=require`); jangan commit DSN berpassword.
- Docker: multi-stage build, binary statically-linked/secukupnya, user non-root, `tzdata` tersedia (`import _ "time/tzdata"`), jangan jalankan sebagai root, expose hanya port API di belakang TLS/reverse proxy.

## 9. Rencana Pengujian Keamanan (Wajib Sebelum Selesai)

Setiap fitur wajib menambah tes regresi keamanan yang relevan. Secara keseluruhan sebelum rilis:

1. **Auth & sesi**
   - login benar/salah/email tidak dikenal (pesan seragam), rate limit 429 + Retry-After,
   - token expired, signature salah, `alg=none`/algoritma lain ditolak 401,
   - cookie flags (`HttpOnly`, `SameSite`, `Secure` di production) diuji via response rekaman,
   - akses admin tanpa cookie/invalid → 401; mutasi dengan Origin asing → 403.
2. **Otorisasi multi-tenant (IDOR)**
   - 2 tenant + 2 admin; setiap endpoint admin diuji lintas tenant → 404 dan data tidak berubah,
   - booking tenant B dengan `service_id` tenant A ditolak (service + DB composite FK).
3. **Input & injection**
   - body > 1 MB → 400/413 (sesuai kontrak; jangan 500),
   - field tak dikenal → 400; JSON ganda/trailing → 400; tipe salah → 400,
   - string berisi `' OR 1=1--`, `<script>`, newline, unicode aneh → tersimpan/ditolak aman (tidak error 500, tidak bocor SQL),
   - `link_gmaps` `javascript:`, `data:`, host asing → 400; `https://maps.google.com/...` diterima,
   - WA invalid/terlalu pendek/dengan simbol → ditolak/dinormalisasi benar.
4. **Business logic abuse**
   - 10 goroutine slot sama → 1 sukses (`201`), 9 `409 SLOT_ALREADY_BOOKED`; DB aktif = 1,
   - 4 booking aktif WA sama tanggal sama → yang ke-4 `429 RATE_LIMITED`,
   - cancel membuka slot; status terminal tidak bisa diubah; transisi invalid 400,
   - walk-in tanpa WA valid; online tanpa WA ditolak.
5. **Kebocoran data**
   - response publik & tiket tidak pernah berisi `628...` penuh (masking benar),
   - log yang dihasilkan saat login/booking/gagal tidak berisi password, token, cookie, WA penuh (tes/review log),
   - error 500 tidak berisi `pq:`/SQL/stack/path.
6. **Rate limit & header**
   - tiap endpoint terbatas sesuai tabel §6.1; spoof `X-Forwarded-For` dari non-proxy tidak mengubah identitas IP,
   - security headers ada di response; CORS preflight origin asing ditolak.
7. **Supply chain & SAST**
   - `govulncheck ./...` tanpa temuan unremediated; `go vet`; `go mod verify`,
   - SAST (Semgrep/CodeQL) untuk pola SQLi, secret, error handling; temuan ditriase ke issue.
8. **Pentest akhir (issue #15)**
   - Lingkungan: staging/lokal dengan data dummy, **bukan produksi**; scope & izin tertulis.
   - Cakupan: OWASP WSTG, OWASP Top 10:2025, otorisasi/IDOR, race condition booking, rate limit, session/cookie/CSRF, error handling, dependency scan, fuzzing ringan input JSON/query.
   - Output: laporan temuan (severity, bukti reproduksi langkah), issue remediation, retest bukti perbaikan.
   - Dilarang melakukan DoS berat/scraping data nyata; gunakan beban terbatas.

### 9.1 Status Bukti Tes (Issue #13/#48)

| Kategori §9 | Bukti tes otomatis |
|---|---|
| Auth/sesi/cookie/CSRF | `internal/service/auth_service_test.go` (pesan seragam, expired/tampered/alg-none/RS256), `internal/handler/auth_handler_test.go` + `customer_handler_test.go` (cookie flags, token tidak di body, log/error tidak bocor), `internal/middleware/auth_test.go` + `origin_test.go` (401 tanpa cookie, Origin asing 403, loopback opt-in) |
| IDOR multi-tenant | `internal/router/security_regression_integration_test.go` (2 tenant + 2 admin: GET business/services/bookings, PUT business, POST services), `business_services_integration_test.go` (PUT/toggle layanan tenant lain 404), `bookings_integration_test.go` (PATCH booking/walk-in tenant lain), `business_status_integration_test.go` (status tenant lain tidak tersentuh) |
| Input/injection | `internal/handler/decode_test.go` (body >1 MB 413, field unknown, JSON ganda, tipe salah), `public_booking_integration_test.go` (WA invalid/tipe salah, validasi), `business_services_integration_test.go` + `business_service_test.go` (`link_gmaps` javascript/data/host asing/userinfo), `security_regression_integration_test.go` (payload `' OR 1=1--`/`<script>`/DROP tersimpan literal, markup ter-escape), `directory_integration_test.go` (search SQLi) |
| Business logic | `public_booking_integration_test.go` (10 goroutine slot sama 1×201/9×409, WA ke-4 429, online tanpa WA 400), `bookings_integration_test.go` (cancel membuka slot, transisi invalid 400, walk-in tanpa WA 201, batas WA 429) |
| Kebocoran data | `public_booking_handler_test.go`/`ticket_handler_test.go`/`ticket_integration_test.go` (WA masked, tanpa nomor penuh), `hardening_test.go` + `middleware_test.go` (redaksi log, 500 generik), `auth_handler_test.go` (500 tanpa SQL/path/stack, log login tanpa password/email) |
| Rate limit/header/CORS | `ratelimit_test.go` (tiap limit §6.1, spoof XFF, rantai trusted proxy, mode Vercel, login per IP+identifier #48, agregat spraying, konkurensi, batas map/cleanup), `hardening_test.go` (security headers, CORS preflight asing ditolak), `ticket_integration_test.go` (429 tiket) |
| Supply chain | CI: `go mod verify`, `govulncheck`, gitleaks (`.github/workflows/ci.yml`); pentest akhir tetap issue #15 |

## 10. Pemetaan NIST CSF 2.0 (Ringkas)

| Fungsi CSF 2.0 | Penerapan di Proyek MVP |
|---|---|
| **Govern (GV)** | Dokumen `agent.md` (aturan kerja, issue-first, DoD), `decisions.md` (ADR/open decision), batas scope MVP, review PR, larangan destructive tanpa izin |
| **Identify (ID)** | `prd.md` aset/data (PII WA, kredensial admin), threat model §1, data classification sederhana (publik vs admin vs rahasia), dependency inventory `go.mod` |
| **Protect (PR)** | Auth Argon2id + JWT cookie, otorisasi tenant, parameterized SQL, validasi input, rate limit, security headers/CORS, secret env, role DB least privilege, HTTPS produksi |
| **Detect (DE)** | Structured log + `request_id`, event keamanan §7, health check, rate limit/auth failure signals, CI govulncheck/SAST |
| **Respond (RS)** | Prosedur triase issue keamanan, laporan pentest + remediation issue, rollback migrasi/backup sebelum perubahan berisiko, incident contact (pemilik proyek) |
| **Recover (RC)** | Backup database (rencana deploy), migrasi forward-only + panduan restore, seed/rebuild lokal, retest setelah perbaikan |

## 11. Checklist Wajib Pra-Merge / Pra-Rilis

- [ ] Perubahan punya issue & acceptance criteria; tidak ada scope creep.
- [ ] Semua endpoint baru punya tes happy path, input invalid, otorisasi negatif, error path.
- [ ] Query SQL 100% parameterized; tidak ada secret/PII di diff/log.
- [ ] Validasi input & batas body/ukuran diterapkan; error mapping terpusat.
- [ ] Endpoint admin memakai `business_id` dari JWT; tes IDOR lintas tenant lulus.
- [ ] Booking online/walk-in memakai transaksi atomik + advisory lock + exclusion constraint; tes konkurensi lulus.
- [ ] Response publik hanya WA masked; kode booking acak; rate limit aktif & teruji.
- [ ] Cookie flags, CSRF Origin check, CORS allowlist, security headers teruji.
- [ ] `go vet ./...`, `go test -race -p 1 ./...`, `go build ./cmd/api`, `govulncheck ./...` lulus (atau temuan tercatat).
- [ ] Migrasi diuji di PostgreSQL nyata; seed idempotent; tidak ada `.env`/secret ter-commit.
- [ ] Dependensi baru direview & dijustifikasi; `go mod verify` lulus.
- [ ] Temuan pentest akhir (issue #15) sudah ditriase & diperbaiki/diterima risiko oleh pemilik proyek sebelum rilis produksi.
