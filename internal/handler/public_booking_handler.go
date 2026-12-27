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
	CreateOnlineBooking(ctx context.Context, businessID string, customerID *string, input service.CreateBookingInput) (domain.Booking, error)
}

// PublicBookingCustomerVerifier adalah kontrak verifikasi sesi pelanggan
// opsional yang dibutuhkan PublicBookingHandler. Implementasinya
// CustomerService; token admin ditolak di sana karena tidak membawa klaim
// typ=customer (issue #49).
type PublicBookingCustomerVerifier interface {
	VerifyCustomerToken(token string) (service.CustomerIdentity, error)
}

// PublicBookingHandler melayani endpoint booking online publik
// (api-contract.md §2.4). Login pelanggan opsional: sesi valid menautkan
// booking ke riwayat pelanggan, tanpa sesi booking tetap jalan sebagai tamu.
type PublicBookingHandler struct {
	businesses PublicBookingBusinessLookup
	bookings   PublicBookingCreator
	customers  PublicBookingCustomerVerifier
	logger     *slog.Logger
}

// NewPublicBookingHandler membuat handler booking online publik. customers
// boleh nil; booking lalu selalu diperlakukan sebagai tamu.
func NewPublicBookingHandler(
	businesses PublicBookingBusinessLookup, bookings PublicBookingCreator,
	customers PublicBookingCustomerVerifier, logger *slog.Logger,
) *PublicBookingHandler {
	return &PublicBookingHandler{
		businesses: businesses, bookings: bookings,
		customers: customers, logger: logger,
	}
}

// optionalCustomerID membaca cookie customer_session secara opsional
// (issue #49): cookie absen/kosong/tidak valid (termasuk token admin yang
// ditaruh di cookie pelanggan) menghasilkan nil alias booking tamu, tidak
// pernah error 401. Hanya identitas terverifikasi yang dikembalikan.
func (h *PublicBookingHandler) optionalCustomerID(r *http.Request) *string {
	if h.customers == nil {
		return nil
	}
	cookie, err := r.Cookie(service.CustomerSessionCookieName)
	if err != nil || cookie.Value == "" {
		return nil
	}
	identity, err := h.customers.VerifyCustomerToken(cookie.Value)
	if err != nil || identity.CustomerID == "" {
		return nil
	}
	customerID := identity.CustomerID
	return &customerID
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

// CreateBooking melayani POST /api/v1/bookings: booking online atomik.
// Login pelanggan opsional lewat cookie customer_session (issue #49); sesi
// tidak ada/tidak valid tetap booking tamu. Body wajib JSON ketat maks
// 1 MB; field tak dikenal (termasuk jam_selesai) ditolak 400
// VALIDATION_ERROR.
func (h *PublicBookingHandler) CreateBooking(w http.ResponseWriter, r *http.Request) {
	// Response memuat nama, WA masked, dan kode booking: jangan di-cache
	// (pentest #15, issue #65).
	NoStore(w)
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
	booking, err := h.bookings.CreateOnlineBooking(
		r.Context(), business.ID, h.optionalCustomerID(r), service.CreateBookingInput{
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
