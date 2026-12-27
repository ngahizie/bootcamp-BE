package service

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

type fakeDirectoryStore struct {
	businesses []domain.DirectoryBusiness
	err        error
	gotFilter  domain.DirectoryFilter
	calls      int
}

func (f *fakeDirectoryStore) ListDirectory(_ context.Context, filter domain.DirectoryFilter) ([]domain.DirectoryBusiness, error) {
	f.calls++
	f.gotFilter = filter
	return f.businesses, f.err
}

func floatPtr(v float64) *float64 { return &v }

func directoryBusiness(id, nama string, rating float64, lat, lng *float64) domain.DirectoryBusiness {
	return domain.DirectoryBusiness{
		ID: id, Slug: id, NamaUsaha: nama, Rating: rating, Lat: lat, Lng: lng,
	}
}

func TestDirectoryService_Haversine(t *testing.T) {
	if got := haversineKM(-6.885, 107.613, -6.885, 107.613); got != 0 {
		t.Errorf("jarak titik sama = %v, want 0", got)
	}
	// Jakarta (-6.2088, 106.8456) → Bandung (-6.9175, 107.6191) ≈ 116.24 km.
	got := haversineKM(-6.2088, 106.8456, -6.9175, 107.6191)
	if math.Abs(got-116.24) > 0.5 {
		t.Errorf("Jakarta-Bandung = %.3f km, want ≈116.24 km", got)
	}
	if reverse := haversineKM(-6.9175, 107.6191, -6.2088, 106.8456); math.Abs(reverse-got) > 1e-9 {
		t.Errorf("haversine tidak simetris: %v vs %v", got, reverse)
	}
}

func TestDirectoryService_SortByRating(t *testing.T) {
	store := &fakeDirectoryStore{businesses: []domain.DirectoryBusiness{
		directoryBusiness("id-b", "Beta", 4.5, nil, nil),
		directoryBusiness("id-a", "Alpha", 4.5, nil, nil),
		directoryBusiness("id-c", "Citra", 4.8, nil, nil),
		directoryBusiness("id-d", "Delta", 3.0, nil, nil),
	}}
	svc := NewDirectoryService(store)

	result, err := svc.ListDirectory(context.Background(), DirectoryQuery{})
	if err != nil {
		t.Fatalf("ListDirectory: %v", err)
	}
	wantOrder := []string{"id-c", "id-a", "id-b", "id-d"}
	for i, want := range wantOrder {
		if result.Businesses[i].Business.ID != want {
			t.Errorf("posisi %d = %s, want %s", i, result.Businesses[i].Business.ID, want)
		}
		if result.Businesses[i].DistanceKM != nil {
			t.Errorf("tanpa koordinat pengguna, distance harus nil")
		}
	}
	if store.gotFilter.Query != "" || store.gotFilter.Category != "" {
		t.Errorf("filter default harus kosong: %+v", store.gotFilter)
	}
}

func TestDirectoryService_SortByNearest(t *testing.T) {
	store := &fakeDirectoryStore{businesses: []domain.DirectoryBusiness{
		directoryBusiness("far", "Jauh", 5.0, floatPtr(-6.9175), floatPtr(107.6191)),   // ~4.5 km
		directoryBusiness("near", "Dekat", 3.0, floatPtr(-6.8850), floatPtr(107.6130)), // 0 km
		directoryBusiness("mid", "Tengah", 4.0, floatPtr(-6.8900), floatPtr(107.6200)), // ~0.95 km
		directoryBusiness("nocoord", "Tanpa Koordinat", 4.9, nil, nil),
	}}
	svc := NewDirectoryService(store)

	result, err := svc.ListDirectory(context.Background(), DirectoryQuery{
		Sort: DirectorySortNearest, Lat: floatPtr(-6.8850), Lng: floatPtr(107.6130),
	})
	if err != nil {
		t.Fatalf("ListDirectory: %v", err)
	}
	wantOrder := []string{"near", "mid", "far", "nocoord"}
	for i, want := range wantOrder {
		if result.Businesses[i].Business.ID != want {
			t.Errorf("posisi %d = %s, want %s", i, result.Businesses[i].Business.ID, want)
		}
	}
	near := result.Businesses[0]
	if near.DistanceKM == nil || *near.DistanceKM != 0 {
		t.Errorf("jarak titik sama = %v, want 0", near.DistanceKM)
	}
	mid := result.Businesses[1]
	if mid.DistanceKM == nil || math.Abs(*mid.DistanceKM-0.95) > 0.02 {
		t.Errorf("jarak mid = %v, want ≈0.95", mid.DistanceKM)
	}
	if result.Businesses[3].DistanceKM != nil {
		t.Errorf("usaha tanpa koordinat harus punya distance nil")
	}
}

