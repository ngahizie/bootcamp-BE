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

// BusinessRepository membaca dan memperbarui profil/pengaturan usaha di PostgreSQL.
// Semua query terparameterisasi; hari libur dibaca dari tabel ternormalisasi
// business_weekly_holidays dan business_special_holidays (ADR-002).
type BusinessRepository struct {
	pool *pgxpool.Pool
}

// NewBusinessRepository membuat repository usaha dari pool database aplikasi.
func NewBusinessRepository(pool *pgxpool.Pool) *BusinessRepository {
	return &BusinessRepository{pool: pool}
}

const businessColumns = `id::text, slug, nama_usaha, deskripsi, alamat, link_gmaps, no_wa,
       to_char(jam_buka, 'HH24:MI'), to_char(jam_tutup, 'HH24:MI'),
       to_char(jam_istirahat_mulai, 'HH24:MI'),
       to_char(jam_istirahat_selesai, 'HH24:MI'),
       enable_staff_selection, category, booking_mode, timezone,
       created_at, updated_at,
       foto_utama, status_toko, tutup_sampai_tanggal::text`

const businessSelect = `SELECT ` + businessColumns + ` FROM businesses `

// GetBySlug mengambil usaha berdasarkan slug publik beserta hari liburnya.
// Mengembalikan domain.ErrNotFound bila slug tidak terdaftar.
func (r *BusinessRepository) GetBySlug(ctx context.Context, slug string) (domain.Business, error) {
	return r.getOne(ctx, businessSelect+"WHERE slug = $1", slug)
}

// GetByID mengambil usaha berdasarkan ID tenant dari JWT terverifikasi.
// Mengembalikan domain.ErrNotFound bila usaha tidak ada.
func (r *BusinessRepository) GetByID(ctx context.Context, businessID string) (domain.Business, error) {
	return r.getOne(ctx, businessSelect+"WHERE id = $1", businessID)
}

// UpdateSettings memperbarui pengaturan usaha dan mengganti seluruh set hari
// libur dalam satu transaksi atomik, lalu mengembalikan data terbaru.
// JamSlotTerblokir nil berarti jeda tambahan lama dipertahankan; non-nil
// (termasuk kosong) mengganti seluruh set business_break_windows dalam
// transaksi yang sama (issue #34).
// Slug dan timezone tidak diubah. Usaha yang tidak ada menghasilkan
// domain.ErrNotFound dan tidak ada baris yang berubah. Catatan: kolom reason
// pada libur khusus tidak ada di kontrak API, sehingga penggantian set
// mengosongkannya.
func (r *BusinessRepository) UpdateSettings(ctx context.Context, business domain.Business) (domain.Business, error) {
	var updated domain.Business
	err := database.WithinTx(ctx, r.pool, func(tx pgx.Tx) error {
		var err error
		updated, err = updateSettingsTx(ctx, tx, business)
		return err
	})
	if err != nil {
		return domain.Business{}, err
	}
	return updated, nil
}

// UpdateSettingsLocked menjalankan UpdateSettings di dalam satu transaksi
// yang mengunci baris businesses (SELECT ... FOR UPDATE) dan memuat nilai
// terbaru lebih dulu, lalu memanggil prepare(current) untuk menghasilkan data
// final. Perubahan status toko dari PATCH /admin/business/status yang commit
// di antara baca dan tulis tidak tertimpa nilai lama PUT. Error dari prepare
// (mis. *domain.ValidationError) membatalkan transaksi tanpa perubahan; usaha
// yang tidak ada menghasilkan domain.ErrNotFound.
func (r *BusinessRepository) UpdateSettingsLocked(
	ctx context.Context, businessID string,
	prepare func(current domain.Business) (domain.Business, error),
) (domain.Business, error) {
	var updated domain.Business
	err := database.WithinTx(ctx, r.pool, func(tx pgx.Tx) error {
		current, err := scanBusiness(tx.QueryRow(ctx,
			businessSelect+"WHERE id = $1 FOR UPDATE", businessID))
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock business: %w", err)
		}
		if err := loadHolidays(ctx, tx, &current); err != nil {
			return err
		}
		if err := loadPhotos(ctx, tx, &current); err != nil {
			return err
		}
		if err := loadBreakWindows(ctx, tx, &current); err != nil {
			return err
		}
		next, err := prepare(current)
		if err != nil {
			return err
		}
		updated, err = updateSettingsTx(ctx, tx, next)
		return err
	})
	if err != nil {
		return domain.Business{}, err
	}
	return updated, nil
}

