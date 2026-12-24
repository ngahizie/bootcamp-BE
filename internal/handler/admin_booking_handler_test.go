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
	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

type fakeAdminBookingService struct {
	queue       service.QueueResult
	booking     domain.Booking
	err         error
	gotBusiness string
	gotDate     string
	gotStatus   string
}

func (f *fakeAdminBookingService) ListQueue(
	_ context.Context, businessID, date, status string,
) (service.QueueResult, error) {
	f.gotBusiness, f.gotDate, f.gotStatus = businessID, date, status
	return f.queue, f.err
}

func (f *fakeAdminBookingService) CreateWalkInBooking(
	_ context.Context, businessID string, _ service.CreateBookingInput,
) (domain.Booking, error) {
	f.gotBusiness = businessID
	return f.booking, f.err
}

func (f *fakeAdminBookingService) UpdateBookingStatus(
	_ context.Context, businessID, _, status string,
) (domain.Booking, error) {
	f.gotBusiness, f.gotStatus = businessID, status
	return f.booking, f.err
}

func adminBookingRequest(method, path, body string) *http.Request {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return req.WithContext(reqctx.WithIdentity(req.Context(), reqctx.Identity{
		UserID:     "11111111-1111-1111-1111-111111111111",
		BusinessID: "22222222-2222-2222-2222-222222222222",
	}))
}

func testAdminBooking() domain.Booking {
	wa := "6281234567890"
	return domain.Booking{
		ID: "33333333-3333-3333-3333-333333333333", KodeBooking: "INV-7K4M92",
		Tanggal: "2026-12-23", JamMulai: "10:30", JamSelesai: "11:00",
		NamaPelanggan: "Budi Santoso", NoWA: &wa,
		Status: domain.BookingStatusPending, Sumber: domain.BookingSourceWalkIn,
		Service: domain.Service{
			ID:          "44444444-4444-4444-4444-444444444444",
			NamaLayanan: "Potong Rambut", Harga: 35000, DurasiMenit: 30,
		},
	}
}

func TestAdminBookingHandler_ListQueue(t *testing.T) {
	svc := &fakeAdminBookingService{queue: service.QueueResult{
		Date:     "2026-12-23",
		Summary:  domain.BookingSummary{Total: 1, Menunggu: 1},
		Bookings: []domain.Booking{testAdminBooking()},
	}}
	handler := NewAdminBookingHandler(svc, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	rec := httptest.NewRecorder()
	handler.ListQueue(rec, adminBookingRequest(http.MethodGet,
		"/api/v1/admin/bookings?date=2026-12-23&status=menunggu", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("response admin booking wajib no-store")
	}
	body := rec.Body.String()
	for _, want := range []string{
		`"date":"2026-12-23"`, `"summary":{"total":1,"menunggu":1`,
		`"kode_booking":"INV-7K4M92"`, `"no_wa":"6281234567890"`,
		`"sumber":"walk_in"`, `"nama_layanan":"Potong Rambut"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body tidak memuat %s: %s", want, body)
		}
	}
	if svc.gotBusiness != "22222222-2222-2222-2222-222222222222" {
		t.Errorf("business_id harus dari JWT, got %q", svc.gotBusiness)
	}
}

func TestAdminBookingHandler_UnauthorizedWithoutIdentity(t *testing.T) {
	handler := NewAdminBookingHandler(&fakeAdminBookingService{},
		slog.New(slog.NewJSONHandler(io.Discard, nil)))
	rec := httptest.NewRecorder()
	handler.ListQueue(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/bookings", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status %d, want 401", rec.Code)
	}
}

func TestAdminBookingHandler_WalkInAndStatus(t *testing.T) {
	svc := &fakeAdminBookingService{booking: testAdminBooking()}
	handler := NewAdminBookingHandler(svc, slog.New(slog.NewJSONHandler(io.Discard, nil)))

	rec := httptest.NewRecorder()
	handler.CreateWalkIn(rec, adminBookingRequest(http.MethodPost,
		"/api/v1/admin/bookings/walk-in",
		`{"service_id":"44444444-4444-4444-4444-444444444444","tanggal":"2026-12-23","jam_mulai":"10:30","nama_pelanggan":"Budi Santoso","no_wa":"","catatan":"Tamu langsung"}`))
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"kode_booking":"INV-7K4M92"`) {
		t.Errorf("walk-in status %d body %s", rec.Code, rec.Body.String())
	}

	// Field business_id dari body ditolak saat decode.
	rec = httptest.NewRecorder()
	handler.CreateWalkIn(rec, adminBookingRequest(http.MethodPost,
		"/api/v1/admin/bookings/walk-in",
		`{"business_id":"99999999-9999-9999-9999-999999999999","service_id":"x"}`))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("business_id di body status %d, want 400", rec.Code)
	}

	rec = httptest.NewRecorder()
	req := withChiParam(adminBookingRequest(http.MethodPatch,
		"/api/v1/admin/bookings/33333333-3333-3333-3333-333333333333/status",
		`{"status":"sedang_dilayani"}`), "id", "33333333-3333-3333-3333-333333333333")
	handler.UpdateStatus(rec, req)
	if rec.Code != http.StatusOK || svc.gotStatus != "sedang_dilayani" {
		t.Errorf("ubah status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestAdminBookingHandler_ErrorMapping(t *testing.T) {
	cases := map[string]struct {
		err    error
		status int
		code   string
	}{
		"conflict":   {domain.ErrSlotConflict, http.StatusConflict, "SLOT_ALREADY_BOOKED"},
		"limit":      {domain.ErrBookingLimit, http.StatusTooManyRequests, "RATE_LIMITED"},
		"transition": {domain.ErrInvalidStatusTransition, http.StatusBadRequest, "INVALID_STATUS_TRANSITION"},
		"not found":  {domain.ErrNotFound, http.StatusNotFound, "NOT_FOUND"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			svc := &fakeAdminBookingService{err: tc.err}
			handler := NewAdminBookingHandler(svc, slog.New(slog.NewJSONHandler(io.Discard, nil)))
			rec := httptest.NewRecorder()
			handler.CreateWalkIn(rec, adminBookingRequest(http.MethodPost,
				"/api/v1/admin/bookings/walk-in", `{"service_id":"x"}`))
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.code) {
				t.Errorf("status %d body %s, want %d %s", rec.Code, rec.Body.String(), tc.status, tc.code)
			}
			if tc.status == http.StatusTooManyRequests && rec.Header().Get("Retry-After") == "" {
				t.Error("429 wajib menyertakan header Retry-After (kontrak §1)")
			}
		})
	}
}
