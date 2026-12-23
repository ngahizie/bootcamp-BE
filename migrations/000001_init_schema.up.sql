CREATE EXTENSION IF NOT EXISTS "pgcrypto";
CREATE EXTENSION IF NOT EXISTS "btree_gist";

CREATE TABLE businesses (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    slug VARCHAR(80) UNIQUE NOT NULL,
    nama_usaha VARCHAR(150) NOT NULL,
    deskripsi TEXT NOT NULL DEFAULT '',
    alamat TEXT NOT NULL,
    link_gmaps TEXT,
    no_wa VARCHAR(20) NOT NULL,
    jam_buka TIME NOT NULL,
    jam_tutup TIME NOT NULL,
    jam_istirahat_mulai TIME,
    jam_istirahat_selesai TIME,
    enable_staff_selection BOOLEAN NOT NULL DEFAULT FALSE,
    timezone VARCHAR(64) NOT NULL DEFAULT 'Asia/Jakarta',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_business_hours CHECK (jam_tutup > jam_buka),
    CONSTRAINT chk_business_break CHECK (
        (jam_istirahat_mulai IS NULL AND jam_istirahat_selesai IS NULL)
        OR (
            jam_istirahat_mulai IS NOT NULL
            AND jam_istirahat_selesai IS NOT NULL
            AND jam_istirahat_mulai >= jam_buka
            AND jam_istirahat_selesai > jam_istirahat_mulai
            AND jam_istirahat_selesai <= jam_tutup
        )
    ),
    CONSTRAINT chk_business_wa_format CHECK (no_wa ~ '^628[0-9]{8,12}$')
);

CREATE TABLE business_weekly_holidays (
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE CASCADE,
    weekday SMALLINT NOT NULL CHECK (weekday BETWEEN 0 AND 6),
    PRIMARY KEY (business_id, weekday)
);

CREATE TABLE business_special_holidays (
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE CASCADE,
    holiday_date DATE NOT NULL,
    reason VARCHAR(150),
    PRIMARY KEY (business_id, holiday_date)
);

CREATE TABLE users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE CASCADE,
    email VARCHAR(150) UNIQUE NOT NULL,
    password_hash VARCHAR(255) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE services (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE CASCADE,
    nama_layanan VARCHAR(120) NOT NULL,
    harga INTEGER NOT NULL CHECK (harga >= 0 AND harga <= 100000000),
    durasi_menit INTEGER NOT NULL
        CHECK (durasi_menit >= 5 AND durasi_menit <= 480 AND durasi_menit % 5 = 0),
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_services_id_business UNIQUE (id, business_id)
);

CREATE TABLE bookings (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE RESTRICT,
    service_id UUID NOT NULL,
    kode_booking VARCHAR(20) UNIQUE NOT NULL,
    nama_pelanggan VARCHAR(120) NOT NULL,
    no_wa VARCHAR(20),
    catatan TEXT,
    tanggal DATE NOT NULL,
    jam_mulai TIME NOT NULL,
    jam_selesai TIME NOT NULL,
    status VARCHAR(20) NOT NULL DEFAULT 'menunggu'
        CHECK (status IN ('menunggu', 'sedang_dilayani', 'selesai', 'batal')),
    sumber VARCHAR(20) NOT NULL DEFAULT 'online'
        CHECK (sumber IN ('online', 'walk_in')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    slot_range INT4RANGE GENERATED ALWAYS AS (
        CASE
            WHEN jam_selesai > jam_mulai THEN int4range(
                (EXTRACT(HOUR FROM jam_mulai)::int * 60 + EXTRACT(MINUTE FROM jam_mulai)::int),
                (EXTRACT(HOUR FROM jam_selesai)::int * 60 + EXTRACT(MINUTE FROM jam_selesai)::int),
                '[)'
            )
            ELSE NULL
        END
    ) STORED,
    CONSTRAINT chk_booking_time CHECK (jam_selesai > jam_mulai),
    CONSTRAINT chk_booking_customer_name
        CHECK (char_length(btrim(nama_pelanggan)) BETWEEN 2 AND 120),
    CONSTRAINT chk_booking_note CHECK (catatan IS NULL OR char_length(catatan) <= 250),
    CONSTRAINT chk_booking_wa_format CHECK (no_wa IS NULL OR no_wa ~ '^628[0-9]{8,12}$'),
    CONSTRAINT chk_booking_online_wa CHECK (sumber = 'walk_in' OR no_wa IS NOT NULL),
    CONSTRAINT fk_bookings_service_business FOREIGN KEY (service_id, business_id)
        REFERENCES services(id, business_id) ON DELETE RESTRICT
);

ALTER TABLE bookings
    ADD CONSTRAINT excl_bookings_no_overlap
    EXCLUDE USING GIST (
        business_id WITH =,
        tanggal WITH =,
        slot_range WITH &&
    )
    WHERE (status IN ('menunggu', 'sedang_dilayani'));

CREATE INDEX idx_users_business_id ON users (business_id);
CREATE INDEX idx_services_business_active ON services (business_id, is_active);
CREATE INDEX idx_bookings_business_date_status ON bookings (business_id, tanggal, status);
CREATE INDEX idx_bookings_business_date_time ON bookings (business_id, tanggal, jam_mulai);
CREATE INDEX idx_bookings_business_date_wa_active
    ON bookings (business_id, tanggal, no_wa)
    WHERE status IN ('menunggu', 'sedang_dilayani');
