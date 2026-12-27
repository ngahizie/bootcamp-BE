package service

import (
	"errors"
	"testing"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

func baseGuardInput() BookingWindowInput {
	return BookingWindowInput{
		Business:               testSlotBusiness(),
		ServiceDurationMinutes: 30,
		Date:                   "2026-12-23", // Rabu
		StartMinutes:           10 * 60,
		Now:                    time.Date(2026, 12, 22, 8, 0, 0, 0, jakarta),
		GranularityMinutes:     15,
		BufferMinutes:          15,
	}
}

func TestBookingGuard_ValidWindow(t *testing.T) {
	if err := ValidateBookingWindow(baseGuardInput()); err != nil {
		t.Errorf("jendela valid ditolak: %v", err)
	}
	// Selesai tepat saat istirahat mulai dan tepat jam tutup: valid.
	input := baseGuardInput()
	input.StartMinutes = 11*60 + 30
	if err := ValidateBookingWindow(input); err != nil {
		t.Errorf("11:30-12:00 harus valid: %v", err)
	}
	input.StartMinutes = 19*60 + 30
	if err := ValidateBookingWindow(input); err != nil {
		t.Errorf("19:30-20:00 harus valid: %v", err)
	}
}

func TestBookingGuard_RejectsOutsideWindow(t *testing.T) {
	cases := map[string]func(*BookingWindowInput){
		"hari libur rutin":  func(i *BookingWindowInput) { i.Date = "2026-12-28" },
		"hari libur khusus": func(i *BookingWindowInput) { i.Date = "2026-12-25" },
		"tanggal lampau": func(i *BookingWindowInput) {
			i.Date = "2026-12-22"
			i.Now = time.Date(2026, 12, 23, 8, 0, 0, 0, jakarta)
		},
		"sebelum jam buka": func(i *BookingWindowInput) { i.StartMinutes = 8*60 + 30 },
		"melewati jam tutup": func(i *BookingWindowInput) {
			i.ServiceDurationMinutes = 45
			i.StartMinutes = 19*60 + 30
		},
		"memotong istirahat": func(i *BookingWindowInput) { i.StartMinutes = 11*60 + 45 },
		"di dalam istirahat": func(i *BookingWindowInput) { i.StartMinutes = 12 * 60 },
		"tidak sejajar granularitas": func(i *BookingWindowInput) {
			i.StartMinutes = 10*60 + 10
		},
		"melanggar buffer hari ini": func(i *BookingWindowInput) {
			i.Now = time.Date(2026, 12, 23, 9, 20, 0, 0, jakarta)
			i.StartMinutes = 9*60 + 30
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			input := baseGuardInput()
			mutate(&input)
			err := ValidateBookingWindow(input)
			if !errors.Is(err, domain.ErrOutsideOperationalHours) {
				t.Errorf("err = %v, want ErrOutsideOperationalHours", err)
			}
		})
	}
}

func TestBookingGuard_BufferExactBoundary(t *testing.T) {
	input := baseGuardInput()
	input.Now = time.Date(2026, 12, 23, 9, 15, 0, 0, jakarta)
	input.StartMinutes = 9*60 + 30 // tepat now+buffer
	if err := ValidateBookingWindow(input); err != nil {
		t.Errorf("slot tepat threshold harus valid: %v", err)
	}
}

// TestBookingGuard_TableCapacity: mode meja tidak ditolak durasi kaku
// jam_selesai melewati jam tutup/istirahat, tetapi kedatangan di dalam
// jam istirahat tetap ditolak (issue #43).
func TestBookingGuard_TableCapacity(t *testing.T) {
	input := baseGuardInput()
	input.BookingMode = domain.BookingModeTableCapacity
	input.ServiceDurationMinutes = 60
	input.StartMinutes = 19*60 + 30 // selesai hitung 20:30, tutup 20:00
	if err := ValidateBookingWindow(input); err != nil {
		t.Errorf("kedatangan meja 19:30 harus valid: %v", err)
	}
	input.StartMinutes = 11*60 + 45 // memotong istirahat 12:00 secara durasi
	if err := ValidateBookingWindow(input); err != nil {
		t.Errorf("kedatangan meja 11:45 harus valid: %v", err)
	}
	input.StartMinutes = 12 * 60 // di dalam istirahat
	if err := ValidateBookingWindow(input); !errors.Is(err, domain.ErrOutsideOperationalHours) {
		t.Errorf("kedatangan di istirahat: err = %v, want ErrOutsideOperationalHours", err)
	}
}
