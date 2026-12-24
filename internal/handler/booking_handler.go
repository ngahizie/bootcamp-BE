package handler

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/ngahizie/bootcamp-be/internal/service"
)

// BookingCreator adalah kontrak pembuatan booking online yang dibutuhkan
// BookingHandler.
type BookingCreator interface {
	CreateOnlineBooking(ctx context.Context, input service.OnlineBookingInput) (service.OnlineBookingResult, error)
}

// BookingHandler melayani endpoint booking online publik tanpa autentikasi.
type BookingHandler struct {
	bookings BookingCreator
	logger   *slog.Logger
}

// NewBookingHandler membuat handler booking dari service booking.
func NewBookingHandler(bookings BookingCreator, logger *slog.Logger) *BookingHandler {
	return &BookingHandler{bookings: bookings, logger: logger}
}

// createBookingRequest adalah body POST /api/v1/bookings (api-contract.md §2.4).
// jam_selesai sengaja tidak ada: field itu dihitung server dan dikirim client
// ditolak sebagai field tak dikenal oleh decodeJSON.
type createBookingRequest struct {
	BusinessSlug  string  `json:"business_slug"`
	ServiceID     string  `json:"service_id"`
	Tanggal       string  `json:"tanggal"`
	JamMulai      string  `json:"jam_mulai"`
	NamaPelanggan string  `json:"nama_pelanggan"`
	NoWA          string  `json:"no_wa"`
	Catatan       *string `json:"catatan"`
}

// createBookingResponse adalah response 201 publik. Nomor WA penuh tidak
// pernah ada di sini; hanya no_wa_masked (prd.md §4.4).
type createBookingResponse struct {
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
}

// CreateBooking melayani POST /api/v1/bookings: booking online atomik tanpa
// login. Body wajib JSON ketat maks 1 MB; field tak dikenal (termasuk
// jam_selesai) ditolak 400 VALIDATION_ERROR.
func (h *BookingHandler) CreateBooking(w http.ResponseWriter, r *http.Request) {
	var request createBookingRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeDecodeError(w, err)
		return
	}
	result, err := h.bookings.CreateOnlineBooking(r.Context(), service.OnlineBookingInput{
		BusinessSlug:  request.BusinessSlug,
		ServiceID:     request.ServiceID,
		Tanggal:       request.Tanggal,
		JamMulai:      request.JamMulai,
		NamaPelanggan: request.NamaPelanggan,
		NoWA:          request.NoWA,
		Catatan:       request.Catatan,
	})
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	WriteSuccess(w, http.StatusCreated, createBookingResponse{
		KodeBooking:   result.Booking.KodeBooking,
		Status:        string(result.Booking.Status),
		Sumber:        result.Booking.Sumber,
		Tanggal:       result.Booking.Tanggal,
		JamMulai:      result.Booking.JamMulai,
		JamSelesai:    result.Booking.JamSelesai,
		NamaPelanggan: result.Booking.NamaPelanggan,
		NoWAMasked:    result.NoWAMasked,
		Service:       toPublicServiceResponse(result.Service),
		NamaUsaha:     result.Business.NamaUsaha,
	}, nil)
}
