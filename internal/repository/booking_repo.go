package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ngahizie/bootcamp-be/internal/database"
	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/bookingcode"
)

// maxKodeBookingAttempts membatasi retry saat kode_booking bentrok dengan
// baris lain (UNIQUE) sebelum menyerah sebagai error internal (database.md §6).
const maxKodeBookingAttempts = 5

// errKodeBookingCollision menandai pelanggaran UNIQUE pada kode_booking yang
// aman diulang dengan kode baru; sentinel ini tidak pernah keluar dari repository.
var errKodeBookingCollision = errors.New("kode booking collision")

// BookingRepository membaca dan menulis booking di PostgreSQL.
// Semua query ter-scope business_id dan terparameterisasi.
type BookingRepository struct {
	pool            *pgxpool.Pool
	nextKodeBooking func() (string, error)
}

// NewBookingRepository membuat repository booking dari pool database aplikasi.
// Sumber kode booking adalah crypto/rand (bookingcode.Generator).
func NewBookingRepository(pool *pgxpool.Pool) *BookingRepository {
	generator := bookingcode.NewGenerator()
	return &BookingRepository{pool: pool, nextKodeBooking: generator.Generate}
}

// ListActiveByBusinessDate mengambil rentang jam booking yang mengunci slot
// (status menunggu/sedang_dilayani) pada satu usaha dan tanggal, urut
// jam_mulai. Booking batal/selesai tidak dikembalikan karena slotnya bebas
// kembali. Hasil tidak pernah nil.
func (r *BookingRepository) ListActiveByBusinessDate(
	ctx context.Context, businessID, date string,
) ([]domain.BookedInterval, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT (EXTRACT(HOUR FROM jam_mulai)::int * 60 + EXTRACT(MINUTE FROM jam_mulai)::int),
		       (EXTRACT(HOUR FROM jam_selesai)::int * 60 + EXTRACT(MINUTE FROM jam_selesai)::int),
		       status
		FROM bookings
		WHERE business_id = $1 AND tanggal = $2::date
		  AND status IN ('menunggu', 'sedang_dilayani')
		ORDER BY jam_mulai ASC, jam_selesai ASC`, businessID, date)
	if err != nil {
		return nil, fmt.Errorf("list active bookings: %w", err)
	}
	defer rows.Close()

	intervals := []domain.BookedInterval{}
	for rows.Next() {
		var interval domain.BookedInterval
		var status string
		if err := rows.Scan(&interval.StartMinutes, &interval.EndMinutes, &status); err != nil {
			return nil, fmt.Errorf("scan active booking: %w", err)
		}
		interval.Status = domain.BookingStatus(status)
		intervals = append(intervals, interval)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate active bookings: %w", err)
	}
	return intervals, nil
}

const bookingColumns = `id::text, business_id::text, service_id::text, kode_booking,
	nama_pelanggan, no_wa, catatan, to_char(tanggal, 'YYYY-MM-DD'),
	to_char(jam_mulai, 'HH24:MI'), to_char(jam_selesai, 'HH24:MI'),
	status, sumber, created_at, updated_at`

// CreateOnline menyimpan booking online secara atomik mengikuti protokol
// database.md §6: advisory transaction lock per (business_id, tanggal),
// cek overlap booking aktif, hitung batas booking aktif per WA, lalu INSERT.
//
// Error yang dikembalikan:
//   - domain.ErrSlotConflict untuk bentrok slot (cek dalam transaksi atau 23P01);
//   - domain.ErrBookingLimit bila nomor WA sudah mencapai batas harian;
//   - domain.ErrNotFound untuk 23503 (composite FK, mis. layanan tenant lain);
//   - *domain.ValidationError untuk 23514 (CHECK constraint).
//
// Kode booking yang bentrok (23505 pada kode_booking) diulang maksimal 5 kali
// dengan transaksi baru; pelanggaran UNIQUE lain tetap error internal.
func (r *BookingRepository) CreateOnline(ctx context.Context, params domain.BookingCreate) (domain.Booking, error) {
	var lastErr error
	for attempt := 0; attempt < maxKodeBookingAttempts; attempt++ {
		booking, err := r.createOnlineOnce(ctx, params)
		if errors.Is(err, errKodeBookingCollision) {
			lastErr = err
			continue
		}
		if err != nil {
			return domain.Booking{}, err
		}
		return booking, nil
	}
	return domain.Booking{}, fmt.Errorf("create booking: kode booking unik tidak tersedia: %w", lastErr)
}

func (r *BookingRepository) createOnlineOnce(ctx context.Context, params domain.BookingCreate) (domain.Booking, error) {
	kode, err := r.nextKodeBooking()
	if err != nil {
		return domain.Booking{}, fmt.Errorf("generate kode booking: %w", err)
	}
	jamMulai := domain.FormatMinutes(params.StartMinutes)
	jamSelesai := domain.FormatMinutes(params.EndMinutes)

	var created domain.Booking
	err = database.WithinTx(ctx, r.pool, func(tx pgx.Tx) error {
		// Menyerialkan seluruh booking pada (business_id, tanggal) yang sama
		// sehingga cek overlap dan hitungan batas WA konsisten antar request.
		if _, err := tx.Exec(ctx, `
			SELECT pg_advisory_xact_lock(
				hashtextextended($1::text || ':' || $2::text, 0)
			)`, params.BusinessID, params.Tanggal); err != nil {
			return fmt.Errorf("acquire booking advisory lock: %w", err)
		}

		var overlap bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM bookings
				WHERE business_id = $1 AND tanggal = $2::date
				  AND status IN ('menunggu', 'sedang_dilayani')
				  AND slot_range && int4range($3::int, $4::int, '[)')
			)`, params.BusinessID, params.Tanggal, params.StartMinutes, params.EndMinutes).Scan(&overlap); err != nil {
			return fmt.Errorf("check booking overlap: %w", err)
		}
		if overlap {
			return domain.ErrSlotConflict
		}

		var activeCount int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM bookings
			WHERE business_id = $1 AND tanggal = $2::date AND no_wa = $3
			  AND status IN ('menunggu', 'sedang_dilayani')`,
			params.BusinessID, params.Tanggal, params.NoWA).Scan(&activeCount); err != nil {
			return fmt.Errorf("count active bookings per wa: %w", err)
		}
		if activeCount >= domain.MaxActiveBookingsPerWADaily {
			return domain.ErrBookingLimit
		}

		row := tx.QueryRow(ctx, `
			INSERT INTO bookings (
				business_id, service_id, kode_booking, nama_pelanggan, no_wa, catatan,
				tanggal, jam_mulai, jam_selesai, status, sumber
			) VALUES (
				$1, $2, $3, $4, $5, $6,
				$7::date, $8::time, $9::time, 'menunggu', 'online'
			)
			RETURNING `+bookingColumns,
			params.BusinessID, params.ServiceID, kode, params.NamaPelanggan, params.NoWA,
			params.Catatan, params.Tanggal, jamMulai, jamSelesai)

		booking, err := scanBooking(row)
		if err != nil {
			mapped, collision := mapCreateBookingError(err)
			if collision {
				return errKodeBookingCollision
			}
			return mapped
		}
		created = booking
		return nil
	})
	if err != nil {
		return domain.Booking{}, err
	}
	return created, nil
}

// mapCreateBookingError menerjemahkan error PostgreSQL saat INSERT booking.
// collision=true berarti 23505 pada kode_booking sehingga aman di-retry.
func mapCreateBookingError(err error) (mapped error, collision bool) {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return fmt.Errorf("insert booking: %w", err), false
	}
	switch pgErr.Code {
	case "23P01":
		return domain.ErrSlotConflict, false
	case "23505":
		if pgErr.ConstraintName == "bookings_kode_booking_key" {
			return errKodeBookingCollision, true
		}
		return fmt.Errorf("insert booking: %w", err), false
	case "23503":
		return domain.ErrNotFound, false
	case "23514":
		return &domain.ValidationError{Details: map[string]string{
			bookingConstraintField(pgErr.ConstraintName): "nilai tidak memenuhi aturan booking",
		}}, false
	case "22001":
		return &domain.ValidationError{Details: map[string]string{
			"booking": "nilai melebihi panjang kolom",
		}}, false
	default:
		return fmt.Errorf("insert booking: %w", err), false
	}
}

func bookingConstraintField(constraint string) string {
	switch constraint {
	case "chk_booking_customer_name":
		return "nama_pelanggan"
	case "chk_booking_note":
		return "catatan"
	case "chk_booking_wa_format", "chk_booking_online_wa":
		return "no_wa"
	case "chk_booking_time":
		return "jam_mulai"
	default:
		return "booking"
	}
}

func scanBooking(row pgx.Row) (domain.Booking, error) {
	var booking domain.Booking
	var status string
	err := row.Scan(
		&booking.ID, &booking.BusinessID, &booking.ServiceID, &booking.KodeBooking,
		&booking.NamaPelanggan, &booking.NoWA, &booking.Catatan, &booking.Tanggal,
		&booking.JamMulai, &booking.JamSelesai, &status, &booking.Sumber,
		&booking.CreatedAt, &booking.UpdatedAt,
	)
	if err != nil {
		return domain.Booking{}, err
	}
	booking.Status = domain.BookingStatus(status)
	return booking, nil
}
