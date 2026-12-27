-- Issue #40: constraint users, trigger updated_at, RLS menyeluruh.
UPDATE users SET email = lower(btrim(email));
ALTER TABLE users
    ADD COLUMN nama VARCHAR(120) NOT NULL DEFAULT 'Pemilik Usaha'
        CHECK (char_length(btrim(nama)) BETWEEN 2 AND 120),
    ADD COLUMN role VARCHAR(20) NOT NULL DEFAULT 'owner'
        CHECK (role IN ('owner', 'staff')),
    ADD CONSTRAINT chk_users_email
        CHECK (email = lower(btrim(email)) AND position('@' IN email) > 1);

CREATE OR REPLACE FUNCTION set_updated_at() RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_businesses_updated_at BEFORE UPDATE ON businesses
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER trg_users_updated_at BEFORE UPDATE ON users
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER trg_customers_updated_at BEFORE UPDATE ON customers
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER trg_services_updated_at BEFORE UPDATE ON services
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER trg_bookings_updated_at BEFORE UPDATE ON bookings
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- business_categories belum ada di versi ini (baru 000008); RLS tabel itu
-- dipasang migrasi 000008 sendiri.
-- Backend Go satu-satunya akses DB. RLS tanpa policy = deny-all untuk role
-- Supabase anon/authenticated lewat PostgREST; owner backend tidak terpengaruh.
-- Blok DO agar aman di PostgreSQL lokal tanpa role Supabase.
DO $$
DECLARE
    t TEXT;
BEGIN
    FOREACH t IN ARRAY ARRAY[
        'businesses','business_weekly_holidays',
        'business_special_holidays','business_photos','business_break_windows',
        'users','customers','services','bookings'
    ] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN
            EXECUTE format('REVOKE ALL ON TABLE %I FROM anon', t);
        END IF;
        IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN
            EXECUTE format('REVOKE ALL ON TABLE %I FROM authenticated', t);
        END IF;
    END LOOP;
END $$;
