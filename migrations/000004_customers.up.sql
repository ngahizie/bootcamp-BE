-- Issue #40/#33: akun pelanggan (local + Google) terpisah dari users admin.
-- Menggantikan migrasi 000003_customers di PR #36 (collision dengan #39);
-- PR #36 cukup membuang file migrasinya dan memakai skema ini.
CREATE TABLE customers (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    nama VARCHAR(120) NOT NULL
        CHECK (char_length(btrim(nama)) BETWEEN 2 AND 120),
    email VARCHAR(150) UNIQUE NOT NULL
        CHECK (email = lower(btrim(email)) AND position('@' IN email) > 1),
    telepon VARCHAR(20) UNIQUE
        CHECK (telepon IS NULL OR telepon ~ '^628[0-9]{8,12}$'),
    kota VARCHAR(100) NOT NULL DEFAULT '',
    avatar_url TEXT,
    password_hash VARCHAR(255),
    provider VARCHAR(20) NOT NULL DEFAULT 'local'
        CHECK (provider IN ('local', 'google')),
    google_sub VARCHAR(255) UNIQUE,
    needs_profile_completion BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_customers_provider_credentials CHECK (
        (provider = 'local' AND password_hash IS NOT NULL AND telepon IS NOT NULL)
        OR (provider = 'google' AND google_sub IS NOT NULL)
    )
);

ALTER TABLE bookings
    ADD COLUMN customer_id UUID REFERENCES customers(id) ON DELETE SET NULL;

CREATE INDEX idx_bookings_customer_id_created
    ON bookings (customer_id, created_at DESC)
    WHERE customer_id IS NOT NULL;
