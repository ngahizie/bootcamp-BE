-- Atribut direktori UMKM publik (issue #26): kategori, area, koordinat,
-- rating, gambar, dan harga mulai. Semua nullable kecuali rating (default 0)
-- agar baris businesses lama tetap valid tanpa backfill.
ALTER TABLE businesses
    ADD COLUMN category VARCHAR(50),
    ADD COLUMN area VARCHAR(100),
    ADD COLUMN lat DOUBLE PRECISION,
    ADD COLUMN lng DOUBLE PRECISION,
    ADD COLUMN rating NUMERIC(2,1) NOT NULL DEFAULT 0,
    ADD COLUMN image_url TEXT,
    ADD COLUMN starting_price BIGINT,
    ADD CONSTRAINT chk_business_lat CHECK (lat IS NULL OR (lat >= -90 AND lat <= 90)),
    ADD CONSTRAINT chk_business_lng CHECK (lng IS NULL OR (lng >= -180 AND lng <= 180)),
    ADD CONSTRAINT chk_business_latlng_pair CHECK ((lat IS NULL) = (lng IS NULL)),
    ADD CONSTRAINT chk_business_rating CHECK (rating >= 0 AND rating <= 5),
    ADD CONSTRAINT chk_business_starting_price CHECK (starting_price IS NULL OR starting_price >= 0);

-- Filter kategori di repository memakai lower(category) = $2, jadi indeks
-- dibuat sebagai expression index agar terpakai. Urutan rating/jarak dihitung
-- di service (skala direktori MVP kecil), jadi tidak ada indeks rating.
CREATE INDEX idx_businesses_category_lower ON businesses (lower(category));
