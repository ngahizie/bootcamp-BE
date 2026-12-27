-- Issue #40: kategori baku sebagai lookup + satu kolom foto kanonik.
-- Dinomori 000008 (bukan 000003): main sudah menerapkan 000004_customers
-- tanpa 000003, jadi kategori ditaruh sesudah 000007 agar database versi 4
-- bisa migrate up lurus tanpa melewatkan versi di bawahnya.
CREATE TABLE business_categories (
    slug VARCHAR(50) PRIMARY KEY,
    label VARCHAR(100) NOT NULL,
    sort_order SMALLINT NOT NULL DEFAULT 0
);

INSERT INTO business_categories (slug, label, sort_order) VALUES
    ('fashion-style', 'Fashion / Style', 1),
    ('health', 'Health', 2),
    ('restaurant-cafe', 'Restaurant / Cafe', 3)
ON CONFLICT (slug) DO NOTHING;

-- Normalisasi nilai lama; nilai di luar kategori baku membuat FK di bawah
-- gagal dengan sengaja agar dibersihkan manual, bukan diam-diam dihapus.
UPDATE businesses
SET category = NULLIF(lower(btrim(category)), '')
WHERE category IS NOT NULL;

ALTER TABLE businesses
    ADD CONSTRAINT fk_businesses_category
        FOREIGN KEY (category) REFERENCES business_categories(slug)
        ON UPDATE CASCADE ON DELETE RESTRICT,
    ADD COLUMN review_count INTEGER NOT NULL DEFAULT 0
        CHECK (review_count >= 0),
    ADD COLUMN foto_utama TEXT
        CHECK (foto_utama IS NULL OR char_length(btrim(foto_utama)) > 0);

-- image_url kosong/spasi menjadi NULL agar tidak melanggar CHECK foto_utama.
UPDATE businesses SET foto_utama = NULLIF(btrim(image_url), '')
WHERE image_url IS NOT NULL;

-- image_url (PR #32) dan foto_utama (PR #39) peran yang sama; kanonik
-- foto_utama. API direktori tetap mengembalikan image_url sebagai alias DTO.
ALTER TABLE businesses DROP COLUMN image_url;

-- RLS deny-all untuk role Supabase, sama seperti 000006 untuk tabel lain.
DO $$
BEGIN
    ALTER TABLE business_categories ENABLE ROW LEVEL SECURITY;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN
        REVOKE ALL ON TABLE business_categories FROM anon;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN
        REVOKE ALL ON TABLE business_categories FROM authenticated;
    END IF;
END $$;
