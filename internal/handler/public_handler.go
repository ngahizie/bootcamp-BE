package handler

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

// PublicBusinessService adalah kontrak profil publik yang dibutuhkan PublicHandler.
type PublicBusinessService interface {
	GetPublicProfile(ctx context.Context, slug string) (domain.Business, []domain.Service, error)
}

// PublicHandler melayani endpoint publik tanpa autentikasi.
type PublicHandler struct {
	business PublicBusinessService
	logger   *slog.Logger
}

// NewPublicHandler membuat handler publik dari service profil usaha.
func NewPublicHandler(business PublicBusinessService, logger *slog.Logger) *PublicHandler {
	return &PublicHandler{business: business, logger: logger}
}

// fullBusinessResponse adalah bentuk business pada kontrak §2.2 dan §4.5.
// Field yang sama dipakai publik dan admin; tidak ada data sensitif di sini
// (no_wa adalah nomor publik usaha, bukan nomor pelanggan).
type fullBusinessResponse struct {
	ID                   string   `json:"id"`
	Slug                 string   `json:"slug"`
	NamaUsaha            string   `json:"nama_usaha"`
	Deskripsi            string   `json:"deskripsi"`
	Alamat               string   `json:"alamat"`
	LinkGmaps            *string  `json:"link_gmaps"`
	NoWA                 string   `json:"no_wa"`
	JamBuka              string   `json:"jam_buka"`
	JamTutup             string   `json:"jam_tutup"`
	JamIstirahatMulai    *string  `json:"jam_istirahat_mulai"`
	JamIstirahatSelesai  *string  `json:"jam_istirahat_selesai"`
	HariLiburRutin       []int    `json:"hari_libur_rutin"`
	TanggalLiburKhusus   []string `json:"tanggal_libur_khusus"`
	JamSlotTerblokir     []string `json:"jam_slot_terblokir"`
	EnableStaffSelection bool     `json:"enable_staff_selection"`
	Category             *string  `json:"category"`
	BookingMode          string   `json:"booking_mode"`
	Timezone             string   `json:"timezone"`
	FotoUtama            *string  `json:"foto_utama"`
	GaleriFoto           []string `json:"galeri_foto"`
	StatusToko           string   `json:"status_toko"`
	TutupSampaiTanggal   *string  `json:"tutup_sampai_tanggal"`
}

func toFullBusinessResponse(business domain.Business) fullBusinessResponse {
	statusToko := string(business.StatusToko)
	if statusToko == "" {
		statusToko = string(domain.StatusTokoOpen)
	}
	return fullBusinessResponse{
		ID:                   business.ID,
		Slug:                 business.Slug,
		NamaUsaha:            business.NamaUsaha,
		Deskripsi:            business.Deskripsi,
		Alamat:               business.Alamat,
		LinkGmaps:            business.LinkGmaps,
		NoWA:                 business.NoWA,
		JamBuka:              business.JamBuka,
		JamTutup:             business.JamTutup,
		JamIstirahatMulai:    business.JamIstirahatMulai,
		JamIstirahatSelesai:  business.JamIstirahatSelesai,
		HariLiburRutin:       nonNilInts(business.HariLiburRutin),
		TanggalLiburKhusus:   nonNilStrings(business.TanggalLiburKhusus),
		JamSlotTerblokir:     nonNilStrings(business.JamSlotTerblokir),
		EnableStaffSelection: business.EnableStaffSelection,
		Category:             business.Category,
		BookingMode:          bookingModeOrDefault(business.BookingMode),
		Timezone:             business.Timezone,
		FotoUtama:            business.FotoUtama,
		GaleriFoto:           nonNilStrings(business.GaleriFoto),
		StatusToko:           statusToko,
		TutupSampaiTanggal:   business.TutupSampaiTanggal,
	}
}

