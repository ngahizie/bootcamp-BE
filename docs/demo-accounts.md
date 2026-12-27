# Akun Demo SIRAM

Data demo sederhana untuk UAT. Jalankan seeder (idempotent, aman diulang):

```bash
go run ./cmd/seed
```

Membutuhkan `DATABASE_URL` di environment atau `.env`. Jangan jalankan ke
database produksi sungguhan; akun ini sengaja memakai password demo yang sama.

## Admin pemilik toko

Password semua akun demo: `DemoSIRAM123`

| Email | Toko |
|---|---|
| demo.barber@siram.demo | Demo Barber Cianjur |
| demo.klinik@siram.demo | Demo Klinik Sehat Bandung |
| demo.kafe@siram.demo | Demo Kafe Senja Cianjur |

## Pelanggan

| Email | Jenis | Password |
|---|---|---|
| demo.pelanggan@siram.demo | lokal | `DemoSIRAM123` |
| demo.google@siram.demo | google (dummy, tanpa secret) | - |

## Isi demo

3 toko (fashion-style, health, restaurant-cafe) status buka dengan foto,
rating, koordinat, jam istirahat, libur mingguan Senin; 2-3 layanan per toko;
5 booking contoh online/walk-in berstatus menunggu, sedang_dilayani, selesai,
dan batal dengan kode `INV-DEM234` sampai `INV-DEM238`.
