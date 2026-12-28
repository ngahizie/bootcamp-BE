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
	registerErr error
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
func (f fakeCustomerService) Register(context.Context, service.RegisterInput) error {
	return f.registerErr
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

// TestCustomerRegisterGenericAccepted adalah regresi HTTP issue #63:
// register sukses membalas 202 generik tanpa cookie sesi dan tanpa data
// customer, sehingga akun baru dan identifier terdaftar tidak terbedakan
// dari respons ini (service menelan konflik unik; lihat tes service).
func TestCustomerRegisterGenericAccepted(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestCustomerHandler(&fakeCustomerService{}).Register(rec,
		customerRequest(http.MethodPost, "/api/v1/public/customers/register",
			`{"nama":"Sari","email":"sari@example.com","password":"password-kuat"}`))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d body %s", rec.Code, rec.Body.String())
	}
	if cookie := rec.Header().Get("Set-Cookie"); cookie != "" {
		t.Fatalf("register tidak boleh memasang cookie sesi: %s", cookie)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"success":true`) ||
		!strings.Contains(body, registerAcceptedMessage) {
		t.Fatalf("body generik tidak sesuai: %s", body)
	}
	for _, leak := range []string{"customer", "expires_in", "is_new", "sari@example.com", "token-uji"} {
		if strings.Contains(body, leak) {
			t.Fatalf("body register membocorkan %q: %s", leak, body)
		}
	}
}

// TestCustomerRegisterValidationStaysExplicit: kesalahan format tetap
// 400 dengan detail field (bukan generik), karena format adalah properti
// input pengirim, bukan keberadaan akun.
func TestCustomerRegisterValidationStaysExplicit(t *testing.T) {
	fake := &fakeCustomerService{registerErr: &domain.ValidationError{Details: map[string]string{
		"email": "format email tidak valid", "telepon": "nomor telepon tidak valid; gunakan nomor Indonesia 08xx atau 628xx",
	}}}
	rec := httptest.NewRecorder()
	newTestCustomerHandler(fake).Register(rec,
		customerRequest(http.MethodPost, "/api/v1/public/customers/register",
			`{"nama":"Sari","email":"bukan-email","telepon":"123","password":"password-kuat"}`))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d body %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{`"code":"VALIDATION_ERROR"`, `"email":"format email tidak valid"`, `"telepon":`} {
		if !strings.Contains(body, want) {
			t.Fatalf("body validasi tidak memuat %s: %s", want, body)
		}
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
