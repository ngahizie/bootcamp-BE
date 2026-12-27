package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

// ServiceRepository mengelola layanan usaha di PostgreSQL.
// Semua query admin ter-scope business_id dari JWT; layanan tenant lain
// menghasilkan domain.ErrNotFound yang sama seperti layanan tidak ada.
// Tidak ada hard delete: penonaktifan memakai is_active=false (ADR-006).
type ServiceRepository struct {
	pool *pgxpool.Pool
}

// NewServiceRepository membuat repository layanan dari pool database aplikasi.
func NewServiceRepository(pool *pgxpool.Pool) *ServiceRepository {
	return &ServiceRepository{pool: pool}
}

const serviceColumns = `id::text, business_id::text, nama_layanan, harga,
	durasi_menit, is_active, total_tables, max_guests, created_at, updated_at`

// ListByBusiness mengambil layanan satu usaha urut created_at, id.
// activeOnly=true hanya mengembalikan layanan aktif (untuk endpoint publik);
// false mengembalikan semua termasuk nonaktif (untuk admin).
func (r *ServiceRepository) ListByBusiness(ctx context.Context, businessID string, activeOnly bool) ([]domain.Service, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+serviceColumns+`
		FROM services
		WHERE business_id = $1 AND (NOT $2 OR is_active)
		ORDER BY created_at ASC, id ASC`, businessID, activeOnly)
	if err != nil {
		return nil, fmt.Errorf("list services: %w", err)
	}
	defer rows.Close()

	services := []domain.Service{}
	for rows.Next() {
		service, err := scanService(rows)
		if err != nil {
			return nil, fmt.Errorf("scan service: %w", err)
		}
		services = append(services, service)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate services: %w", err)
	}
	return services, nil
}

// GetByIDAndBusiness mengambil satu layanan yang wajib milik businessID.
// Layanan tenant lain menghasilkan domain.ErrNotFound.
func (r *ServiceRepository) GetByIDAndBusiness(ctx context.Context, serviceID, businessID string) (domain.Service, error) {
	service, err := scanService(r.pool.QueryRow(ctx, `
		SELECT `+serviceColumns+` FROM services
		WHERE id = $1 AND business_id = $2`, serviceID, businessID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Service{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Service{}, fmt.Errorf("query service: %w", err)
	}
	return service, nil
}

// Create menyisipkan layanan baru untuk businessID pada struct service dan
// mengembalikan baris tersimpan beserta ID dan timestamp dari database.
func (r *ServiceRepository) Create(ctx context.Context, service domain.Service) (domain.Service, error) {
	if service.TotalTables == 0 {
		service.TotalTables = 1
	}
	created, err := scanService(r.pool.QueryRow(ctx, `
		INSERT INTO services (business_id, nama_layanan, harga, durasi_menit, is_active,
		                      total_tables, max_guests)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING `+serviceColumns,
		service.BusinessID, service.NamaLayanan, service.Harga,
		service.DurasiMenit, service.IsActive, service.TotalTables,
		service.MaxGuests))
	if err != nil {
		return domain.Service{}, fmt.Errorf("create service: %w", err)
	}
	return created, nil
}

// Update mengganti seluruh field layanan yang wajib milik businessID-nya.
// Layanan tenant lain tidak berubah dan menghasilkan domain.ErrNotFound.
func (r *ServiceRepository) Update(ctx context.Context, service domain.Service) (domain.Service, error) {
	if service.TotalTables == 0 {
		service.TotalTables = 1
	}
	updated, err := scanService(r.pool.QueryRow(ctx, `
		UPDATE services
		SET nama_layanan = $3, harga = $4, durasi_menit = $5, is_active = $6,
		    total_tables = $7, max_guests = $8, updated_at = NOW()
		WHERE id = $1 AND business_id = $2
		RETURNING `+serviceColumns,
		service.ID, service.BusinessID, service.NamaLayanan, service.Harga,
		service.DurasiMenit, service.IsActive, service.TotalTables,
		service.MaxGuests))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Service{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Service{}, fmt.Errorf("update service: %w", err)
	}
	return updated, nil
}

// ToggleActive membalikkan is_active secara atomik untuk layanan milik
// businessID. Layanan tenant lain tidak berubah dan menghasilkan
// domain.ErrNotFound.
func (r *ServiceRepository) ToggleActive(ctx context.Context, serviceID, businessID string) (domain.Service, error) {
	updated, err := scanService(r.pool.QueryRow(ctx, `
		UPDATE services
		SET is_active = NOT is_active, updated_at = NOW()
		WHERE id = $1 AND business_id = $2
		RETURNING `+serviceColumns, serviceID, businessID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Service{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Service{}, fmt.Errorf("toggle service: %w", err)
	}
	return updated, nil
}

// ExpireOverdueBookingsForBusiness menjalankan lazy auto-cancel satu
// tenant sekali sebelum profil publik menghitung sisa meja per layanan.
func (r *ServiceRepository) ExpireOverdueBookingsForBusiness(
	ctx context.Context, businessID string,
) error {
	_, err := expireOverdueBookings(ctx, r.pool, &businessID)
	return err
}

// CountActiveTableBookings menghitung meja terpakai satu layanan
// table_capacity yang beririsan dengan jendela [startMinutes,endMinutes)
// pada satu tanggal. Pemanggil wajib lazy auto-cancel lebih dulu, sekali
// untuk seluruh layanan (issue #43).
func (r *ServiceRepository) CountActiveTableBookings(
	ctx context.Context, businessID, serviceID, date string, startMinutes, endMinutes int,
) (int, error) {
	var count int
	err := r.pool.QueryRow(ctx,
		`SELECT count(*) FROM bookings WHERE `+tableOverlapCondition,
		businessID, serviceID, date, startMinutes, endMinutes).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count active table bookings: %w", err)
	}
	return count, nil
}

func scanService(row pgx.Row) (domain.Service, error) {
	var service domain.Service
	err := row.Scan(
		&service.ID, &service.BusinessID, &service.NamaLayanan, &service.Harga,
		&service.DurasiMenit, &service.IsActive, &service.TotalTables,
		&service.MaxGuests, &service.CreatedAt, &service.UpdatedAt,
	)
	if err != nil {
		return domain.Service{}, err
	}
	return service, nil
}
