package domain

import "time"

// Customer adalah akun pelanggan publik (issue #33), terpisah dari User admin.
// PasswordHash dan GoogleSub tidak pernah keluar ke response API.
type Customer struct {
	ID                     string
	Nama                   string
	Email                  string
	Telepon                *string
	Kota                   string
	PasswordHash           *string
	Provider               string
	GoogleSub              *string
	NeedsProfileCompletion bool
	CreatedAt              time.Time
	UpdatedAt              time.Time
}
