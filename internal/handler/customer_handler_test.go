package handler

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ngahizie/bootcamp-be/internal/config"
	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

type fakeCustomerService struct {
	googleErr error
}

func (f fakeCustomerService) result() service.CustomerLoginResult {
	telepon := "6281234567890"
	return service.CustomerLoginResult{
		Customer: domain.Customer{
			ID: "11111111-1111-4111-8111-111111111111", Nama: "Sari",
			Email: "sari@example.com", Telepon: &telepon, Kota: "Cianjur",
			Provider: "local",
		},
		Token: "token-uji", ExpiresIn: 86400, IsNew: true,
	}
}
func (f fakeCustomerService) Register(context.Context, service.RegisterInput) (service.CustomerLoginResult, error) {
	return f.result(), nil
}
func (f fakeCustomerService) Login(context.Context, string, string) (service.CustomerLoginResult, error) {
	return f.result(), nil
}
func (f fakeCustomerService) GoogleLogin(context.Context, string, string) (service.CustomerLoginResult, error) {
	if f.googleErr != nil {
		return service.CustomerLoginResult{}, f.googleErr
	}
	return f.result(), nil
}
func (f fakeCustomerService) Me(context.Context, service.CustomerIdentity) (domain.Customer, error) {
	return f.result().Customer, nil
}
func (f fakeCustomerService) UpdateProfile(context.Context, service.CustomerIdentity, service.UpdateProfileInput) (domain.Customer, error) {
	return f.result().Customer, nil
}

func newTestCustomerHandler(svc CustomerService) *CustomerHandler {
	return NewCustomerHandler(svc, config.Config{
		CookieSecure: true, CookieSameSite: "Lax",
	}, slog.New(slog.NewJSONHandler(io.Discard, nil)))
}

func customerRequest(method, path, body string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func TestCustomerRegisterSetsSessionCookie(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestCustomerHandler(fakeCustomerService{}).Register(rec,
		customerRequest(http.MethodPost, "/api/v1/public/customers/register",
			`{"nama":"Sari","email":"sari@example.com","password":"password-kuat"}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d body %s", rec.Code, rec.Body.String())
	}
	cookie := rec.Header().Get("Set-Cookie")
	if !strings.Contains(cookie, "customer_session=") || !strings.Contains(cookie, "HttpOnly") ||
		!strings.Contains(cookie, "Secure") {
		t.Fatalf("cookie = %s", cookie)
	}
	if strings.Contains(rec.Body.String(), "token-uji") {
		t.Fatal("token bocor ke body")
	}
}

func TestCustomerGoogleNotConfigured503(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestCustomerHandler(fakeCustomerService{googleErr: domain.ErrGoogleNotConfigured}).GoogleLogin(rec,
		customerRequest(http.MethodPost, "/api/v1/public/customers/google",
			`{"code":"x","redirect_uri":"https://app.example/callback"}`))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d body %s", rec.Code, rec.Body.String())
	}
}

func TestCustomerLogoutExpiresCookie(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestCustomerHandler(fakeCustomerService{}).Logout(rec,
		customerRequest(http.MethodPost, "/api/v1/public/customers/logout", `{}`))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Set-Cookie"), "Max-Age=0") &&
		!strings.Contains(rec.Header().Get("Set-Cookie"), "customer_session=;") {
		t.Fatalf("status = %d cookie %s", rec.Code, rec.Header().Get("Set-Cookie"))
	}
}
