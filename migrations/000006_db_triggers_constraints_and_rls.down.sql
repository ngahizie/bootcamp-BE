-- RLS dimatikan kembali; grant anon/authenticated tidak dipulihkan otomatis.
DO $$
DECLARE
    t TEXT;
BEGIN
    FOREACH t IN ARRAY ARRAY[
        'business_categories','businesses','business_weekly_holidays',
        'business_special_holidays','business_photos','business_break_windows',
        'users','customers','services','bookings'
    ] LOOP
        EXECUTE format('ALTER TABLE %I DISABLE ROW LEVEL SECURITY', t);
    END LOOP;
END $$;

DROP TRIGGER trg_bookings_updated_at ON bookings;
DROP TRIGGER trg_services_updated_at ON services;
DROP TRIGGER trg_customers_updated_at ON customers;
DROP TRIGGER trg_users_updated_at ON users;
DROP TRIGGER trg_businesses_updated_at ON businesses;
DROP FUNCTION set_updated_at();

ALTER TABLE users
    DROP CONSTRAINT chk_users_email,
    DROP COLUMN role,
    DROP COLUMN nama;
