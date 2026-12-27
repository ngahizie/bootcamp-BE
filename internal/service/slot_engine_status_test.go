package service

import (
	"testing"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

func TestSlotEngine_StoreClosedHidesSlots(t *testing.T) {
	tutupBesok := "2026-12-23"
	cases := []struct {
		name     string
		status   domain.StatusToko
		tutup    *string
		wantSlot bool
	}{
		{"open menampilkan slot", domain.StatusTokoOpen, nil, true},
		{"closed tanpa tanggal", domain.StatusTokoClosed, nil, false},
		{"closed tutup besok, tanggal 2026-12-23 sudah buka", domain.StatusTokoClosed, &tutupBesok, true},
		{"closing_after_queue tanggal mendatang tetap buka", domain.StatusTokoClosingAfterQueue, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := baseSlotInput(30)
			input.Business.StatusToko = tc.status
			input.Business.TutupSampaiTanggal = tc.tutup
			result, err := ComputeSlots(input)
			if err != nil {
				t.Fatal(err)
			}
			if result.IsHoliday {
				t.Error("toko tutup bukan hari libur")
			}
			_, present := slotStarts(result)["09:00"]
			if present != tc.wantSlot {
				t.Errorf("slot 09:00 present=%v, want %v (slots=%v)", present, tc.wantSlot, result.Slots)
			}
		})
	}
}

func TestSlotEngine_ClosingAfterQueueTodayHidesSlots(t *testing.T) {
	input := baseSlotInput(30)
	input.Business.StatusToko = domain.StatusTokoClosingAfterQueue
	input.Date = "2026-12-22"
	input.Now = time.Date(2026, 12, 22, 8, 0, 0, 0, jakarta)
	result, err := ComputeSlots(input)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Slots) != 0 || result.IsHoliday {
		t.Errorf("closing_after_queue hari ini harus tanpa slot & bukan libur: %+v", result)
	}
}

func TestSlotEngine_ClosedUntilTomorrowHidesToday(t *testing.T) {
	tutup := "2026-12-23"
	input := baseSlotInput(30)
	input.Business.StatusToko = domain.StatusTokoClosed
	input.Business.TutupSampaiTanggal = &tutup
	input.Date = "2026-12-22"
	input.Now = time.Date(2026, 12, 22, 8, 0, 0, 0, jakarta)
	result, err := ComputeSlots(input)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Slots) != 0 {
		t.Errorf("closed sampai 2026-12-23 harus tanpa slot pada 2026-12-22: %v", result.Slots)
	}

	input.Date = "2026-12-23"
	input.Now = time.Date(2026, 12, 22, 8, 0, 0, 0, jakarta)
	result, err = ComputeSlots(input)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Slots) == 0 {
		t.Error("closed sampai 2026-12-23 harus membuka slot mulai 2026-12-23")
	}
}

// TestSlotEngine_ClosingAfterQueueExpiresTomorrow membuktikan closing_after_queue
// dengan tutup_sampai_tanggal = besok (close_finish_queue) menolak slot hari
// ini dan menawarkan slot lagi mulai besok (review PR #39).
func TestSlotEngine_ClosingAfterQueueExpiresTomorrow(t *testing.T) {
	tutupBesok := "2026-12-23"
	input := baseSlotInput(30)
	input.Business.StatusToko = domain.StatusTokoClosingAfterQueue
	input.Business.TutupSampaiTanggal = &tutupBesok
	input.Date = "2026-12-22"
	input.Now = time.Date(2026, 12, 22, 8, 0, 0, 0, jakarta)
	result, err := ComputeSlots(input)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Slots) != 0 || result.IsHoliday {
		t.Errorf("closing_after_queue bertutup besok harus tanpa slot hari ini: %+v", result)
	}

	input.Date = "2026-12-23"
	result, err = ComputeSlots(input)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Slots) == 0 {
		t.Error("closing_after_queue bertutup 2026-12-23 harus menawarkan slot mulai 2026-12-23")
	}
}
