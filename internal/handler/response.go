package handler

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/apiresponse"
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

// WriteDomainError memetakan sentinel error domain ke HTTP dalam satu tempat.
// Error tak dikenal menjadi 500 generik + request_id; detail hanya masuk log server.
func WriteDomainError(w http.ResponseWriter, r *http.Request, logger *slog.Logger, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidCredentials):
		WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Email atau password salah", nil)
	case errors.Is(err, domain.ErrNotFound):
		WriteError(w, http.StatusNotFound, "NOT_FOUND", "Resource tidak ditemukan", nil)
	default:
		logger.ErrorContext(r.Context(), "internal error",
			slog.String("request_id", reqctx.RequestID(r.Context())),
			slog.String("error", err.Error()),
		)
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Terjadi kesalahan pada server", map[string]any{
			"request_id": reqctx.RequestID(r.Context()),
		})
	}
}
