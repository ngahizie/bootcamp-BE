package handler

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

// PublicSlotService adalah kontrak daftar slot yang dibutuhkan SlotHandler.
type PublicSlotService interface {
	ListSlots(ctx context.Context, slug, serviceID, date string) (service.SlotListResult, error)
}

// SlotHandler melayani endpoint daftar slot kosong publik tanpa autentikasi.
type SlotHandler struct {
	slots  PublicSlotService
	logger *slog.Logger
}

// NewSlotHandler membuat handler slot dari service daftar slot.
func NewSlotHandler(slots PublicSlotService, logger *slog.Logger) *SlotHandler {
	return &SlotHandler{slots: slots, logger: logger}
}

type slotResponse struct {
	JamMulai        string `json:"jam_mulai"`
	JamSelesai      string `json:"jam_selesai"`
	AvailableTables *int   `json:"available_tables"`
}

type slotListResponse struct {
	Date            string         `json:"date"`
	IsHoliday       bool           `json:"is_holiday"`
	HolidayReason   *string        `json:"holiday_reason"`
	ServiceID       string         `json:"service_id"`
	DurasiMenit     int            `json:"durasi_menit"`
	Slots           []slotResponse `json:"slots"`
	BookingMode     string         `json:"booking_mode"`
	TotalTables     int            `json:"total_tables"`
	MaxGuests       *int           `json:"max_guests"`
	AvailableTables *int           `json:"available_tables"`
}

// ListSlots melayani GET /api/v1/businesses/{slug}/slots?service_id=&date=
// (api-contract.md §2.3). Kedua query wajib ada tepat satu kali; format
// tanggal divalidasi service. Usaha/layanan tidak ada atau milik tenant
// lain menghasilkan 404 seragam, layanan nonaktif 400 SERVICE_INACTIVE.
func (h *SlotHandler) ListSlots(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	details := map[string]string{}
	serviceID := singleQueryValue(query, "service_id", details)
	date := singleQueryValue(query, "date", details)
	if len(details) > 0 {
		writeServiceError(w, r, h.logger, &domain.ValidationError{Details: details})
		return
	}

	result, err := h.slots.ListSlots(r.Context(), chi.URLParam(r, "slug"), serviceID, date)
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	slots := make([]slotResponse, 0, len(result.Slots))
	for _, slot := range result.Slots {
		slots = append(slots, slotResponse{
			JamMulai: slot.JamMulai, JamSelesai: slot.JamSelesai,
			AvailableTables: slot.AvailableTables,
		})
	}
	WriteSuccess(w, http.StatusOK, slotListResponse{
		Date:            result.Date,
		IsHoliday:       result.IsHoliday,
		HolidayReason:   result.HolidayReason,
		ServiceID:       result.ServiceID,
		DurasiMenit:     result.DurationMinutes,
		Slots:           slots,
		BookingMode:     bookingModeOrDefault(result.BookingMode),
		TotalTables:     result.TotalTables,
		MaxGuests:       result.MaxGuests,
		AvailableTables: result.AvailableTables,
	}, nil)
}

// singleQueryValue mengambil query wajib yang harus muncul tepat satu kali
// dan tidak kosong; pelanggaran dicatat ke details validasi per field.
func singleQueryValue(query map[string][]string, name string, details map[string]string) string {
	values, ok := query[name]
	if !ok || len(values) == 0 || values[0] == "" {
		details[name] = "query " + name + " wajib diisi"
		return ""
	}
	if len(values) > 1 {
		details[name] = "query " + name + " hanya boleh diisi satu kali"
		return ""
	}
	return values[0]
}
