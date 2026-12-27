package handler

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

type fakeAdminBusinessService struct {
	business     domain.Business
	err          error
	gotTenant    string
	gotInput     service.UpdateBusinessInput
	updateCall   bool
	statusResult service.BusinessStatusResult
	statusErr    error
	gotStatus    service.BusinessStatusInput
	statusCalled bool
}

func (f *fakeAdminBusinessService) UpdateBusinessStatus(
	_ context.Context, businessID string, input service.BusinessStatusInput,
) (service.BusinessStatusResult, error) {
	f.gotTenant = businessID
	f.gotStatus = input
	f.statusCalled = true
	if f.statusErr != nil {
		return service.BusinessStatusResult{}, f.statusErr
	}
	result := f.statusResult
	if result.Business.ID == "" {
		result.Business = f.business
	}
	return result, nil
}

func (f *fakeAdminBusinessService) GetAdminBusiness(_ context.Context, businessID string) (domain.Business, error) {
	f.gotTenant = businessID
	return f.business, f.err
}

func (f *fakeAdminBusinessService) UpdateAdminBusiness(_ context.Context, businessID string, input service.UpdateBusinessInput) (domain.Business, error) {
	f.gotTenant = businessID
	f.gotInput = input
	f.updateCall = true
	return f.business, f.err
}

type fakeAdminServiceService struct {
	services  []domain.Service
	service   domain.Service
	err       error
	gotTenant string
	gotID     string
}

func (f *fakeAdminServiceService) ListServices(_ context.Context, businessID string) ([]domain.Service, error) {
	f.gotTenant = businessID
	return f.services, f.err
}

func (f *fakeAdminServiceService) CreateService(_ context.Context, businessID string, _ service.ServiceInput) (domain.Service, error) {
	f.gotTenant = businessID
	return f.service, f.err
}

func (f *fakeAdminServiceService) UpdateService(_ context.Context, businessID, serviceID string, _ service.ServiceInput) (domain.Service, error) {
	f.gotTenant = businessID
	f.gotID = serviceID
	return f.service, f.err
}

func (f *fakeAdminServiceService) ToggleService(_ context.Context, businessID, serviceID string) (domain.Service, error) {
	f.gotTenant = businessID
	f.gotID = serviceID
	return f.service, f.err
}

func testBusiness() domain.Business {
	breakStart, breakEnd := "12:00", "13:00"
	return domain.Business{
		ID: "22222222-2222-4222-8222-222222222222", Slug: "pangkas-rapi-studio",
		NamaUsaha: "Pangkas Rapi Studio", Deskripsi: "Barbershop lokal.",
		Alamat: "Jl. Buah Batu No. 128, Bandung", NoWA: "6281234567890",
		JamBuka: "09:00", JamTutup: "20:00",
		JamIstirahatMulai: &breakStart, JamIstirahatSelesai: &breakEnd,
		HariLiburRutin: []int{1}, TanggalLiburKhusus: []string{"2026-12-25"},
		Timezone: "Asia/Jakarta",
	}
}

func testService() domain.Service {
	return domain.Service{
		ID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", NamaLayanan: "Creambath",
		Harga: 75000, DurasiMenit: 45, IsActive: true,
		CreatedAt: time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC),
		UpdatedAt: time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC),
	}
}

func newTestAdminHandler(business AdminBusinessService, services AdminServiceService) *AdminHandler {
	return NewAdminHandler(business, services, slog.New(slog.NewJSONHandler(io.Discard, nil)))
}

func adminRequest(method, path, body string) *http.Request {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return req.WithContext(reqctx.WithIdentity(req.Context(), reqctx.Identity{
		UserID: "11111111-1111-4111-8111-111111111111", BusinessID: "tenant-dari-jwt",
	}))
}

func withChiParam(req *http.Request, key, value string) *http.Request {
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add(key, value)
	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, routeCtx))
}

const validBusinessBody = `{
	"nama_usaha":"Pangkas Rapi Studio","deskripsi":"Barbershop lokal.",
	"alamat":"Jl. Buah Batu No. 128, Bandung","link_gmaps":null,
	"no_wa":"081234567890","jam_buka":"09:00","jam_tutup":"20:00",
	"jam_istirahat_mulai":null,"jam_istirahat_selesai":null,
	"hari_libur_rutin":[1],"tanggal_libur_khusus":["2026-12-25"],
	"enable_staff_selection":false}`

