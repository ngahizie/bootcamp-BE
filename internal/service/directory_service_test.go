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
