package domain

import "errors"

// ErrNotFound dikembalikan saat resource tidak ada atau milik tenant lain.
// Keduanya sengaja tidak dibedakan untuk mencegah enumerasi lintas tenant.
var ErrNotFound = errors.New("not found")

// ErrInvalidCredentials dikembalikan untuk email tidak dikenal maupun password salah.
// Pesan ke client wajib generik agar tidak membocorkan keberadaan akun.
var ErrInvalidCredentials = errors.New("invalid credentials")
