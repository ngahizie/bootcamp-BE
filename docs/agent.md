# AI Agent & Developer Guide — Backend (`bootcamp-BE`)

Dokumen ini **wajib dibaca sebelum mengubah apa pun** di repo `bootcamp-BE`. Aturan di sini mengikat AI agent (open code, Claude, Codex, Gemini, dsb.) maupun developer manusia.

## 1. Sumber Kebenaran & Sikap Kerja

1. Baca dokumen terkait di `bootcamp-BE/docs/` sebelum menulis kode. Urutan minimal:
   `agent.md` → `prd.md` → `structure.md` → `database.md` → `api-contract.md` → `security.md` → `testing.md`.
2. `bootcamp-BE/docs/` menang atas `../Docs/` untuk keputusan backend. Jangan mengubah `../Docs/` dari tugas backend kecuali diminta eksplisit.
3. Jika dokumen saling bertentangan atau ada hal belum diputuskan:
   - Jangan berasumsi diam-diam.
   - Cek `decisions.md`; jika belum ada, tulis pertanyaan/blocker di issue dan minta konfirmasi pemilik proyek.
4. **Jangan menghayal.** Perilaku library, SQL, constraint, atau versi tool harus dibuktikan dengan membaca dokumentasi resmi atau menjalankan perintah/tes.
5. Laporkan status apa adanya: "sudah terverifikasi", "diasumsikan", atau "belum diuji". Jangan pernah mengklaim tes lulus tanpa menjalankannya.
6. Jangan menyembunyikan kegagalan di bawah ringkasan sukses. Laporkan error, keterbatasan, dan risiko di depan.

## 2. Workflow Wajib: Issue → Branch → Tes → PR

### 2.1 Issue dulu, bukan coding dulu
Sebelum **perubahan apa pun** (kode, migrasi, konfigurasi, dokumen perilaku):