func TestDirectoryService_DistanceIncludedWhenCoordinatesProvided(t *testing.T) {
	store := &fakeDirectoryStore{businesses: []domain.DirectoryBusiness{
		directoryBusiness("a", "A", 4.0, floatPtr(-6.8850), floatPtr(107.6130)),
		directoryBusiness("b", "B", 4.5, nil, nil),
	}}
	svc := NewDirectoryService(store)
	result, err := svc.ListDirectory(context.Background(), DirectoryQuery{
		Sort: DirectorySortRating, Lat: floatPtr(-6.8850), Lng: floatPtr(107.6130),
	})
	if err != nil {
		t.Fatalf("ListDirectory: %v", err)
	}
	// sort=rating tetap rating desc: B (4.5) lalu A (4.0); jarak tetap dihitung.
	if result.Businesses[0].Business.ID != "b" || result.Businesses[0].DistanceKM != nil {
		t.Errorf("item tanpa koordinat usaha harus di depan (rating lebih tinggi) dengan distance nil")
	}
	if result.Businesses[1].Business.ID != "a" || result.Businesses[1].DistanceKM == nil ||
		*result.Businesses[1].DistanceKM != 0 {
		t.Errorf("item berkoordinat harus punya distance 0: %v", result.Businesses[1].DistanceKM)
	}
}

func TestDirectoryService_Validation(t *testing.T) {
	store := &fakeDirectoryStore{}
	svc := NewDirectoryService(store)

	longQ := make([]byte, 101)
	for i := range longQ {
		longQ[i] = 'a'
	}
	cases := []struct {
		name     string
		query    DirectoryQuery
		wantKey  string
		wantKey2 string
	}{
		{name: "sort tidak dikenal", query: DirectoryQuery{Sort: "populer"}, wantKey: "sort"},
		{name: "lat tanpa lng", query: DirectoryQuery{Lat: floatPtr(-6.9)}, wantKey: "lat", wantKey2: "lng"},
		{name: "lng tanpa lat", query: DirectoryQuery{Lng: floatPtr(107.6)}, wantKey: "lat", wantKey2: "lng"},
		{name: "lat di luar rentang", query: DirectoryQuery{Lat: floatPtr(91), Lng: floatPtr(107)}, wantKey: "lat"},
		{name: "lng di luar rentang", query: DirectoryQuery{Lat: floatPtr(-6.9), Lng: floatPtr(-181)}, wantKey: "lng"},
		{name: "lat NaN", query: DirectoryQuery{Lat: floatPtr(math.NaN()), Lng: floatPtr(107)}, wantKey: "lat"},
		{name: "nearest tanpa koordinat", query: DirectoryQuery{Sort: "nearest"}, wantKey: "lat", wantKey2: "lng"},
		{name: "q terlalu panjang", query: DirectoryQuery{Query: string(longQ)}, wantKey: "q"},
		{name: "category terlalu panjang", query: DirectoryQuery{Category: string(make([]byte, 51))}, wantKey: "category"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.ListDirectory(context.Background(), tc.query)
			var validationErr *domain.ValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("error %v, want ValidationError", err)
			}
			if _, ok := validationErr.Details[tc.wantKey]; !ok {
				t.Errorf("details %v tidak memuat %q", validationErr.Details, tc.wantKey)
			}
			if tc.wantKey2 != "" {
				if _, ok := validationErr.Details[tc.wantKey2]; !ok {
					t.Errorf("details %v tidak memuat %q", validationErr.Details, tc.wantKey2)
				}
			}
		})
	}
	if store.calls != 0 {
		t.Errorf("store dipanggil %d kali untuk input invalid, want 0", store.calls)
	}
}

