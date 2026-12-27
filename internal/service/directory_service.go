package service

import (
	"context"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

// Nilai sort direktori publik (issue #26).
const (
	DirectorySortRating  = "rating"
	DirectorySortNearest = "nearest"
)

// Batas paginasi direktori publik (issue #38): page default 1, limit default
// 20 dan maksimal 100. Di luar rentang ditolak 400 VALIDATION_ERROR, bukan
// di-clamp, agar klien tidak diam-diam mendapat data yang salah.
const (
	DirectoryDefaultPage  = 1
	DirectoryDefaultLimit = 20
	DirectoryMaxLimit     = 100
)

const (
	maxDirectoryQueryLength    = 100
	maxDirectoryCategoryLength = 50
	earthRadiusKM              = 6371.0088
)

// DirectoryStore adalah kontrak baca direktori UMKM publik.
type DirectoryStore interface {
	ListDirectory(ctx context.Context, filter domain.DirectoryFilter) ([]domain.DirectoryBusiness, error)
}

// DirectoryQuery adalah parameter GET /api/v1/public/businesses yang sudah
// di-parse handler. Lat/Lng nil berarti koordinat pengguna tidak dikirim.
// Page dan Limit adalah nilai mentah query (string): kosong berarti default
// (1 dan 20), selain itu wajib bilangan bulat dalam rentang.
type DirectoryQuery struct {
	Query    string
	Category string
	Sort     string
	Lat      *float64
	Lng      *float64
	Page     string
	Limit    string
}

// DirectoryItem adalah satu UMKM direktori beserta jarak dari pengguna
// (nil bila koordinat pengguna atau koordinat usaha tidak tersedia).
type DirectoryItem struct {
	Business   domain.DirectoryBusiness
	DistanceKM *float64
}

// DirectoryResult adalah satu halaman UMKM direktori yang sudah terfilter,
// terurut, dan dipotong sesuai page/limit. Total adalah jumlah seluruh baris
// yang cocok sebelum dipotong; TotalPages = ceil(Total/Limit) (0 bila kosong).
type DirectoryResult struct {
	Businesses []DirectoryItem
	Total      int
	Page       int
	Limit      int
	TotalPages int
}

// DirectoryService melayani direktori UMKM publik: validasi parameter,
// pemfilteran via store, perhitungan jarak (haversine), dan pengurutan.
type DirectoryService struct {
	businesses DirectoryStore
}

// NewDirectoryService membuat DirectoryService dari store direktori.
func NewDirectoryService(businesses DirectoryStore) *DirectoryService {
	return &DirectoryService{businesses: businesses}
}

// ListDirectory mengembalikan daftar UMKM sesuai query direktori publik.
//
// Aturan parameter:
//   - q opsional (maks 100 karakter, di-trim);
//   - category opsional (maks 50 karakter, case-insensitive);
//   - sort opsional: "rating" (default) atau "nearest";
//   - lat & lng opsional tetapi harus dikirim bersamaan dan berada pada
//     rentang valid (-90..90, -180..180); sort=nearest mewajibkan keduanya;
//   - page opsional bilangan bulat >= 1 (default 1);
//   - limit opsional bilangan bulat 1..100 (default 20).
//
// Pelanggaran parameter menghasilkan *domain.ValidationError (400). Urutan:
//   - rating: rating DESC, nama_usaha ASC, id ASC;
//   - nearest: jarak ASC (usaha tanpa koordinat di belakang), lalu rating
//     DESC, nama_usaha ASC, id ASC.
//
// Paginasi diterapkan setelah pengurutan; page di luar jangkauan hasil
// menghasilkan Businesses kosong (bukan error) dengan meta tetap terisi.
func (s *DirectoryService) ListDirectory(ctx context.Context, query DirectoryQuery) (DirectoryResult, error) {
	details := map[string]string{}

	search := strings.TrimSpace(query.Query)
	if utf8.RuneCountInString(search) > maxDirectoryQueryLength {
		details["q"] = "q maksimal 100 karakter"
	}
	category := strings.ToLower(strings.TrimSpace(query.Category))
	if utf8.RuneCountInString(category) > maxDirectoryCategoryLength {
		details["category"] = "category maksimal 50 karakter"
	}
	sortBy := strings.ToLower(strings.TrimSpace(query.Sort))
	if sortBy == "" {
		sortBy = DirectorySortRating
	}
	if sortBy != DirectorySortRating && sortBy != DirectorySortNearest {
		details["sort"] = "sort harus rating atau nearest"
	}
	page, okPage := parseDirectoryPage(query.Page)
	if !okPage {
		details["page"] = "page harus bilangan bulat >= 1"
	}
	limit, okLimit := parseDirectoryLimit(query.Limit)
	if !okLimit {
		details["limit"] = "limit harus bilangan bulat 1-100"
	}

	if (query.Lat == nil) != (query.Lng == nil) {
		details["lat"] = "lat dan lng harus dikirim bersamaan"
		details["lng"] = "lat dan lng harus dikirim bersamaan"
	} else if query.Lat != nil {
		if math.IsNaN(*query.Lat) || math.IsInf(*query.Lat, 0) || *query.Lat < -90 || *query.Lat > 90 {
			details["lat"] = "lat harus angka -90 sampai 90"
		}
		if math.IsNaN(*query.Lng) || math.IsInf(*query.Lng, 0) || *query.Lng < -180 || *query.Lng > 180 {
			details["lng"] = "lng harus angka -180 sampai 180"
		}
	}
	if sortBy == DirectorySortNearest && query.Lat == nil && query.Lng == nil {
		details["lat"] = "lat dan lng wajib diisi untuk sort=nearest"
		details["lng"] = "lat dan lng wajib diisi untuk sort=nearest"
	}
	if len(details) > 0 {
		return DirectoryResult{}, &domain.ValidationError{Details: details}
	}

	businesses, err := s.businesses.ListDirectory(ctx, domain.DirectoryFilter{
		Query:    search,
		Category: category,
	})
	if err != nil {
		return DirectoryResult{}, err
	}
	items := make([]DirectoryItem, 0, len(businesses))
	for _, business := range businesses {
		item := DirectoryItem{Business: business}
		if query.Lat != nil && business.Lat != nil && business.Lng != nil {
			// Simpan jarak mentah untuk pengurutan; pembulatan 2 desimal
			// dilakukan handler saat serialisasi response.
			distance := haversineKM(*query.Lat, *query.Lng, *business.Lat, *business.Lng)
			item.DistanceKM = &distance
		}
		items = append(items, item)
	}
	sort.SliceStable(items, func(i, j int) bool {
		return directoryItemLess(sortBy, items[i], items[j])
	})

	total := len(items)
	totalPages := 0
	if total > 0 {
		totalPages = (total + limit - 1) / limit
	}
	// Hitung offset aman: bila page melewati halaman terakhir (atau angka
	// sangat besar), hasil kosong tanpa overflow perkalian.
	from := total
	if page-1 <= total/limit {
		from = (page - 1) * limit
	}
	to := from + limit
	if to > total {
		to = total
	}
	pageItems := make([]DirectoryItem, 0, to-from)
	if from < to {
		pageItems = append(pageItems, items[from:to]...)
	}
	return DirectoryResult{
		Businesses: pageItems,
		Total:      total,
		Page:       page,
		Limit:      limit,
		TotalPages: totalPages,
	}, nil
}

// parseDirectoryPage mem-parse query page: kosong = default 1, selain itu
// wajib bilangan bulat >= 1. ok=false berarti parameter invalid.
func parseDirectoryPage(raw string) (int, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return DirectoryDefaultPage, true
	}
	value, err := strconv.Atoi(trimmed)
	if err != nil || value < 1 {
		return 0, false
	}
	return value, true
}

