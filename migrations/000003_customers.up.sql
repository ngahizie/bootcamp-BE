-- Issue #33: akun pelanggan (local + Google) terpisah dari users admin.
CREATE TABLE IF NOT EXISTS customers (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    nama VARCHAR(120) NOT NULL,
    email VARCHAR(150) UNIQUE NOT NULL,
    telepon VARCHAR(20) UNIQUE,
    kota VARCHAR(100) NOT NULL DEFAULT '',
    password_hash VARCHAR(255),
    provider VARCHAR(20) NOT NULL DEFAULT 'local'
        CHECK (provider IN ('local', 'google')),
    google_sub VARCHAR(255) UNIQUE,
    needs_profile_completion BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_customers_nama CHECK (char_length(btrim(nama)) BETWEEN 2 AND 120),
    CONSTRAINT chk_customers_email CHECK (email = lower(email) AND position('@' IN email) > 1),
    CONSTRAINT chk_customers_telepon CHECK (telepon IS NULL OR telepon ~ '^628[0-9]{8,12}$'),
    CONSTRAINT chk_customers_provider_credentials CHECK (
        (provider = 'local' AND password_hash IS NOT NULL)
        OR (provider = 'google' AND google_sub IS NOT NULL)
    )
);

ALTER TABLE bookings
    ADD COLUMN IF NOT EXISTS customer_id UUID
        REFERENCES customers(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_bookings_customer_id ON bookings (customer_id);

-- Backend Go adalah satu-satunya akses DB. Di Supabase, role anon/authenticated
-- tidak boleh membaca tabel ini lewat PostgREST; RLS tanpa policy = deny-all
-- untuk role tersebut. Blok DO agar migrasi tetap jalan di PostgreSQL lokal
-- yang tidak punya role Supabase.
ALTER TABLE customers ENABLE ROW LEVEL SECURITY;
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN
        REVOKE ALL ON TABLE customers FROM anon;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN
        REVOKE ALL ON TABLE customers FROM authenticated;
    END IF;
END $$;