func TestAdminHandler_BusinessGetAndUpdateUseJWTTenant(t *testing.T) {
	businessSvc := &fakeAdminBusinessService{business: testBusiness()}
	handler := newTestAdminHandler(businessSvc, &fakeAdminServiceService{})

	rec := httptest.NewRecorder()
	handler.GetBusiness(rec, adminRequest(http.MethodGet, "/api/v1/admin/business", ""))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"slug":"pangkas-rapi-studio"`) {
		t.Fatalf("GET business status %d body %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("response admin wajib Cache-Control no-store")
	}

	rec = httptest.NewRecorder()
	handler.UpdateBusiness(rec, adminRequest(http.MethodPut, "/api/v1/admin/business", validBusinessBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT business status %d body %s", rec.Code, rec.Body.String())
	}
	if businessSvc.gotTenant != "tenant-dari-jwt" {
		t.Errorf("tenant = %q, want dari JWT context", businessSvc.gotTenant)
	}
	if businessSvc.gotInput.LinkGmaps != nil || businessSvc.gotInput.JamIstirahatMulai != nil {
		t.Error("field null harus diteruskan sebagai nil ke service")
	}
}

func TestAdminHandler_RejectsUnknownFieldsIncludingTenantInjection(t *testing.T) {
	businessSvc := &fakeAdminBusinessService{business: testBusiness()}
	handler := newTestAdminHandler(businessSvc, &fakeAdminServiceService{service: testService()})

	for _, body := range []string{
		strings.Replace(validBusinessBody, `"nama_usaha"`, `"business_id":"tenant-lain","nama_usaha"`, 1),
		strings.Replace(validBusinessBody, `"nama_usaha"`, `"slug":"slug-baru","nama_usaha"`, 1),
	} {
		rec := httptest.NewRecorder()
		handler.UpdateBusiness(rec, adminRequest(http.MethodPut, "/api/v1/admin/business", body))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "VALIDATION_ERROR") {
			t.Errorf("body field asing status %d body %s, want 400 VALIDATION_ERROR", rec.Code, rec.Body.String())
		}
	}
	if businessSvc.updateCall {
		t.Error("body dengan field asing tidak boleh sampai ke service")
	}

	// Harga desimal dan string ditolak saat decode integer.
	for _, body := range []string{
		`{"nama_layanan":"Creambath","harga":75000.5,"durasi_menit":45}`,
		`{"nama_layanan":"Creambath","harga":"75000","durasi_menit":45}`,
		`{"nama_layanan":"Creambath","harga":75000,"durasi_menit":45,"business_id":"tenant-lain"}`,
	} {
		rec := httptest.NewRecorder()
		handler.CreateService(rec, adminRequest(http.MethodPost, "/api/v1/admin/services", body))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"harga"`) && !strings.Contains(rec.Body.String(), `"business_id"`) {
			t.Errorf("create body %s status %d body %s, want 400 dengan detail field", body, rec.Code, rec.Body.String())
		}
	}
}

func TestAdminHandler_ServicesCRUDResponses(t *testing.T) {
	serviceSvc := &fakeAdminServiceService{
		services: []domain.Service{testService()},
		service:  testService(),
	}
	handler := newTestAdminHandler(&fakeAdminBusinessService{}, serviceSvc)
	serviceID := testService().ID

	rec := httptest.NewRecorder()
	handler.ListServices(rec, adminRequest(http.MethodGet, "/api/v1/admin/services", ""))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"is_active":true`) {
		t.Fatalf("list status %d body %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	handler.CreateService(rec, adminRequest(http.MethodPost, "/api/v1/admin/services",
		`{"nama_layanan":"Creambath","harga":75000,"durasi_menit":45}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status %d body %s, want 201", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req := withChiParam(adminRequest(http.MethodPut, "/api/v1/admin/services/"+serviceID,
		`{"nama_layanan":"Creambath","harga":80000,"durasi_menit":45,"is_active":true}`), "id", serviceID)
	handler.UpdateService(rec, req)
	if rec.Code != http.StatusOK || serviceSvc.gotID != serviceID || serviceSvc.gotTenant != "tenant-dari-jwt" {
		t.Fatalf("update status %d id %q tenant %q", rec.Code, serviceSvc.gotID, serviceSvc.gotTenant)
	}

	rec = httptest.NewRecorder()
	req = withChiParam(adminRequest(http.MethodPatch, "/api/v1/admin/services/"+serviceID+"/toggle", ""), "id", serviceID)
	handler.ToggleService(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestAdminHandler_ErrorMappingAndMissingIdentity(t *testing.T) {
	handler := newTestAdminHandler(
		&fakeAdminBusinessService{err: &domain.ValidationError{Details: map[string]string{"jam_tutup": "harus setelah jam buka"}}},
		&fakeAdminServiceService{err: domain.ErrNotFound},
	)
	rec := httptest.NewRecorder()
	handler.UpdateBusiness(rec, adminRequest(http.MethodPut, "/api/v1/admin/business", validBusinessBody))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"jam_tutup"`) {
		t.Errorf("validation status %d body %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req := withChiParam(adminRequest(http.MethodPatch, "/api/v1/admin/services/x/toggle", ""), "id", "x")
	handler.ToggleService(rec, req)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "NOT_FOUND") {
		t.Errorf("not found status %d body %s", rec.Code, rec.Body.String())
	}

	// Tanpa identitas JWT handler menolak 401 (fail-closed).
	rec = httptest.NewRecorder()
	handler.GetBusiness(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/business", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("tanpa identitas status %d, want 401", rec.Code)
	}
}
