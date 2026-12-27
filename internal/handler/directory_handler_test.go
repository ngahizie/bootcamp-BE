package handler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

type fakeDirectoryService struct {
	result service.DirectoryResult
	err    error
	got    service.DirectoryQuery
	calls  int
}

func (f *fakeDirectoryService) ListDirectory(_ context.Context, query service.DirectoryQuery) (service.DirectoryResult, error) {
	f.calls++
	f.got = query
	return f.result, f.err
}

func directoryRequest(rawQuery string) *http.Request {
	return httptest.NewRequest(http.MethodGet, "/api/v1/public/businesses?"+rawQuery, nil)
}

func TestDirectoryHandler_List(t *testing.T) {
	area := "Dago"
	category := "restaurant-cafe"
	price := int64(15000)
	image := "https://img.example/sate.jpg"
	lat := -6.885
	lng := 107.613
	distance := 0.0
	svc := &fakeDirectoryService{result: service.DirectoryResult{
		Businesses: []service.DirectoryItem{{
			Business: domain.DirectoryBusiness{
				ID: "b1", Slug: "warung-sate", NamaUsaha: "Warung Sate Dago",
				Deskripsi: "Sate ayam khas", Alamat: "Jl. Dago No. 10",
				Area: &area, Category: &category, Rating: 4.8, StartingPrice: &price,
				ImageURL: &image, Lat: &lat, Lng: &lng,
			},
			DistanceKM: &distance,
		}},
		Total: 1, Page: 1, Limit: 20, TotalPages: 1,
	}}
	handler := NewDirectoryHandler(svc, slog.New(slog.NewJSONHandler(io.Discard, nil)))

	rec := httptest.NewRecorder()
	handler.List(rec, directoryRequest("q=sate&category=restaurant-cafe&sort=nearest&lat=-6.885&lng=107.613"))
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, body)
	}
	for _, want := range []string{
		`"total":1`, `"slug":"warung-sate"`, `"nama_usaha":"Warung Sate Dago"`,
		`"area":"Dago"`, `"category":"restaurant-cafe"`, `"rating":4.8`,
		`"starting_price":15000`, `"image_url":"https://img.example/sate.jpg"`,
		`"lat":-6.885`, `"lng":107.613`, `"distance_km":0`,
		`"meta":{"page":1,"limit":20,"total":1,"total_pages":1}`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body tidak memuat %s: %s", want, body)
		}
	}
	// Field internal usaha tidak boleh muncul di direktori publik.
	for _, forbidden := range []string{"no_wa", "jam_buka", "jam_tutup", "enable_staff_selection", "timezone"} {
		if strings.Contains(body, forbidden) {
			t.Errorf("response direktori memuat field internal %q: %s", forbidden, body)
		}
	}
	if svc.got.Query != "sate" || svc.got.Category != "restaurant-cafe" || svc.got.Sort != "nearest" {
		t.Errorf("query diteruskan salah: %+v", svc.got)
	}
	if svc.got.Lat == nil || *svc.got.Lat != -6.885 || svc.got.Lng == nil || *svc.got.Lng != 107.613 {
		t.Errorf("lat/lng tidak diteruskan: %+v", svc.got)
	}

	// Jarak mentah dari service dibulatkan 2 desimal saat serialisasi response.
	distance = 1.23456
	rec = httptest.NewRecorder()
	handler.List(rec, directoryRequest(""))
	if !strings.Contains(rec.Body.String(), `"distance_km":1.23`) {
		t.Errorf("distance_km harus dibulatkan 2 desimal: %s", rec.Body.String())
	}

	// page/limit mentah diteruskan ke service untuk divalidasi & dipakai.
	rec = httptest.NewRecorder()
	handler.List(rec, directoryRequest("page=2&limit=5"))
	if rec.Code != http.StatusOK || svc.got.Page != "2" || svc.got.Limit != "5" {
		t.Errorf("page/limit diteruskan = %q/%q status %d", svc.got.Page, svc.got.Limit, rec.Code)
	}
}

