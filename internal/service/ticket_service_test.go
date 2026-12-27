package service

import (
	"context"
	"errors"
	"testing"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

type fakeTicketStore struct {
	ticket  domain.BookingTicket
	err     error
	gotKode string
	calls   int
}

func (f *fakeTicketStore) GetTicketByKodeBooking(_ context.Context, kode string) (domain.BookingTicket, error) {
	f.calls++
	f.gotKode = kode
	return f.ticket, f.err
}

func TestTicketService_GetTicket(t *testing.T) {
	estimasi := 3
	store := &fakeTicketStore{ticket: domain.BookingTicket{
		Booking:           domain.Booking{KodeBooking: "INV-7K4M92"},
		EstimasiAntreanKe: &estimasi,
	}}
	svc := NewTicketService(store)

	ticket, err := svc.GetTicket(context.Background(), " INV-7K4M92 ")
	if err != nil {
		t.Fatalf("GetTicket valid: %v", err)
	}
	if ticket.Booking.KodeBooking != "INV-7K4M92" || store.gotKode != "INV-7K4M92" {
		t.Errorf("kode tidak diteruskan: ticket=%q got=%q", ticket.Booking.KodeBooking, store.gotKode)
	}
	if ticket.EstimasiAntreanKe == nil || *ticket.EstimasiAntreanKe != 3 {
		t.Errorf("estimasi hilang: %v", ticket.EstimasiAntreanKe)
	}
}

func TestTicketService_InvalidFormatRejectedBeforeStore(t *testing.T) {
	store := &fakeTicketStore{}
	svc := NewTicketService(store)
	for _, kode := range []string{"", "inv-7k4m92", "INV-7K4M9", "INV-0K4M92", "INV-7K4M9O", "bukan-kode"} {
		_, err := svc.GetTicket(context.Background(), kode)
		var validationErr *domain.ValidationError
		if !errors.As(err, &validationErr) {
			t.Errorf("kode %q: error %v, want ValidationError", kode, err)
			continue
		}
		if _, ok := validationErr.Details["kode_booking"]; !ok {
			t.Errorf("kode %q: details %v tidak memuat kode_booking", kode, validationErr.Details)
		}
	}
	if store.calls != 0 {
		t.Errorf("store dipanggil %d kali untuk kode invalid, want 0", store.calls)
	}
}

func TestTicketService_NotFoundPropagated(t *testing.T) {
	store := &fakeTicketStore{err: domain.ErrNotFound}
	svc := NewTicketService(store)
	if _, err := svc.GetTicket(context.Background(), "INV-7K4M92"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("error %v, want ErrNotFound", err)
	}
}
