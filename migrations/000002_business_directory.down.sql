DROP INDEX IF EXISTS idx_businesses_category_lower;

ALTER TABLE businesses
    DROP CONSTRAINT IF EXISTS chk_business_starting_price,
    DROP CONSTRAINT IF EXISTS chk_business_rating,
    DROP CONSTRAINT IF EXISTS chk_business_latlng_pair,
    DROP CONSTRAINT IF EXISTS chk_business_lng,
    DROP CONSTRAINT IF EXISTS chk_business_lat,
    DROP COLUMN IF EXISTS starting_price,
    DROP COLUMN IF EXISTS image_url,
    DROP COLUMN IF EXISTS rating,
    DROP COLUMN IF EXISTS lng,
    DROP COLUMN IF EXISTS lat,
    DROP COLUMN IF EXISTS area,
    DROP COLUMN IF EXISTS category;
