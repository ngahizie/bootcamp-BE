package domain

import "errors"

// ErrNotFound dikembalikan saat resource tidak ada atau milik tenant lain.
// Keduanya sengaja tidak dibedakan untuk mencegah enumerasi lintas tenant.
var ErrNotFound = errors.New("not found")

// ErrInvalidCredentials dikembalikan untuk email tidak dikenal maupun password salah.
// Pesan ke client wajib generik agar tidak membocorkan keberadaan akun.
var ErrInvalidCredentials = errors.New("invalid credentials")

// ValidationError menandai input yang melanggar aturan validasi domain.
// Details memetakan nama field kontrak API ke pesan aman untuk client;
// handler menerjemahkannya menjadi 400 VALIDATION_ERROR.
type ValidationError struct {
	Details map[string]string
}

// Error mengembalikan pesan generik; detail per field ada di Details.
func (e *ValidationError) Error() string {
	return "validation error"
}
