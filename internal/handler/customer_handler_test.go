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
	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

type fakeCustomerService struct {
	googleErr   error
	bookings    []domain.CustomerBooking
	gotIdentity service.CustomerIdentity
	gotLimit    int
	gotOffset   int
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
func (f *fakeCustomerService) ListBookings(_ context.Context, identity service.CustomerIdentity, limit, offset int) ([]domain.CustomerBooking, error) {
	f.gotIdentity, f.gotLimit, f.gotOffset = identity, limit, offset
	return f.bookings, nil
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
	newTestCustomerHandler(&fakeCustomerService{}).Register(rec,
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
	newTestCustomerHandler(&fakeCustomerService{googleErr: domain.ErrGoogleNotConfigured}).GoogleLogin(rec,
		customerRequest(http.MethodPost, "/api/v1/public/customers/google",
			`{"code":"x","redirect_uri":"https://app.example/callback"}`))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d body %s", rec.Code, rec.Body.String())
	}
}

func TestCustomerLogoutExpiresCookie(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestCustomerHandler(&fakeCustomerService{}).Logout(rec,
		customerRequest(http.MethodPost, "/api/v1/public/customers/logout", `{}`))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Set-Cookie"), "Max-Age=0") &&
		!strings.Contains(rec.Header().Get("Set-Cookie"), "customer_session=;") {
		t.Fatalf("status = %d cookie %s", rec.Code, rec.Header().Get("Set-Cookie"))
	}
}

func TestCustomerListBookingsRequiresSession(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestCustomerHandler(&fakeCustomerService{}).ListBookings(rec,
		customerRequest(http.MethodGet, "/api/v1/public/customers/bookings", ""))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("tanpa sesi status = %d body %s", rec.Code, rec.Body.String())
	}
}

func TestCustomerListBookingsOwnHistoryAndLimitClamp(t *testing.T) {
	fake := &fakeCustomerService{bookings: []domain.CustomerBooking{{
		ID: "b1", KodeBooking: "INV-AAAAAA", BusinessSlug: "barber-a", NamaUsaha: "Barber A",
		NamaLayanan: "Potong", Status: domain.BookingStatusPending,
		Tanggal: "2026-12-28", JamMulai: "10:00", JamSelesai: "10:30",
	}}}
	req := customerRequest(http.MethodGet,
		"/api/v1/public/customers/bookings?limit=500&offset=5&customer_id=orang-lain", "")
	req = req.WithContext(reqctx.WithCustomerIdentity(req.Context(),
		reqctx.CustomerIdentity{CustomerID: "cust-saya"}))
	rec := httptest.NewRecorder()
	newTestCustomerHandler(fake).ListBookings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body %s", rec.Code, rec.Body.String())
	}
	if fake.gotIdentity.CustomerID != "cust-saya" || fake.gotLimit != 100 || fake.gotOffset != 5 {
		t.Fatalf("identity/limit/offset = %+v %d %d", fake.gotIdentity, fake.gotLimit, fake.gotOffset)
	}
	body := rec.Body.String()
	for _, want := range []string{`"kode_booking":"INV-AAAAAA"`, `"business_slug":"barber-a"`,
		`"nama_usaha":"Barber A"`, `"waktu_mulai":"2026-12-28T10:00:00"`, `"limit":100`,
		`"booking_mode":"time_slot"`, `"jumlah_tamu":null`, `"expires_at":null`,
		`"cancel_reason":null`, `"bookings":[`, `"offset":5`} {
		if !strings.Contains(body, want) {
			t.Fatalf("body tidak memuat %s: %s", want, body)
		}
	}
	if strings.Contains(body, "no_wa") {
		t.Fatalf("no_wa bocor: %s", body)
	}
}

func TestCustomerListBookingsInvalidLimit(t *testing.T) {
	req := customerRequest(http.MethodGet, "/api/v1/public/customers/bookings?limit=abc", "")
	req = req.WithContext(reqctx.WithCustomerIdentity(req.Context(),
		reqctx.CustomerIdentity{CustomerID: "cust-saya"}))
	rec := httptest.NewRecorder()
	newTestCustomerHandler(&fakeCustomerService{}).ListBookings(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d body %s", rec.Code, rec.Body.String())
	}
}
