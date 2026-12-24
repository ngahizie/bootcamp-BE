package service

import (
	"testing"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

var jakarta = mustLocation("Asia/Jakarta")

func mustLocation(name string) *time.Location {
	location, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return location
}

func slotStrPtr(value string) *string { return &value }

// testSlotBusiness: buka 09:00-20:00, istirahat 12:00-13:00, libur rutin
// Senin (1), libur khusus 2026-12-25 (Jumat).
func testSlotBusiness() domain.Business {
	return domain.Business{
		ID:                  "11111111-1111-1111-1111-111111111111",
		Slug:                "usaha-a",
		JamBuka:             "09:00",
		JamTutup:            "20:00",
		JamIstirahatMulai:   slotStrPtr("12:00"),
		JamIstirahatSelesai: slotStrPtr("13:00"),
		HariLiburRutin:      []int{1},
		TanggalLiburKhusus:  []string{"2026-12-25"},
		Timezone:            "Asia/Jakarta",
	}
}

// baseSlotInput: Rabu 2026-12-23, now sehari sebelumnya agar buffer tidak
// ikut campur kecuali pada tes buffer itu sendiri.
func baseSlotInput(duration int) SlotEngineInput {
	return SlotEngineInput{
		Business:               testSlotBusiness(),
		ServiceDurationMinutes: duration,
		Date:                   "2026-12-23",
		Now:                    time.Date(2026, 12, 22, 8, 0, 0, 0, jakarta),
		GranularityMinutes:     15,
		BufferMinutes:          15,
	}
}

func slotStarts(result SlotEngineResult) map[string]string {
	starts := make(map[string]string, len(result.Slots))
	for _, slot := range result.Slots {
		starts[slot.JamMulai] = slot.JamSelesai
	}
	return starts
}

func assertSlot(t *testing.T, result SlotEngineResult, start string, wantPresent bool) {
	t.Helper()
	_, present := slotStarts(result)[start]
	if present != wantPresent {
		t.Errorf("slot %s present=%v, want %v (slots=%v)", start, present, wantPresent, result.Slots)
	}
}

func TestSlotEngine_OverlapHalfOpen30(t *testing.T) {
	input := baseSlotInput(30)
	input.Bookings = []domain.BookedInterval{
		{StartMinutes: 10 * 60, EndMinutes: 10*60 + 30, Status: domain.BookingStatusPending},
	}
	result, err := ComputeSlots(input)
	if err != nil {
		t.Fatal(err)
	}
	assertSlot(t, result, "09:30", true)  // selesai tepat saat booking mulai
	assertSlot(t, result, "10:00", false) // bentrok penuh
	assertSlot(t, result, "10:30", true)  // mulai tepat saat booking selesai
}

func TestSlotEngine_OverlapHalfOpen45(t *testing.T) {
	input := baseSlotInput(45)
	input.Bookings = []domain.BookedInterval{
		{StartMinutes: 10 * 60, EndMinutes: 10*60 + 30, Status: domain.BookingStatusInService},
	}
	result, err := ComputeSlots(input)
	if err != nil {
		t.Fatal(err)
	}
	assertSlot(t, result, "09:30", false) // 09:30-10:15 beririsan 15 menit
	assertSlot(t, result, "09:00", true)  // 09:00-09:45 bebas
	assertSlot(t, result, "10:30", true)  // 10:30-11:15 bebas
	if end := slotStarts(result)["10:30"]; end != "11:15" {
		t.Errorf("slot 10:30 selesai %s, want 11:15", end)
	}
}

func TestSlotEngine_GranularityAndClosingBoundary(t *testing.T) {
	result, err := ComputeSlots(baseSlotInput(45))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Slots) == 0 || result.Slots[0].JamMulai != "09:00" {
		t.Fatalf("slot pertama = %v, want mulai 09:00", result.Slots)
	}
	assertSlot(t, result, "09:15", true)  // langkah 15 menit
	assertSlot(t, result, "19:15", true)  // 19:15-20:00 tepat tutup
	assertSlot(t, result, "19:30", false) // 19:30-20:15 melewati tutup
}

func TestSlotEngine_BreakOverlap(t *testing.T) {
	result60, err := ComputeSlots(baseSlotInput(60))
	if err != nil {
		t.Fatal(err)
	}
	assertSlot(t, result60, "11:30", false) // 11:30-12:30 memotong istirahat
	assertSlot(t, result60, "11:00", true)  // 11:00-12:00 tepat sebelum istirahat
	assertSlot(t, result60, "13:00", true)  // tepat sesudah istirahat

	result30, err := ComputeSlots(baseSlotInput(30))
	if err != nil {
		t.Fatal(err)
	}
	assertSlot(t, result30, "11:30", true)
	assertSlot(t, result30, "11:45", false)
	assertSlot(t, result30, "12:00", false)
	assertSlot(t, result30, "13:00", true)
}

func TestSlotEngine_NoBreak(t *testing.T) {
	input := baseSlotInput(30)
	input.Business.JamIstirahatMulai = nil
	input.Business.JamIstirahatSelesai = nil
	result, err := ComputeSlots(input)
	if err != nil {
		t.Fatal(err)
	}
	assertSlot(t, result, "12:00", true)
}

