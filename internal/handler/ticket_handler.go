package handler

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/phone"
)

// PublicTicketService adalah kontrak baca tiket publik yang dibutuhkan
// TicketHandler.
type PublicTicketService interface {
	GetTicket(ctx context.Context, kode string) (domain.BookingTicket, error)
}

// TicketHandler melayani endpoint tiket publik tanpa autentikasi
// (api-contract.md §2.5). Response tidak pernah memuat nomor WA penuh.
type TicketHandler struct {
	tickets PublicTicketService
	logger  *slog.Logger
}

// NewTicketHandler membuat handler tiket publik dari service tiket.
func NewTicketHandler(tickets PublicTicketService, logger *slog.Logger) *TicketHandler {
	return &TicketHandler{tickets: tickets, logger: logger}
}

type ticketBusinessResponse struct {
	Slug      string  `json:"slug"`
	NamaUsaha string  `json:"nama_usaha"`
	Alamat    string  `json:"alamat"`
	LinkGmaps *string `json:"link_gmaps"`
}

// ticketResponse adalah data response GET /api/v1/bookings/{kode_booking}
// (api-contract.md §2.5). Nomor WA penuh sengaja tidak ada di struct ini;
// hanya no_wa_masked (nil untuk walk-in tanpa nomor).
type ticketResponse struct {
	KodeBooking       string                 `json:"kode_booking"`
	Status            string                 `json:"status"`
	Sumber            string                 `json:"sumber"`
	Tanggal           string                 `json:"tanggal"`
	JamMulai          string                 `json:"jam_mulai"`
	JamSelesai        string                 `json:"jam_selesai"`
	EstimasiAntreanKe *int                   `json:"estimasi_antrean_ke"`
	NamaPelanggan     string                 `json:"nama_pelanggan"`
	NoWAMasked        *string                `json:"no_wa_masked"`
	Catatan           *string                `json:"catatan"`
	BookingMode       string                 `json:"booking_mode"`
	JumlahTamu        *int                   `json:"jumlah_tamu"`
	ExpiresAt         *string                `json:"expires_at"`
	CancelReason      *string                `json:"cancel_reason"`
	Service           publicServiceResponse  `json:"service"`
	Business          ticketBusinessResponse `json:"business"`
}

// GetTicket melayani GET /api/v1/bookings/{kode_booking}. Kode berformat
// salah → 400 VALIDATION_ERROR; kode valid tetapi tidak ada → 404 NOT_FOUND
// seragam. Kode booking tidak pernah di-log bersama data pelanggan.
func (h *TicketHandler) GetTicket(w http.ResponseWriter, r *http.Request) {
	// Response tiket memuat nama, catatan, dan WA (masked) pelanggan;
	// jangan pernah disimpan cache browser/proxy (security.md §6.2).
	NoStore(w)
	ticket, err := h.tickets.GetTicket(r.Context(), chi.URLParam(r, "kode_booking"))
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	var masked *string
	if ticket.Booking.NoWA != nil {
		value, err := phone.MaskWhatsApp(*ticket.Booking.NoWA)
		if err != nil {
			writeServiceError(w, r, h.logger, fmt.Errorf("mask no_wa: %w", err))
			return
		}
		masked = &value
	}
	WriteSuccess(w, http.StatusOK, ticketResponse{
		KodeBooking:       ticket.Booking.KodeBooking,
		Status:            string(ticket.Booking.Status),
		Sumber:            string(ticket.Booking.Sumber),
		Tanggal:           ticket.Booking.Tanggal,
		JamMulai:          ticket.Booking.JamMulai,
		JamSelesai:        ticket.Booking.JamSelesai,
		EstimasiAntreanKe: ticket.EstimasiAntreanKe,
		NamaPelanggan:     ticket.Booking.NamaPelanggan,
		NoWAMasked:        masked,
		Catatan:           ticket.Booking.Catatan,
		BookingMode:       bookingModeOrDefault(ticket.Booking.BookingMode),
		JumlahTamu:        ticket.Booking.JumlahTamu,
		ExpiresAt:         formatExpiresAt(ticket.Booking.ExpiresAt),
		CancelReason:      formatCancelReason(ticket.Booking.CancelReason),
		Service:           toPublicServiceResponse(ticket.Booking.Service),
		Business: ticketBusinessResponse{
			Slug:      ticket.Business.Slug,
			NamaUsaha: ticket.Business.NamaUsaha,
			Alamat:    ticket.Business.Alamat,
			LinkGmaps: ticket.Business.LinkGmaps,
		},
	}, nil)
}
