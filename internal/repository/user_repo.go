package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

// UserRepository membaca akun admin dari PostgreSQL dengan query terparameterisasi.
type UserRepository struct {
	pool *pgxpool.Pool
}

// NewUserRepository membuat repository user dari pool database aplikasi.
func NewUserRepository(pool *pgxpool.Pool) *UserRepository {
	return &UserRepository{pool: pool}
}

const userWithBusinessSelect = `
SELECT u.id::text, u.business_id::text, u.email, u.password_hash,
       b.id::text, b.slug, b.nama_usaha, b.alamat, b.link_gmaps
FROM users u
JOIN businesses b ON b.id = u.business_id
`

const findUserByEmailQuery = userWithBusinessSelect + "WHERE lower(u.email) = $1"

const findUserByIDAndBusinessQuery = userWithBusinessSelect + "WHERE u.id = $1 AND u.business_id = $2"

// FindByEmail mencari user beserta ringkasan usahanya berdasarkan email ternormalisasi.
// Mengembalikan domain.ErrNotFound bila email tidak terdaftar.
func (r *UserRepository) FindByEmail(ctx context.Context, email string) (domain.User, domain.BusinessSummary, error) {
	return r.queryOne(ctx, findUserByEmailQuery, email)
}

// FindByIDAndBusiness mencari user yang wajib milik businessID dari JWT terverifikasi.
// User milik tenant lain menghasilkan domain.ErrNotFound, sama seperti user tidak ada.
func (r *UserRepository) FindByIDAndBusiness(ctx context.Context, userID, businessID string) (domain.User, domain.BusinessSummary, error) {
	return r.queryOne(ctx, findUserByIDAndBusinessQuery, userID, businessID)
}

func (r *UserRepository) queryOne(ctx context.Context, query string, args ...any) (domain.User, domain.BusinessSummary, error) {
	var user domain.User
	var business domain.BusinessSummary
	err := r.pool.QueryRow(ctx, query, args...).Scan(
		&user.ID, &user.BusinessID, &user.Email, &user.PasswordHash,
		&business.ID, &business.Slug, &business.NamaUsaha, &business.Alamat, &business.LinkGmaps,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, domain.BusinessSummary{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.User{}, domain.BusinessSummary{}, fmt.Errorf("query user: %w", err)
	}
	return user, business, nil
}
