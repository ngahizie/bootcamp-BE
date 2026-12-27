-- Issue #43: booking resto/kafe berbasis kapasitas meja + auto-cancel
-- 15 menit untuk semua kategori.
--
-- Usaha kategori restaurant-cafe memakai table_capacity: beberapa booking
-- boleh paralel selama meja tersedia, jadi exclusion constraint overlap
-- hanya berlaku untuk booking_mode time_slot. Kategori lain tetap
-- time_slot dan tetap terkunci anti-overlap seperti sebelumnya.

ALTER TABLE businesses
    ADD COLUMN booking_mode VARCHAR(20) NOT NULL DEFAULT 'time_slot'
        CHECK (booking_mode IN ('time_slot', 'table_capacity'));

UPDATE businesses
SET booking_mode = 'table_capacity'
WHERE category = 'restaurant-cafe';

-- Jaga booking_mode tetap sinkron dengan kategori: mengubah kategori ke
-- restaurant-cafe otomatis mengaktifkan table_capacity, mengubahnya ke
-- kategori lain (atau NULL) kembali ke time_slot.
CREATE OR REPLACE FUNCTION sync_business_booking_mode()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.category = 'restaurant-cafe' THEN
        NEW.booking_mode := 'table_capacity';
    ELSE
        NEW.booking_mode := 'time_slot';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER trg_businesses_sync_booking_mode
    BEFORE INSERT OR UPDATE OF category ON businesses
    FOR EACH ROW
    EXECUTE FUNCTION sync_business_booking_mode();

ALTER TABLE services
    ADD COLUMN total_tables INTEGER NOT NULL DEFAULT 1
        CHECK (total_tables BETWEEN 1 AND 500),
    ADD COLUMN max_guests SMALLINT
        CHECK (max_guests IS NULL OR max_guests BETWEEN 1 AND 50);

ALTER TABLE bookings
    ADD COLUMN booking_mode VARCHAR(20) NOT NULL DEFAULT 'time_slot'
        CHECK (booking_mode IN ('time_slot', 'table_capacity')),
    ADD COLUMN jumlah_tamu SMALLINT
        CHECK (jumlah_tamu IS NULL OR jumlah_tamu BETWEEN 1 AND 50),
    ADD COLUMN expires_at TIMESTAMPTZ,
    ADD COLUMN cancel_reason VARCHAR(40)
        CHECK (cancel_reason IS NULL OR cancel_reason IN (
            'customer_cancel', 'owner_cancel', 'auto_expired_15m', 'store_closed'
        ));

-- Booking lama mewarisi mode usaha pemiliknya saat migrasi berjalan.
UPDATE bookings b
SET booking_mode = biz.booking_mode
FROM businesses biz
WHERE biz.id = b.business_id;

-- Booking menunggu yang sudah ada ikut kedaluwarsa 15 menit setelah jadwal
-- kedatangan menurut zona waktu usaha, sama seperti booking baru.
UPDATE bookings b
SET expires_at = ((b.tanggal + b.jam_mulai) AT TIME ZONE biz.timezone)
    + INTERVAL '15 minutes'
FROM businesses biz
WHERE biz.id = b.business_id
  AND b.status = 'menunggu'
  AND b.expires_at IS NULL;

ALTER TABLE bookings DROP CONSTRAINT excl_bookings_no_overlap;

ALTER TABLE bookings
    ADD CONSTRAINT excl_bookings_no_overlap
    EXCLUDE USING GIST (
        business_id WITH =,
        tanggal WITH =,
        slot_range WITH &&
    )
    WHERE (booking_mode = 'time_slot'
       AND status IN ('menunggu', 'sedang_dilayani'));

CREATE INDEX idx_bookings_pending_expiry
    ON bookings (expires_at)
    WHERE status = 'menunggu' AND expires_at IS NOT NULL;

CREATE INDEX idx_bookings_service_date_active
    ON bookings (service_id, tanggal, status)
    WHERE status IN ('menunggu', 'sedang_dilayani');
