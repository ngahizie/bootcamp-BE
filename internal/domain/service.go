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
	// TotalTables adalah jumlah meja untuk mode table_capacity (issue #43);
	// MaxGuests kapasitas orang per meja, nil berarti tidak dibatasi.
	TotalTables int
	MaxGuests   *int
	// AvailableTables hanya terisi pada response publik/slot table_capacity:
	// total_tables dikurangi booking meja aktif. Nil untuk time_slot.
	AvailableTables *int
	CreatedAt       time.Time
	UpdatedAt       time.Time
}
