# REST API Contract — Backend (`bootcamp-BE`)

Kontrak resmi antara `bootcamp-BE` dan `bootcamp-FE`. Mengikuti `../Docs/api-contract.md` dengan klarifikasi backend di `decisions.md` (cookie auth, kode booking acak, granularitas slot, estimasi antrean nullable, `enable_staff_selection`).

- Base Path: `/api/v1`
- Content-Type: `application/json; charset=utf-8`
- Field JSON: `snake_case` sesuai kontrak di bawah
- Tanggal: `YYYY-MM-DD`; Jam: `HH:MM` 24-jam zona waktu usaha; Timestamp: RFC3339 dengan offset (`2026-12-23T09:00:00+07:00`)
- Auth admin: cookie `admin_session` (HttpOnly). Request FE wajib `credentials: 'include'`; **tidak ada** `access_token` di body login.

## 1. Envelope & Error Standar

### 1.1 Sukses
```json
{ "success": true, "data": {}, "meta": {} }
```
`meta` opsional.

### 1.2 Error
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

### 1.3 Kode Error

| HTTP | `error.code` | Arti |
|---|---|---|
| 400 | `VALIDATION_ERROR` | Payload/query/path tidak valid (nama, WA, format tanggal/jam, UUID, field tidak dikenal, body terlalu besar) |
| 400 | `SERVICE_INACTIVE` | Layanan tidak ada/nonaktif untuk usaha tersebut |
| 400 | `STORE_CLOSED` | Usaha sedang tutup (`status_toko=closed`, atau `closing_after_queue` selama tanggal booking sebelum `tutup_sampai_tanggal`) sehingga tidak menerima booking baru |
| 400 | `OUTSIDE_OPERATIONAL_HOURS` | Tanggal libur, di luar jam buka/tutup, memotong istirahat, atau melanggar buffer waktu |
| 400 | `INVALID_STATUS_TRANSITION` | Transisi status tidak diizinkan |
| 401 | `UNAUTHORIZED` | Cookie/token hilang, tidak valid, atau kedaluwarsa |
| 403 | `FORBIDDEN` | Origin/CSRF tidak valid atau aksi ditolak kebijakan |
| 404 | `NOT_FOUND` | Usaha, layanan, booking, atau resource admin (termasuk milik tenant lain) tidak ditemukan |
| 409 | `SLOT_ALREADY_BOOKED` | Slot beririsan dengan booking aktif lain (mode `time_slot`) |
| 409 | `TABLES_FULL` | Semua meja terisi booking aktif (mode `table_capacity`, issue #43) |
| 413 | `PAYLOAD_TOO_LARGE` | Body request melebihi batas 1 MB |
| 415 | `UNSUPPORTED_MEDIA_TYPE` | Endpoint dengan body JSON menerima Content-Type selain `application/json` |
| 429 | `RATE_LIMITED` | Melebihi rate limit (per IP; login per IP+identifier untuk kegagalan) atau batas 3 booking aktif per WA per tanggal |
| 500 | `INTERNAL_ERROR` | Kesalahan internal server (tanpa detail internal; sertakan `request_id`) |

- `429` menyertakan header `Retry-After` (detik).
- Error `500` hanya memuat pesan generik; detail (error SQL/stack) hanya di log server dengan `request_id`.
- Resource milik tenant lain pada endpoint admin dikembalikan `404 NOT_FOUND`, bukan `403`, untuk mencegah enumerasi.

## 2. Endpoint Publik

### 2.1 Health Check
`GET /healthz`

Response `200`:
```json
{ "status": "ok", "database": "up", "timezone": "Asia/Jakarta" }
```
Jika DB down → `503` dengan `status: "degraded"`, `database: "down"` (tanpa detail koneksi/error).

### 2.2 Profil Usaha & Layanan Aktif
`GET /api/v1/businesses/:slug`

Response `200`:
```json
{
  "success": true,
  "data": {
    "business": {
      "id": "b1a2c3d4-...",
      "slug": "pangkas-rapi-studio",
      "nama_usaha": "Pangkas Rapi Studio",
      "deskripsi": "Barbershop lokal modern & rapi tanpa antre lama.",
      "alamat": "Jl. Buah Batu No. 128, Bandung",
      "link_gmaps": "https://maps.google.com/?q=Pangkas+Rapi+Studio+Bandung",
      "no_wa": "6281234567890",
      "jam_buka": "09:00",
      "jam_tutup": "20:00",
      "jam_istirahat_mulai": "12:00",
      "jam_istirahat_selesai": "13:00",
      "hari_libur_rutin": [1],
      "tanggal_libur_khusus": ["2026-12-25"],
      "jam_slot_terblokir": ["10:00-10:30"],
      "enable_staff_selection": false,
      "timezone": "Asia/Jakarta",
      "foto_utama": "https://cdn.example.com/tempat/utama.jpg",
      "galeri_foto": ["https://cdn.example.com/1.jpg", "https://cdn.example.com/2.jpg"],
      "status_toko": "open",
      "tutup_sampai_tanggal": null
    },
    "services": [
      {
        "id": "s1...",
        "nama_layanan": "Potong Rambut Reguler",
        "harga": 35000,
        "durasi_menit": 30
      }
    ]
  }
}
```
- `hari_libur_rutin`: array integer unik 0–6 (0=Minggu..6=Sabtu).
- `tanggal_libur_khusus`: array string `YYYY-MM-DD` terurut.
- `jam_slot_terblokir`: jeda tambahan terurut `string[]` berformat
  `"HH:MM-HH:MM"` (issue #34), selalu array (kosong bila tidak ada).
- `foto_utama`: URL `https://` maks 500 karakter atau `null`; `galeri_foto`: array maks 6 URL `https://` (tidak pernah `null`, kosong → `[]`).
- `status_toko`: `open` | `closing_after_queue` | `closed`; `tutup_sampai_tanggal`: `YYYY-MM-DD` atau `null` (toko efektif menerima booking lagi mulai tanggal tersebut). Galeri dibaca dari `business_photos` urut `sort_order` 1..6.
- `status_toko` adalah status **tersimpan**; FE menghitung status efektif dengan `tutup_sampai_tanggal`: bila `status_toko` `closed`/`closing_after_queue` dan tanggal hari ini (zona waktu usaha) sudah `>= tutup_sampai_tanggal`, usaha efektif buka kembali walaupun `status_toko` belum diubah (backend tetap menolak booking untuk tanggal sebelum `tutup_sampai_tanggal`).
- Hanya layanan `is_active=true` yang dikembalikan.
- `no_wa` usaha adalah nomor publik usaha (bukan nomor pelanggan).

### 2.3 Daftar Slot Kosong
`GET /api/v1/businesses/:slug/slots?service_id={uuid}&date={YYYY-MM-DD}`

- Query wajib keduanya; `service_id` harus layanan aktif milik usaha; `date` format valid.
- Kandidat slot setiap `SLOT_GRANULARITY_MINUTES` (default 15 menit) dengan
  `jam_mulai` sejajar kelipatan granularitas sejak tengah malam (kandidat
  pertama kelipatan pertama >= `jam_buka`); hanya slot yang seluruh rentang
  `[jam_mulai, jam_selesai)` valid sesuai `prd.md` §4.1 yang dikembalikan.
  Durasi fleksibel tidak menggeser kandidat: booking 09:15 berdurasi 13
  menit selesai 09:28, slot kosong berikutnya mulai 09:30. Slot yang
  beririsan jam istirahat utama atau `jam_slot_terblokir` tidak ditawarkan.
- Tanggal lampau/libur: `is_holiday` atau `slots: []` (tanggal lampau → `slots: []`).
- Toko tutup (`status_toko=closed` atau `closing_after_queue` dengan `tutup_sampai_tanggal`, untuk tanggal sebelum `tutup_sampai_tanggal`; tanpa tanggal: `closed` semua tanggal, `closing_after_queue` hanya hari ini): `is_holiday=false` dan `slots: []` (bukan hari libur, hanya tidak ada slot baru).
- Response `200`:
```json
{
  "success": true,
  "data": {
    "date": "2026-12-23",
    "is_holiday": false,
    "holiday_reason": null,
    "service_id": "s1...",
    "durasi_menit": 30,
    "slots": [
      { "jam_mulai": "09:00", "jam_selesai": "09:30" },
      { "jam_mulai": "09:15", "jam_selesai": "09:45" }
    ]
  }
}
```
- `holiday_reason`: `"weekly"` / `"special"` / `null` (nilai final ditetapkan di service; FE hanya menampilkan status libur). Jika `is_holiday=true`, `slots` selalu `[]`.
- Error: `404 NOT_FOUND` (usaha/layanan tidak ada), `400 VALIDATION_ERROR` / `SERVICE_INACTIVE`, `429 RATE_LIMITED`.

### 2.4 Buat Booking Online
`POST /api/v1/bookings`

Request:
```json
{
  "business_slug": "pangkas-rapi-studio",
  "service_id": "s1...",
  "tanggal": "2026-12-23",
  "jam_mulai": "10:30",
  "nama_pelanggan": "Budi Santoso",
  "no_wa": "081234567890",
  "catatan": "Potong samping tipis 1 cm"
}
```
Ketentuan:
- Login pelanggan opsional (issue #49): bila request membawa cookie
  `customer_session` valid, booking tersimpan dengan `customer_id` pelanggan
  sesi dan langsung muncul di `GET /api/v1/public/customers/bookings`.
  Cookie tidak ada/tidak valid (termasuk token admin) tetap booking tamu
  dengan `customer_id = null`, bukan `401`. `customer_id` tidak pernah
  diterima dari body request.
- `jam_selesai` dihitung server; client tidak mengirim `jam_selesai`.
- Field tak dikenal ditolak (`400 VALIDATION_ERROR`); body maks 1 MB.
- `no_wa` dinormalisasi; `catatan` kosong/absen → `null`.
- Validasi berurutan sesuai `prd.md` §4.2 (layanan → format → waktu → bentrok → batas WA).
- `tanggal` booking online maksimal 90 hari dari hari ini menurut zona waktu usaha; lewat itu `400 VALIDATION_ERROR` field `tanggal` (pentest #15, issue #59).

Response `201`:
```json
{
  "success": true,
  "data": {
    "kode_booking": "INV-7K4M92",
    "status": "menunggu",
    "sumber": "online",
    "tanggal": "2026-12-23",
    "jam_mulai": "10:30",
    "jam_selesai": "11:00",
    "nama_pelanggan": "Budi Santoso",
    "no_wa_masked": "0812-****-7890",
    "service": {
      "id": "s1...",
      "nama_layanan": "Potong Rambut Reguler",
      "harga": 35000,
      "durasi_menit": 30
    },
    "nama_usaha": "Pangkas Rapi Studio"
  }
}
```
- Response publik tidak pernah memuat nomor WA penuh.
- Error: `400` (`VALIDATION_ERROR`/`SERVICE_INACTIVE`/`OUTSIDE_OPERATIONAL_HOURS`/`STORE_CLOSED`), `404`, `409` (`SLOT_ALREADY_BOOKED`/`TABLES_FULL`), `429` (`RATE_LIMITED`).
- Issue #43: usaha `restaurant-cafe` memakai `booking_mode: "table_capacity"` — booking paralel diterima selama meja yang beririsan dengan jendela kedatangan `[jam_mulai, jam_mulai+durasi)` belum penuh (tamu `sedang_dilayani` tetap mengunci meja sampai `selesai`/`batal`), request boleh memuat `jumlah_tamu` (1-50, ditolak `400` bila melebihi `max_guests` layanan), dan response booking/tiket/riwayat/antrean memuat `booking_mode`, `jumlah_tamu`, `expires_at`, `cancel_reason`. Profil usaha memuat `category` + `booking_mode`; layanan memuat `total_tables`, `max_guests`, `available_tables` (null untuk `time_slot`; di profil publik nilainya sisa meja **hari ini pada waktu sekarang** zona usaha). Response slots memuat keempat field meja tersebut: `available_tables` per slot adalah sisa meja jendela slot itu, field tingkat atas adalah minimum antar-slot hari tersebut. Semantik slot meja sama dengan guard booking: kandidat kedatangan mulai sebelum `jam_tutup` dan di luar istirahat, `jam_selesai` boleh melewati `jam_tutup`. Admin `POST/PUT /api/v1/admin/services` menerima `total_tables` (1-500, default 1 saat create) dan `max_guests` (1-50 atau null); field meja yang absen pada PUT mempertahankan nilai tersimpan.
- Auto-cancel 15 menit (semua kategori): booking `menunggu` yang belum check-in sampai `expires_at` (jadwal kedatangan + 15 menit, atau waktu pembuatan + 15 menit bila kedatangan sudah tiba) menjadi `batal` dengan `cancel_reason: "auto_expired_15m"`, dijalankan worker periodik dan lazy sweep di awal transaksi/read booking.

### 2.5 Tiket & Status Antrean Publik
`GET /api/v1/bookings/:kode_booking`

Response `200`:
```json
{
  "success": true,
  "data": {
    "kode_booking": "INV-7K4M92",
    "status": "menunggu",
    "sumber": "online",
    "tanggal": "2026-12-23",
    "jam_mulai": "10:30",
    "jam_selesai": "11:00",
    "estimasi_antrean_ke": 3,
    "nama_pelanggan": "Budi Santoso",
    "no_wa_masked": "0812-****-7890",
    "catatan": "Potong samping tipis 1 cm",
    "service": {
      "id": "s1...",
      "nama_layanan": "Potong Rambut Reguler",
      "harga": 35000,
      "durasi_menit": 30
    },
    "business": {
      "slug": "pangkas-rapi-studio",
      "nama_usaha": "Pangkas Rapi Studio",
      "alamat": "Jl. Buah Batu No. 128, Bandung",
      "link_gmaps": "https://maps.google.com/?q=Pangkas+Rapi+Studio+Bandung"
    }
  }
}
```
- `no_wa_masked` wajib; `no_wa` penuh tidak pernah dikirim.
- `estimasi_antrean_ke`: integer 1-based untuk status aktif; `null` untuk status `selesai`/`batal`.
- Kode booking adalah capability token acak; rate limit 30/menit/IP.
- Error: `404 NOT_FOUND` (kode tidak ada), `429`.

### 2.6 Direktori UMKM Publik
`GET /api/v1/public/businesses`

Query param (semua opsional):

| Param | Nilai | Catatan |
|---|---|---|
| `q` | teks, maks 100 karakter | Pencarian case-insensitive (substring) pada `nama_usaha`, `deskripsi`, `alamat`, `area`; karakter `%`/`_` diperlakukan literal |
| `category` | teks, maks 50 karakter | Exact match case-insensitive (mis. `fashion-style`, `health`, `restaurant-cafe`) |
| `sort` | `rating` (default) \| `nearest` | `rating`: rating DESC, nama ASC, id ASC. `nearest`: jarak ASC (usaha tanpa koordinat di belakang), lalu rating DESC, nama ASC, id ASC |
| `lat` | angka -90..90 | Harus dikirim bersama `lng`; wajib untuk `sort=nearest` |
| `lng` | angka -180..180 | Harus dikirim bersama `lat`; wajib untuk `sort=nearest` |
| `page` | bilangan bulat >= 1 | Default `1`; di luar rentang / bukan bilangan bulat → `400 VALIDATION_ERROR` (bukan di-clamp) |
| `limit` | bilangan bulat 1..100 | Default `20`; di luar rentang / bukan bilangan bulat → `400 VALIDATION_ERROR` (bukan di-clamp) |

Response `200`:
```json
{
  "success": true,
  "data": {
    "businesses": [
      {
        "id": "b1...",
        "slug": "warung-sate-dago",
        "nama_usaha": "Warung Sate Dago",
        "deskripsi": "Sate ayam khas",
        "alamat": "Jl. Dago No. 10",
        "area": "Dago",
        "category": "restaurant-cafe",
        "rating": 4.8,
        "starting_price": 15000,
        "image_url": "https://img.example/sate.jpg",
        "lat": -6.885,
        "lng": 107.613,
        "distance_km": 0.95
      }
    ],
    "total": 25,
    "meta": { "page": 1, "limit": 20, "total": 25, "total_pages": 2 }
  }
}
```
Ketentuan:
- `distance_km` = jarak haversine (km, dibulatkan 2 desimal) dari `lat`/`lng` pengguna; `null` bila koordinat pengguna tidak dikirim atau koordinat usaha belum ada. Jarak mentah dipakai untuk pengurutan `nearest`.
- `area`, `category`, `starting_price`, `image_url`, `lat`, `lng` dapat `null`; `rating` `0` berarti belum ada rating.
- Field internal usaha (`no_wa`, jam operasional, hari libur, `enable_staff_selection`, `timezone`) tidak pernah dikirim.
- **Paginasi (issue #38):** daftar difilter dan diurutkan lebih dulu, lalu dipotong `limit` per halaman. `total` = jumlah seluruh baris yang cocok (sama dengan `meta.total`); `meta.total_pages = ceil(total / limit)` (`0` bila `total = 0`); `businesses` hanya berisi baris halaman `page` saat ini. `page` di luar jangkauan (mis. `page=4` saat `total_pages=3`) tetap `200` dengan `businesses: []` dan `meta` terisi.
- Hasil kosong dikirim `businesses: []` dengan `total: 0`, `meta.total: 0`, `meta.total_pages: 0`.
- **Rate limit (issue #38):** per IP `RATE_LIMIT_DIRECTORY_PER_MIN` (default `60`/menit, `middleware.RateLimit` pola issue #13); melebihi batas → `429 RATE_LIMITED` + header `Retry-After` (detik), tanpa data direktori.
- Error: `400 VALIDATION_ERROR` dengan detail per field untuk `q`/`category`/`sort`/`lat`/`lng`/`page`/`limit` invalid (termasuk `lat` tanpa `lng`, `lat`/`lng`/`page`/`limit` ganda, `sort=nearest` tanpa koordinat, `page < 1`, `limit < 1` atau `> 100`, atau nilai di luar rentang).
- Query direktori dibatasi maks 500 baris sebagai pengaman (pentest #15, issue #64); paginasi memotong dari hasil terbatas itu.

## 3. Auth Admin

### 3.1 Login
`POST /api/v1/auth/login`

Request:
```json
{ "email": "owner@pangkasrapi.test", "password": "demo12345" }
```
Response `200`:
```json
{
  "success": true,
  "data": {
    "user": {
      "id": "u1...",
      "email": "owner@pangkasrapi.test",
      "business_id": "b1a2c3d4-...",
      "nama_usaha": "Pangkas Rapi Studio"
    },
    "expires_in": 86400
  }
}
```
Header response: `Set-Cookie: admin_session=<jwt>; Path=/; HttpOnly; SameSite=Lax; [Secure]; Max-Age=86400`.
- **Tidak ada `access_token` di body** (keputusan ADR-003). FE cukup menyimpan state `user` di memori dan memanggil `GET /auth/me` saat load.
- Gagal kredensial → `401 UNAUTHORIZED` dengan pesan generik `"Email atau password salah"` (tidak membedakan email tidak ada vs password salah).
- Rate limit 5 kegagalan/menit per IP+email → `429 RATE_LIMITED` + `Retry-After`; login sukses tidak mengonsumsi kuota (detail `security.md` §6.1).

### 3.2 Cek Sesi
`GET /api/v1/auth/me` (cookie valid wajib)

Response `200`: `{ success: true, data: { user: {...}, business: {...ringkas...} } }`.
Tanpa/invalid/expired cookie → `401 UNAUTHORIZED`.

### 3.3 Logout
`POST /api/v1/auth/logout` (cookie valid; mutasi wajib lolos cek Origin)

Response `200`: `{ success: true, data: { message: "Berhasil keluar" } }` + `Set-Cookie` yang meng-expire `admin_session`.

## 4. Endpoint Admin (Wajib Cookie Valid + `business_id` dari JWT)

Semua endpoint `/api/v1/admin/*`:
- Tanpa cookie valid → `401 UNAUTHORIZED`.
- Mutasi (`POST`/`PUT`/`PATCH`/`DELETE`) wajib `Origin`/`Referer` sesuai whitelist → jika tidak, `403 FORBIDDEN`.
- `business_id` **tidak pernah** diterima dari body/query/path. Resource tenant lain → `404 NOT_FOUND`.

### 4.1 Daftar Antrean Harian
`GET /api/v1/admin/bookings?date={YYYY-MM-DD}&status={all|menunggu|sedang_dilayani|selesai|batal}`

- Default `date` = hari ini di timezone usaha; `status=all`; urut `jam_mulai ASC, created_at ASC, id ASC`.
- `summary` menghitung seluruh booking pada tanggal tersebut (tidak terfilter status), sedangkan `bookings` mengikuti filter `status`.
- Response `200`:
```json
{
  "success": true,
  "data": {
    "date": "2026-12-23",
    "summary": { "total": 8, "menunggu": 4, "sedang_dilayani": 1, "selesai": 2, "batal": 1 },
    "bookings": [
      {
        "id": "bk1...",
        "kode_booking": "INV-7K4M92",
        "tanggal": "2026-12-23",
        "jam_mulai": "10:30",
        "jam_selesai": "11:00",
        "nama_pelanggan": "Budi Santoso",
        "no_wa": "6281234567890",
        "catatan": "Potong samping tipis 1 cm",
        "status": "menunggu",
        "sumber": "online",
        "service": {
          "id": "s1...",
          "nama_layanan": "Potong Rambut Reguler",
          "harga": 35000,
          "durasi_menit": 30
        },
        "created_at": "2026-12-23T08:15:00+07:00",
        "updated_at": "2026-12-23T08:15:00+07:00"
      }
    ]
  }
}
```
- `no_wa` penuh hanya boleh ada di response admin terautentikasi ini.

### 4.2 Input Walk-in
`POST /api/v1/admin/bookings/walk-in`

Request:
```json
{
  "service_id": "s1...",
  "tanggal": "2026-12-23",
  "jam_mulai": "11:00",
  "nama_pelanggan": "Andi Pratama",
  "no_wa": "",
  "catatan": "Tamu langsung"
}
```
- `no_wa` dan `catatan` opsional; `no_wa` kosong → NULL; jika diisi wajib valid & dinormalisasi.
- Response `201`: objek booking admin lengkap (lihat 4.1) dengan `sumber: "walk_in"`, `no_wa` null/628xxx.
- Error sama dengan booking online (layanan, waktu, bentrok, batas WA jika no_wa diisi), termasuk `400 STORE_CLOSED` bila toko sedang tutup.

### 4.3 Ubah Status
`PATCH /api/v1/admin/bookings/:id/status`

Request: `{ "status": "sedang_dilayani" }`
Nilai valid: `sedang_dilayani`, `selesai`, `batal` (mengikuti state machine `prd.md` §4.5).
Response `200`: objek booking admin dengan status terbaru.
- Transisi tidak valid → `400 INVALID_STATUS_TRANSITION`.
- Booking tidak ada/tenant lain → `404 NOT_FOUND`.

### 4.4 Manajemen Layanan
- `GET /api/v1/admin/services` — semua layanan milik tenant (termasuk `is_active:false`), urut `created_at ASC, id ASC`.
- `POST /api/v1/admin/services`:
  ```json
  { "nama_layanan": "Creambath", "harga": 75000, "durasi_menit": 45 }
  ```
  `is_active` opsional (default `true`). Response `201` objek layanan.
- `PUT /api/v1/admin/services/:id` — update penuh (bukan partial):
  ```json
  { "nama_layanan": "Creambath", "harga": 80000, "durasi_menit": 45, "is_active": true }
  ```
  Response `200`.
- `PATCH /api/v1/admin/services/:id/toggle` — balikkan `is_active`; response `200` objek layanan.
- Tidak ada `DELETE` (layanan nonaktif tidak menghapus riwayat booking).
- Validasi: `nama_layanan` 1–120 setelah trim; `harga` 0..100000000 integer; `durasi_menit` 1..480 menit fleksibel (issue #34; mis. 13).
- Error `404` untuk ID tidak ada/tenant lain; `400 VALIDATION_ERROR`.

### 4.5 Pengaturan Usaha
`GET /api/v1/admin/business` — detail pengaturan usaha milik admin.

`PUT /api/v1/admin/business` — update (body penuh field yang diubah; field tidak dikenal ditolak):
```json
{
  "nama_usaha": "Pangkas Rapi Studio",
  "deskripsi": "Barbershop lokal modern & rapi tanpa antre lama.",
  "alamat": "Jl. Buah Batu No. 128, Bandung",
  "link_gmaps": "https://maps.google.com/?q=Pangkas+Rapi+Studio+Bandung",
  "no_wa": "081234567890",
  "jam_buka": "09:00",
  "jam_tutup": "20:00",
  "jam_istirahat_mulai": "12:00",
  "jam_istirahat_selesai": "13:00",
  "hari_libur_rutin": [1],
  "tanggal_libur_khusus": ["2026-12-25"],
  "jam_slot_terblokir": ["10:00-10:30"],
  "enable_staff_selection": false,
  "foto_utama": "https://cdn.example.com/tempat/utama.jpg",
  "galeri_foto": ["https://cdn.example.com/1.jpg", "https://cdn.example.com/2.jpg"],
  "status_toko": "open",
  "tutup_sampai_tanggal": null
}
```
Aturan:
- `jam_buka < jam_tutup`; jam istirahat keduanya null atau memenuhi `jam_buka <= mulai < selesai <= jam_tutup`.
- `no_wa` dinormalisasi ke `628xxx` sebelum simpan; response mengembalikan format `628xxx`.
- `link_gmaps` boleh null; jika diisi wajib `https://` dan host allowlist (`maps.google.com`, `www.google.com`, `google.com`, `maps.app.goo.gl`, `goo.gl`).
- `hari_libur_rutin`: integer unik 0–6; `tanggal_libur_khusus`: array unik `YYYY-MM-DD` valid.
- `jam_slot_terblokir` opsional: absen/`null` mempertahankan jeda lama,
  `[]` mengosongkan, array terisi mengganti seluruh set. Maks 20 rentang
  `"HH:MM-HH:MM"` ketat, mulai < selesai, seluruhnya di dalam jam
  operasional, tidak tumpang tindih/duplikat antarjeda maupun dengan jam
  istirahat utama; pelanggaran → `400 VALIDATION_ERROR` detail
  `jam_slot_terblokir`. Jeda lama yang menjadi tidak sah karena jam
  operasional berubah juga ditolak bila field absen. Disimpan ternormalisasi
  di tabel `business_break_windows`, bukan JSONB.
- `enable_staff_selection`: MVP hanya boleh `false`; `true` → `400 VALIDATION_ERROR` dengan pesan fitur belum tersedia (OD-01).
- `foto_utama`: URL `https://` valid tanpa spasi, maks 500 karakter; `""` mengosongkan (`null`). `galeri_foto`: array maks 6 URL `https://` valid, disimpan ternormalisasi di tabel `business_photos` (urutan array = `sort_order` 1..n, dibaca kembali terurut); `[]` mengosongkan galeri. Field `foto_utama`/`galeri_foto`/`status_toko`/`tutup_sampai_tanggal` opsional: bila tidak dikirim, nilai lama dipertahankan.
- `status_toko`: `open` | `closing_after_queue` | `closed`. `tutup_sampai_tanggal`: `YYYY-MM-DD` valid atau `""` untuk mengosongkan. Sesuai constraint `chk_business_status_tutup` (#42), `status_toko=open` selalu menormalkan `tutup_sampai_tanggal` menjadi `null` walau klien mengirim tanggal. Perubahan status lewat PUT tidak membatalkan booking; gunakan `PATCH /api/v1/admin/business/status` untuk penanganan antrean.
- `slug` tidak diubah lewat endpoint ini.
- Response `200` berisi data business admin lengkap (termasuk `slug`, holiday arrays, `foto_utama`, `galeri_foto`, `status_toko`, `tutup_sampai_tanggal`, dll); `GET /api/v1/admin/business` mengembalikan bentuk yang sama.

### 4.6 Status Buka/Tutup Toko
`PATCH /api/v1/admin/business/status` — aksi tutup/buka toko dari dashboard pemilik (wajib cookie admin + CSRF origin; `business_id` dari JWT).

Request:
```json
{ "action": "close_finish_queue", "date": "2026-12-28" }
```
- `action` wajib salah satu: `close_finish_queue`, `close_cancel_all`, `reopen_now`, `reopen_tomorrow`, `reopen_day_after_tomorrow`.
- `date` opsional `YYYY-MM-DD` valid (hanya dipakai `close_cancel_all`; default hari ini menurut zona waktu usaha).

| `action` | Efek |
|---|---|
| `close_finish_queue` | `status_toko = 'closing_after_queue'`, `tutup_sampai_tanggal = besok`; booking baru ditolak (`400 STORE_CLOSED`) sampai besok, antrean aktif tetap bisa diselesaikan, dan toko otomatis menerima booking lagi besok tanpa aksi admin |
| `close_cancel_all` | `status_toko = 'closed'`, seluruh booking `menunggu`/`sedang_dilayani` pada `date` (atau hari ini) dibatalkan atomik dalam satu transaksi |
| `reopen_now` | `status_toko = 'open'`, `tutup_sampai_tanggal = null`, libur khusus hari ini dihapus |
| `reopen_tomorrow` | `status_toko = 'closed'`, `tutup_sampai_tanggal = besok` (toko efektif menerima booking lagi besok) |
| `reopen_day_after_tomorrow` | `status_toko = 'closed'`, `tutup_sampai_tanggal = lusa` |

Response `200`:
```json
{
  "success": true,
  "data": {
    "business": { "slug": "pangkas-rapi-studio", "status_toko": "closed", "tutup_sampai_tanggal": null, "...": "field business lengkap" },
    "cancelled_count": 2
  }
}
```
- `cancelled_count` = jumlah booking yang dibatalkan aksi ini (`0` untuk aksi selain `close_cancel_all`).
- `action` tidak dikenal/kosong atau `date` invalid → `400 VALIDATION_ERROR` dengan detail field (`action`/`date`); field tidak dikenal (termasuk `business_id`) ditolak saat decode.
- Response admin selalu `Cache-Control: no-store`.

## 5. Auth Pelanggan (Issue #33)

Cookie sesi pelanggan `customer_session` (HttpOnly) terpisah dari
`admin_session`; JWT membawa klaim `typ=customer` dan tidak bisa dipakai
sebagai token admin, begitu pula sebaliknya. Token tidak pernah ada di body.

- `POST /api/v1/public/customers/register` — `{nama, email, telepon?, kota?, password}`
  (password min 8). Selalu `202 {message}` generik yang sama dan **tanpa
  cookie sesi**, baik akun baru dibuat maupun email/telepon sudah
  terdaftar (anti-enumerasi issue #63/pentest P15-08; tidak ada lagi
  `201`/`409` yang membedakan). Register tidak auto-login: FE
  mengarahkan pengguna ke login, lalu `POST .../login` memasang sesi.
  Format salah tetap `400 VALIDATION_ERROR` dengan detail per field.
- `POST /api/v1/public/customers/login` — `{identifier, password}`; identifier
  email atau nomor telepon (`08xx`/`628xx`). Gagal selalu `401` generik.
- `POST /api/v1/public/customers/google` — `{code, redirect_uri}`; code ditukar
  ke Google, `id_token` divalidasi (iss/aud/exp/email_verified). Pelanggan baru
  `201` dengan `needs_profile_completion=true`. Bila `GOOGLE_CLIENT_ID/SECRET`
  belum dikonfigurasi → `503 SERVICE_UNAVAILABLE`. Email Google terverifikasi
  yang sama dengan akun lokal **ditautkan** ke akun itu (jalur pemulihan
  squatting; lihat security.md §6.5), bukan `409`.
- `GET /api/v1/public/customers/me` — profil dari cookie sesi.
- `PATCH /api/v1/public/customers/me` — `{nama?, email?, telepon?, kota?,
  current_password?}`; `needs_profile_completion` menjadi `false` bila
  telepon+kota terisi. Ganti email/telepon pada akun berpassword wajib
  `current_password` benar (salah/kosong → `401`). Email akun Google
  tidak dapat diubah (`400`). Konflik email/telepon → `409 CONFLICT`.
- `POST /api/v1/public/customers/logout` — meng-expire cookie.
- `GET /api/v1/public/customers/bookings?limit=&offset=` — riwayat reservasi
  pelanggan login (issue #28), terurut `waktu_mulai` terbaru. `limit`
  default 20 maks 100, `offset` default 0. Response `data` berformat
  `{bookings: [{id, kode_booking, business_slug, nama_usaha, nama_layanan,
  status, tanggal, jam_mulai, jam_selesai, waktu_mulai, booking_mode,
  jumlah_tamu, expires_at, cancel_reason}], limit, offset}`.
  `booking_mode`, `jumlah_tamu`, `expires_at`, dan `cancel_reason` saat ini
  selalu `null` karena kolomnya belum ada di skema `bookings` (issue #49);
  field-nya tetap hadir agar kontrak stabil. Hanya booking
  dengan `customer_id` = pelanggan sesi; booking lama tanpa `customer_id`
  tidak ditampilkan dan tidak dicocokkan lewat nomor telepon (tanpa
  verifikasi itu risiko IDOR/PII). Tanpa sesi/token admin → `401`.

Register di-rate-limit per IP; login pelanggan/Google memakai batas kegagalan per IP+identifier seperti login admin (`security.md` §6.1); PATCH/logout
wajib Origin allowlist (CSRF). Objek `customer`:
`{id, nama, email, telepon, kota, provider, needs_profile_completion}`.
