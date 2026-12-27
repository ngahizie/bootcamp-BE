ALTER TABLE businesses ADD COLUMN image_url TEXT;
UPDATE businesses SET image_url = foto_utama WHERE foto_utama IS NOT NULL;
ALTER TABLE businesses
    DROP COLUMN foto_utama,
    DROP COLUMN review_count,
    DROP CONSTRAINT fk_businesses_category;
DROP TABLE business_categories;