func TestDirectoryService_FilterNormalizationAndStoreError(t *testing.T) {
	store := &fakeDirectoryStore{}
	svc := NewDirectoryService(store)
	if _, err := svc.ListDirectory(context.Background(), DirectoryQuery{
		Query: "  sate  ", Category: "  Restaurant-Cafe ", Sort: " RATING ",
	}); err != nil {
		t.Fatalf("ListDirectory: %v", err)
	}
	if store.gotFilter.Query != "sate" || store.gotFilter.Category != "restaurant-cafe" {
		t.Errorf("filter tidak dinormalisasi: %+v", store.gotFilter)
	}

	store.err = errors.New("db down")
	if _, err := svc.ListDirectory(context.Background(), DirectoryQuery{}); err == nil {
		t.Fatal("error store harus diteruskan")
	}
}

func TestDirectoryService_PaginationDefaultsAndSlicing(t *testing.T) {
	businesses := make([]domain.DirectoryBusiness, 0, 5)
	for i, id := range []string{"a", "b", "c", "d", "e"} {
		businesses = append(businesses, directoryBusiness(id, "Usaha "+id, float64(5-i), nil, nil))
	}
	store := &fakeDirectoryStore{businesses: businesses}
	svc := NewDirectoryService(store)

	// Tanpa page/limit: default page 1, limit 20, semua 5 baris.
	result, err := svc.ListDirectory(context.Background(), DirectoryQuery{})
	if err != nil {
		t.Fatalf("default: %v", err)
	}
	if result.Page != 1 || result.Limit != 20 || result.Total != 5 || result.TotalPages != 1 ||
		len(result.Businesses) != 5 {
		t.Errorf("default paginasi salah: page=%d limit=%d total=%d pages=%d len=%d",
			result.Page, result.Limit, result.Total, result.TotalPages, len(result.Businesses))
	}

	// Halaman pertama & kedua dengan limit 2 (urutan rating desc: a,b | c,d | e).
	page1, err := svc.ListDirectory(context.Background(), DirectoryQuery{Limit: "2"})
	if err != nil {
		t.Fatalf("limit=2: %v", err)
	}
	if page1.Page != 1 || page1.Limit != 2 || page1.Total != 5 || page1.TotalPages != 3 ||
		len(page1.Businesses) != 2 || page1.Businesses[0].Business.ID != "a" || page1.Businesses[1].Business.ID != "b" {
		t.Errorf("halaman 1 salah: %+v", page1)
	}
	page2, err := svc.ListDirectory(context.Background(), DirectoryQuery{Page: "2", Limit: "2"})
	if err != nil {
		t.Fatalf("page=2: %v", err)
	}
	if page2.Page != 2 || len(page2.Businesses) != 2 || page2.Businesses[0].Business.ID != "c" ||
		page2.Businesses[1].Business.ID != "d" || page2.Total != 5 || page2.TotalPages != 3 {
		t.Errorf("halaman 2 salah: %+v", page2)
	}
	page3, err := svc.ListDirectory(context.Background(), DirectoryQuery{Page: "3", Limit: "2"})
	if err != nil {
		t.Fatalf("page=3: %v", err)
	}
	if len(page3.Businesses) != 1 || page3.Businesses[0].Business.ID != "e" {
		t.Errorf("halaman 3 harus berisi 1 baris (e): %+v", page3.Businesses)
	}

	// Page di luar jangkauan: Businesses kosong (non-nil) tapi meta tetap terisi.
	beyond, err := svc.ListDirectory(context.Background(), DirectoryQuery{Page: "4", Limit: "2"})
	if err != nil {
		t.Fatalf("page=4: %v", err)
	}
	if beyond.Businesses == nil || len(beyond.Businesses) != 0 ||
		beyond.Total != 5 || beyond.Page != 4 || beyond.Limit != 2 || beyond.TotalPages != 3 {
		t.Errorf("page di luar jangkauan salah: %+v", beyond)
	}
	huge, err := svc.ListDirectory(context.Background(), DirectoryQuery{Page: "999999999999", Limit: "100"})
	if err != nil {
		t.Fatalf("page besar: %v", err)
	}
	if len(huge.Businesses) != 0 || huge.Total != 5 || huge.Page != 999999999999 {
		t.Errorf("page besar harus kosong tanpa error: %+v", huge)
	}

	// Hasil kosong: total_pages 0, businesses [] non-nil.
	empty, err := NewDirectoryService(&fakeDirectoryStore{}).ListDirectory(context.Background(), DirectoryQuery{})
	if err != nil {
		t.Fatalf("kosong: %v", err)
	}
	if empty.Businesses == nil || len(empty.Businesses) != 0 || empty.Total != 0 || empty.TotalPages != 0 ||
		empty.Page != 1 || empty.Limit != 20 {
		t.Errorf("hasil kosong salah: %+v", empty)
	}

	// Paginasi diterapkan setelah urutan nearest (jarak terdekat dulu).
	store = &fakeDirectoryStore{businesses: []domain.DirectoryBusiness{
		directoryBusiness("far", "Jauh", 5.0, floatPtr(-6.9175), floatPtr(107.6191)),
		directoryBusiness("near", "Dekat", 3.0, floatPtr(-6.8850), floatPtr(107.6130)),
		directoryBusiness("mid", "Tengah", 4.0, floatPtr(-6.8900), floatPtr(107.6200)),
	}}
	svc = NewDirectoryService(store)
	nearest, err := svc.ListDirectory(context.Background(), DirectoryQuery{
		Sort: DirectorySortNearest, Lat: floatPtr(-6.8850), Lng: floatPtr(107.6130),
		Page: "2", Limit: "1",
	})
	if err != nil {
		t.Fatalf("nearest page 2: %v", err)
	}
	if len(nearest.Businesses) != 1 || nearest.Businesses[0].Business.ID != "mid" || nearest.Total != 3 ||
		nearest.TotalPages != 3 {
		t.Errorf("nearest halaman 2 harus 'mid': %+v", nearest)
	}
}

