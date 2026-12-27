package service

import (
	"context"
	"strings"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/bookingcode"
)

// TicketStore adalah kontrak baca tiket publik berdasarkan kode booking.
type TicketStore interface {
	GetTicketByKodeBooking(ctx context.Context, kode string) (domain.BookingTicket, error)
}

// TicketService melayani tiket publik: validasi format kode booking lalu
// membaca booking, layanan, usaha publik, dan estimasi antrean dari store.
type TicketService struct {
	tickets TicketStore
}

// NewTicketService membuat TicketService dari store tiket.
func NewTicketService(tickets TicketStore) *TicketService {
	return &TicketService{tickets: tickets}
}

// GetTicket mengembalikan tiket publik untuk kode booking (api-contract §2.5).
//
// Format kode yang tidak sesuai menghasilkan *domain.ValidationError
// (400 VALIDATION_ERROR) sebelum menyentuh database. Kode berformat benar
// tetapi tidak terdaftar menghasilkan domain.ErrNotFound (404 seragam,
// tanpa membedakan alasan). Kode tidak pernah di-log di sini.
func (s *TicketService) GetTicket(ctx context.Context, kode string) (domain.BookingTicket, error) {
	kode = strings.TrimSpace(kode)
	if !bookingcode.IsValid(kode) {
		return domain.BookingTicket{}, &domain.ValidationError{Details: map[string]string{
			"kode_booking": "format kode booking tidak valid",
		}}
	}
	return s.tickets.GetTicketByKodeBooking(ctx, kode)
}
