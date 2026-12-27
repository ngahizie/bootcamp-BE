package handler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/phone"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

// PublicBookingBusinessLookup adalah kontrak resolusi slug publik ke usaha
// yang dibutuhkan PublicBookingHandler.
type PublicBookingBusinessLookup interface {
	GetPublicBusinessBySlug(ctx context.Context, slug string) (domain.Business, error)
}

// PublicBookingCreator adalah kontrak pembuatan booking online yang
// dibutuhkan PublicBookingHandler. Implementasinya BookingService bersama
// (satu jalur guard/transaksi dengan walk-in admin).
type PublicBookingCreator interface {
	CreateOnlineBooking(ctx context.Context, businessID string, input service.CreateBookingInput) (domain.Booking, error)
}

// PublicBookingHandler melayani endpoint booking online publik tanpa
// autentikasi (api-contract.md §2.4).
type PublicBookingHandler struct {
	businesses PublicBookingBusinessLookup
	bookings   PublicBookingCreator
	logger     *slog.Logger
}

// NewPublicBookingHandler membuat handler booking online publik.
func NewPublicBookingHandler(
	businesses PublicBookingBusinessLookup, bookings PublicBookingCreator, logger *slog.Logger,
) *PublicBookingHandler {
	return &PublicBookingHandler{businesses: businesses, bookings: bookings, logger: logger}
}

// createPublicBookingRequest adalah body POST /api/v1/bookings. business_slug
// di-resolve server ke business_id; jam_selesai sengaja tidak ada sehingga
// dikirim client ditolak sebagai field tak dikenal oleh decodeJSON.
type createPublicBookingRequest struct {
	BusinessSlug  *string `json:"business_slug"`
	ServiceID     *string `json:"service_id"`
	Tanggal       *string `json:"tanggal"`
	JamMulai      *string `json:"jam_mulai"`
	NamaPelanggan *string `json:"nama_pelanggan"`
	NoWA          *string `json:"no_wa"`
	Catatan       *string `json:"catatan"`
	JumlahTamu    *int    `json:"jumlah_tamu"`
}

// createPublicBookingResponse adalah response 201 publik. Nomor WA penuh
// tidak pernah ada di sini; hanya no_wa_masked (prd.md §4.4).
type createPublicBookingResponse struct {
	KodeBooking   string                `json:"kode_booking"`
	Status        string                `json:"status"`
	Sumber        string                `json:"sumber"`
	Tanggal       string                `json:"tanggal"`
	JamMulai      string                `json:"jam_mulai"`
	JamSelesai    string                `json:"jam_selesai"`
	NamaPelanggan string                `json:"nama_pelanggan"`
	NoWAMasked    string                `json:"no_wa_masked"`
	Service       publicServiceResponse `json:"service"`
	NamaUsaha     string                `json:"nama_usaha"`
	BookingMode   string                `json:"booking_mode"`
	JumlahTamu    *int                  `json:"jumlah_tamu"`
	ExpiresAt     *string               `json:"expires_at"`
	CancelReason  *string               `json:"cancel_reason"`
}

// CreateBooking melayani POST /api/v1/bookings: booking online atomik tanpa
// login. Body wajib JSON ketat maks 1 MB; field tak dikenal (termasuk
// jam_selesai) ditolak 400 VALIDATION_ERROR.
func (h *PublicBookingHandler) CreateBooking(w http.ResponseWriter, r *http.Request) {
	var request createPublicBookingRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeDecodeError(w, err)
		return
	}
	slug := ""
	if request.BusinessSlug != nil {
		slug = *request.BusinessSlug
	}
	if slug == "" {
		writeServiceError(w, r, h.logger, &domain.ValidationError{Details: map[string]string{
			"business_slug": "business_slug wajib diisi",
		}})
		return
	}
	business, err := h.businesses.GetPublicBusinessBySlug(r.Context(), slug)
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	booking, err := h.bookings.CreateOnlineBooking(r.Context(), business.ID, service.CreateBookingInput{
		ServiceID:     request.ServiceID,
		Tanggal:       request.Tanggal,
		JamMulai:      request.JamMulai,
		NamaPelanggan: request.NamaPelanggan,
		NoWA:          request.NoWA,
		Catatan:       request.Catatan,
		JumlahTamu:    request.JumlahTamu,
	})
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	if booking.NoWA == nil {
		// Booking online wajib bernomor WA (ditegakkan DB); nil di sini
		// berarti pelanggaran invariant, jangan kirim response sukses.
		writeServiceError(w, r, h.logger, errors.New("online booking tanpa no_wa"))
		return
	}
	masked, err := phone.MaskWhatsApp(*booking.NoWA)
	if err != nil {
		writeServiceError(w, r, h.logger, fmt.Errorf("mask no_wa: %w", err))
		return
	}
	WriteSuccess(w, http.StatusCreated, createPublicBookingResponse{
		KodeBooking:   booking.KodeBooking,
		Status:        string(booking.Status),
		Sumber:        string(booking.Sumber),
		Tanggal:       booking.Tanggal,
		JamMulai:      booking.JamMulai,
		JamSelesai:    booking.JamSelesai,
		NamaPelanggan: booking.NamaPelanggan,
		NoWAMasked:    masked,
		Service:       toPublicServiceResponse(booking.Service),
		NamaUsaha:     business.NamaUsaha,
		BookingMode:   bookingModeOrDefault(booking.BookingMode),
		JumlahTamu:    booking.JumlahTamu,
		ExpiresAt:     formatExpiresAt(booking.ExpiresAt),
		CancelReason:  formatCancelReason(booking.CancelReason),
	}, nil)
}