func TestDirectoryHandler_EmptyResultAndNulls(t *testing.T) {
	svc := &fakeDirectoryService{result: service.DirectoryResult{
		Businesses: []service.DirectoryItem{{
			Business: domain.DirectoryBusiness{ID: "b1", Slug: "usaha-a", NamaUsaha: "Usaha A", Rating: 0},
		}},
		Total: 1, Page: 1, Limit: 20, TotalPages: 1,
	}}
	handler := NewDirectoryHandler(svc, slog.New(slog.NewJSONHandler(io.Discard, nil)))

	rec := httptest.NewRecorder()
	handler.List(rec, directoryRequest(""))
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, body)
	}
	for _, want := range []string{
		`"area":null`, `"category":null`, `"starting_price":null`, `"image_url":null`,
		`"lat":null`, `"lng":null`, `"distance_km":null`, `"rating":0`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body tidak memuat %s: %s", want, body)
		}
	}

	// Hasil kosong harus array [] dengan total 0 & meta tetap terisi, bukan null.
	svc.result = service.DirectoryResult{Businesses: nil, Total: 0, Page: 3, Limit: 10, TotalPages: 0}
	rec = httptest.NewRecorder()
	handler.List(rec, directoryRequest("page=3&limit=10"))
	body = rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `"businesses":[]`) ||
		!strings.Contains(body, `"total":0`) {
		t.Errorf("hasil kosong status %d body %s", rec.Code, body)
	}
	if !strings.Contains(body, `"meta":{"page":3,"limit":10,"total":0,"total_pages":0}`) {
		t.Errorf("meta hasil kosong salah: %s", body)
	}
}

func TestDirectoryHandler_ValidationAndErrors(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	cases := []struct {
		name      string
		rawQuery  string
		wantField string
	}{
		{name: "lat bukan angka", rawQuery: "lat=abc&lng=107.6", wantField: "lat"},
		{name: "lng bukan angka", rawQuery: "lat=-6.9&lng=xyz", wantField: "lng"},
		{name: "lat NaN", rawQuery: "lat=NaN&lng=107.6", wantField: "lat"},
		{name: "lat ganda", rawQuery: "lat=-6.9&lat=-6.8&lng=107.6", wantField: "lat"},
		{name: "q ganda", rawQuery: "q=a&q=b", wantField: "q"},
		{name: "page ganda", rawQuery: "page=1&page=2", wantField: "page"},
		{name: "limit ganda", rawQuery: "limit=5&limit=6", wantField: "limit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeDirectoryService{}
			handler := NewDirectoryHandler(svc, logger)
			rec := httptest.NewRecorder()
			handler.List(rec, directoryRequest(tc.rawQuery))
			body := rec.Body.String()
			if rec.Code != http.StatusBadRequest || !strings.Contains(body, "VALIDATION_ERROR") ||
				!strings.Contains(body, tc.wantField) {
				t.Errorf("status %d body %s, want 400 dengan field %q", rec.Code, body, tc.wantField)
			}
			if svc.calls != 0 {
				t.Errorf("service tidak boleh dipanggil saat parameter invalid")
			}
		})
	}

	// Error validasi dari service dipetakan 400.
	svc := &fakeDirectoryService{err: &domain.ValidationError{Details: map[string]string{"sort": "sort harus rating atau nearest"}}}
	handler := NewDirectoryHandler(svc, logger)
	rec := httptest.NewRecorder()
	handler.List(rec, directoryRequest("sort=populer"))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "VALIDATION_ERROR") {
		t.Errorf("validasi service status %d body %s", rec.Code, rec.Body.String())
	}

	// Error internal menjadi 500 generik tanpa detail.
	svc = &fakeDirectoryService{err: errors.New("db error: koneksi putus")}
	handler = NewDirectoryHandler(svc, logger)
	rec = httptest.NewRecorder()
	handler.List(rec, directoryRequest(""))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "koneksi putus") {
		t.Errorf("error internal status %d body %s", rec.Code, rec.Body.String())
	}
}