func TestDirectoryService_PaginationValidation(t *testing.T) {
	cases := []struct {
		name    string
		query   DirectoryQuery
		field   string
		wantMsg string
	}{
		{"page nol", DirectoryQuery{Page: "0"}, "page", "page harus bilangan bulat >= 1"},
		{"page negatif", DirectoryQuery{Page: "-1"}, "page", "page harus bilangan bulat >= 1"},
		{"page bukan angka", DirectoryQuery{Page: "abc"}, "page", "page harus bilangan bulat >= 1"},
		{"page desimal", DirectoryQuery{Page: "1.5"}, "page", "page harus bilangan bulat >= 1"},
		{"page overflow", DirectoryQuery{Page: "99999999999999999999"}, "page", "page harus bilangan bulat >= 1"},
		{"limit nol", DirectoryQuery{Limit: "0"}, "limit", "limit harus bilangan bulat 1-100"},
		{"limit negatif", DirectoryQuery{Limit: "-5"}, "limit", "limit harus bilangan bulat 1-100"},
		{"limit di atas 100", DirectoryQuery{Limit: "101"}, "limit", "limit harus bilangan bulat 1-100"},
		{"limit bukan angka", DirectoryQuery{Limit: "banyak"}, "limit", "limit harus bilangan bulat 1-100"},
		{"page dan limit invalid", DirectoryQuery{Page: "x", Limit: "y"}, "page", "page harus bilangan bulat >= 1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeDirectoryStore{}
			svc := NewDirectoryService(store)
			_, err := svc.ListDirectory(context.Background(), tc.query)
			var validationErr *domain.ValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("error %v, want ValidationError", err)
			}
			if got := validationErr.Details[tc.field]; got != tc.wantMsg {
				t.Errorf("details[%q] = %q, want %q", tc.field, got, tc.wantMsg)
			}
			if store.calls != 0 {
				t.Errorf("store dipanggil %d kali untuk input invalid, want 0", store.calls)
			}
		})
	}

	// Batas valid: page=1 & limit=100 diterima dan diteruskan.
	store := &fakeDirectoryStore{}
	svc := NewDirectoryService(store)
	result, err := svc.ListDirectory(context.Background(), DirectoryQuery{Page: "1", Limit: "100"})
	if err != nil {
		t.Fatalf("batas valid harus diterima: %v", err)
	}
	if result.Page != 1 || result.Limit != 100 || store.calls != 1 {
		t.Errorf("batas valid salah: %+v calls=%d", result, store.calls)
	}
}
