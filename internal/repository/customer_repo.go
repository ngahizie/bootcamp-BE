package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ngahizie/bootcamp-be/internal/database"
	"github.com/ngahizie/bootcamp-be/internal/domain"
)

// CustomerRepository mengakses tabel customers dengan query terparameterisasi.
type CustomerRepository struct {
	pool *pgxpool.Pool
}

// NewCustomerRepository membuat repository pelanggan dari pool aplikasi.
func NewCustomerRepository(pool *pgxpool.Pool) *CustomerRepository {
	return &CustomerRepository{pool: pool}
}

const customerColumns = `id::text, nama, email, telepon, kota, password_hash,
	provider, google_sub, needs_profile_completion, created_at, updated_at`

func scanCustomer(row pgx.Row) (domain.Customer, error) {
	var c domain.Customer
	err := row.Scan(&c.ID, &c.Nama, &c.Email, &c.Telepon, &c.Kota,
		&c.PasswordHash, &c.Provider, &c.GoogleSub,
		&c.NeedsProfileCompletion, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Customer{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Customer{}, err
	}
	return c, nil
}

func mapCustomerWriteError(err error) error {
	if database.IsSQLState(err, "23505") {
		return domain.ErrConflict
	}
	return err
}

// Create menyisipkan pelanggan baru; tabrakan unik email/telepon/google_sub
// menjadi domain.ErrConflict.
func (r *CustomerRepository) Create(ctx context.Context, c domain.Customer) (domain.Customer, error) {
	created, err := scanCustomer(r.pool.QueryRow(ctx, `
		INSERT INTO customers (nama, email, telepon, kota, password_hash, provider, google_sub, needs_profile_completion)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING `+customerColumns,
		c.Nama, c.Email, c.Telepon, c.Kota, c.PasswordHash, c.Provider, c.GoogleSub, c.NeedsProfileCompletion))
	if err != nil {
		return domain.Customer{}, mapCustomerWriteError(fmt.Errorf("create customer: %w", err))
	}
	return created, nil
}

// FindByEmail mencari pelanggan berdasarkan email ternormalisasi.
func (r *CustomerRepository) FindByEmail(ctx context.Context, email string) (domain.Customer, error) {
	return r.findOne(ctx, "lower(email) = $1", email)
}

// FindByTelepon mencari pelanggan berdasarkan telepon format 62.
func (r *CustomerRepository) FindByTelepon(ctx context.Context, telepon string) (domain.Customer, error) {
	return r.findOne(ctx, "telepon = $1", telepon)
}

// FindByGoogleSub mencari pelanggan berdasarkan subject Google.
func (r *CustomerRepository) FindByGoogleSub(ctx context.Context, sub string) (domain.Customer, error) {
	return r.findOne(ctx, "google_sub = $1", sub)
}

// FindByID mencari pelanggan berdasarkan ID dari JWT terverifikasi.
func (r *CustomerRepository) FindByID(ctx context.Context, id string) (domain.Customer, error) {
	return r.findOne(ctx, "id = $1", id)
}

func (r *CustomerRepository) findOne(ctx context.Context, where string, arg any) (domain.Customer, error) {
	customer, err := scanCustomer(r.pool.QueryRow(ctx,
		"SELECT "+customerColumns+" FROM customers WHERE "+where, arg))
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return domain.Customer{}, fmt.Errorf("query customer: %w", err)
	}
	return customer, err
}

// LinkGoogle menautkan subject Google terverifikasi ke akun existing,
// menginvalidasi password lokal lama (password_hash=NULL, provider='google')
// agar pendaftar lokal tak terverifikasi (squatting) tidak bisa login lagi
// dengan password-nya, dan menghitung ulang needs_profile_completion dari
// kelengkapan telepon/kota.
// Hanya menautkan bila belum tertaut atau tertaut ke subject yang sama;
// tabrakan unik subject lain menjadi ErrConflict.
func (r *CustomerRepository) LinkGoogle(ctx context.Context, id, sub string) (domain.Customer, error) {
	linked, err := scanCustomer(r.pool.QueryRow(ctx, `
		UPDATE customers
		SET google_sub = $2,
		    password_hash = NULL,
		    provider = 'google',
		    needs_profile_completion = (telepon IS NULL OR kota = ''),
		    updated_at = NOW()
		WHERE id = $1 AND (google_sub IS NULL OR google_sub = $2)
		RETURNING `+customerColumns, id, sub))
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Customer{}, domain.ErrConflict
	}
	if err != nil {
		return domain.Customer{}, mapCustomerWriteError(fmt.Errorf("link google customer: %w", err))
	}
	return linked, nil
}