func updateSettingsTx(ctx context.Context, tx pgx.Tx, business domain.Business) (domain.Business, error) {
	row := tx.QueryRow(ctx, `
		UPDATE businesses
		SET nama_usaha = $2, deskripsi = $3, alamat = $4, link_gmaps = $5,
		    no_wa = $6, jam_buka = $7::time, jam_tutup = $8::time,
		    jam_istirahat_mulai = $9::time, jam_istirahat_selesai = $10::time,
		    enable_staff_selection = $11, foto_utama = $12,
		    status_toko = $13, tutup_sampai_tanggal = $14::date, updated_at = NOW()
		WHERE id = $1
		RETURNING `+businessColumns,
		business.ID, business.NamaUsaha, business.Deskripsi, business.Alamat,
		business.LinkGmaps, business.NoWA, business.JamBuka, business.JamTutup,
		business.JamIstirahatMulai, business.JamIstirahatSelesai,
		business.EnableStaffSelection, business.FotoUtama,
		string(business.StatusToko), business.TutupSampaiTanggal,
	)
	scanned, err := scanBusiness(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Business{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Business{}, fmt.Errorf("update business: %w", err)
	}
	if err := replaceHolidays(ctx, tx, business); err != nil {
		return domain.Business{}, err
	}
	if err := replacePhotos(ctx, tx, business); err != nil {
		return domain.Business{}, err
	}
	// JamSlotTerblokir nil berarti jeda lama dipertahankan; non-nil
	// (termasuk kosong) mengganti seluruh set (issue #34).
	if business.JamSlotTerblokir != nil {
		if err := replaceBreakWindows(ctx, tx, business); err != nil {
			return domain.Business{}, err
		}
	}
	scanned.HariLiburRutin = business.HariLiburRutin
	scanned.TanggalLiburKhusus = business.TanggalLiburKhusus
	scanned.GaleriFoto = business.GaleriFoto
	if scanned.GaleriFoto == nil {
		scanned.GaleriFoto = []string{}
	}
	if err := loadBreakWindows(ctx, tx, &scanned); err != nil {
		return domain.Business{}, err
	}
	return scanned, nil
}

// UpdateBusinessStatus menerapkan perubahan status toko (issue #35) dalam
// satu transaksi: update businesses.status_toko/tutup_sampai_tanggal, bila
// diminta batalkan booking aktif (menunggu/sedang_dilayani) pada tanggal
// tertentu dan hitung jumlahnya, lalu hapus libur khusus tanggal tertentu.
// Usaha yang tidak ada menghasilkan domain.ErrNotFound tanpa perubahan.
func (r *BusinessRepository) UpdateBusinessStatus(
	ctx context.Context, change domain.BusinessStatusChange,
) (domain.Business, int, error) {
	var updated domain.Business
	cancelled := 0
	err := database.WithinTx(ctx, r.pool, func(tx pgx.Tx) error {
		scanned, err := scanBusiness(tx.QueryRow(ctx, `
			UPDATE businesses
			SET status_toko = $2, tutup_sampai_tanggal = $3::date, updated_at = NOW()
			WHERE id = $1
			RETURNING `+businessColumns,
			change.BusinessID, string(change.Status), change.TutupSampaiTanggal))
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("update business status: %w", err)
		}
		if change.CancelBookingsDate != "" {
			tag, err := tx.Exec(ctx, `
				UPDATE bookings SET status = 'batal', cancel_reason = 'store_closed', updated_at = NOW()
				WHERE business_id = $1 AND tanggal = $2::date
				  AND status IN ('menunggu', 'sedang_dilayani')`,
				change.BusinessID, change.CancelBookingsDate)
			if err != nil {
				return fmt.Errorf("cancel active bookings: %w", err)
			}
			cancelled = int(tag.RowsAffected())
		}
		if change.DeleteSpecialHolidayDate != "" {
			if _, err := tx.Exec(ctx, `
				DELETE FROM business_special_holidays
				WHERE business_id = $1 AND holiday_date = $2::date`,
				change.BusinessID, change.DeleteSpecialHolidayDate); err != nil {
				return fmt.Errorf("delete special holiday: %w", err)
			}
		}
		if err := loadHolidays(ctx, tx, &scanned); err != nil {
			return err
		}
		if err := loadPhotos(ctx, tx, &scanned); err != nil {
			return err
		}
		if err := loadBreakWindows(ctx, tx, &scanned); err != nil {
			return err
		}
		updated = scanned
		return nil
	})
	if err != nil {
		return domain.Business{}, 0, err
	}
	return updated, cancelled, nil
}

