package domain

import "time"

// StatusToko adalah status buka/tutup usaha pada kolom businesses.status_toko.
type StatusToko string

// Nilai status toko yang dikenal sistem (issue #35).
const (
	// StatusTokoOpen: toko buka normal.
	StatusTokoOpen StatusToko = "open"
	// StatusTokoClosingAfterQueue: antrean aktif tetap dilayani, tetapi
	// booking baru untuk hari ini ditolak.
	StatusTokoClosingAfterQueue StatusToko = "closing_after_queue"
	// StatusTokoClosed: toko tutup; bila TutupSampaiTanggal terisi, toko
	// menerima booking lagi mulai tanggal tersebut.
	StatusTokoClosed StatusToko = "closed"
)

// Business adalah profil dan pengaturan operasional satu usaha (tenant).
// Jam disimpan sebagai string "HH:MM" jam dinding zona waktu usaha, sesuai
// kontrak API; HariLiburRutin berisi weekday 0 (Minggu) sampai 6 (Sabtu)
// terurut unik dan TanggalLiburKhusus berisi tanggal "YYYY-MM-DD" terurut unik.
// Kedua slice tidak pernah nil pada hasil repository agar JSON menjadi [].
// GaleriFoto juga tidak pernah nil (maks 6 URL https).
type Business struct {
	ID                  string
	Slug                string
	NamaUsaha           string
	Deskripsi           string
	Alamat              string
	LinkGmaps           *string
	NoWA                string
	JamBuka             string
	JamTutup            string
	JamIstirahatMulai   *string
	JamIstirahatSelesai *string
	// JamSlotTerblokir adalah jeda tambahan "HH:MM-HH:MM" terurut, dari
	// tabel business_break_windows (issue #34). Nil pada masukan
	// UpdateSettings berarti pertahankan jeda lama; hasil repository
	// selalu non-nil agar JSON menjadi [].
	JamSlotTerblokir     []string
	HariLiburRutin       []int
	TanggalLiburKhusus   []string
	EnableStaffSelection bool
	Category             *string
	BookingMode          BookingMode
	Timezone             string
	FotoUtama            *string
	GaleriFoto           []string
	StatusToko           StatusToko
	TutupSampaiTanggal   *string
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// RejectsNewBooking melaporkan apakah usaha menolak booking baru untuk
// tanggal target "YYYY-MM-DD" relatif terhadap hari ini "YYYY-MM-DD" menurut
// zona waktu usaha (issue #35):
//   - open: tidak pernah menolak;
//   - closing_after_queue: menolak booking baru hari ini (tanggal <= hari ini);
//   - closed: menolak sampai TutupSampaiTanggal (inklusif sebelum tanggal itu);
//     tanpa TutupSampaiTanggal berarti tutup tanpa batas sampai dibuka lagi.
func (b Business) RejectsNewBooking(date, today string) bool {
	switch b.StatusToko {
	case StatusTokoClosingAfterQueue:
		// closing_after_queue: tolak booking baru sampai tutup_sampai_tanggal
		// (close_finish_queue menyimpan besok sehingga kedaluwarsa otomatis);
		// tanpa tanggal, tolak booking hari ini saja.
		if b.TutupSampaiTanggal != nil && *b.TutupSampaiTanggal != "" {
			return date < *b.TutupSampaiTanggal
		}
		return date <= today
	case StatusTokoClosed:
		if b.TutupSampaiTanggal == nil || *b.TutupSampaiTanggal == "" {
			return true
		}
		return date < *b.TutupSampaiTanggal
	default:
		return false
	}
}

// BusinessStatusChange adalah parameter perubahan status toko yang dijalankan
// repository dalam satu transaksi. CancelBookingsDate dan
// DeleteSpecialHolidayDate kosong berarti langkah tersebut tidak dijalankan.
type BusinessStatusChange struct {
	BusinessID               string
	Status                   StatusToko
	TutupSampaiTanggal       *string
	CancelBookingsDate       string
	DeleteSpecialHolidayDate string
}
