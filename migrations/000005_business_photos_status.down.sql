ALTER TABLE businesses
    DROP CONSTRAINT IF EXISTS chk_business_galeri_foto,
    DROP CONSTRAINT IF EXISTS chk_business_status_toko,
    DROP COLUMN IF EXISTS tutup_sampai_tanggal,
    DROP COLUMN IF EXISTS status_toko,
    DROP COLUMN IF EXISTS galeri_foto,
    DROP COLUMN IF EXISTS foto_utama;
