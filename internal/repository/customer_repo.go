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
