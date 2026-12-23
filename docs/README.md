# Bootcamp BE — Dokumentasi Resmi Backend

Dokumen di folder `docs/` ini adalah **single source of truth untuk backend `bootcamp-BE`** (Golang + PostgreSQL) pada proyek **Sistem Reservasi & Antrean UMKM (MVP)**.

> **Status baseline:** 23 Desember 2026 — dokumentasi, migrasi database, dan scaffold Go (config, healthz, middleware dasar, Makefile/Docker) sudah diimplementasikan. Issue #2 dan #3 lulus tes lokal; fitur domain (auth, layanan, booking, antrean) dikerjakan pada issue #4–#16.

## Hubungan dengan Dokumen Global

- Dokumen produk/desain lintas repo berada di `../Docs/` (workspace `Bootcamp/Docs/`).
- Untuk **keputusan teknis backend**, urutan otoritasnya:
  1. `bootcamp-BE/docs/` (dokumen ini) — mengikat implementasi & review backend.
  2. `../Docs/` — referensi produk, desain FE, dan konteks lintas repo.
- Jika ada perbedaan, **catat di [decisions.md](./decisions.md)** dan jangan diam-diam memilih salah satu. Perbedaan yang sudah diketahui tercatat di sana.

## Indeks Dokumen

| Dokumen | Wajib dibaca saat | Isi |
|---|---|---|
| [agent.md](./agent.md) | Sebelum menyentuh kode/issue apa pun | Aturan kerja AI & developer, issue-first workflow, konvensi kode, definisi Done |
| [prd.md](./prd.md) | Memahami perilaku backend | Scope MVP BE, aturan bisnis, state machine, validasi, acceptance criteria |
| [structure.md](./structure.md) | Menentukan lokasi file & arsitektur | Tech stack final, struktur folder, layer dependency, env vars, routing, error envelope |
| [security.md](./security.md) | Setiap fitur baru / review keamanan | Threat model, OWASP Top 10:2025, NIST CSF 2.0, auth, multi-tenant, rate limit, rencana pentest |
| [database.md](./database.md) | Migrasi, query, transaksi, seed | ERD, kamus tabel, DDL terverifikasi, constraint, indeks, protokol transaksi anti-bentrok |
| [api-contract.md](./api-contract.md) | Implementasi handler & integrasi FE | Kontrak REST `/api/v1`, request/response, kode error, aturan auth cookie |
| [testing.md](./testing.md) | Menulis & menjalankan tes | Piramida tes, test matrix per fitur, concurrency test, security test, UAT |
| [decisions.md](./decisions.md) | Sebelum mengubah keputusan desain | ADR (keputusan diterima) & open decision yang butuh konfirmasi |
| [deployment.md](./deployment.md) | Setup lokal & rilis | PostgreSQL lokal, migrasi, seed, Makefile, Docker, checklist produksi |

## Urutan Baca untuk AI Agent / Developer Baru

1. `agent.md` — aturan main & gerbang perubahan.
2. `prd.md` — apa yang dibangun & invarian domain.
3. `structure.md` — di mana menaruh kode.
4. `database.md` → `api-contract.md` → `security.md` → `testing.md` — detail implementasi per lapisan.
5. `decisions.md` — jangan ulangi perdebatan yang sudah diputuskan; cek open decision.

## Fakta Cepat Stack BE

- Bahasa: **Go 1.25+** (toolchain lokal terverifikasi: Go 1.27.2), modul tanpa ORM.
- Router: **chi v5** (`github.com/go-chi/chi/v5`), handler `net/http` idiomatik.
- Database: **PostgreSQL 16+** (lokal terverifikasi: PostgreSQL 18.3), driver **pgx/v5** (`pgxpool`), query SQL parameterized.
- Migrasi: **golang-migrate** (`migrate` CLI), file SQL di `migrations/`; aplikasi tidak auto-migrate saat startup.
- Auth admin: **JWT HS256** di cookie `HttpOnly` `admin_session`; hashing password **Argon2id**.
- Logging: `log/slog` JSON terstruktur; validasi: `go-playground/validator/v10` + validasi domain eksplisit.
- Zona waktu: `Asia/Jakarta` (dari `businesses.timezone`), tidak pernah bergantung `time.Local`.
- Uang: integer rupiah (`int64`), bukan float.

## Aturan Mutlak (Ringkas)

1. **Issue dulu, baru kerja.** Setiap perubahan harus punya issue. Pecah menjadi issue kecil; jangan langsung mengerjakan tanpa issue. Lihat `agent.md` §2.
2. **Bahasa kode konsisten Inggris.** Nama file, package, tipe, fungsi, variabel, konstanta, dan test **wajib Inggris**. Komentar/docstring fungsi boleh dan dianjurkan Bahasa Indonesia untuk menjelaskan tujuan, parameter, return, error.
3. **Satu fitur = satu bukti tes.** Minimal: happy path, input tidak valid, otorisasi negatif (IDOR), jalur error. Booking wajib concurrency test.
4. **Jangan menghayal.** Jika perilaku/library/DB belum terbukti, uji langsung atau tulis "belum terverifikasi".
5. **Keamanan bukan tahap akhir.** OWASP Top 10:2025 + NIST CSF 2.0 diterapkan sejak desain; pentest dilakukan di akhir setelah semua fitur & tes keamanan hijau.
6. **Rahasia tidak boleh bocor.** `.env`, token, cookie, password, nomor WA penuh pelanggan tidak masuk log, commit, atau response publik.
7. **Jangan over-engineering.** Tidak ada payment gateway, WA API berbayar, akun pelanggan, microservices, Kafka, WebSocket di MVP.
