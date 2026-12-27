package service

import (
	"context"
	"errors"
	"testing"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

// Issue #34: booking 09:15 durasi 13 selesai 09:28, slot berikutnya yang
// ditawarkan mulai 09:30 (kelipatan 15 berikutnya), bukan 09:28.
func TestSlotEngine_FlexibleDurationRoundsNextSlotUp(t *testing.T) {
	input := baseSlotInput(13)
	input.Bookings = []domain.BookedInterval{
		{StartMinutes: 9*60 + 15, EndMinutes: 9*60 + 28, Status: domain.BookingStatusPending},
	}
	result, err := ComputeSlots(input)
	if err != nil {
		t.Fatal(err)
	}
	assertSlot(t, result, "09:00", true)  // 09:00-09:13 bebas
	assertSlot(t, result, "09:15", false) // bentrok booking
	assertSlot(t, result, "09:30", true)  // kelipatan berikutnya sesudah 09:28
	if end := slotStarts(result)["09:30"]; end != "09:43" {
		t.Errorf("slot 09:30 selesai %s, want 09:43", end)
	}
	for _, slot := range result.Slots {
		start, err := parseClockMinutes(slot.JamMulai)
		if err != nil || start%15 != 0 {
			t.Errorf("slot %s tidak sejajar kelipatan 15", slot.JamMulai)
		}
	}
}

// Jam buka tidak sejajar kelipatan: kandidat pertama dibulatkan ke atas.
func TestSlotEngine_FirstCandidateAlignedToGranularity(t *testing.T) {
	input := baseSlotInput(30)
	input.Business.JamBuka = "09:10"
	result, err := ComputeSlots(input)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Slots) == 0 || result.Slots[0].JamMulai != "09:15" {
		t.Fatalf("slot pertama = %v, want mulai 09:15", result.Slots)
	}
}

func TestSlotEngine_ExtraBreaksBlockSlots(t *testing.T) {
	input := baseSlotInput(30)
	input.Business.JamSlotTerblokir = []string{"10:00-10:30", "15:00-15:45"}
	result, err := ComputeSlots(input)
	if err != nil {
		t.Fatal(err)
	}
	assertSlot(t, result, "09:30", true)  // selesai tepat jeda mulai
	assertSlot(t, result, "09:45", false) // memotong jeda
	assertSlot(t, result, "10:00", false)
	assertSlot(t, result, "10:30", true) // tepat sesudah jeda
	assertSlot(t, result, "14:45", false)
	assertSlot(t, result, "15:45", true)
	// Istirahat utama tetap berlaku bersamaan.
	assertSlot(t, result, "12:00", false)
}

func TestBookingGuard_ExtraBreakAndAlignment(t *testing.T) {
	input := baseGuardInput()
	input.Business.JamSlotTerblokir = []string{"10:00-10:30"}
	input.StartMinutes = 10 * 60
	if err := ValidateBookingWindow(input); !errors.Is(err, domain.ErrOutsideOperationalHours) {
		t.Errorf("booking di jeda tambahan err = %v, want ErrOutsideOperationalHours", err)
	}
	input.StartMinutes = 9*60 + 45 // 09:45-10:15 memotong jeda
	if err := ValidateBookingWindow(input); !errors.Is(err, domain.ErrOutsideOperationalHours) {
		t.Errorf("booking memotong jeda err = %v, want ErrOutsideOperationalHours", err)
	}
	input.StartMinutes = 10*60 + 30
	if err := ValidateBookingWindow(input); err != nil {
		t.Errorf("booking tepat sesudah jeda harus valid: %v", err)
	}
	// Durasi fleksibel 13 menit pada slot sejajar valid; mulai 09:28 tidak.
	input.ServiceDurationMinutes = 13
	input.StartMinutes = 9*60 + 15
	if err := ValidateBookingWindow(input); err != nil {
		t.Errorf("booking 09:15 durasi 13 harus valid: %v", err)
	}
	input.StartMinutes = 9*60 + 28
	if err := ValidateBookingWindow(input); !errors.Is(err, domain.ErrOutsideOperationalHours) {
		t.Errorf("mulai tidak sejajar err = %v, want ErrOutsideOperationalHours", err)
	}
}

func TestServiceService_FlexibleDurationAccepted(t *testing.T) {
	svc := NewServiceService(&fakeServiceStore{})
	for _, duration := range []int{1, 13, 457, 480} {
		input := validServiceInput()
		input.DurasiMenit = intPtr(duration)
		created, err := svc.CreateService(context.Background(), testBusinessID, input)
		if err != nil {
			t.Errorf("durasi %d harus diterima: %v", duration, err)
		} else if created.DurasiMenit != duration {
			t.Errorf("durasi tersimpan %d, want %d", created.DurasiMenit, duration)
		}
	}
}

