-- Issue #40: penyesuaian customers setelah 000004_customers ter-merge
-- lewat PR #36. Hanya delta skema dari rancangan #40 yang belum ada di
-- main; constraint telepon wajib untuk akun local TIDAK diteruskan karena
-- register lokal di main mengizinkan telepon kosong (needs_profile_completion).
ALTER TABLE customers ADD COLUMN IF NOT EXISTS avatar_url TEXT;

CREATE INDEX IF NOT EXISTS idx_bookings_customer_id_created
    ON bookings (customer_id, created_at DESC)
    WHERE customer_id IS NOT NULL;
