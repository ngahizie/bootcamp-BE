package middleware

import (
	"context"
	"errors"
	"net/http"

	"github.com/ngahizie/bootcamp-be/internal/domain"

	"github.com/ngahizie/bootcamp-be/internal/handler"
	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

// TokenVerifier adalah kontrak verifikasi JWT sesi untuk middleware Auth.
type TokenVerifier interface {
	VerifyToken(token string) (service.Identity, error)
}

// SessionChecker adalah kontrak opsional pemeriksaan keberadaan subjek
// sesi di store. Bila verifier mengimplementasikannya, Auth memanggilnya
// setiap request agar user yang dihapus langsung kehilangan akses
// (pentest #15, issue #58).
type SessionChecker interface {
	VerifySession(ctx context.Context, identity service.Identity) error
}

// Auth mewajibkan cookie admin_session valid dan menyimpan identitas terverifikasi ke context.
// Tanpa cookie valid request ditolak 401 sebelum mencapai handler (fail-closed).
func Auth(verifier TokenVerifier) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cookie, err := r.Cookie(service.SessionCookieName)
			if err != nil || cookie.Value == "" {
				writeUnauthorized(w)
				return
			}
			identity, err := verifier.VerifyToken(cookie.Value)
			if err != nil {
				writeUnauthorized(w)
				return
			}
			if checker, ok := verifier.(SessionChecker); ok {
				if err := checker.VerifySession(r.Context(), identity); err != nil {
					if errors.Is(err, domain.ErrInvalidCredentials) {
						writeUnauthorized(w)
						return
					}
					handler.WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Terjadi kesalahan pada server", nil)
					return
				}
			}
			ctx := reqctx.WithIdentity(r.Context(), reqctx.Identity{
				UserID:     identity.UserID,
				BusinessID: identity.BusinessID,
			})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func writeUnauthorized(w http.ResponseWriter) {
	handler.WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Sesi tidak valid atau sudah berakhir", nil)
}
