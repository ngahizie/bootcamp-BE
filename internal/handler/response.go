package handler

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/apiresponse"
	"github.com/ngahizie/bootcamp-be/internal/pkg/redact"
	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
)

// WriteSuccess menulis response sukses dengan envelope standar API.
// Semua handler wajib memakai fungsi ini agar format response konsisten.
func WriteSuccess(w http.ResponseWriter, status int, data, meta any) {
	apiresponse.WriteSuccess(w, status, data, meta)
}

// WriteError menulis response error dengan envelope standar API.
// Pesan error tidak boleh memuat detail internal (SQL, stack, path file, DSN).
func WriteError(w http.ResponseWriter, status int, code, message string, details map[string]any) {
	apiresponse.WriteError(w, status, code, message, details)
}

// NoStore menandai response berisi data sensitif agar tidak disimpan cache mana pun.
func NoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
}

// writeServiceError memetakan error domain/service ke envelope standar:
// ErrNotFound menjadi 404 seragam (termasuk resource tenant lain),
// ValidationError menjadi 400 dengan detail per field yang aman, dan error
// lain menjadi 500 generik dengan request_id (detail hanya di log server).
func writeServiceError(w http.ResponseWriter, r *http.Request, logger *slog.Logger, err error) {
	var validationErr *domain.ValidationError
	switch {
	case errors.Is(err, domain.ErrInvalidCredentials):
		WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Email atau password salah", nil)
	case errors.Is(err, domain.ErrConflict):
		WriteError(w, http.StatusConflict, "CONFLICT", "Data sudah terdaftar, silakan masuk atau gunakan data lain", nil)
	case errors.Is(err, domain.ErrGoogleNotConfigured):
		WriteError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Login Google belum dikonfigurasi", nil)
	case errors.Is(err, domain.ErrNotFound):
		WriteError(w, http.StatusNotFound, "NOT_FOUND", "Resource tidak ditemukan", nil)
	case errors.Is(err, domain.ErrServiceInactive):
		WriteError(w, http.StatusBadRequest, "SERVICE_INACTIVE", "Layanan tidak aktif", nil)
	case errors.Is(err, domain.ErrStoreClosed):
		WriteError(w, http.StatusBadRequest, "STORE_CLOSED",
			"Toko sedang tutup dan tidak menerima booking baru", nil)
	case errors.Is(err, domain.ErrSlotConflict):
		WriteError(w, http.StatusConflict, "SLOT_ALREADY_BOOKED",
			"Maaf, slot jam ini baru saja terisi. Silakan pilih jam lain", nil)
	case errors.Is(err, domain.ErrTablesFull):
		WriteError(w, http.StatusConflict, "TABLES_FULL",
			"Maaf, semua meja sedang terisi. Silakan coba lagi nanti", nil)
	case errors.Is(err, domain.ErrBookingLimit):
		// Kontrak §1: 429 wajib menyertakan Retry-After (detik). Batas
		// booking per WA per tanggal hanya longgar bila ada booking yang
		// batal/selesai atau tanggal berganti, jadi nilai konservatif 1 jam.
		w.Header().Set("Retry-After", "3600")
		WriteError(w, http.StatusTooManyRequests, "RATE_LIMITED",
			"Batas booking aktif untuk nomor WhatsApp ini sudah tercapai", nil)
	case errors.Is(err, domain.ErrInvalidStatusTransition):
		WriteError(w, http.StatusBadRequest, "INVALID_STATUS_TRANSITION",
			"Perubahan status tidak diizinkan dari status saat ini", nil)
	case errors.Is(err, domain.ErrOutsideOperationalHours):
		WriteError(w, http.StatusBadRequest, "OUTSIDE_OPERATIONAL_HOURS",
			"Tanggal atau jam berada di luar jam operasional", nil)
	case errors.As(err, &validationErr):
		details := make(map[string]any, len(validationErr.Details))
		for field, message := range validationErr.Details {
			details[field] = message
		}
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Data yang dikirim tidak valid", details)
	default:
		logger.ErrorContext(r.Context(), "request failed",
			slog.String("request_id", reqctx.RequestID(r.Context())),
			slog.String("method", r.Method),
			slog.String("path", redact.Path(r.URL.Path)),
			slog.String("error", err.Error()),
		)
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Terjadi kesalahan pada server", map[string]any{
			"request_id": reqctx.RequestID(r.Context()),
		})
	}
}
