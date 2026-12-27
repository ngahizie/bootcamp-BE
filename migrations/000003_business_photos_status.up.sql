-- Foto tempat, status buka/tutup toko, dan tanggal tutup sementara (issue #35).
ALTER TABLE businesses
    ADD COLUMN foto_utama TEXT,
    ADD COLUMN galeri_foto JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN status_toko VARCHAR(30) NOT NULL DEFAULT 'open',
    ADD COLUMN tutup_sampai_tanggal DATE,
    ADD CONSTRAINT chk_business_status_toko
        CHECK (status_toko IN ('open', 'closing_after_queue', 'closed')),
    ADD CONSTRAINT chk_business_galeri_foto
        CHECK (jsonb_typeof(galeri_foto) = 'array' AND jsonb_array_length(galeri_foto) <= 6);