func TestBusinessService_ExtraBreaksValidation(t *testing.T) {
	cases := []struct {
		name   string
		breaks []string
	}{
		{"format salah", []string{"10:00"}},
		{"jam tidak valid", []string{"25:00-26:00"}},
		{"terbalik", []string{"10:30-10:00"}},
		{"sama", []string{"10:00-10:00"}},
		{"di luar jam operasional", []string{"08:30-09:30"}},
		{"melewati jam tutup", []string{"19:30-20:30"}},
		{"tumpang tindih antarjeda", []string{"10:00-10:30", "10:15-10:45"}},
		{"duplikat", []string{"10:00-10:30", "10:00-10:30"}},
		{"tumpang tindih istirahat utama", []string{"11:30-12:30"}},
		{"terlalu banyak", make([]string, maxExtraBreaks+1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeBusinessStore{}
			svc := NewBusinessService(store, &fakeActiveServiceLister{})
			input := validBusinessInput()
			input.JamSlotTerblokir = &tc.breaks
			_, err := svc.UpdateAdminBusiness(context.Background(), testBusinessID, input)
			var validationErr *domain.ValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("err = %v, want ValidationError", err)
			}
			if _, ok := validationErr.Details["jam_slot_terblokir"]; !ok {
				t.Errorf("details %v tidak memuat jam_slot_terblokir", validationErr.Details)
			}
			if store.updated != nil {
				t.Error("input invalid tidak boleh sampai ke store")
			}
		})
	}
}

func TestBusinessService_ExtraBreaksSortedAndPreserved(t *testing.T) {
	store := &fakeBusinessStore{business: domain.Business{
		ID: testBusinessID, JamSlotTerblokir: []string{"15:00-15:30"},
	}}
	svc := NewBusinessService(store, &fakeActiveServiceLister{})

	// Absen: jeda lama dipertahankan (nil diteruskan ke store).
	input := validBusinessInput()
	if _, err := svc.UpdateAdminBusiness(context.Background(), testBusinessID, input); err != nil {
		t.Fatalf("update tanpa jam_slot_terblokir: %v", err)
	}
	if store.updated.JamSlotTerblokir != nil {
		t.Errorf("absen harus nil (pertahankan), got %v", store.updated.JamSlotTerblokir)
	}

	// Terisi tidak urut: disimpan terurut. Bersebelahan (half-open) sah.
	breaks := []string{"15:00-15:30", "10:00-10:30", "10:30-11:00"}
	input.JamSlotTerblokir = &breaks
	updated, err := svc.UpdateAdminBusiness(context.Background(), testBusinessID, input)
	if err != nil {
		t.Fatalf("update jeda valid: %v", err)
	}
	want := []string{"10:00-10:30", "10:30-11:00", "15:00-15:30"}
	if len(updated.JamSlotTerblokir) != len(want) {
		t.Fatalf("jeda = %v, want %v", updated.JamSlotTerblokir, want)
	}
	for i := range want {
		if updated.JamSlotTerblokir[i] != want[i] {
			t.Errorf("jeda[%d] = %s, want %s", i, updated.JamSlotTerblokir[i], want[i])
		}
	}

	// Kosong eksplisit: mengosongkan (non-nil kosong diteruskan).
	empty := []string{}
	input.JamSlotTerblokir = &empty
	if _, err := svc.UpdateAdminBusiness(context.Background(), testBusinessID, input); err != nil {
		t.Fatalf("update jeda kosong: %v", err)
	}
	if store.updated.JamSlotTerblokir == nil || len(store.updated.JamSlotTerblokir) != 0 {
		t.Errorf("kosong eksplisit harus non-nil kosong, got %v", store.updated.JamSlotTerblokir)
	}
}

// Jeda lama yang jadi tidak sah karena jam operasional berubah ditolak
// bila field absen, agar tidak ada jeda yatim di luar jam operasional.
func TestBusinessService_PreservedBreaksMustStayValid(t *testing.T) {
	store := &fakeBusinessStore{business: domain.Business{
		ID: testBusinessID, JamSlotTerblokir: []string{"09:00-09:30"},
	}}
	svc := NewBusinessService(store, &fakeActiveServiceLister{})
	input := validBusinessInput()
	input.JamBuka = strPtr("10:00")
	_, err := svc.UpdateAdminBusiness(context.Background(), testBusinessID, input)
	var validationErr *domain.ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("err = %v, want ValidationError", err)
	}
	if _, ok := validationErr.Details["jam_slot_terblokir"]; !ok {
		t.Errorf("details %v tidak memuat jam_slot_terblokir", validationErr.Details)
	}
}
