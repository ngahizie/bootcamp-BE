package domain

import "testing"

func TestBusinessRejectsNewBooking(t *testing.T) {
	tutup := "2026-12-29"
	cases := []struct {
		name  string
		store Business
		date  string
		today string
		want  bool
	}{
		{"open selalu menerima", Business{StatusToko: StatusTokoOpen}, "2026-12-27", "2026-12-27", false},
		{"status kosong dianggap open", Business{}, "2026-12-27", "2026-12-27", false},
		{"closing_after_queue tolak hari ini", Business{StatusToko: StatusTokoClosingAfterQueue}, "2026-12-27", "2026-12-27", true},
		{"closing_after_queue tolak tanggal lampau", Business{StatusToko: StatusTokoClosingAfterQueue}, "2026-12-26", "2026-12-27", true},
		{"closing_after_queue terima besok", Business{StatusToko: StatusTokoClosingAfterQueue}, "2026-12-28", "2026-12-27", false},
		{"closing_after_queue + tutup besok tolak hari ini", Business{StatusToko: StatusTokoClosingAfterQueue, TutupSampaiTanggal: &tutup}, "2026-12-27", "2026-12-27", true},
		{"closing_after_queue + tutup besok tolak 28", Business{StatusToko: StatusTokoClosingAfterQueue, TutupSampaiTanggal: &tutup}, "2026-12-28", "2026-12-27", true},
		{"closing_after_queue + tutup besok terima 29", Business{StatusToko: StatusTokoClosingAfterQueue, TutupSampaiTanggal: &tutup}, "2026-12-29", "2026-12-27", false},
		{"closing_after_queue kedaluwarsa: hari ini = tutup_sampai", Business{StatusToko: StatusTokoClosingAfterQueue, TutupSampaiTanggal: &tutup}, "2026-12-29", "2026-12-29", false},
		{"closing_after_queue kedaluwarsa: terima booking hari ini", Business{StatusToko: StatusTokoClosingAfterQueue, TutupSampaiTanggal: &tutup}, "2026-12-29", "2026-12-30", false},
		{"closed tanpa tanggal tolak semua", Business{StatusToko: StatusTokoClosed}, "2027-01-10", "2026-12-27", true},
		{"closed string kosong tolak semua", Business{StatusToko: StatusTokoClosed, TutupSampaiTanggal: new(string)}, "2027-01-10", "2026-12-27", true},
		{"closed tolak sebelum tutup_sampai", Business{StatusToko: StatusTokoClosed, TutupSampaiTanggal: &tutup}, "2026-12-28", "2026-12-27", true},
		{"closed tolak hari ini bila tutup besok", Business{StatusToko: StatusTokoClosed, TutupSampaiTanggal: &tutup}, "2026-12-27", "2026-12-27", true},
		{"closed terima tepat di tutup_sampai", Business{StatusToko: StatusTokoClosed, TutupSampaiTanggal: &tutup}, "2026-12-29", "2026-12-27", false},
		{"closed terima setelah tutup_sampai", Business{StatusToko: StatusTokoClosed, TutupSampaiTanggal: &tutup}, "2026-12-30", "2026-12-27", false},
		{"closed tetap tolak tanggal lampau", Business{StatusToko: StatusTokoClosed, TutupSampaiTanggal: &tutup}, "2026-12-26", "2026-12-27", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.store.RejectsNewBooking(tc.date, tc.today); got != tc.want {
				t.Errorf("RejectsNewBooking(%s, %s) = %v, want %v", tc.date, tc.today, got, tc.want)
			}
		})
	}
}
