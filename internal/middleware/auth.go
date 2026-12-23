package middleware

import (
	"net/http"

	"github.com/ngahizie/bootcamp-be/internal/handler"
	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

// TokenVerifier adalah kontrak verifikasi JWT sesi untuk middleware Auth.
type TokenVerifier interface {
	VerifyToken(token string) (service.Identity, error)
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