// UpdateProfile memperbarui field profil yang boleh diubah pelanggan.
func (r *CustomerRepository) UpdateProfile(ctx context.Context, c domain.Customer) (domain.Customer, error) {
	updated, err := scanCustomer(r.pool.QueryRow(ctx, `
		UPDATE customers
		SET nama = $2, email = $3, telepon = $4, kota = $5,
		    needs_profile_completion = $6, updated_at = NOW()
		WHERE id = $1
		RETURNING `+customerColumns,
		c.ID, c.Nama, c.Email, c.Telepon, c.Kota, c.NeedsProfileCompletion))
	if err != nil {
		return domain.Customer{}, mapCustomerWriteError(fmt.Errorf("update customer: %w", err))
	}
	return updated, nil
}

// ListBookingsByCustomerID mengambil riwayat booking satu pelanggan,
// ter-scope customer_id dari sesi terverifikasi (tidak pernah dari input
// client). Booking lama tanpa customer_id tidak ikut; pencocokan nomor
// telepon tanpa verifikasi sengaja tidak dilakukan (risiko IDOR/PII).
// Urut waktu mulai terbaru, lalu created_at terbaru.
func (r *CustomerRepository) ListBookingsByCustomerID(
	ctx context.Context, customerID string, limit, offset int,
) ([]domain.CustomerBooking, error) {
	// Lazy auto-cancel agar riwayat pelanggan langsung menampilkan batal
	// untuk booking menunggu yang kedaluwarsa (issue #43); sweep terbatas
	// usaha yang punya booking pelanggan ini.
	if err := expireOverdueForCustomer(ctx, r.pool, customerID); err != nil {
		return nil, err
	}
	rows, err := r.pool.Query(ctx, `
		SELECT b.id::text, b.kode_booking, biz.slug, biz.nama_usaha, s.nama_layanan,
		       b.status, b.tanggal::text,
		       to_char(b.jam_mulai, 'HH24:MI'), to_char(b.jam_selesai, 'HH24:MI'),
		       b.booking_mode, b.jumlah_tamu, b.expires_at, b.cancel_reason,
		       b.created_at
		FROM bookings b
		JOIN businesses biz ON biz.id = b.business_id
		JOIN services s ON s.id = b.service_id AND s.business_id = b.business_id
		WHERE b.customer_id = $1
		ORDER BY b.tanggal DESC, b.jam_mulai DESC, b.created_at DESC
		LIMIT $2 OFFSET $3`, customerID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list customer bookings: %w", err)
	}
	defer rows.Close()
	bookings := []domain.CustomerBooking{}
	for rows.Next() {
		var b domain.CustomerBooking
		var status, bookingMode string
		var cancelReason *string
		if err := rows.Scan(&b.ID, &b.KodeBooking, &b.BusinessSlug, &b.NamaUsaha, &b.NamaLayanan,
			&status, &b.Tanggal, &b.JamMulai, &b.JamSelesai,
			&bookingMode, &b.JumlahTamu, &b.ExpiresAt, &cancelReason,
			&b.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan customer booking: %w", err)
		}
		b.Status = domain.BookingStatus(status)
		b.BookingMode = domain.BookingMode(bookingMode)
		if cancelReason != nil {
			reason := domain.CancelReason(*cancelReason)
			b.CancelReason = &reason
		}
		bookings = append(bookings, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list customer bookings: %w", err)
	}
	return bookings, nil
}
