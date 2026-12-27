package handler

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

// AdminBusinessService adalah kontrak pengaturan usaha yang dibutuhkan AdminHandler.
type AdminBusinessService interface {
	GetAdminBusiness(ctx context.Context, businessID string) (domain.Business, error)
	UpdateAdminBusiness(ctx context.Context, businessID string, input service.UpdateBusinessInput) (domain.Business, error)
	UpdateBusinessStatus(ctx context.Context, businessID string, input service.BusinessStatusInput) (service.BusinessStatusResult, error)
}

// AdminServiceService adalah kontrak CRUD layanan yang dibutuhkan AdminHandler.
type AdminServiceService interface {
	ListServices(ctx context.Context, businessID string) ([]domain.Service, error)
	CreateService(ctx context.Context, businessID string, input service.ServiceInput) (domain.Service, error)
	UpdateService(ctx context.Context, businessID, serviceID string, input service.ServiceInput) (domain.Service, error)
	ToggleService(ctx context.Context, businessID, serviceID string) (domain.Service, error)
}

// AdminHandler melayani endpoint /api/v1/admin/* untuk pengaturan usaha dan
// layanan. business_id selalu diambil dari identitas JWT di context yang
// dipasang middleware Auth, tidak pernah dari body/query/path.
type AdminHandler struct {
	business AdminBusinessService
	services AdminServiceService
	logger   *slog.Logger
}

// NewAdminHandler membuat handler admin dari service usaha dan layanan.
func NewAdminHandler(business AdminBusinessService, services AdminServiceService, logger *slog.Logger) *AdminHandler {
	return &AdminHandler{business: business, services: services, logger: logger}
}

// identity mengambil identitas admin terverifikasi dari context.
// Mengembalikan ok=false dan menulis 401 bila middleware Auth belum berjalan
// (fail-closed, pertahanan berlapis di luar router).
func (h *AdminHandler) identity(w http.ResponseWriter, r *http.Request) (reqctx.Identity, bool) {
	return adminIdentity(w, r)
}

// adminIdentity mengambil identitas admin terverifikasi dari context dan
// menandai response no-store. Mengembalikan ok=false dan menulis 401 bila
// middleware Auth belum berjalan (fail-closed).
func adminIdentity(w http.ResponseWriter, r *http.Request) (reqctx.Identity, bool) {
	w.Header().Set("Cache-Control", "no-store")
	identity, ok := reqctx.IdentityFromContext(r.Context())
	if !ok {
		WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Sesi tidak valid atau sudah berakhir", nil)
		return reqctx.Identity{}, false
	}
	return identity, true
}

// logChange mencatat perubahan pengaturan/layanan sebagai event keamanan
// tanpa PII: hanya request_id, user_id, business_id, dan resource terkait.
func (h *AdminHandler) logChange(r *http.Request, message string, identity reqctx.Identity, serviceID string) {
	attrs := []any{
		slog.String("request_id", reqctx.RequestID(r.Context())),
		slog.String("user_id", identity.UserID),
		slog.String("business_id", identity.BusinessID),
	}
	if serviceID != "" {
		attrs = append(attrs, slog.String("service_id", serviceID))
	}
	h.logger.InfoContext(r.Context(), message, attrs...)
}

// GetBusiness melayani GET /api/v1/admin/business: pengaturan lengkap tenant.
func (h *AdminHandler) GetBusiness(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.identity(w, r)
	if !ok {
		return
	}
	business, err := h.business.GetAdminBusiness(r.Context(), identity.BusinessID)
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	WriteSuccess(w, http.StatusOK, map[string]any{
		"business": toFullBusinessResponse(business),
	}, nil)
}

type updateBusinessRequest struct {
	NamaUsaha            *string   `json:"nama_usaha"`
	Deskripsi            *string   `json:"deskripsi"`
	Alamat               *string   `json:"alamat"`
	LinkGmaps            *string   `json:"link_gmaps"`
	NoWA                 *string   `json:"no_wa"`
	JamBuka              *string   `json:"jam_buka"`
	JamTutup             *string   `json:"jam_tutup"`
	JamIstirahatMulai    *string   `json:"jam_istirahat_mulai"`
	JamIstirahatSelesai  *string   `json:"jam_istirahat_selesai"`
	HariLiburRutin       *[]int    `json:"hari_libur_rutin"`
	TanggalLiburKhusus   *[]string `json:"tanggal_libur_khusus"`
	EnableStaffSelection *bool     `json:"enable_staff_selection"`
	JamSlotTerblokir     *[]string `json:"jam_slot_terblokir"`
	FotoUtama            *string   `json:"foto_utama"`
	GaleriFoto           *[]string `json:"galeri_foto"`
	StatusToko           *string   `json:"status_toko"`
	TutupSampaiTanggal   *string   `json:"tutup_sampai_tanggal"`
}