func (r *BusinessRepository) getOne(ctx context.Context, query string, arg string) (domain.Business, error) {
	business, err := scanBusiness(r.pool.QueryRow(ctx, query, arg))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Business{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Business{}, fmt.Errorf("query business: %w", err)
	}
	if err := loadHolidays(ctx, r.pool, &business); err != nil {
		return domain.Business{}, err
	}
	if err := loadPhotos(ctx, r.pool, &business); err != nil {
		return domain.Business{}, err
	}
	if err := loadBreakWindows(ctx, r.pool, &business); err != nil {
		return domain.Business{}, err
	}
	return business, nil
}

func scanBusiness(row pgx.Row) (domain.Business, error) {
	var business domain.Business
	var bookingMode, status string
	err := row.Scan(
		&business.ID, &business.Slug, &business.NamaUsaha, &business.Deskripsi,
		&business.Alamat, &business.LinkGmaps, &business.NoWA,
		&business.JamBuka, &business.JamTutup,
		&business.JamIstirahatMulai, &business.JamIstirahatSelesai,
		&business.EnableStaffSelection, &business.Category, &bookingMode,
		&business.Timezone, &business.CreatedAt, &business.UpdatedAt,
		&business.FotoUtama, &status, &business.TutupSampaiTanggal,
	)
	if err != nil {
		return domain.Business{}, err
	}
	business.BookingMode = domain.BookingMode(bookingMode)
	business.HariLiburRutin = []int{}
	business.TanggalLiburKhusus = []string{}
	business.JamSlotTerblokir = []string{}
	business.GaleriFoto = []string{}
	business.StatusToko = domain.StatusToko(status)
	if business.StatusToko == "" {
		business.StatusToko = domain.StatusTokoOpen
	}
	return business, nil
}

// loadPhotos mengisi galeri foto usaha dari tabel ternormalisasi
// business_photos, urut sort_order (1..6) sehingga urutan galeri_foto API
// stabil. Hasil tidak pernah nil.
func loadPhotos(ctx context.Context, querier database.Querier, business *domain.Business) error {
	rows, err := querier.Query(ctx, `
		SELECT url FROM business_photos
		WHERE business_id = $1 ORDER BY sort_order ASC, id ASC`, business.ID)
	if err != nil {
		return fmt.Errorf("query business photos: %w", err)
	}
	defer rows.Close()
	photos := []string{}
	for rows.Next() {
		var url string
		if err := rows.Scan(&url); err != nil {
			return fmt.Errorf("scan business photo: %w", err)
		}
		photos = append(photos, url)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate business photos: %w", err)
	}
	business.GaleriFoto = photos
	return nil
}

