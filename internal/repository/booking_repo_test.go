package repository

import (
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

// TestBookingConstraintValidation memastikan pelanggaran CHECK (23514)
// menjadi *domain.ValidationError dengan field kontrak yang aman, bukan 500.
func TestBookingConstraintValidation(t *testing.T) {
	cases := []struct {
		constraint string
		wantField  string
	}{
		{"chk_booking_customer_name", "nama_pelanggan"},
		{"chk_booking_note", "catatan"},
		{"chk_booking_wa_format", "no_wa"},
		{"chk_booking_online_wa", "no_wa"},
		{"chk_booking_time", "jam_mulai"},
		{"constraint_lain", "booking"},
	}
	for _, tc := range cases {
		err := bookingConstraintValidation(&pgconn.PgError{Code: "23514", ConstraintName: tc.constraint})
		var validationErr *domain.ValidationError
		if !errors.As(err, &validationErr) {
			t.Fatalf("%s: error %v bukan ValidationError", tc.constraint, err)
		}
		if _, ok := validationErr.Details[tc.wantField]; !ok {
			t.Errorf("%s: details %v tidak memuat %q", tc.constraint, validationErr.Details, tc.wantField)
		}
	}
}

// TestBookingExpiresAt: expires_at = kedatangan + 15 menit menurut zona
// usaha; kedatangan yang sudah lewat memakai now + 15 menit (issue #43).
func TestBookingExpiresAt(t *testing.T) {
	business := domain.Business{Timezone: "Asia/Jakarta"}
	jakarta, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		t.Fatalf("load location: %v", err)
	}
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, jakarta)

	future := bookingExpiresAt(business, "2026-12-27", 19*60, now)
	wantFuture := time.Date(2026, 12, 27, 19, 15, 0, 0, jakarta)
	if !future.Equal(wantFuture) {
		t.Errorf("expires_at mendatang = %v, want %v", future, wantFuture)
	}

	past := bookingExpiresAt(business, "2026-12-27", 9*60, now)
	if want := now.Add(15 * time.Minute); !past.Equal(want) {
		t.Errorf("expires_at kedatangan lewat = %v, want %v", past, want)
	}
}
