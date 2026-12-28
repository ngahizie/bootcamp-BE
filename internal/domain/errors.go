package domain

import "errors"

// ErrNotFound dikembalikan saat resource tidak ada atau milik tenant lain.
// Keduanya sengaja tidak dibedakan untuk mencegah enumerasi lintas tenant.
var ErrNotFound = errors.New("not found")

// ErrServiceInactive dikembalikan saat layanan ada dan milik usaha yang
// dirujuk, tetapi is_active=false. Handler memetakannya menjadi
// 400 SERVICE_INACTIVE sesuai kontrak API.
var ErrServiceInactive = errors.New("service inactive")

// ErrStoreClosed dikembalikan saat usaha berstatus tutup (closed atau
// closing_after_queue untuk tanggal hari ini) sehingga tidak menerima
// booking baru (issue #35). Handler memetakannya menjadi 400 STORE_CLOSED.
var ErrStoreClosed = errors.New("store closed")

// ErrOutsideOperationalHours dikembalikan saat tanggal/jam booking berada
// di hari libur, tanggal lampau, di luar jam operasional, memotong jam
// istirahat, tidak sejajar granularitas slot, atau melanggar buffer hari
// ini. Handler memetakannya menjadi 400 OUTSIDE_OPERATIONAL_HOURS.
var ErrOutsideOperationalHours = errors.New("outside operational hours")

// ErrSlotConflict dikembalikan saat slot beririsan dengan booking aktif
// lain, termasuk dari exclusion constraint database (23P01). Handler
// memetakannya menjadi 409 SLOT_ALREADY_BOOKED.
var ErrSlotConflict = errors.New("slot already booked")

// ErrTablesFull dikembalikan saat seluruh meja layanan table_capacity
// sedang terpakai booking aktif (issue #43). Handler memetakannya menjadi
// 409 TABLES_FULL.
var ErrTablesFull = errors.New("tables full")

// ErrBookingLimit dikembalikan saat nomor WA yang sama sudah memiliki 3
// booking aktif pada usaha dan tanggal yang sama (anti-hoarding).
// Handler memetakannya menjadi 429 RATE_LIMITED.
var ErrBookingLimit = errors.New("booking limit reached")

// ErrInvalidStatusTransition dikembalikan saat perubahan status booking
// melanggar state machine prd.md §4.5. Handler memetakannya menjadi
// 400 INVALID_STATUS_TRANSITION.
var ErrInvalidStatusTransition = errors.New("invalid status transition")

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

// ErrConflict dikembalikan saat nilai unik (email/telepon pelanggan) sudah
// dipakai akun lain. Handler memetakannya menjadi 409 CONFLICT generik agar
// tidak membocorkan field mana yang bertabrakan. Khusus register publik,
// service menelan error ini menjadi respons 202 generik anti-enumerasi
// (issue #63); 409 tersisa untuk jalur terautentikasi/terverifikasi
// (PATCH /me, linking Google subject lain).
var ErrConflict = errors.New("conflict")

// ErrGoogleNotConfigured dikembalikan saat login Google dipakai tetapi
// GOOGLE_CLIENT_ID/SECRET belum dikonfigurasi. Handler: 503.
var ErrGoogleNotConfigured = errors.New("google oauth not configured")