// replacePhotos mengganti seluruh galeri foto usaha dengan urutan
// sort_order 1..n (maks 6 sudah divalidasi service dan CHECK DB).
func replacePhotos(ctx context.Context, tx pgx.Tx, business domain.Business) error {
	if _, err := tx.Exec(ctx,
		`DELETE FROM business_photos WHERE business_id = $1`, business.ID); err != nil {
		return fmt.Errorf("delete business photos: %w", err)
	}
	for index, url := range business.GaleriFoto {
		if _, err := tx.Exec(ctx, `
			INSERT INTO business_photos (business_id, url, sort_order) VALUES ($1, $2, $3)`,
			business.ID, url, index+1); err != nil {
			return fmt.Errorf("insert business photo: %w", err)
		}
	}
	return nil
}

// loadHolidays mengisi hari libur rutin (urut weekday) dan tanggal libur
// khusus (urut tanggal) untuk usaha yang sudah terbaca.
func loadHolidays(ctx context.Context, querier database.Querier, business *domain.Business) error {
	weeklyRows, err := querier.Query(ctx, `
		SELECT weekday FROM business_weekly_holidays
		WHERE business_id = $1 ORDER BY weekday ASC`, business.ID)
	if err != nil {
		return fmt.Errorf("query weekly holidays: %w", err)
	}
	defer weeklyRows.Close()
	for weeklyRows.Next() {
		var weekday int
		if err := weeklyRows.Scan(&weekday); err != nil {
			return fmt.Errorf("scan weekly holiday: %w", err)
		}
		business.HariLiburRutin = append(business.HariLiburRutin, weekday)
	}
	if err := weeklyRows.Err(); err != nil {
		return fmt.Errorf("iterate weekly holidays: %w", err)
	}

	specialRows, err := querier.Query(ctx, `
		SELECT holiday_date::text FROM business_special_holidays
		WHERE business_id = $1 ORDER BY holiday_date ASC`, business.ID)
	if err != nil {
		return fmt.Errorf("query special holidays: %w", err)
	}
	defer specialRows.Close()
	for specialRows.Next() {
		var holidayDate string
		if err := specialRows.Scan(&holidayDate); err != nil {
			return fmt.Errorf("scan special holiday: %w", err)
		}
		business.TanggalLiburKhusus = append(business.TanggalLiburKhusus, holidayDate)
	}
	if err := specialRows.Err(); err != nil {
		return fmt.Errorf("iterate special holidays: %w", err)
	}
	return nil
}

// replaceHolidays menghapus set hari libur lama lalu menyisipkan set baru.
// Wajib dipanggil di dalam transaksi yang sama dengan update businesses agar
// penggantian bersifat atomik dan tidak menyisakan baris yang dihapus.
func replaceHolidays(ctx context.Context, tx pgx.Tx, business domain.Business) error {
	if _, err := tx.Exec(ctx,
		`DELETE FROM business_weekly_holidays WHERE business_id = $1`, business.ID); err != nil {
		return fmt.Errorf("delete weekly holidays: %w", err)
	}
	if _, err := tx.Exec(ctx,
		`DELETE FROM business_special_holidays WHERE business_id = $1`, business.ID); err != nil {
		return fmt.Errorf("delete special holidays: %w", err)
	}
	for _, weekday := range business.HariLiburRutin {
		if _, err := tx.Exec(ctx, `
			INSERT INTO business_weekly_holidays (business_id, weekday) VALUES ($1, $2)`,
			business.ID, weekday); err != nil {
			return fmt.Errorf("insert weekly holiday: %w", err)
		}
	}
	for _, holidayDate := range business.TanggalLiburKhusus {
		if _, err := tx.Exec(ctx, `
			INSERT INTO business_special_holidays (business_id, holiday_date) VALUES ($1, $2::date)`,
			business.ID, holidayDate); err != nil {
			return fmt.Errorf("insert special holiday: %w", err)
		}
	}
	return nil
}

