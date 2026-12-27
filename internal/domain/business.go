package domain

import "time"

// Business adalah profil dan pengaturan operasional satu usaha (tenant).
// Jam disimpan sebagai string "HH:MM" jam dinding zona waktu usaha, sesuai
// kontrak API; HariLiburRutin berisi weekday 0 (Minggu) sampai 6 (Sabtu)
// terurut unik dan TanggalLiburKhusus berisi tanggal "YYYY-MM-DD" terurut unik.
// Kedua slice tidak pernah nil pada hasil repository agar JSON menjadi [].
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
	Timezone             string
	CreatedAt            time.Time
	UpdatedAt            time.Time
}
