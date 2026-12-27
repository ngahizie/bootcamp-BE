package handler

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

// AdminBookingService adalah kontrak antrean/walk-in/status yang
// dibutuhkan AdminBookingHandler.
type AdminBookingService interface {
	ListQueue(ctx context.Context, businessID, date, status string) (service.QueueResult, error)
	CreateWalkInBooking(ctx context.Context, businessID string, input service.CreateBookingInput) (domain.Booking, error)
	UpdateBookingStatus(ctx context.Context, businessID, bookingID, status string) (domain.Booking, error)
}

// AdminBookingHandler melayani dashboard antrean admin. Response memuat
// no_wa penuh pelanggan, sehingga hanya boleh lewat middleware Auth,
// selalu no-store, dan body tidak pernah di-log. business_id selalu dari
// identitas JWT, tidak pernah dari body/query/path.
type AdminBookingHandler struct {
	bookings AdminBookingService
	logger   *slog.Logger
}

// NewAdminBookingHandler membuat handler booking admin dari service booking.
func NewAdminBookingHandler(bookings AdminBookingService, logger *slog.Logger) *AdminBookingHandler {
	return &AdminBookingHandler{bookings: bookings, logger: logger}
}

// adminBookingResponse adalah objek booking admin lengkap (kontrak §4.1),
// termasuk no_wa penuh yang hanya tampil di endpoint admin terautentikasi.
type adminBookingResponse struct {
	ID            string                `json:"id"`
	KodeBooking   string                `json:"kode_booking"`
	Tanggal       string                `json:"tanggal"`
	JamMulai      string                `json:"jam_mulai"`
	JamSelesai    string                `json:"jam_selesai"`
	NamaPelanggan string                `json:"nama_pelanggan"`
	NoWA          *string               `json:"no_wa"`
	Catatan       *string               `json:"catatan"`
	Status        string                `json:"status"`
	Sumber        string                `json:"sumber"`
	BookingMode   string                `json:"booking_mode"`
	JumlahTamu    *int                  `json:"jumlah_tamu"`
	ExpiresAt     *string               `json:"expires_at"`
	CancelReason  *string               `json:"cancel_reason"`
	Service       publicServiceResponse `json:"service"`
	CreatedAt     string                `json:"created_at"`
	UpdatedAt     string                `json:"updated_at"`
}

func toAdminBookingResponse(booking domain.Booking) adminBookingResponse {
	return adminBookingResponse{
		ID:            booking.ID,
		KodeBooking:   booking.KodeBooking,
		Tanggal:       booking.Tanggal,
		JamMulai:      booking.JamMulai,
		JamSelesai:    booking.JamSelesai,
		NamaPelanggan: booking.NamaPelanggan,
		NoWA:          booking.NoWA,
		Catatan:       booking.Catatan,
		Status:        string(booking.Status),
		Sumber:        string(booking.Sumber),
		BookingMode:   bookingModeOrDefault(booking.BookingMode),
		JumlahTamu:    booking.JumlahTamu,
		ExpiresAt:     formatExpiresAt(booking.ExpiresAt),
		CancelReason:  formatCancelReason(booking.CancelReason),
		Service:       toPublicServiceResponse(booking.Service),
		CreatedAt:     booking.CreatedAt.Format(time.RFC3339),
		UpdatedAt:     booking.UpdatedAt.Format(time.RFC3339),
	}
}

type queueSummaryResponse struct {
	Total          int `json:"total"`
	Menunggu       int `json:"menunggu"`
	SedangDilayani int `json:"sedang_dilayani"`
	Selesai        int `json:"selesai"`
	Batal          int `json:"batal"`
}

type queueResponse struct {
	Date     string                 `json:"date"`
	Summary  queueSummaryResponse   `json:"summary"`
	Bookings []adminBookingResponse `json:"bookings"`
}

