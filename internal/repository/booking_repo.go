package repository

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

// BookingRepository membaca dan (pada issue booking) menulis booking di
// PostgreSQL. Semua query ter-scope business_id dan terparameterisasi.
type BookingRepository struct {
	pool *pgxpool.Pool
}

// NewBookingRepository membuat repository booking dari pool database aplikasi.
func NewBookingRepository(pool *pgxpool.Pool) *BookingRepository {
	return &BookingRepository{pool: pool}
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