// UpdateBusiness melayani PUT /api/v1/admin/business dengan body penuh §4.5.
// Field tidak dikenal (termasuk slug/business_id) ditolak saat decode;
// validasi domain dilakukan service dan hasilnya 400 dengan detail per field.
func (h *AdminHandler) UpdateBusiness(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.identity(w, r)
	if !ok {
		return
	}
	var req updateBusinessRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	business, err := h.business.UpdateAdminBusiness(r.Context(), identity.BusinessID, service.UpdateBusinessInput{
		NamaUsaha:            req.NamaUsaha,
		Deskripsi:            req.Deskripsi,
		Alamat:               req.Alamat,
		LinkGmaps:            req.LinkGmaps,
		NoWA:                 req.NoWA,
		JamBuka:              req.JamBuka,
		JamTutup:             req.JamTutup,
		JamIstirahatMulai:    req.JamIstirahatMulai,
		JamIstirahatSelesai:  req.JamIstirahatSelesai,
		HariLiburRutin:       req.HariLiburRutin,
		TanggalLiburKhusus:   req.TanggalLiburKhusus,
		EnableStaffSelection: req.EnableStaffSelection,
		JamSlotTerblokir:     req.JamSlotTerblokir,
		FotoUtama:            req.FotoUtama,
		GaleriFoto:           req.GaleriFoto,
		StatusToko:           req.StatusToko,
		TutupSampaiTanggal:   req.TutupSampaiTanggal,
	})
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	h.logChange(r, "business settings updated", identity, "")
	WriteSuccess(w, http.StatusOK, map[string]any{
		"business": toFullBusinessResponse(business),
	}, nil)
}

type updateBusinessStatusRequest struct {
	Action *string `json:"action"`
	Date   *string `json:"date"`
}

// UpdateBusinessStatus melayani PATCH /api/v1/admin/business/status (issue
// #35): aksi tutup/buka toko dengan penanganan antrean aktif. Tenant selalu
// dari JWT; body hanya action (wajib) dan date (opsional). Response memuat
// business terbaru dan cancelled_count (jumlah booking dibatalkan).
func (h *AdminHandler) UpdateBusinessStatus(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.identity(w, r)
	if !ok {
		return
	}
	var req updateBusinessStatusRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	action := ""
	if req.Action != nil {
		action = *req.Action
	}
	date := ""
	if req.Date != nil {
		date = *req.Date
	}
	result, err := h.business.UpdateBusinessStatus(r.Context(), identity.BusinessID, service.BusinessStatusInput{
		Action: action,
		Date:   date,
	})
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	h.logChange(r, "business status updated", identity, "")
	WriteSuccess(w, http.StatusOK, map[string]any{
		"business":        toFullBusinessResponse(result.Business),
		"cancelled_count": result.CancelledCount,
	}, nil)
}

// ListServices melayani GET /api/v1/admin/services: semua layanan tenant
// termasuk nonaktif, urut created_at lalu id.
func (h *AdminHandler) ListServices(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.identity(w, r)
	if !ok {
		return
	}
	services, err := h.services.ListServices(r.Context(), identity.BusinessID)
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	WriteSuccess(w, http.StatusOK, map[string]any{
		"services": toAdminServiceResponses(services),
	}, nil)
}

type serviceRequest struct {
	NamaLayanan *string `json:"nama_layanan"`
	Harga       *int64  `json:"harga"`
	DurasiMenit *int    `json:"durasi_menit"`
	IsActive    *bool   `json:"is_active"`
	TotalTables *int    `json:"total_tables"`
	MaxGuests   *int    `json:"max_guests"`
}

func (req serviceRequest) toInput() service.ServiceInput {
	return service.ServiceInput{
		NamaLayanan: req.NamaLayanan,
		Harga:       req.Harga,
		DurasiMenit: req.DurasiMenit,
		IsActive:    req.IsActive,
		TotalTables: req.TotalTables,
		MaxGuests:   req.MaxGuests,
	}
}

// CreateService melayani POST /api/v1/admin/services dan mengembalikan 201.
// Harga desimal/string ditolak saat decode karena field bertipe integer.
func (h *AdminHandler) CreateService(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.identity(w, r)
	if !ok {
		return
	}
	var req serviceRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	created, err := h.services.CreateService(r.Context(), identity.BusinessID, req.toInput())
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	h.logChange(r, "service created", identity, created.ID)
	WriteSuccess(w, http.StatusCreated, map[string]any{
		"service": toAdminServiceResponse(created),
	}, nil)
}

// UpdateService melayani PUT /api/v1/admin/services/{id} (update penuh).
// ID tenant lain/tidak ada/tidak valid menghasilkan 404 seragam.
func (h *AdminHandler) UpdateService(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.identity(w, r)
	if !ok {
		return
	}
	var req serviceRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	updated, err := h.services.UpdateService(r.Context(), identity.BusinessID, chi.URLParam(r, "id"), req.toInput())
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	h.logChange(r, "service updated", identity, updated.ID)
	WriteSuccess(w, http.StatusOK, map[string]any{
		"service": toAdminServiceResponse(updated),
	}, nil)
}

// ToggleService melayani PATCH /api/v1/admin/services/{id}/toggle:
// membalikkan is_active tanpa menghapus layanan (soft disable).
func (h *AdminHandler) ToggleService(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.identity(w, r)
	if !ok {
		return
	}
	updated, err := h.services.ToggleService(r.Context(), identity.BusinessID, chi.URLParam(r, "id"))
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	h.logChange(r, "service toggled", identity, updated.ID)
	WriteSuccess(w, http.StatusOK, map[string]any{
		"service": toAdminServiceResponse(updated),
	}, nil)
}