// ListQueue melayani GET /api/v1/admin/bookings?date=&status= (§4.1).
// date/status opsional tepat satu kali; default ditangani service.
func (h *AdminBookingHandler) ListQueue(w http.ResponseWriter, r *http.Request) {
	identity, ok := adminIdentity(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	details := map[string]string{}
	date := optionalQueryValue(query, "date", details)
	status := optionalQueryValue(query, "status", details)
	if len(details) > 0 {
		writeServiceError(w, r, h.logger, &domain.ValidationError{Details: details})
		return
	}
	result, err := h.bookings.ListQueue(r.Context(), identity.BusinessID, date, status)
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	bookings := make([]adminBookingResponse, 0, len(result.Bookings))
	for _, booking := range result.Bookings {
		bookings = append(bookings, toAdminBookingResponse(booking))
	}
	WriteSuccess(w, http.StatusOK, queueResponse{
		Date: result.Date,
		Summary: queueSummaryResponse{
			Total:          result.Summary.Total,
			Menunggu:       result.Summary.Menunggu,
			SedangDilayani: result.Summary.SedangDilayani,
			Selesai:        result.Summary.Selesai,
			Batal:          result.Summary.Batal,
		},
		Bookings: bookings,
	}, nil)
}

type walkInRequest struct {
	ServiceID     *string `json:"service_id"`
	Tanggal       *string `json:"tanggal"`
	JamMulai      *string `json:"jam_mulai"`
	NamaPelanggan *string `json:"nama_pelanggan"`
	NoWA          *string `json:"no_wa"`
	Catatan       *string `json:"catatan"`
	JumlahTamu    *int    `json:"jumlah_tamu"`
}

// CreateWalkIn melayani POST /api/v1/admin/bookings/walk-in (§4.2).
// Field tidak dikenal (termasuk business_id/jam_selesai) ditolak saat
// decode; validasi domain dilakukan service booking bersama.
func (h *AdminBookingHandler) CreateWalkIn(w http.ResponseWriter, r *http.Request) {
	identity, ok := adminIdentity(w, r)
	if !ok {
		return
	}
	var req walkInRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	booking, err := h.bookings.CreateWalkInBooking(r.Context(), identity.BusinessID,
		service.CreateBookingInput{
			ServiceID:     req.ServiceID,
			Tanggal:       req.Tanggal,
			JamMulai:      req.JamMulai,
			NamaPelanggan: req.NamaPelanggan,
			NoWA:          req.NoWA,
			Catatan:       req.Catatan,
			JumlahTamu:    req.JumlahTamu,
		})
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	h.logBookingChange(r, "walk-in booking created", identity, booking)
	WriteSuccess(w, http.StatusCreated, toAdminBookingResponse(booking), nil)
}

type updateStatusRequest struct {
	Status *string `json:"status"`
}

// UpdateStatus melayani PATCH /api/v1/admin/bookings/{id}/status (§4.3).
func (h *AdminBookingHandler) UpdateStatus(w http.ResponseWriter, r *http.Request) {
	identity, ok := adminIdentity(w, r)
	if !ok {
		return
	}
	var req updateStatusRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	status := ""
	if req.Status != nil {
		status = *req.Status
	}
	booking, err := h.bookings.UpdateBookingStatus(
		r.Context(), identity.BusinessID, chi.URLParam(r, "id"), status)
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	h.logBookingChange(r, "booking status updated", identity, booking)
	WriteSuccess(w, http.StatusOK, toAdminBookingResponse(booking), nil)
}

// logBookingChange mencatat event booking tanpa PII: hanya request_id,
// user_id, business_id, booking_id, status, dan sumber.
func (h *AdminBookingHandler) logBookingChange(
	r *http.Request, message string, identity reqctx.Identity, booking domain.Booking,
) {
	h.logger.InfoContext(r.Context(), message,
		slog.String("request_id", reqctx.RequestID(r.Context())),
		slog.String("user_id", identity.UserID),
		slog.String("business_id", identity.BusinessID),
		slog.String("booking_id", booking.ID),
		slog.String("status", string(booking.Status)),
		slog.String("sumber", string(booking.Sumber)),
	)
}

// optionalQueryValue mengambil query opsional yang boleh absen tetapi
// tidak boleh muncul lebih dari satu kali.
func optionalQueryValue(query map[string][]string, name string, details map[string]string) string {
	values, ok := query[name]
	if !ok || len(values) == 0 {
		return ""
	}
	if len(values) > 1 {
		details[name] = "query " + name + " hanya boleh diisi satu kali"
		return ""
	}
	return values[0]
}
