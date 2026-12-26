package repository

import (
	"errors"
	"testing"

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