func nonNilInts(values []int) []int {
	if values == nil {
		return []int{}
	}
	return values
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// publicServiceResponse adalah layanan aktif pada profil publik (§2.2).
type publicServiceResponse struct {
	ID              string `json:"id"`
	NamaLayanan     string `json:"nama_layanan"`
	Harga           int64  `json:"harga"`
	DurasiMenit     int    `json:"durasi_menit"`
	TotalTables     int    `json:"total_tables"`
	MaxGuests       *int   `json:"max_guests"`
	AvailableTables *int   `json:"available_tables"`
}

// toPublicServiceResponse memetakan satu layanan domain ke response publik.
func toPublicServiceResponse(service domain.Service) publicServiceResponse {
	return publicServiceResponse{
		ID:              service.ID,
		NamaLayanan:     service.NamaLayanan,
		Harga:           service.Harga,
		DurasiMenit:     service.DurasiMenit,
		TotalTables:     service.TotalTables,
		MaxGuests:       service.MaxGuests,
		AvailableTables: service.AvailableTables,
	}
}

// bookingModeOrDefault menormalkan mode kosong (data lama/fake) ke time_slot.
func bookingModeOrDefault(mode domain.BookingMode) string {
	if mode == "" {
		return string(domain.BookingModeTimeSlot)
	}
	return string(mode)
}

// formatExpiresAt memformat expires_at RFC3339, nil tetap null di JSON.
func formatExpiresAt(expiresAt *time.Time) *string {
	if expiresAt == nil {
		return nil
	}
	formatted := expiresAt.Format(time.RFC3339)
	return &formatted
}

// formatCancelReason memformat cancel_reason, nil tetap null di JSON.
func formatCancelReason(reason *domain.CancelReason) *string {
	if reason == nil {
		return nil
	}
	formatted := string(*reason)
	return &formatted
}

func toPublicServiceResponses(services []domain.Service) []publicServiceResponse {
	responses := make([]publicServiceResponse, 0, len(services))
	for _, service := range services {
		responses = append(responses, toPublicServiceResponse(service))
	}
	return responses
}

// adminServiceResponse adalah layanan pada endpoint admin (§4.4), termasuk
// is_active dan timestamp audit dalam format RFC3339.
type adminServiceResponse struct {
	ID          string `json:"id"`
	NamaLayanan string `json:"nama_layanan"`
	Harga       int64  `json:"harga"`
	DurasiMenit int    `json:"durasi_menit"`
	IsActive    bool   `json:"is_active"`
	TotalTables int    `json:"total_tables"`
	MaxGuests   *int   `json:"max_guests"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

func toAdminServiceResponse(service domain.Service) adminServiceResponse {
	return adminServiceResponse{
		ID:          service.ID,
		NamaLayanan: service.NamaLayanan,
		Harga:       service.Harga,
		DurasiMenit: service.DurasiMenit,
		IsActive:    service.IsActive,
		TotalTables: service.TotalTables,
		MaxGuests:   service.MaxGuests,
		CreatedAt:   service.CreatedAt.Format(time.RFC3339),
		UpdatedAt:   service.UpdatedAt.Format(time.RFC3339),
	}
}

func toAdminServiceResponses(services []domain.Service) []adminServiceResponse {
	responses := make([]adminServiceResponse, 0, len(services))
	for _, service := range services {
		responses = append(responses, toAdminServiceResponse(service))
	}
	return responses
}

// GetBusinessProfile melayani GET /api/v1/businesses/{slug}: profil usaha
// publik dan hanya layanan aktif. Slug tidak dikenal menghasilkan 404.
func (h *PublicHandler) GetBusinessProfile(w http.ResponseWriter, r *http.Request) {
	business, services, err := h.business.GetPublicProfile(r.Context(), chi.URLParam(r, "slug"))
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	WriteSuccess(w, http.StatusOK, map[string]any{
		"business": toFullBusinessResponse(business),
		"services": toPublicServiceResponses(services),
	}, nil)
}
