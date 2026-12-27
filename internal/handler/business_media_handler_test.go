package handler

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

func TestAdminHandler_UpdateBusinessStatusEndpoint(t *testing.T) {
	closedBusiness := testBusiness()
	closedBusiness.StatusToko = domain.StatusTokoClosed
	businessSvc := &fakeAdminBusinessService{
		business: testBusiness(),
		statusResult: service.BusinessStatusResult{
			Business:       closedBusiness,
			CancelledCount: 3,
		},
	}
	handler := newTestAdminHandler(businessSvc, &fakeAdminServiceService{})

	rec := httptest.NewRecorder()
	handler.UpdateBusinessStatus(rec, adminRequest(http.MethodPatch, "/api/v1/admin/business/status",
		`{"action":"close_cancel_all","date":"2026-12-28"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s, want 200", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`"success":true`, `"status_toko":"closed"`, `"galeri_foto":[]`, `"cancelled_count":3`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body tidak memuat %s: %s", want, body)
		}
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("response admin wajib Cache-Control no-store")
	}
	if businessSvc.gotTenant != "tenant-dari-jwt" {
		t.Errorf("tenant = %q, want dari JWT context", businessSvc.gotTenant)
	}
	if businessSvc.gotStatus.Action != "close_cancel_all" || businessSvc.gotStatus.Date != "2026-12-28" {
		t.Errorf("input status diteruskan = %+v", businessSvc.gotStatus)
	}
}

func TestAdminHandler_UpdateBusinessStatusRejectsUnknownFields(t *testing.T) {
	businessSvc := &fakeAdminBusinessService{business: testBusiness()}
	handler := newTestAdminHandler(businessSvc, &fakeAdminServiceService{})
	for _, body := range []string{
		`{"action":"reopen_now","business_id":"tenant-lain"}`,
		`{"action":123}`,
		`{"action":"reopen_now"`,
	} {
		rec := httptest.NewRecorder()
		handler.UpdateBusinessStatus(rec, adminRequest(http.MethodPatch, "/api/v1/admin/business/status", body))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "VALIDATION_ERROR") {
			t.Errorf("body %s status %d body %s, want 400 VALIDATION_ERROR", body, rec.Code, rec.Body.String())
		}
	}
	if businessSvc.statusCalled {
		t.Error("body invalid tidak boleh sampai ke service")
	}
}

func TestAdminHandler_UpdateBusinessStatusMapsServiceErrors(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode int
		wantBody string
	}{
		{"validasi", &domain.ValidationError{Details: map[string]string{"action": "action tidak dikenal"}},
			http.StatusBadRequest, `"action"`},
		{"tidak ditemukan", domain.ErrNotFound, http.StatusNotFound, "NOT_FOUND"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			businessSvc := &fakeAdminBusinessService{business: testBusiness(), statusErr: tc.err}
			handler := newTestAdminHandler(businessSvc, &fakeAdminServiceService{})
			rec := httptest.NewRecorder()
			handler.UpdateBusinessStatus(rec, adminRequest(http.MethodPatch, "/api/v1/admin/business/status",
				`{"action":"reopen_now"}`))
			if rec.Code != tc.wantCode || !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Errorf("status %d body %s, want %d %s", rec.Code, rec.Body.String(), tc.wantCode, tc.wantBody)
			}
		})
	}
}

func TestAdminHandler_UpdateBusinessStatusRequiresIdentity(t *testing.T) {
	handler := newTestAdminHandler(&fakeAdminBusinessService{}, &fakeAdminServiceService{})
	rec := httptest.NewRecorder()
	handler.UpdateBusinessStatus(rec, httptest.NewRequest(http.MethodPatch,
		"/api/v1/admin/business/status", strings.NewReader(`{"action":"reopen_now"}`)))
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "UNAUTHORIZED") {
		t.Errorf("status %d body %s, want 401 UNAUTHORIZED", rec.Code, rec.Body.String())
	}
}

func TestAdminHandler_BusinessResponseIncludesMediaAndStatus(t *testing.T) {
	foto := "https://cdn.example.com/utama.jpg"
	tutup := "2026-12-30"
	business := testBusiness()
	business.FotoUtama = &foto
	business.GaleriFoto = []string{"https://cdn.example.com/1.jpg", "https://cdn.example.com/2.jpg"}
	business.StatusToko = domain.StatusTokoClosed
	business.TutupSampaiTanggal = &tutup

	businessSvc := &fakeAdminBusinessService{business: business}
	handler := newTestAdminHandler(businessSvc, &fakeAdminServiceService{})
	rec := httptest.NewRecorder()
	handler.GetBusiness(rec, adminRequest(http.MethodGet, "/api/v1/admin/business", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET business status %d body %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"foto_utama":"https://cdn.example.com/utama.jpg"`,
		`"galeri_foto":["https://cdn.example.com/1.jpg","https://cdn.example.com/2.jpg"]`,
		`"status_toko":"closed"`,
		`"tutup_sampai_tanggal":"2026-12-30"`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("response admin tidak memuat %s: %s", want, rec.Body.String())
		}
	}

	body := strings.Replace(validBusinessBody, `"enable_staff_selection":false`,
		`"enable_staff_selection":false,"foto_utama":"https://cdn.example.com/a.jpg",`+
			`"galeri_foto":["https://cdn.example.com/1.jpg"],"status_toko":"closed",`+
			`"tutup_sampai_tanggal":"2026-12-30"`, 1)
	rec = httptest.NewRecorder()
	handler.UpdateBusiness(rec, adminRequest(http.MethodPut, "/api/v1/admin/business", body))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT business status %d body %s", rec.Code, rec.Body.String())
	}
	input := businessSvc.gotInput
	if input.FotoUtama == nil || *input.FotoUtama != "https://cdn.example.com/a.jpg" {
		t.Errorf("foto_utama diteruskan = %v", input.FotoUtama)
	}
	if input.GaleriFoto == nil || len(*input.GaleriFoto) != 1 {
		t.Errorf("galeri_foto diteruskan = %v", input.GaleriFoto)
	}
	if input.StatusToko == nil || *input.StatusToko != "closed" {
		t.Errorf("status_toko diteruskan = %v", input.StatusToko)
	}
	if input.TutupSampaiTanggal == nil || *input.TutupSampaiTanggal != "2026-12-30" {
		t.Errorf("tutup_sampai_tanggal diteruskan = %v", input.TutupSampaiTanggal)
	}

	// Field media absen -> nil (service mempertahankan nilai lama).
	rec = httptest.NewRecorder()
	handler.UpdateBusiness(rec, adminRequest(http.MethodPut, "/api/v1/admin/business", validBusinessBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT tanpa field media status %d body %s", rec.Code, rec.Body.String())
	}
	if businessSvc.gotInput.FotoUtama != nil || businessSvc.gotInput.GaleriFoto != nil ||
		businessSvc.gotInput.StatusToko != nil || businessSvc.gotInput.TutupSampaiTanggal != nil {
		t.Errorf("field media absen harus nil: %+v", businessSvc.gotInput)
	}
}

func TestPublicHandler_BusinessProfileIncludesMediaAndStatus(t *testing.T) {
	foto := "https://cdn.example.com/utama.jpg"
	tutup := "2026-12-30"
	business := testBusiness()
	business.FotoUtama = &foto
	business.GaleriFoto = []string{"https://cdn.example.com/1.jpg"}
	business.StatusToko = domain.StatusTokoClosingAfterQueue
	business.TutupSampaiTanggal = &tutup

	handler := NewPublicHandler(
		&fakePublicBusinessService{business: business, services: []domain.Service{testService()}},
		slog.New(slog.NewJSONHandler(io.Discard, nil)),
	)
	rec := httptest.NewRecorder()
	req := withChiParam(httptest.NewRequest(http.MethodGet, "/api/v1/businesses/pangkas-rapi-studio", nil),
		"slug", "pangkas-rapi-studio")
	handler.GetBusinessProfile(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"foto_utama":"https://cdn.example.com/utama.jpg"`,
		`"galeri_foto":["https://cdn.example.com/1.jpg"]`,
		`"status_toko":"closing_after_queue"`,
		`"tutup_sampai_tanggal":"2026-12-30"`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("profil publik tidak memuat %s: %s", want, rec.Body.String())
		}
	}
}

func TestPublicHandler_BusinessProfileDefaultsOpenWithoutMedia(t *testing.T) {
	handler := NewPublicHandler(
		&fakePublicBusinessService{business: testBusiness()},
		slog.New(slog.NewJSONHandler(io.Discard, nil)),
	)
	rec := httptest.NewRecorder()
	req := withChiParam(httptest.NewRequest(http.MethodGet, "/api/v1/businesses/pangkas-rapi-studio", nil),
		"slug", "pangkas-rapi-studio")
	handler.GetBusinessProfile(rec, req)
	body := rec.Body.String()
	for _, want := range []string{
		`"foto_utama":null`, `"galeri_foto":[]`, `"status_toko":"open"`, `"tutup_sampai_tanggal":null`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("profil publik default tidak memuat %s: %s", want, body)
		}
	}
}
