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
)

// BookingRepository membaca dan menulis booking di PostgreSQL mengikuti
// protokol transaksi docs/database.md §6. Semua query ter-scope
// business_id dan terparameterisasi; booking tenant lain menghasilkan
// domain.ErrNotFound yang sama seperti booking tidak ada.
type BookingRepository struct {
	pool *pgxpool.Pool
}

// NewBookingRepository membuat repository booking dari pool database aplikasi.
func NewBookingRepository(pool *pgxpool.Pool) *BookingRepository {
	return &BookingRepository{pool: pool}
}

// maxActiveBookingsPerWhatsApp adalah batas anti-hoarding per nomor WA,
// usaha, dan tanggal (prd.md §4.2 langkah 5).
const maxActiveBookingsPerWhatsApp = 3

// maxBookingCodeAttempts adalah batas retry generate kode saat collision
// unik kode_booking (docs/database.md §6 langkah 10).
const maxBookingCodeAttempts = 5

const bookingColumns = `
	b.id::text, b.business_id::text, b.service_id::text, b.kode_booking,
	b.nama_pelanggan, b.no_wa, b.catatan, b.tanggal::text,
	to_char(b.jam_mulai, 'HH24:MI'), to_char(b.jam_selesai, 'HH24:MI'),
	b.status, b.sumber, b.created_at, b.updated_at,
	s.id::text, s.business_id::text, s.nama_layanan, s.harga,
	s.durasi_menit, s.is_active, s.created_at, s.updated_at`

const bookingFromJoin = `
	FROM bookings b
	JOIN services s ON s.id = b.service_id AND s.business_id = b.business_id
`

func scanBooking(row pgx.Row) (domain.Booking, error) {
	var booking domain.Booking
	var status, source string
	err := row.Scan(
		&booking.ID, &booking.BusinessID, &booking.ServiceID, &booking.KodeBooking,
		&booking.NamaPelanggan, &booking.NoWA, &booking.Catatan, &booking.Tanggal,
		&booking.JamMulai, &booking.JamSelesai, &status, &source,
		&booking.CreatedAt, &booking.UpdatedAt,
		&booking.Service.ID, &booking.Service.BusinessID, &booking.Service.NamaLayanan,
		&booking.Service.Harga, &booking.Service.DurasiMenit, &booking.Service.IsActive,
		&booking.Service.CreatedAt, &booking.Service.UpdatedAt,
	)
	if err != nil {
		return domain.Booking{}, err
	}
	booking.Status = domain.BookingStatus(status)
	booking.Sumber = domain.BookingSource(source)
	return booking, nil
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

// ListByBusinessDate mengambil antrean satu usaha pada satu tanggal, urut
// jam_mulai, created_at, id. status kosong berarti semua status. Hasil
// tidak pernah nil dan hanya berisi booking tenant businessID.
func (r *BookingRepository) ListByBusinessDate(
	ctx context.Context, businessID, date string, status domain.BookingStatus,
) ([]domain.Booking, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+bookingColumns+bookingFromJoin+`
		WHERE b.business_id = $1 AND b.tanggal = $2::date
		  AND ($3 = '' OR b.status = $3)
		ORDER BY b.jam_mulai ASC, b.created_at ASC, b.id ASC`,
		businessID, date, string(status))
	if err != nil {
		return nil, fmt.Errorf("list bookings: %w", err)
	}
	defer rows.Close()

	bookings := []domain.Booking{}
	for rows.Next() {
		booking, err := scanBooking(rows)
		if err != nil {
			return nil, fmt.Errorf("scan booking: %w", err)
		}
		bookings = append(bookings, booking)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate bookings: %w", err)
	}
	return bookings, nil
}

// SummaryByBusinessDate menghitung seluruh booking satu usaha pada satu
// tanggal per status, tanpa filter status (api-contract.md §4.1).
func (r *BookingRepository) SummaryByBusinessDate(
	ctx context.Context, businessID, date string,
) (domain.BookingSummary, error) {
	var summary domain.BookingSummary
	err := r.pool.QueryRow(ctx, `
		SELECT count(*),
		       count(*) FILTER (WHERE status = 'menunggu'),
		       count(*) FILTER (WHERE status = 'sedang_dilayani'),
		       count(*) FILTER (WHERE status = 'selesai'),
		       count(*) FILTER (WHERE status = 'batal')
		FROM bookings
		WHERE business_id = $1 AND tanggal = $2::date`, businessID, date).Scan(
		&summary.Total, &summary.Menunggu, &summary.SedangDilayani,
		&summary.Selesai, &summary.Batal)
	if err != nil {
		return domain.BookingSummary{}, fmt.Errorf("booking summary: %w", err)
	}
	return summary, nil
}

