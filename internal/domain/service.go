package domain

import "time"

// Service adalah layanan yang dapat dibooking pada satu usaha.
// Harga adalah integer rupiah; layanan nonaktif (IsActive=false) disembunyikan
// dari publik tanpa menghapus riwayat booking yang merujuknya (soft disable).
type Service struct {
	ID          string
	BusinessID  string
	NamaLayanan string
	Harga       int64
	DurasiMenit int
	IsActive    bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}
