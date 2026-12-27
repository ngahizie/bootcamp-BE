package handler

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

type fakePublicBookingBusinessLookup struct {
	business domain.Business
	err      error
	gotSlug  string
}

func (f *fakePublicBookingBusinessLookup) GetPublicBusinessBySlug(
	_ context.Context, slug string,
) (domain.Business, error) {
	f.gotSlug = slug
	return f.business, f.err
}

type fakePublicBookingCreator struct {
	booking       domain.Booking
	err           error
	gotBusinessID string
	gotCustomerID *string
	gotInput      service.CreateBookingInput
}

func (f *fakePublicBookingCreator) CreateOnlineBooking(
	_ context.Context, businessID string, customerID *string, input service.CreateBookingInput,
) (domain.Booking, error) {
	f.gotBusinessID = businessID
	f.gotCustomerID = customerID
	f.gotInput = input
	return f.booking, f.err
}

type fakePublicBookingCustomerVerifier struct {
	identity service.CustomerIdentity
	err      error
	gotToken string
}

func (f *fakePublicBookingCustomerVerifier) VerifyCustomerToken(
	token string,
) (service.CustomerIdentity, error) {
	f.gotToken = token
	return f.identity, f.err
}

func publicBookingRequest(body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/bookings", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func testPublicBooking() domain.Booking {
	wa := "6281234567890"
	return domain.Booking{
		ID: "33333333-3333-3333-3333-333333333333", BusinessID: "22222222-2222-2222-2222-222222222222",
		ServiceID: "44444444-4444-4444-4444-444444444444", KodeBooking: "INV-7K4M92",
		Tanggal: "2026-12-23", JamMulai: "10:30", JamSelesai: "11:00",
		NamaPelanggan: "Budi Santoso", NoWA: &wa,
		Status: domain.BookingStatusPending, Sumber: domain.BookingSourceOnline,
		Service: domain.Service{
			ID: "44444444-4444-4444-4444-444444444444", NamaLayanan: "Potong Rambut",
			Harga: 35000, DurasiMenit: 30,
		},
	}
}

