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

// Slot adalah satu kandidat jam booking dalam format "HH:MM" jam dinding
// zona waktu usaha, sesuai kontrak API §2.3. Rentangnya half-open
// [JamMulai, JamSelesai).
type Slot struct {
	JamMulai   string
	JamSelesai string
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

// Sumber booking sesuai kolom bookings.sumber (database.md §3.6).
const (
	BookingSourceOnline = "online"
	BookingSourceWalkIn = "walk_in"
)

// MaxActiveBookingsPerWADaily adalah batas anti-hoarding: satu nomor WA
// maksimal 3 booking aktif pada usaha & tanggal yang sama (prd.md §4.2).
const MaxActiveBookingsPerWADaily = 3

// Booking adalah satu baris tabel bookings yang sudah tersimpan.
// Tanggal berformat "YYYY-MM-DD" dan jam berformat "HH:MM" waktu lokal usaha.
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
	Sumber        string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// BookingCreate adalah data booking siap simpan. Jam dinyatakan dalam menit
// sejak 00:00 agar repository tidak perlu parsing ulang; jam_selesai selalu
// dihitung server dari durasi layanan.
type BookingCreate struct {
	BusinessID    string
	ServiceID     string
	Tanggal       string
	StartMinutes  int
	EndMinutes    int
	NamaPelanggan string
	NoWA          string
	Catatan       *string
}