// parseDirectoryLimit mem-parse query limit: kosong = default 20, selain itu
// wajib bilangan bulat 1..100. ok=false berarti parameter invalid.
func parseDirectoryLimit(raw string) (int, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return DirectoryDefaultLimit, true
	}
	value, err := strconv.Atoi(trimmed)
	if err != nil || value < 1 || value > DirectoryMaxLimit {
		return 0, false
	}
	return value, true
}

// directoryItemLess membandingkan dua item direktori sesuai aturan urutan.
func directoryItemLess(sortBy string, a, b DirectoryItem) bool {
	if sortBy == DirectorySortNearest {
		switch {
		case a.DistanceKM == nil && b.DistanceKM != nil:
			return false
		case a.DistanceKM != nil && b.DistanceKM == nil:
			return true
		case a.DistanceKM != nil && b.DistanceKM != nil && *a.DistanceKM != *b.DistanceKM:
			return *a.DistanceKM < *b.DistanceKM
		}
	}
	if a.Business.Rating != b.Business.Rating {
		return a.Business.Rating > b.Business.Rating
	}
	if a.Business.NamaUsaha != b.Business.NamaUsaha {
		return a.Business.NamaUsaha < b.Business.NamaUsaha
	}
	return a.Business.ID < b.Business.ID
}

// haversineKM menghitung jarak lingkaran besar (km) antara dua koordinat
// WGS84. Nilai a di-clamp ke [0,1] agar kesalahan pembulatan floating point
// tidak menghasilkan NaN.
func haversineKM(lat1, lng1, lat2, lng2 float64) float64 {
	const toRadians = math.Pi / 180
	dLat := (lat2 - lat1) * toRadians
	dLng := (lng2 - lng1) * toRadians
	sinLat := math.Sin(dLat / 2)
	sinLng := math.Sin(dLng / 2)
	a := sinLat*sinLat + math.Cos(lat1*toRadians)*math.Cos(lat2*toRadians)*sinLng*sinLng
	a = math.Min(1, math.Max(0, a))
	return 2 * earthRadiusKM * math.Asin(math.Sqrt(a))
}