func TestPublicBookingHandler_CreateBooking(t *testing.T) {
	lookup := &fakePublicBookingBusinessLookup{business: domain.Business{
		ID: "22222222-2222-2222-2222-222222222222", NamaUsaha: "Pangkas Rapi Studio",
	}}
	creator := &fakePublicBookingCreator{booking: testPublicBooking()}
	handler := NewPublicBookingHandler(lookup, creator, nil, slog.New(slog.NewJSONHandler(io.Discard, nil)))

	rec := httptest.NewRecorder()
	handler.CreateBooking(rec, publicBookingRequest(`{
		"business_slug":"pangkas-rapi-studio",
		"service_id":"44444444-4444-4444-4444-444444444444",
		"tanggal":"2026-12-23","jam_mulai":"10:30",
		"nama_pelanggan":"Budi Santoso","no_wa":"0812-3456-7890",
		"catatan":"Potong samping tipis"}`))
	body := rec.Body.String()
	if rec.Code != http.StatusCreated {
		t.Fatalf("status %d body %s", rec.Code, body)
	}
	for _, want := range []string{
		`"kode_booking":"INV-7K4M92"`, `"status":"menunggu"`, `"sumber":"online"`,
		`"jam_selesai":"11:00"`, `"no_wa_masked":"0812-****-7890"`,
		`"nama_layanan":"Potong Rambut"`, `"nama_usaha":"Pangkas Rapi Studio"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body tidak memuat %s: %s", want, body)
		}
	}
	if strings.Contains(body, "6281234567890") || strings.Contains(body, "081234567890") ||
		strings.Contains(body, `"no_wa"`) {
		t.Errorf("response publik membocorkan nomor WA penuh: %s", body)
	}
	if lookup.gotSlug != "pangkas-rapi-studio" {
		t.Errorf("slug di-resolve %q", lookup.gotSlug)
	}
	if creator.gotBusinessID != "22222222-2222-2222-2222-222222222222" {
		t.Errorf("business_id harus dari slug yang di-resolve, got %q", creator.gotBusinessID)
	}
	if creator.gotCustomerID != nil {
		t.Errorf("tanpa cookie customer_id harus nil (tamu), got %v", creator.gotCustomerID)
	}
	if creator.gotInput.ServiceID == nil || *creator.gotInput.ServiceID != "44444444-4444-4444-4444-444444444444" ||
		creator.gotInput.NoWA == nil || *creator.gotInput.NoWA != "0812-3456-7890" {
		t.Errorf("input service tidak diteruskan apa adanya: %+v", creator.gotInput)
	}
}

func TestPublicBookingHandler_ValidationAndErrorMapping(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	newHandler := func(creatorErr error) (*PublicBookingHandler, *fakePublicBookingBusinessLookup, *fakePublicBookingCreator) {
		lookup := &fakePublicBookingBusinessLookup{business: domain.Business{
			ID: "22222222-2222-2222-2222-222222222222", NamaUsaha: "Usaha A",
		}}
		creator := &fakePublicBookingCreator{booking: testPublicBooking(), err: creatorErr}
		return NewPublicBookingHandler(lookup, creator, nil, logger), lookup, creator
	}

	validBody := `{"business_slug":"usaha-a","service_id":"44444444-4444-4444-4444-444444444444",
		"tanggal":"2026-12-23","jam_mulai":"10:30","nama_pelanggan":"Budi Santoso","no_wa":"081234567890"}`

	// Field tak dikenal termasuk jam_selesai ditolak 400 VALIDATION_ERROR.
	handler, _, _ := newHandler(nil)
	rec := httptest.NewRecorder()
	handler.CreateBooking(rec, publicBookingRequest(strings.Replace(validBody,
		`"no_wa":"081234567890"`, `"no_wa":"081234567890","jam_selesai":"11:00"`, 1)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "VALIDATION_ERROR") ||
		!strings.Contains(rec.Body.String(), "jam_selesai") {
		t.Errorf("jam_selesai dari client status %d body %s", rec.Code, rec.Body.String())
	}

	// business_slug kosong/hilang ditolak sebelum lookup.
	handler, lookup, _ := newHandler(nil)
	rec = httptest.NewRecorder()
	handler.CreateBooking(rec, publicBookingRequest(strings.Replace(validBody,
		`"business_slug":"usaha-a",`, "", 1)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "business_slug") {
		t.Errorf("business_slug hilang status %d body %s", rec.Code, rec.Body.String())
	}
	if lookup.gotSlug != "" {
		t.Errorf("lookup tidak boleh dipanggil saat slug kosong, got %q", lookup.gotSlug)
	}

	// Slug tidak dikenal → 404.
	handler, lookup, _ = newHandler(nil)
	lookup.business, lookup.err = domain.Business{}, domain.ErrNotFound
	rec = httptest.NewRecorder()
	handler.CreateBooking(rec, publicBookingRequest(validBody))
	if rec.Code != http.StatusNotFound {
		t.Errorf("slug asing status %d body %s", rec.Code, rec.Body.String())
	}

	// Error domain dari service dipetakan ke status kontrak.
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
		wantRetry  bool
	}{
		{name: "slot conflict", err: domain.ErrSlotConflict, wantStatus: http.StatusConflict, wantCode: "SLOT_ALREADY_BOOKED"},
		{name: "batas WA", err: domain.ErrBookingLimit, wantStatus: http.StatusTooManyRequests, wantCode: "RATE_LIMITED", wantRetry: true},
		{name: "layanan nonaktif", err: domain.ErrServiceInactive, wantStatus: http.StatusBadRequest, wantCode: "SERVICE_INACTIVE"},
		{name: "di luar jam", err: domain.ErrOutsideOperationalHours, wantStatus: http.StatusBadRequest, wantCode: "OUTSIDE_OPERATIONAL_HOURS"},
		{name: "tidak ditemukan", err: domain.ErrNotFound, wantStatus: http.StatusNotFound, wantCode: "NOT_FOUND"},
		{name: "validasi", err: &domain.ValidationError{Details: map[string]string{"no_wa": "invalid"}},
			wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler, _, _ := newHandler(tc.err)
			rec := httptest.NewRecorder()
			handler.CreateBooking(rec, publicBookingRequest(validBody))
			body := rec.Body.String()
			if rec.Code != tc.wantStatus || !strings.Contains(body, tc.wantCode) {
				t.Fatalf("status %d body %s, want %d %s", rec.Code, body, tc.wantStatus, tc.wantCode)
			}
			if tc.wantRetry && rec.Header().Get("Retry-After") == "" {
				t.Errorf("429 batas WA wajib menyertakan header Retry-After")
			}
		})
	}

	// Invariant: booking online tanpa no_wa tidak boleh dikirim sebagai 201.
	handler, _, creator := newHandler(nil)
	creator.booking = testPublicBooking()
	creator.booking.NoWA = nil
	rec = httptest.NewRecorder()
	handler.CreateBooking(rec, publicBookingRequest(validBody))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "INV-7K4M92") {
		t.Errorf("no_wa nil status %d body %s", rec.Code, rec.Body.String())
	}
}

// TestPublicBookingHandler_OptionalCustomerSession membuktikan issue #49 di
// level handler: cookie customer_session valid meneruskan customer_id ke
// service, sedangkan cookie tidak valid (termasuk token admin yang ditolak
// verifier typ=customer) tetap booking tamu 201, bukan 401.
func TestPublicBookingHandler_OptionalCustomerSession(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	validBody := `{"business_slug":"usaha-a","service_id":"44444444-4444-4444-4444-444444444444",` +
		`"tanggal":"2026-12-23","jam_mulai":"10:30","nama_pelanggan":"Sari","no_wa":"081234567890"}`
	customerID := "11111111-1111-4111-8111-111111111111"

	cases := []struct {
		name         string
		cookieValue  string
		verifier     *fakePublicBookingCustomerVerifier
		wantCustomer *string
	}{
		{
			name:        "sesi pelanggan valid menautkan customer_id",
			cookieValue: "token-pelanggan-valid",
			verifier: &fakePublicBookingCustomerVerifier{
				identity: service.CustomerIdentity{CustomerID: customerID},
			},
			wantCustomer: &customerID,
		},
		{
			name:        "cookie tidak valid tetap tamu",
			cookieValue: "token-ngaco",
			verifier: &fakePublicBookingCustomerVerifier{
				err: domain.ErrInvalidCredentials,
			},
		},
		{
			name:        "token admin di cookie pelanggan tetap tamu",
			cookieValue: "token-admin",
			verifier: &fakePublicBookingCustomerVerifier{
				err: domain.ErrInvalidCredentials,
			},
		},
		{
			name:     "tanpa cookie tetap tamu",
			verifier: &fakePublicBookingCustomerVerifier{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lookup := &fakePublicBookingBusinessLookup{business: domain.Business{
				ID: "22222222-2222-2222-2222-222222222222", NamaUsaha: "Usaha A",
			}}
			creator := &fakePublicBookingCreator{booking: testPublicBooking()}
			handler := NewPublicBookingHandler(lookup, creator, tc.verifier, logger)
			req := publicBookingRequest(validBody)
			if tc.cookieValue != "" {
				req.AddCookie(&http.Cookie{
					Name: service.CustomerSessionCookieName, Value: tc.cookieValue,
				})
			}
			rec := httptest.NewRecorder()
			handler.CreateBooking(rec, req)
			if rec.Code != http.StatusCreated {
				t.Fatalf("status %d body %s, want 201 (bukan 401)", rec.Code, rec.Body.String())
			}
			switch {
			case tc.wantCustomer == nil && creator.gotCustomerID != nil:
				t.Errorf("customer_id = %v, want nil (tamu)", *creator.gotCustomerID)
			case tc.wantCustomer != nil && creator.gotCustomerID == nil:
				t.Error("customer_id nil, want terisi dari sesi")
			case tc.wantCustomer != nil && *creator.gotCustomerID != *tc.wantCustomer:
				t.Errorf("customer_id = %q, want %q", *creator.gotCustomerID, *tc.wantCustomer)
			}
			if tc.cookieValue != "" && tc.verifier.gotToken != tc.cookieValue {
				t.Errorf("token cookie diteruskan ke verifier = %q", tc.verifier.gotToken)
			}
		})
	}
}
