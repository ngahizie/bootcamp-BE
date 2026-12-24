package domain

import "testing"

func TestValidBookingTransition_StateMachine(t *testing.T) {
	statuses := []BookingStatus{
		BookingStatusPending, BookingStatusInService,
		BookingStatusCompleted, BookingStatusCancelled,
	}
	valid := map[[2]BookingStatus]bool{
		{BookingStatusPending, BookingStatusInService}:   true,
		{BookingStatusPending, BookingStatusCancelled}:   true,
		{BookingStatusInService, BookingStatusCompleted}: true,
		{BookingStatusInService, BookingStatusCancelled}: true,
	}
	for _, from := range statuses {
		for _, to := range statuses {
			want := valid[[2]BookingStatus{from, to}]
			if got := ValidBookingTransition(from, to); got != want {
				t.Errorf("transisi %s -> %s = %v, want %v", from, to, got, want)
			}
		}
	}
}