func TestSlotEngine_Holidays(t *testing.T) {
	weekly := baseSlotInput(30)
	weekly.Date = "2026-12-28" // Senin
	result, err := ComputeSlots(weekly)
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsHoliday || result.HolidayReason == nil || *result.HolidayReason != HolidayReasonWeekly {
		t.Errorf("libur rutin: is_holiday=%v reason=%v", result.IsHoliday, result.HolidayReason)
	}
	if len(result.Slots) != 0 {
		t.Errorf("hari libur harus slots kosong, got %v", result.Slots)
	}

	special := baseSlotInput(30)
	special.Date = "2026-12-25" // Jumat, libur khusus
	result, err = ComputeSlots(special)
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsHoliday || result.HolidayReason == nil || *result.HolidayReason != HolidayReasonSpecial {
		t.Errorf("libur khusus: is_holiday=%v reason=%v", result.IsHoliday, result.HolidayReason)
	}
	if len(result.Slots) != 0 {
		t.Errorf("hari libur harus slots kosong, got %v", result.Slots)
	}

	normal, err := ComputeSlots(baseSlotInput(30))
	if err != nil {
		t.Fatal(err)
	}
	if normal.IsHoliday || normal.HolidayReason != nil || len(normal.Slots) == 0 {
		t.Errorf("hari biasa: is_holiday=%v reason=%v slots=%d", normal.IsHoliday, normal.HolidayReason, len(normal.Slots))
	}
}

func TestSlotEngine_BufferToday(t *testing.T) {
	input := baseSlotInput(30)
	input.Now = time.Date(2026, 12, 23, 9, 20, 0, 0, jakarta) // threshold 09:35
	result, err := ComputeSlots(input)
	if err != nil {
		t.Fatal(err)
	}
	assertSlot(t, result, "09:30", false)
	assertSlot(t, result, "09:45", true)
	assertSlot(t, result, "10:00", true)

	// Besok tidak kena buffer: 09:00 tetap tampil.
	tomorrow := baseSlotInput(30)
	tomorrow.Date = "2026-12-24"
	tomorrow.Now = input.Now
	result, err = ComputeSlots(tomorrow)
	if err != nil {
		t.Fatal(err)
	}
	assertSlot(t, result, "09:00", true)
}

func TestSlotEngine_BufferExactBoundary(t *testing.T) {
	// now 09:15 + buffer 15 = threshold tepat 09:30 -> slot 09:30 tampil.
	input := baseSlotInput(30)
	input.Now = time.Date(2026, 12, 23, 9, 15, 0, 0, jakarta)
	result, err := ComputeSlots(input)
	if err != nil {
		t.Fatal(err)
	}
	assertSlot(t, result, "09:30", true)
	assertSlot(t, result, "09:15", false)

	// Satu detik lewat batas: threshold 09:30:01 -> slot 09:30 hilang.
	input.Now = time.Date(2026, 12, 23, 9, 15, 1, 0, jakarta)
	result, err = ComputeSlots(input)
	if err != nil {
		t.Fatal(err)
	}
	assertSlot(t, result, "09:30", false)
	assertSlot(t, result, "09:45", true)
}

func TestSlotEngine_PastDate(t *testing.T) {
	input := baseSlotInput(30)
	input.Date = "2026-12-22" // Selasa, kemarin menurut now
	input.Now = time.Date(2026, 12, 23, 8, 0, 0, 0, jakarta)
	result, err := ComputeSlots(input)
	if err != nil {
		t.Fatal(err)
	}
	if result.IsHoliday {
		t.Error("tanggal lampau bukan hari libur")
	}
	if result.Slots == nil || len(result.Slots) != 0 {
		t.Errorf("tanggal lampau harus slots [] non-nil, got %v", result.Slots)
	}
}

func TestSlotEngine_LockingStatuses(t *testing.T) {
	for _, status := range []domain.BookingStatus{
		domain.BookingStatusPending, domain.BookingStatusInService,
	} {
		input := baseSlotInput(30)
		input.Bookings = []domain.BookedInterval{
			{StartMinutes: 10 * 60, EndMinutes: 10*60 + 30, Status: status},
		}
		result, err := ComputeSlots(input)
		if err != nil {
			t.Fatal(err)
		}
		assertSlot(t, result, "10:00", false)
	}
	for _, status := range []domain.BookingStatus{
		domain.BookingStatusCancelled, domain.BookingStatusCompleted,
	} {
		input := baseSlotInput(30)
		input.Bookings = []domain.BookedInterval{
			{StartMinutes: 10 * 60, EndMinutes: 10*60 + 30, Status: status},
		}
		result, err := ComputeSlots(input)
		if err != nil {
			t.Fatal(err)
		}
		assertSlot(t, result, "10:00", true)
	}
}

func TestSlotEngine_InvalidInput(t *testing.T) {
	cases := map[string]func(*SlotEngineInput){
		"durasi nol":       func(i *SlotEngineInput) { i.ServiceDurationMinutes = 0 },
		"granularitas nol": func(i *SlotEngineInput) { i.GranularityMinutes = 0 },
		"buffer negatif":   func(i *SlotEngineInput) { i.BufferMinutes = -1 },
		"tanggal invalid":  func(i *SlotEngineInput) { i.Date = "23-12-2026" },
		"tanggal mustahil": func(i *SlotEngineInput) { i.Date = "2026-02-30" },
		"jam buka invalid": func(i *SlotEngineInput) { i.Business.JamBuka = "9:00" },
		"tutup sebelum buka": func(i *SlotEngineInput) {
			i.Business.JamBuka, i.Business.JamTutup = "20:00", "09:00"
		},
		"istirahat setengah": func(i *SlotEngineInput) { i.Business.JamIstirahatSelesai = nil },
		"timezone invalid":   func(i *SlotEngineInput) { i.Business.Timezone = "Bukan/Zona" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			input := baseSlotInput(30)
			mutate(&input)
			if _, err := ComputeSlots(input); err == nil {
				t.Errorf("ComputeSlots(%s) harus error", name)
			}
		})
	}
}