1. Cek apakah issue sudah ada di GitHub `https://github.com/ngahizie/bootcamp-BE/issues` (backlog #1–#16).
2. Jika belum ada, **buat issue dulu** dengan template `.github/ISSUE_TEMPLATE/` (fitur/bug/security/task). Pecah pekerjaan besar menjadi issue kecil yang bisa diselesaikan dan diuji mandiri.
3. Setiap issue wajib memuat: konteks, scope, **out of scope**, acceptance criteria, test yang harus lulus, dependency, dan risiko keamanan.
4. **Jangan mengerjakan issue yang belum ditugaskan/diminta.** Jika menemukan masalah baru saat bekerja, buat issue baru, jangan sekalian dikerjakan di branch yang sama (kecuali blocker langsung dan disetujui).
5. Issue lokal di folder `issues/` sudah dihapus; semua issue sekarang hanya ada di GitHub.

### 2.2 Branch & commit
- Format branch: `<type>/<issue-number>-<slug-inggris>`, contoh:
  `feat/4-admin-auth`, `fix/9-slot-conflict-status`, `security/13-rate-limit`, `test/2-schema-constraints`.
- Commit wajib **Conventional Commits** dalam Bahasa Inggris:
  - `feat(auth): add admin login with argon2id and cookie session`
  - `fix(booking): return 409 on exclusion violation`
  - `test(slots): cover 45-minute service break overlap`
  - `docs(database): document verified composite foreign key`
  - `chore(ci): add govulncheck workflow`
- Satu commit = satu perubahan logis. Jangan campur refactor massal dengan bugfix.
- **Tanpa trailer `Co-Authored-By`** dan tanpa atribusi AI pada commit.
- Jangan commit: `.env`, secret, binary build (`bin/`), file scratch, dump database, screenshot berisi data pribadi.
- Jangan `git push --force`, `git reset --hard`, `git clean`, atau menghapus data tanpa izin eksplisit pemilik proyek.

### 2.3 Pull request
- PR harus mengacu ke issue (`Closes #<id>`), menjelaskan perubahan, bukti verifikasi (perintah + hasil), risiko, dan hal yang belum teruji.
- PR hanya boleh merge jika checklist `agent.md` §7 dan `security.md` terpenuhi.

## 3. Konvensi Bahasa & Kode

### 3.1 Bahasa
- **Kode 100% Inggris:** nama file, package, tipe, fungsi, method, variabel, konstanta, test, branch, commit, pesan error internal (`ErrSlotConflict`, bukan `ErrSlotBentrok`).
- **API JSON & kolom DB** mengikuti kontrak yang sudah ada: `snake_case` Bahasa Indonesia (`nama_pelanggan`, `jam_mulai`, `kode_booking`) agar FE dan dokumen tidak berubah. Jangan menerjemahkan nama field kontrak tanpa memperbarui `api-contract.md`.
- **Komentar/docstring fungsi wajib** untuk fungsi publik dan fungsi non-trivial; boleh Bahasa Indonesia. Isi minimal: tujuan, parameter, return, error yang dikembalikan/dilempar, dan alasan keputusan penting. Komentar harus menjelaskan kontrak/mengapa, bukan menarasikan ulang baris kode.
- Contoh:
  ```go
  // CreateOnlineBooking memvalidasi jadwal lalu menyimpan booking online secara atomik.
  // Parameter ctx dipakai untuk cancel/timeout query; input harus sudah lolos decode handler.
  // Mengembalikan booking tersimpan atau domain.ErrSlotConflict/ErrOutsideHours/ErrServiceInactive.
  func (s *BookingService) CreateOnlineBooking(ctx context.Context, input CreateBookingInput) (*domain.Booking, error)
  ```

### 3.2 Clean code (wajib)
- Satu fungsi satu tanggung jawab; target ≤ 40 baris dan ≤ 3 level nesting. Pecah helper bila melebihi.
- Nama menjelaskan maksud (`calculateSlotEnd`, `normalizeWhatsAppNumber`), hindari singkatan samar (`dt`, `res`, `usr`).
- Tidak ada magic number/string; taruh di konstanta bernama (`DefaultBookingBufferMinutes = 15`, `SlotGranularityMinutes = 15`, status constants di `domain`).
- Tidak ada kode mati, import tak terpakai, `fmt.Println` debug, atau duplikasi blok (≥ 2× ekstrak helper).
- Error eksplisit:
  - Jangan `catch`/`if err != nil {}` kosong dan jangan menelan error.
  - Bungkus error dengan konteks bila perlu (`fmt.Errorf("load service: %w", err)`) sambil tetap menjaga `errors.Is` untuk sentinel error.
  - Handler memetakan sentinel/domain error ke HTTP; jangan bocorkan error SQL/internal ke client.
- `panic` hanya boleh di `cmd/*` saat startup gagal total; handler wajib dilindungi recovery middleware.
- Semua akses DB/service menerima `context.Context` sebagai parameter pertama dan meneruskannya ke `pgx`.

## 4. Arsitektur & Batas Layer

Detail ada di `structure.md`. Ringkasnya:

```text
router → handler → service → repository → PostgreSQL
             └────────┴──────────┴──→ domain
```

- `router/` hanya mendaftarkan route & urutan middleware; tidak ada logic.
- `handler/` hanya decode/validasi format request, panggil service, tulis JSON envelope. **Dilarang SQL dan aturan bisnis.**
- `service/` memegang aturan bisnis (slot engine, booking guard, transisi status, auth, masking PII, normalisasi input). **Dilarang akses `pgx`/HTTP langsung.**
- `repository/` hanya query SQL parameterized dan transaksi; tidak tahu HTTP.
- `domain/` struct + sentinel error + konstanta status; tanpa dependency HTTP/SQL.
- `middleware/` untuk cross-cutting HTTP (auth, CORS, rate limit, logging, recovery, security headers, request ID).
- Dilarang membuat package `utils`/`helpers` serampangan; utilitas domain-spesifik masuk `internal/pkg/<nama>` yang fokus.

## 5. Aturan Domain yang Tidak Boleh Dilanggar

1. **Rumus overlap:** `mulai_A < selesai_B && selesai_A > mulai_B` untuk rentang half-open `[mulai, selesai)` pada usaha & tanggal yang sama.
2. **Satu transaksi atomik** untuk cek layanan aktif, jam operasional/libur/istirahat/buffer, bentrok slot, batas booking per WA, dan `INSERT bookings`. Booking online & walk-in wajib memanggil service/guard yang sama.
3. **Exclusion constraint DB** (`excl_bookings_no_overlap`) adalah jaminan terakhir; error PostgreSQL `23P01` harus dipetakan ke `domain.ErrSlotConflict` → `409 SLOT_ALREADY_BOOKED`.
4. **Pembatalan membuka slot:** status `batal` tidak lagi dianggap aktif; slot otomatis tersedia di query ketersediaan.
5. **Buffer hari ini:** slot hari ini dengan `jam_mulai < now + 15 menit` (zona waktu usaha) tidak boleh muncul dan tidak boleh bisa dibooking.
6. **Zona waktu eksplisit:** pakai `time.LoadLocation(business.Timezone)`; default `Asia/Jakarta`. Jangan `time.Local` atau `time.Now()` tanpa location untuk logika slot.
7. **Harga integer rupiah:** `int64`, bukan `float64`.
8. **WA:** normalisasi ke `628xxx` sebelum disimpan; response publik hanya `no_wa_masked`; nomor penuh hanya di endpoint admin terautentikasi.
9. **Multi-tenant:** `business_id` untuk semua endpoint admin **selalu** dari context JWT terverifikasi, tidak pernah dari body/query/path. Resource milik tenant lain → `404 NOT_FOUND` (bukan 403 yang membocorkan keberadaan).
10. **Soft disable layanan:** `is_active=false` menyembunyikannya dari publik tanpa menghapus booking historis.
11. **Tanpa login pelanggan.** Jangan menambah OTP/akun/poin.
12. **Kontrak API** (`api-contract.md`) wajib diikuti persis: status code, envelope, nama field, kode error.

## 6. Aturan Pengujian & Verifikasi

- **Satu fitur = satu bukti.** Setiap endpoint/use case baru wajib punya tes:
  1. happy path,
  2. input tidak valid,
  3. otorisasi negatif (tanpa token, token invalid, lintas tenant/IDOR),
  4. jalur error (conflict/not found/internal).
- Fitur booking & slot wajib punya tes unit slot engine + integration test PostgreSQL + **concurrency test 10 goroutine** (tepat 1 sukses, sisanya conflict).
- Gunakan `TEST_DATABASE_URL` (database tes terpisah, bukan database dev/prod). Jangan pernah menjalankan tes destruktif ke `DATABASE_URL` produksi.
- Perintah verifikasi minimum sebelum menyatakan selesai:
  ```sh
  gofmt -w .
  go vet ./...
  go test -race -p 1 ./...
  go build ./cmd/api
  govulncheck ./...
  ```
  (Jika `TEST_DATABASE_URL` belum diset, tes integrasi harus jelas melaporkan skip/error; jangan diam-diam dianggap lulus.)
- Untuk perubahan database: tes constraint (overlap, FK silang tenant, status batal, holiday unik) di PostgreSQL nyata, bukan mock.
- Untuk perubahan keamanan: tambah tes regresi sesuai `security.md` §9 dan `testing.md`.
- Jangan menulis tes yang hanya "hijau karena di-skip" atau mengubah ekspektasi agar tes lulus tanpa memperbaiki bug.

## 7. Definisi "Done" (Checklist Backend)

Sebuah issue hanya boleh ditutup jika:

- [ ] Ada issue yang jelas & branch sesuai format.
- [ ] Kode mengikuti `structure.md`, `prd.md`, `api-contract.md`, `security.md`, dan konvensi bahasa di dokumen ini.
- [ ] Semua fungsi publik/non-trivial punya komentar/docstring sesuai kontrak.
- [ ] Tes baru mencakup happy path, input invalid, otorisasi negatif, error path; untuk slot/booking termasuk concurrency test.
- [ ] `gofmt` bersih, `go vet ./...` lulus, `go test -race -p 1 ./...` lulus, `go build ./cmd/api` sukses, `govulncheck ./...` lulus (atau temuan tercatat & ditindaklanjuti).
- [ ] Tidak ada secret/PII di kode, log, commit, atau response publik.
- [ ] Perubahan skema/API/perilaku sudah memperbarui dokumen terkait di `docs/` dan (jika perlu) `decisions.md`.
- [ ] PR menjelaskan bukti verifikasi (perintah + output ringkas) dan hal yang belum teruji.

## 8. Batas Kewenangan & Keamanan Tool

- Otonom: membaca, mencari, menganalisis, membuat branch, menulis kode/tes, menjalankan tes/lint/build, membuat draft issue/PR.
- **Wajib izin eksplisit pemilik proyek** untuk: menghapus file/data, `DROP`/`TRUNCATE` tabel/database, menimpa file milik user di luar scope issue, force-push, mengubah kredensial, membuka port/firewall, `sudo`, menghapus data test milik bersama, atau migrasi yang menghilangkan kolom/data.
- Jangan pernah mencetak isi `.env`, `auth.json`, token JWT, cookie, password, atau API key ke chat/log/commit.
- Dilarang menambah dependency baru tanpa alasan jelas dan persetujuan/justifikasi di issue; utamakan stdlib & dependensi yang sudah ditetapkan di `structure.md`.
- Jangan mengubah file di `../Docs/` atau repo FE untuk tugas backend.

## 9. Batas Over-Engineering (Dilarang di MVP)

Kecuali diminta eksplisit untuk fase berikutnya:
- Payment gateway (Midtrans/Xendit), DP otomatis.
- Integrasi WhatsApp API berbayar (Fonnte/Wablas); MVP hanya `wa.me` di FE.
- Akun/login pelanggan, OTP, poin loyalitas.
- Multi-staf penuh / jadwal shift (lihat `decisions.md` OD-01).
- Laporan keuangan/analitik kompleks.
- WebSocket/chat real-time, message broker (Kafka/RabbitMQ), microservices, Kubernetes.
- ORM berat; cukup `pgx` + SQL parameterized.
- RLS/hybrid tenancy lanjutan (dicatat sebagai future hardening, lihat `decisions.md`).

## 10. Jika Ragu

1. Cek dokumen di `docs/` dan `decisions.md`.
2. Cari bukti dengan menjalankan perintah/tes atau dokumentasi resmi.
3. Jika tetap belum jelas, tulis pertanyaan di issue/PR dan jangan menebak.
4. Utamakan solusi yang benar, teruji, dan konsisten dengan arsitektur daripada cepat tetapi rapuh.
