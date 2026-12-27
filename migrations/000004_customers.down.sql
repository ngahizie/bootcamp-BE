DROP INDEX IF EXISTS idx_bookings_customer_id_created;
ALTER TABLE bookings DROP COLUMN customer_id;
DROP TABLE customers;