// loadBreakWindows mengisi jeda tambahan "HH:MM-HH:MM" terurut jam mulai
// dari business_break_windows (issue #34).
func loadBreakWindows(ctx context.Context, querier database.Querier, business *domain.Business) error {
	rows, err := querier.Query(ctx, `
		SELECT to_char(jam_mulai, 'HH24:MI') || '-' || to_char(jam_selesai, 'HH24:MI')
		FROM business_break_windows
		WHERE business_id = $1 ORDER BY jam_mulai ASC, jam_selesai ASC`, business.ID)
	if err != nil {
		return fmt.Errorf("query break windows: %w", err)
	}
	defer rows.Close()
	business.JamSlotTerblokir = []string{}
	for rows.Next() {
		var window string
		if err := rows.Scan(&window); err != nil {
			return fmt.Errorf("scan break window: %w", err)
		}
		business.JamSlotTerblokir = append(business.JamSlotTerblokir, window)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate break windows: %w", err)
	}
	return nil
}

// replaceBreakWindows mengganti seluruh jeda tambahan usaha dalam transaksi
// pemanggil. Validasi format/overlap sudah dilakukan service; exclusion
// constraint DB adalah jaminan terakhir.
func replaceBreakWindows(ctx context.Context, tx pgx.Tx, business domain.Business) error {
	if _, err := tx.Exec(ctx,
		`DELETE FROM business_break_windows WHERE business_id = $1`, business.ID); err != nil {
		return fmt.Errorf("delete break windows: %w", err)
	}
	for _, window := range business.JamSlotTerblokir {
		if _, err := tx.Exec(ctx, `
			INSERT INTO business_break_windows (business_id, jam_mulai, jam_selesai)
			VALUES ($1, $2::time, $3::time)`,
			business.ID, window[:5], window[6:]); err != nil {
			return fmt.Errorf("insert break window: %w", err)
		}
	}
	return nil
}

// maxDirectoryResults adalah batas keras baris direktori publik sampai
// paginasi issue #38 selesai, agar response tidak tumbuh tanpa batas
// (pentest #15, issue #64).
const maxDirectoryResults = 500

// ListDirectory mengambil usaha untuk direktori publik (maks
// maxDirectoryResults baris) dengan filter teks (substring
// case-insensitive pada nama_usaha, deskripsi, alamat, area) dan kategori
// (exact match case-insensitive). Query terparameterisasi; pencarian
// memakai strpos sehingga karakter % atau _ dari input tidak berfungsi
// sebagai wildcard. Urutan final (rating/jarak) ditentukan service;
// repository mengembalikan urut nama_usaha, id agar deterministik. Hasil
// tidak pernah nil.
func (r *BusinessRepository) ListDirectory(
	ctx context.Context, filter domain.DirectoryFilter,
) ([]domain.DirectoryBusiness, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id::text, slug, nama_usaha, deskripsi, alamat, area, category,
		       rating::float8, starting_price, foto_utama AS image_url, lat, lng
		FROM businesses
		WHERE ($1 = ''
		       OR strpos(lower(nama_usaha), lower($1)) > 0
		       OR strpos(lower(deskripsi), lower($1)) > 0
		       OR strpos(lower(alamat), lower($1)) > 0
		       OR strpos(lower(COALESCE(area, '')), lower($1)) > 0)
		  AND ($2 = '' OR lower(category) = $2)
		ORDER BY nama_usaha ASC, id ASC
		LIMIT $3`, filter.Query, filter.Category, maxDirectoryResults)
	if err != nil {
		return nil, fmt.Errorf("list directory businesses: %w", err)
	}
	defer rows.Close()

	businesses := []domain.DirectoryBusiness{}
	for rows.Next() {
		var business domain.DirectoryBusiness
		if err := rows.Scan(
			&business.ID, &business.Slug, &business.NamaUsaha, &business.Deskripsi,
			&business.Alamat, &business.Area, &business.Category, &business.Rating,
			&business.StartingPrice, &business.ImageURL, &business.Lat, &business.Lng,
		); err != nil {
			return nil, fmt.Errorf("scan directory business: %w", err)
		}
		businesses = append(businesses, business)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate directory businesses: %w", err)
	}
	return businesses, nil
}
