-- Catatan: down gagal bila ada layanan berdurasi bukan kelipatan 5 / < 5.
ALTER TABLE services DROP CONSTRAINT chk_services_durasi_menit;
ALTER TABLE services
    ADD CONSTRAINT services_durasi_menit_check
        CHECK (durasi_menit >= 5 AND durasi_menit <= 480 AND durasi_menit % 5 = 0);
ALTER TABLE businesses
    DROP CONSTRAINT chk_business_status_tutup,
    DROP COLUMN tutup_sampai_tanggal,
    DROP COLUMN status_toko;
DROP TABLE business_break_windows;
DROP TABLE business_photos;
