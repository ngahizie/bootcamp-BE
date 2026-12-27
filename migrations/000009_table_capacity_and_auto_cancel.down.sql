-- Rollback issue #43. Perhatian: mengembalikan exclusion constraint lama
-- akan gagal bila sudah ada booking table_capacity aktif yang beririsan,
-- karena data itu memang tidak sah menurut aturan lama. Bersihkan atau
-- batalkan booking paralel tersebut sebelum menjalankan down migration.

DROP INDEX IF EXISTS idx_bookings_service_date_active;
DROP INDEX IF EXISTS idx_bookings_pending_expiry;

ALTER TABLE bookings DROP CONSTRAINT excl_bookings_no_overlap;

ALTER TABLE bookings
    ADD CONSTRAINT excl_bookings_no_overlap
    EXCLUDE USING GIST (
        business_id WITH =,
        tanggal WITH =,
        slot_range WITH &&
    )
    WHERE (status IN ('menunggu', 'sedang_dilayani'));

ALTER TABLE bookings
    DROP COLUMN cancel_reason,
    DROP COLUMN expires_at,
    DROP COLUMN jumlah_tamu,
    DROP COLUMN booking_mode;

ALTER TABLE services
    DROP COLUMN max_guests,
    DROP COLUMN total_tables;

DROP TRIGGER IF EXISTS trg_businesses_sync_booking_mode ON businesses;
DROP FUNCTION IF EXISTS sync_business_booking_mode();

ALTER TABLE businesses DROP COLUMN booking_mode;
