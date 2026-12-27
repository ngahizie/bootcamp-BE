package middleware

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

type fakeVerifier struct{}

func (fakeVerifier) VerifyToken(token string) (service.Identity, error) {
	if token != "token-valid" {
		return service.Identity{}, errors.New("invalid")
	}
	return service.Identity{UserID: "u1", BusinessID: "b1"}, nil
}

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity, ok := reqctx.IdentityFromContext(r.Context())
		if !ok || identity.BusinessID != "b1" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
}

func TestAuth_RejectsMissingAndInvalidCookie(t *testing.T) {
	handler := Auth(fakeVerifier{})(okHandler())

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("tanpa cookie status = %d, want 401", rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.AddCookie(&http.Cookie{Name: service.SessionCookieName, Value: "token-palsu"})
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("cookie invalid status = %d, want 401", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.AddCookie(&http.Cookie{Name: service.SessionCookieName, Value: "token-valid"})
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("cookie valid status = %d, want 200", rec.Code)
	}
}

func TestCSRFOrigin_MutationsRequireWhitelistedOrigin(t *testing.T) {
	handler := CSRFOrigin([]string{"https://vii.web.id"})(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))

	cases := []struct {
		name    string
		method  string
		origin  string
		referer string
		want    int
	}{
		{"origin whitelist", http.MethodPost, "https://vii.web.id", "", http.StatusOK},
		{"origin asing", http.MethodPost, "https://jahat.example", "", http.StatusForbidden},
		{"tanpa origin", http.MethodPost, "", "", http.StatusForbidden},
		{"referer whitelist", http.MethodPost, "", "https://vii.web.id/dashboard", http.StatusOK},
		{"referer asing", http.MethodDelete, "", "https://jahat.example/x", http.StatusForbidden},
		{"get bebas", http.MethodGet, "", "", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/api/v1/auth/logout", nil)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.referer != "" {
				req.Header.Set("Referer", tc.referer)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Errorf("status = %d, want %d", rec.Code, tc.want)
			}
		})
	}
}

func TestLoginRateLimit_BlocksAfterLimit(t *testing.T) {
	// Handler selalu gagal (401): yang dibatasi adalah percobaan gagal;
	// login sukses me-reset counter (issue #48, lihat ratelimit_test.go).
	handler := LoginRateLimit(2, nil)(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	for i := 1; i <= 3; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
		req.RemoteAddr = "203.0.113.10:12345"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		want := http.StatusUnauthorized
		if i == 3 {
			want = http.StatusTooManyRequests
		}
		if rec.Code != want {
			t.Fatalf("request %d status = %d, want %d", i, rec.Code, want)
		}
		if i == 3 && rec.Header().Get("Retry-After") == "" {
			t.Error("429 wajib menyertakan Retry-After")
		}
	}
}
