package handler

import (
	"context"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

// PublicDirectoryService adalah kontrak direktori UMKM publik yang dibutuhkan
// DirectoryHandler.
type PublicDirectoryService interface {
	ListDirectory(ctx context.Context, query service.DirectoryQuery) (service.DirectoryResult, error)
}

// DirectoryHandler melayani endpoint direktori UMKM publik tanpa autentikasi
// (issue #26).
type DirectoryHandler struct {
	directory PublicDirectoryService
	logger    *slog.Logger
}

// NewDirectoryHandler membuat handler direktori dari service direktori.
func NewDirectoryHandler(directory PublicDirectoryService, logger *slog.Logger) *DirectoryHandler {
	return &DirectoryHandler{directory: directory, logger: logger}
}

// directoryBusinessResponse adalah satu item direktori publik. distance_km
// null bila koordinat pengguna atau koordinat usaha tidak tersedia.
type directoryBusinessResponse struct {
	ID            string   `json:"id"`
	Slug          string   `json:"slug"`
	NamaUsaha     string   `json:"nama_usaha"`
	Deskripsi     string   `json:"deskripsi"`
	Alamat        string   `json:"alamat"`
	Area          *string  `json:"area"`
	Category      *string  `json:"category"`
	Rating        float64  `json:"rating"`
	StartingPrice *int64   `json:"starting_price"`
	ImageURL      *string  `json:"image_url"`
	Lat           *float64 `json:"lat"`
	Lng           *float64 `json:"lng"`
	DistanceKM    *float64 `json:"distance_km"`
}

type directoryMetaResponse struct {
	Page       int `json:"page"`
	Limit      int `json:"limit"`
	Total      int `json:"total"`
	TotalPages int `json:"total_pages"`
}

type directoryListResponse struct {
	Businesses []directoryBusinessResponse `json:"businesses"`
	Total      int                         `json:"total"`
	Meta       directoryMetaResponse       `json:"meta"`
}

// List melayani GET /api/v1/public/businesses?q=&category=&sort=&lat=&lng=&page=&limit=.
// Setiap parameter opsional hanya boleh muncul sekali; lat/lng di-parse
// sebagai angka desimal dan rentangnya divalidasi service, sedangkan
// page/limit divalidasi service (bilangan bulat dalam rentang). Daftar kosong
// dikirim sebagai [] (bukan null) dengan total 0. `total` = jumlah seluruh
// baris yang cocok (sama dengan `meta.total`), `businesses` = satu halaman.
func (h *DirectoryHandler) List(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	details := map[string]string{}
	q := optionalQueryValue(query, "q", details)
	category := optionalQueryValue(query, "category", details)
	sortParam := optionalQueryValue(query, "sort", details)
	page := optionalQueryValue(query, "page", details)
	limit := optionalQueryValue(query, "limit", details)

	var lat, lng *float64
	if raw := optionalQueryValue(query, "lat", details); raw != "" {
		parsed, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
			details["lat"] = "lat harus angka desimal"
		} else {
			lat = &parsed
		}
	}
	if raw := optionalQueryValue(query, "lng", details); raw != "" {
		parsed, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
			details["lng"] = "lng harus angka desimal"
		} else {
			lng = &parsed
		}
	}
	if len(details) > 0 {
		writeServiceError(w, r, h.logger, &domain.ValidationError{Details: details})
		return
	}

	result, err := h.directory.ListDirectory(r.Context(), service.DirectoryQuery{
		Query:    q,
		Category: category,
		Sort:     sortParam,
		Lat:      lat,
		Lng:      lng,
		Page:     page,
		Limit:    limit,
	})
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	businesses := make([]directoryBusinessResponse, 0, len(result.Businesses))
	for _, item := range result.Businesses {
		business := item.Business
		var distanceKM *float64
		if item.DistanceKM != nil {
			rounded := math.Round(*item.DistanceKM*100) / 100
			distanceKM = &rounded
		}
		businesses = append(businesses, directoryBusinessResponse{
			ID:            business.ID,
			Slug:          business.Slug,
			NamaUsaha:     business.NamaUsaha,
			Deskripsi:     business.Deskripsi,
			Alamat:        business.Alamat,
			Area:          business.Area,
			Category:      business.Category,
			Rating:        business.Rating,
			StartingPrice: business.StartingPrice,
			ImageURL:      business.ImageURL,
			Lat:           business.Lat,
			Lng:           business.Lng,
			DistanceKM:    distanceKM,
		})
	}
	WriteSuccess(w, http.StatusOK, directoryListResponse{
		Businesses: businesses,
		Total:      result.Total,
		Meta: directoryMetaResponse{
			Page:       result.Page,
			Limit:      result.Limit,
			Total:      result.Total,
			TotalPages: result.TotalPages,
		},
	}, nil)
}
