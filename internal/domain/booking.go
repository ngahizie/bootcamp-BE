package domain

import (
	"fmt"
	"time"
)

// BookingStatus adalah status booking sesuai kontrak API dan kolom
// bookings.status. Nilai string-nya Bahasa Indonesia karena itulah yang
// tampil di API dan tersimpan di database.
type BookingStatus string

// Status booking yang dikenal sistem (prd.md §4.5).
const (
	BookingStatusPending   BookingStatus = "menunggu"
	BookingStatusInService BookingStatus = "sedang_dilayani"
	BookingStatusCompleted BookingStatus = "selesai"
	BookingStatusCancelled BookingStatus = "batal"
)

// LocksSlot melaporkan apakah status ini mengunci slot dari booking lain.
// Hanya menunggu dan sedang_dilayani yang mengunci (prd.md §4.1); selesai
// dan batal membuka kembali slotnya.
func (s BookingStatus) LocksSlot() bool {
	return s == BookingStatusPending || s == BookingStatusInService
}

// ValidBookingTransition melaporkan apakah perubahan status dari -> to
// diizinkan state machine prd.md §4.5. Status terminal (selesai, batal)
// tidak dapat diubah lagi, termasuk ke status yang sama.
func ValidBookingTransition(from, to BookingStatus) bool {
	switch from {
	case BookingStatusPending:
		return to == BookingStatusInService || to == BookingStatusCancelled
	case BookingStatusInService:
		return to == BookingStatusCompleted || to == BookingStatusCancelled
	default:
		return false
	}
}

// BookingMode adalah cara usaha menjual ketersediaan (issue #43).
// restaurant-cafe memakai table_capacity (jumlah meja), kategori lain
// memakai time_slot (satu booking aktif per rentang waktu).
type BookingMode string

// Mode booking yang dikenal sistem.
const (
	BookingModeTimeSlot      BookingMode = "time_slot"
	BookingModeTableCapacity BookingMode = "table_capacity"
)

// CancelReason adalah alasan pembatalan booking (issue #43). Nilai string
// mengikuti kolom bookings.cancel_reason.
type CancelReason string

// Alasan pembatalan yang dikenal sistem.
const (
	CancelReasonCustomer    CancelReason = "customer_cancel"
	CancelReasonOwner       CancelReason = "owner_cancel"
	CancelReasonAutoExpired CancelReason = "auto_expired_15m"
	CancelReasonStoreClosed CancelReason = "store_closed"
)

// BookingSource adalah sumber booking sesuai kolom bookings.sumber.
type BookingSource string

// Sumber booking yang dikenal sistem.
const (
	BookingSourceOnline BookingSource = "online"
	BookingSourceWalkIn BookingSource = "walk_in"
)

// Booking adalah satu pemesanan layanan pada satu usaha. Tanggal dan jam
// adalah string kalender/jam dinding zona waktu usaha sesuai kontrak API;
// jam_selesai selalu hasil hitung server dari durasi layanan. NoWA nil
// hanya untuk walk-in tanpa nomor; Catatan nil berarti tidak ada catatan.
// Service adalah data layanan saat ini (nama/harga mengikuti layanan,
// lihat OD-02), bukan snapshot saat booking dibuat.
type Booking struct {
	ID            string
	BusinessID    string
	ServiceID     string
	KodeBooking   string
	NamaPelanggan string
	NoWA          *string
	Catatan       *string
	Tanggal       string
	JamMulai      string
	JamSelesai    string
	Status        BookingStatus
	Sumber        BookingSource
	BookingMode   BookingMode
	JumlahTamu    *int
	ExpiresAt     *time.Time
	CancelReason  *CancelReason
	Service       Service
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// BookingSummary adalah hitungan booking satu usaha pada satu tanggal per
// status, untuk dashboard antrean admin (api-contract.md §4.1). Summary
// selalu menghitung seluruh booking tanggal itu, tidak terfilter status.
type BookingSummary struct {
	Total          int
	Menunggu       int
	SedangDilayani int
	Selesai        int
	Batal          int
}

// PublicBusinessInfo adalah field usaha yang boleh tampil di tiket publik
// (api-contract.md §2.5). Sengaja tidak memuat pengaturan jam/libur, nomor
// WA usaha, atau data admin lain.
type PublicBusinessInfo struct {
	Slug      string
	NamaUsaha string
	Alamat    string
	LinkGmaps *string
}

// BookingTicket adalah data tiket publik: booking beserta layanan saat ini,
// informasi usaha publik, dan estimasi antrean 1-based. EstimasiAntreanKe
// nil untuk status terminal (selesai/batal).
type BookingTicket struct {
	Booking           Booking
	Business          PublicBusinessInfo
	EstimasiAntreanKe *int
}

// Slot adalah satu kandidat jam booking dalam format "HH:MM" jam dinding
// zona waktu usaha, sesuai kontrak API §2.3. Rentangnya half-open
// [JamMulai, JamSelesai).
type Slot struct {
	JamMulai   string
	JamSelesai string
	// AvailableTables hanya terisi mode table_capacity: sisa meja yang
	// beririsan dengan jendela kedatangan slot ini (issue #43).
	AvailableTables *int
}

// BookedInterval adalah rentang jam satu booking yang sudah tersimpan,
// dinyatakan dalam menit sejak 00:00 jam dinding usaha agar slot engine
// dapat bekerja murni tanpa parsing berulang. Status ikut dibawa agar
// engine sendiri yang memutuskan status pengunci (pertahanan berlapis di
// atas filter query repository).
type BookedInterval struct {
	StartMinutes int
	EndMinutes   int
	Status       BookingStatus
}

// FormatMinutes mengubah menit sejak 00:00 menjadi "HH:MM".
// Nilai di luar satu hari tetap diformat apa adanya (mis. 1440 -> "24:00")
// agar pemanggil yang memvalidasi rentang, bukan fungsi format ini.
func FormatMinutes(minutes int) string {
	return fmt.Sprintf("%02d:%02d", minutes/60, minutes%60)
}

// CustomerBooking adalah baris riwayat reservasi milik pelanggan login
// (issue #28). Sengaja tanpa no_wa/catatan agar response riwayat tidak
// membawa PII yang tidak dibutuhkan tab Aktivitas.
type CustomerBooking struct {
	ID           string
	KodeBooking  string
	BusinessSlug string
	NamaUsaha    string
	NamaLayanan  string
	Status       BookingStatus
	Tanggal      string
	JamMulai     string
	JamSelesai   string
	BookingMode  BookingMode
	JumlahTamu   *int
	ExpiresAt    *time.Time
	CancelReason *CancelReason
	CreatedAt    time.Time
}
