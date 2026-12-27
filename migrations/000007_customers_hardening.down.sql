DROP INDEX IF EXISTS idx_bookings_customer_id_created;
ALTER TABLE customers DROP COLUMN IF EXISTS avatar_url;