// CreateBookingParams adalah masukan transaksi pembuatan booking bersama
// online dan walk-in. Validate dipanggil di dalam transaksi setelah usaha
// dan layanan terbaca, agar aturan waktu memakai data terbaru yang sama
// dengan yang akan ditulis; GenerateCode dipanggil per percobaan insert.
type CreateBookingParams struct {
	BusinessID string
	// CustomerID opsional: terisi hanya untuk booking online pelanggan
	// login (issue #49); nil berarti booking tamu/walk-in (NULL).
	CustomerID    *string
	ServiceID     string
	Tanggal       string
	StartMinutes  int
	NamaPelanggan string
	NoWA          *string
	Catatan       *string
	Sumber        domain.BookingSource
	Validate      func(business domain.Business, service domain.Service) error
	GenerateCode  func() (string, error)
}

// CreateBooking menjalankan protokol docs/database.md §6 dalam satu
// transaksi: muat usaha + layanan composite, validasi service, advisory
// lock per (usaha, tanggal), cek overlap aktif, batas WA, lalu insert
// dengan retry collision kode maks. 5× (savepoint per percobaan karena
// error membatalkan transaksi PostgreSQL). Exclusion constraint 23P01
// menjadi domain.ErrSlotConflict sebagai jaminan terakhir.
func (r *BookingRepository) CreateBooking(
	ctx context.Context, params CreateBookingParams,
) (domain.Booking, error) {
	var created domain.Booking
	err := database.WithinTx(ctx, r.pool, func(tx pgx.Tx) error {
		// Kunci baris businesses sampai transaksi selesai: PATCH
		// /admin/business/status (close_cancel_all) mengubah status toko lalu
		// membatalkan booking aktif pada baris yang sama, sehingga booking
		// yang memvalidasi status "open" tidak bisa menyelip setelah
		// pembatalan massal commit (issue #35 review).
		business, err := scanBusiness(tx.QueryRow(ctx,
			businessSelect+"WHERE id = $1 FOR UPDATE", params.BusinessID))
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("load business for booking: %w", err)
		}
		if err := loadHolidays(ctx, tx, &business); err != nil {
			return err
		}
		if err := loadBreakWindows(ctx, tx, &business); err != nil {
			return err
		}
		service, err := scanService(tx.QueryRow(ctx, `
			SELECT `+serviceColumns+` FROM services
			WHERE id = $1 AND business_id = $2`, params.ServiceID, params.BusinessID))
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("load service for booking: %w", err)
		}
		if params.Validate != nil {
			if err := params.Validate(business, service); err != nil {
				return err
			}
		}
		endMinutes := params.StartMinutes + service.DurasiMenit

		// Sesi pelanggan valid tetapi akunnya sudah terhapus tidak boleh
		// menggagalkan booking: perlakukan sebagai tamu (customer_id NULL).
		// FOR SHARE menahan penghapusan akun sampai transaksi selesai agar
		// FK customer_id tidak gagal di tengah jalan.
		customerID := params.CustomerID
		if customerID != nil {
			var existingCustomerID string
			err := tx.QueryRow(ctx, `
				SELECT id::text FROM customers WHERE id = $1 FOR SHARE`,
				*customerID).Scan(&existingCustomerID)
			if errors.Is(err, pgx.ErrNoRows) {
				customerID = nil
			} else if err != nil {
				return fmt.Errorf("load customer for booking: %w", err)
			}
		}

		if _, err := tx.Exec(ctx, `
			SELECT pg_advisory_xact_lock(
				hashtextextended($1::text || ':' || $2::text, 0))`,
			params.BusinessID, params.Tanggal); err != nil {
			return fmt.Errorf("acquire booking lock: %w", err)
		}

		var overlaps bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM bookings
				WHERE business_id = $1 AND tanggal = $2::date
				  AND status IN ('menunggu', 'sedang_dilayani')
				  AND slot_range && int4range($3, $4, '[)')
			)`, params.BusinessID, params.Tanggal, params.StartMinutes, endMinutes).Scan(&overlaps); err != nil {
			return fmt.Errorf("check booking overlap: %w", err)
		}
		if overlaps {
			return domain.ErrSlotConflict
		}

		if params.NoWA != nil {
			var activeCount int
			if err := tx.QueryRow(ctx, `
				SELECT count(*) FROM bookings
				WHERE business_id = $1 AND tanggal = $2::date AND no_wa = $3
				  AND status IN ('menunggu', 'sedang_dilayani')`,
				params.BusinessID, params.Tanggal, *params.NoWA).Scan(&activeCount); err != nil {
				return fmt.Errorf("count active bookings by whatsapp: %w", err)
			}
			if activeCount >= maxActiveBookingsPerWhatsApp {
				return domain.ErrBookingLimit
			}
		}

		for attempt := 0; attempt < maxBookingCodeAttempts; attempt++ {
			code, err := params.GenerateCode()
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `SAVEPOINT booking_insert`); err != nil {
				return fmt.Errorf("savepoint booking insert: %w", err)
			}
			booking, err := scanBooking(tx.QueryRow(ctx, `
				WITH inserted AS (
					INSERT INTO bookings (
						business_id, customer_id, service_id, kode_booking, nama_pelanggan,
						no_wa, catatan, tanggal, jam_mulai, jam_selesai, status, sumber)
					VALUES ($1, $2, $3, $4, $5, $6, $7, $8::date, $9::time, $10::time,
					        'menunggu', $11)
					RETURNING *
				)
				SELECT `+bookingColumns+`
				FROM inserted b
				JOIN services s ON s.id = b.service_id AND s.business_id = b.business_id`,
				params.BusinessID, customerID, params.ServiceID, code, params.NamaPelanggan,
				params.NoWA, params.Catatan, params.Tanggal,
				domain.FormatMinutes(params.StartMinutes), domain.FormatMinutes(endMinutes),
				string(params.Sumber)))
			if err == nil {
				if _, err := tx.Exec(ctx, `RELEASE SAVEPOINT booking_insert`); err != nil {
					return fmt.Errorf("release booking savepoint: %w", err)
				}
				created = booking
				return nil
			}
			if _, rollbackErr := tx.Exec(ctx, `ROLLBACK TO SAVEPOINT booking_insert`); rollbackErr != nil {
				return fmt.Errorf("rollback booking savepoint: %w", rollbackErr)
			}
			switch {
			case database.IsSQLState(err, "23505"):
				continue // collision kode_booking: generate ulang
			case database.IsSQLState(err, "23P01"):
				return domain.ErrSlotConflict
			case database.IsSQLState(err, "23503"):
				return domain.ErrNotFound
			case database.IsSQLState(err, "23514"):
				return bookingConstraintValidation(err)
			case database.IsSQLState(err, "22001"):
				return &domain.ValidationError{Details: map[string]string{
					"booking": "nilai melebihi panjang kolom",
				}}
			default:
				return fmt.Errorf("insert booking: %w", err)
			}
		}
		return fmt.Errorf("insert booking: kode booking bentrok %d kali", maxBookingCodeAttempts)
	})
	if err != nil {
		return domain.Booking{}, err
	}
	return created, nil
}

// bookingConstraintValidation memetakan pelanggaran CHECK constraint (23514)
// pada tabel bookings menjadi *domain.ValidationError dengan nama field
// kontrak API yang aman, bukan error internal 500.
func bookingConstraintValidation(err error) error {
	field := "booking"
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.ConstraintName {
		case "chk_booking_customer_name":
			field = "nama_pelanggan"
		case "chk_booking_note":
			field = "catatan"
		case "chk_booking_wa_format", "chk_booking_online_wa":
			field = "no_wa"
		case "chk_booking_time":
			field = "jam_mulai"
		}
	}
	return &domain.ValidationError{Details: map[string]string{
		field: "nilai tidak memenuhi aturan booking",
	}}
}

// GetTicketByKodeBooking mengambil tiket publik berdasarkan kode booking:
// booking + layanan + field usaha publik + estimasi antrean 1-based.
// Estimasi hanya untuk status aktif (menunggu/sedang_dilayani) dan dihitung
// dari posisi booking aktif lain pada usaha & tanggal yang sama dengan urutan
// (jam_mulai, created_at, id) ASC; status terminal (selesai/batal) nil.
// Kode yang tidak ada menghasilkan domain.ErrNotFound.
func (r *BookingRepository) GetTicketByKodeBooking(
	ctx context.Context, kode string,
) (domain.BookingTicket, error) {
	var ticket domain.BookingTicket
	var status, source string
	var estimasi *int
	err := r.pool.QueryRow(ctx, `
		SELECT `+bookingColumns+`,
		       bu.slug, bu.nama_usaha, bu.alamat, bu.link_gmaps,
		       CASE WHEN b.status IN ('menunggu', 'sedang_dilayani') THEN (
		           SELECT count(*) + 1
		           FROM bookings b2
		           WHERE b2.business_id = b.business_id
		             AND b2.tanggal = b.tanggal
		             AND b2.status IN ('menunggu', 'sedang_dilayani')
		             AND (b2.jam_mulai, b2.created_at, b2.id) < (b.jam_mulai, b.created_at, b.id)
		       ) ELSE NULL END
		FROM bookings b
		JOIN services s ON s.id = b.service_id AND s.business_id = b.business_id
		JOIN businesses bu ON bu.id = b.business_id
		WHERE b.kode_booking = $1`, kode).Scan(
		&ticket.Booking.ID, &ticket.Booking.BusinessID, &ticket.Booking.ServiceID, &ticket.Booking.KodeBooking,
		&ticket.Booking.NamaPelanggan, &ticket.Booking.NoWA, &ticket.Booking.Catatan, &ticket.Booking.Tanggal,
		&ticket.Booking.JamMulai, &ticket.Booking.JamSelesai, &status, &source,
		&ticket.Booking.CreatedAt, &ticket.Booking.UpdatedAt,
		&ticket.Booking.Service.ID, &ticket.Booking.Service.BusinessID, &ticket.Booking.Service.NamaLayanan,
		&ticket.Booking.Service.Harga, &ticket.Booking.Service.DurasiMenit, &ticket.Booking.Service.IsActive,
		&ticket.Booking.Service.CreatedAt, &ticket.Booking.Service.UpdatedAt,
		&ticket.Business.Slug, &ticket.Business.NamaUsaha, &ticket.Business.Alamat, &ticket.Business.LinkGmaps,
		&estimasi,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.BookingTicket{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.BookingTicket{}, fmt.Errorf("get ticket by kode booking: %w", err)
	}
	ticket.Booking.Status = domain.BookingStatus(status)
	ticket.Booking.Sumber = domain.BookingSource(source)
	ticket.EstimasiAntreanKe = estimasi
	return ticket, nil
}

// UpdateStatus mengubah status satu booking tenant businessID dalam
// transaksi row lock (docs/database.md §6.1). validate dipanggil service
// untuk menegakkan state machine atas status terkini di bawah lock,
// sehingga dua update bersamaan tidak bisa lolos dua-duanya. Booking
// tidak ada atau milik tenant lain menghasilkan domain.ErrNotFound.
func (r *BookingRepository) UpdateStatus(
	ctx context.Context, businessID, bookingID string,
	newStatus domain.BookingStatus,
	validate func(current domain.Booking) error,
) (domain.Booking, error) {
	var updated domain.Booking
	err := database.WithinTx(ctx, r.pool, func(tx pgx.Tx) error {
		current, err := scanBooking(tx.QueryRow(ctx, `
			SELECT `+bookingColumns+bookingFromJoin+`
			WHERE b.id = $1 AND b.business_id = $2
			FOR UPDATE OF b`, bookingID, businessID))
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("load booking for status update: %w", err)
		}
		if validate != nil {
			if err := validate(current); err != nil {
				return err
			}
		}
		booking, err := scanBooking(tx.QueryRow(ctx, `
			WITH updated AS (
				UPDATE bookings SET status = $3, updated_at = NOW()
				WHERE id = $1 AND business_id = $2
				RETURNING *
			)
			SELECT `+bookingColumns+`
			FROM updated b
			JOIN services s ON s.id = b.service_id AND s.business_id = b.business_id`,
			bookingID, businessID, string(newStatus)))
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			if database.IsSQLState(err, "23P01") {
				return domain.ErrSlotConflict
			}
			return fmt.Errorf("update booking status: %w", err)
		}
		updated = booking
		return nil
	})
	if err != nil {
		return domain.Booking{}, err
	}
	return updated, nil
}
