-- Hanya untuk lingkungan lokal/tes. Jangan jalankan di produksi tanpa backup.
ALTER TABLE bookings DROP COLUMN IF EXISTS customer_id;
DROP TABLE IF EXISTS customers;
