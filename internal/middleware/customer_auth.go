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

// CustomerTokenVerifier adalah kontrak verifikasi JWT pelanggan.
type CustomerTokenVerifier interface {
	VerifyCustomerToken(token string) (service.CustomerIdentity, error)
}

// CustomerSessionChecker adalah kontrak opsional pemeriksaan keberadaan
// subjek sesi pelanggan (pentest #15, issue #58).
type CustomerSessionChecker interface {
	VerifyCustomerSession(ctx context.Context, identity service.CustomerIdentity) error
}

// CustomerAuth mewajibkan cookie customer_session valid. Token admin
// ditolak karena tidak membawa klaim typ=customer (fail-closed).
func CustomerAuth(verifier CustomerTokenVerifier) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cookie, err := r.Cookie(service.CustomerSessionCookieName)
			if err != nil || cookie.Value == "" {
				writeUnauthorized(w)
				return
			}
			identity, err := verifier.VerifyCustomerToken(cookie.Value)
			if err != nil {
				writeUnauthorized(w)
				return
			}
			if checker, ok := verifier.(CustomerSessionChecker); ok {
				if err := checker.VerifyCustomerSession(r.Context(), identity); err != nil {
					if errors.Is(err, domain.ErrInvalidCredentials) {
						writeUnauthorized(w)
						return
					}
					handler.WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Terjadi kesalahan pada server", nil)
					return
				}
			}
			ctx := reqctx.WithCustomerIdentity(r.Context(), reqctx.CustomerIdentity{
				CustomerID: identity.CustomerID,
			})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
