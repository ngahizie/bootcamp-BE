-- Issue #40: galeri & jeda ternormalisasi, status toko, durasi fleksibel.
-- Menggantikan migrasi 000003_business_photos_status di PR #39 (galeri JSONB).
CREATE TABLE business_photos (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE CASCADE,
    url TEXT NOT NULL CHECK (char_length(btrim(url)) > 0),
    sort_order SMALLINT NOT NULL CHECK (sort_order BETWEEN 1 AND 6),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (business_id, sort_order)
);

CREATE TABLE business_break_windows (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE CASCADE,
    label VARCHAR(80) NOT NULL DEFAULT 'Jeda Operasional',
    jam_mulai TIME NOT NULL,
    jam_selesai TIME NOT NULL,
    break_range INT4RANGE GENERATED ALWAYS AS (
        CASE WHEN jam_selesai > jam_mulai THEN int4range(
            (EXTRACT(HOUR FROM jam_mulai)::int * 60 + EXTRACT(MINUTE FROM jam_mulai)::int),
            (EXTRACT(HOUR FROM jam_selesai)::int * 60 + EXTRACT(MINUTE FROM jam_selesai)::int),
            '[)')
        ELSE NULL END
    ) STORED,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (jam_selesai > jam_mulai),
    EXCLUDE USING GIST (business_id WITH =, break_range WITH &&)
);

ALTER TABLE businesses
    ADD COLUMN status_toko VARCHAR(30) NOT NULL DEFAULT 'open'
        CHECK (status_toko IN ('open', 'closing_after_queue', 'closed')),
    ADD COLUMN tutup_sampai_tanggal DATE,
    ADD CONSTRAINT chk_business_status_tutup CHECK (
        (status_toko = 'open' AND tutup_sampai_tanggal IS NULL)
        OR status_toko IN ('closing_after_queue', 'closed')
    );

-- Durasi fleksibel per layanan (mis. 13 menit), tidak lagi kelipatan 5.
ALTER TABLE services DROP CONSTRAINT services_durasi_menit_check;
ALTER TABLE services
    ADD CONSTRAINT chk_services_durasi_menit
        CHECK (durasi_menit BETWEEN 1 AND 480);
