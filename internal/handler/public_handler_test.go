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
)

type fakePublicBusinessService struct {
	business domain.Business
	services []domain.Service
	err      error
	gotSlug  string
}

func (f *fakePublicBusinessService) GetPublicProfile(_ context.Context, slug string) (domain.Business, []domain.Service, error) {
	f.gotSlug = slug
	return f.business, f.services, f.err
}

func TestPublicHandler_GetBusinessProfile(t *testing.T) {
	svc := &fakePublicBusinessService{
		business: testBusiness(),
		services: []domain.Service{testService()},
	}
	handler := NewPublicHandler(svc, slog.New(slog.NewJSONHandler(io.Discard, nil)))

	rec := httptest.NewRecorder()
	req := withChiParam(httptest.NewRequest(http.MethodGet, "/api/v1/businesses/pangkas-rapi-studio", nil),
		"slug", "pangkas-rapi-studio")
	handler.GetBusinessProfile(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`"success":true`, `"slug":"pangkas-rapi-studio"`, `"no_wa":"6281234567890"`,
		`"hari_libur_rutin":[1]`, `"tanggal_libur_khusus":["2026-12-25"]`,
		`"nama_layanan":"Creambath"`, `"enable_staff_selection":false`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body tidak memuat %s: %s", want, body)
		}
	}
	if strings.Contains(body, "is_active") || strings.Contains(body, "business_id") {
		t.Errorf("profil publik tidak boleh memuat field admin: %s", body)
	}
	if svc.gotSlug != "pangkas-rapi-studio" {
		t.Errorf("slug diteruskan = %q", svc.gotSlug)
	}
}

func TestPublicHandler_UnknownSlug404(t *testing.T) {
	handler := NewPublicHandler(
		&fakePublicBusinessService{err: domain.ErrNotFound},
		slog.New(slog.NewJSONHandler(io.Discard, nil)),
	)
	rec := httptest.NewRecorder()
	req := withChiParam(httptest.NewRequest(http.MethodGet, "/api/v1/businesses/tidak-ada", nil), "slug", "tidak-ada")
	handler.GetBusinessProfile(rec, req)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "NOT_FOUND") {
		t.Errorf("status %d body %s, want 404 NOT_FOUND", rec.Code, rec.Body.String())
	}
}
