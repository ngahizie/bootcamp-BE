package handler

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ngahizie/bootcamp-be/internal/config"
	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

type fakeAuthService struct {
	loginErr error
}

func (f fakeAuthService) Login(_ context.Context, email, _ string) (service.LoginResult, error) {
	if f.loginErr != nil {
		return service.LoginResult{}, f.loginErr
	}
	return service.LoginResult{
		User: domain.User{
			ID:         "11111111-1111-4111-8111-111111111111",
			BusinessID: "22222222-2222-4222-8222-222222222222",
			Email:      email,
		},
		Business:  domain.BusinessSummary{ID: "22222222-2222-4222-8222-222222222222", NamaUsaha: "Pangkas Rapi Studio"},
		Token:     "token-rahasia",
		ExpiresIn: 86400,
	}, nil
}

func (f fakeAuthService) Me(_ context.Context, _ service.Identity) (domain.User, domain.BusinessSummary, error) {
	return domain.User{ID: "u1", Email: "owner@pangkasrapi.test"},
		domain.BusinessSummary{NamaUsaha: "Pangkas Rapi Studio"}, nil
}

func newTestAuthHandler(svc AuthService) *AuthHandler {
	return NewAuthHandler(svc, config.Config{
		CookieSecure:   true,
		CookieSameSite: "Lax",
	}, slog.New(slog.NewJSONHandler(io.Discard, nil)))
}

func newLoginRequest(body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func TestLogin_SetsCookieFlagsAndNoTokenInBody(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestAuthHandler(fakeAuthService{}).Login(rec,
		newLoginRequest(`{"email":"owner@pangkasrapi.test","password":"demo12345"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	cookie := rec.Header().Get("Set-Cookie")
	for _, want := range []string{"admin_session=token-rahasia", "Path=/", "HttpOnly", "Secure", "SameSite=Lax", "Max-Age=86400"} {
		if !strings.Contains(cookie, want) {
			t.Errorf("Set-Cookie %q tidak memuat %q", cookie, want)
		}
	}
	if strings.Contains(rec.Body.String(), "token-rahasia") || strings.Contains(rec.Body.String(), "access_token") {
		t.Errorf("body login tidak boleh memuat token: %s", rec.Body.String())
	}
}

func TestLogin_InvalidCredentialsGeneric401(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestAuthHandler(fakeAuthService{loginErr: domain.ErrInvalidCredentials}).Login(rec,
		newLoginRequest(`{"email":"owner@pangkasrapi.test","password":"salah"}`))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Email atau password salah") {
		t.Errorf("pesan harus generik: %s", rec.Body.String())
	}
	if rec.Header().Get("Set-Cookie") != "" {
		t.Error("login gagal tidak boleh memasang cookie")
	}
}

func TestLogin_RejectsUnknownFieldAndWrongContentType(t *testing.T) {
	handler := newTestAuthHandler(fakeAuthService{})

	rec := httptest.NewRecorder()
	handler.Login(rec, newLoginRequest(`{"email":"owner@pangkasrapi.test","password":"x","business_id":"tenant-lain"}`))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("field tidak dikenal status = %d, want 400", rec.Code)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "text/plain")
	rec = httptest.NewRecorder()
	handler.Login(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("content-type salah status = %d, want 415", rec.Code)
	}
}

func TestMe_RequiresIdentity(t *testing.T) {
	handler := newTestAuthHandler(fakeAuthService{})

	rec := httptest.NewRecorder()
	handler.Me(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("me tanpa identitas status = %d, want 401", rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req = req.WithContext(reqctx.WithIdentity(req.Context(), reqctx.Identity{UserID: "u1", BusinessID: "b1"}))
	rec = httptest.NewRecorder()
	handler.Me(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("me dengan identitas status = %d, body %s", rec.Code, rec.Body.String())
	}
}

func TestLogout_ExpiresCookie(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestAuthHandler(fakeAuthService{}).Logout(rec,
		httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	cookie := rec.Header().Get("Set-Cookie")
	if !strings.Contains(cookie, "admin_session=;") || !strings.Contains(cookie, "Max-Age=0") {
		t.Errorf("cookie logout harus meng-expire sesi: %q", cookie)
	}
}

// TestLogin_InternalErrorAndLogDoNotLeak membuktikan docs/security.md §9.5:
// error 500 tidak memuat SQL/path/stack, dan log login gagal tidak memuat
// password/email (OWASP A09/A10).
func TestLogin_InternalErrorAndLogDoNotLeak(t *testing.T) {
	internal := errors.New("pq: SELECT password_hash FROM users; /home/app/internal/service/auth.go:42 goroutine 1 [running]")
	rec := httptest.NewRecorder()
	newTestAuthHandler(fakeAuthService{loginErr: internal}).Login(rec,
		newLoginRequest(`{"email":"owner@pangkasrapi.test","password":"demo12345"}`))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	for _, leaked := range []string{"pq:", "SELECT", "password_hash", "/home/app", "goroutine", "demo12345"} {
		if strings.Contains(rec.Body.String(), leaked) {
			t.Errorf("body 500 membocorkan %q: %s", leaked, rec.Body.String())
		}
	}

	var buf bytes.Buffer
	handler := NewAuthHandler(fakeAuthService{loginErr: domain.ErrInvalidCredentials},
		config.Config{CookieSecure: true, CookieSameSite: "Lax"},
		slog.New(slog.NewJSONHandler(&buf, nil)))
	rec = httptest.NewRecorder()
	handler.Login(rec, newLoginRequest(`{"email":"owner@pangkasrapi.test","password":"password-rahasia"}`))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("login gagal status = %d, want 401", rec.Code)
	}
	for _, leaked := range []string{"password-rahasia", "owner@pangkasrapi.test"} {
		if strings.Contains(buf.String(), leaked) {
			t.Errorf("log login gagal membocorkan %q: %s", leaked, buf.String())
		}
	}
}
