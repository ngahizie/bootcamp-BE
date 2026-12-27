package service

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

const (
	maxServiceNameLength = 120
	maxServicePrice      = 100_000_000
	minServiceDuration   = 5
	maxServiceDuration   = 480
	serviceDurationStep  = 5
	uuidCanonicalLength  = 36
)

// ServiceStore adalah kontrak penyimpanan layanan yang dibutuhkan ServiceService.
// Semua method admin wajib ter-scope businessID dari JWT.
type ServiceStore interface {
	ListByBusiness(ctx context.Context, businessID string, activeOnly bool) ([]domain.Service, error)
	GetByIDAndBusiness(ctx context.Context, serviceID, businessID string) (domain.Service, error)
	Create(ctx context.Context, service domain.Service) (domain.Service, error)
	Update(ctx context.Context, service domain.Service) (domain.Service, error)
	ToggleActive(ctx context.Context, serviceID, businessID string) (domain.Service, error)
}

// ServiceInput adalah body POST/PUT layanan admin (api-contract §4.4).
// Pointer membedakan field absen dari nilai nol: harga 0 sah, tetapi harga
// absen ditolak. IsActive opsional saat create (default true) dan wajib
// saat update penuh.
type ServiceInput struct {
	NamaLayanan *string
	Harga       *int64
	DurasiMenit *int
	IsActive    *bool
	// TotalTables/MaxGuests untuk table_capacity (issue #43); opsional,
	// default total_tables 1 dan max_guests null (tidak dibatasi).
	TotalTables *int
	MaxGuests   *int
}

// ServiceService menangani CRUD layanan admin dengan soft disable.
type ServiceService struct {
	services ServiceStore
}

// NewServiceService membuat ServiceService dari store layanan.
func NewServiceService(services ServiceStore) *ServiceService {
	return &ServiceService{services: services}
}

// ListServices mengambil semua layanan tenant termasuk nonaktif,
// urut created_at lalu id (dijamin repository).
func (s *ServiceService) ListServices(ctx context.Context, businessID string) ([]domain.Service, error) {
	return s.services.ListByBusiness(ctx, businessID, false)
}

// CreateService memvalidasi lalu membuat layanan baru untuk businessID dari JWT.
func (s *ServiceService) CreateService(ctx context.Context, businessID string, input ServiceInput) (domain.Service, error) {
	service, details := validateServiceInput(businessID, input, false)
	if len(details) > 0 {
		return domain.Service{}, &domain.ValidationError{Details: details}
	}
	return s.services.Create(ctx, service)
}

// UpdateService mengganti penuh layanan serviceID milik businessID dari JWT.
// ID tidak valid, tidak ada, atau milik tenant lain menghasilkan
// domain.ErrNotFound yang seragam.
func (s *ServiceService) UpdateService(ctx context.Context, businessID, serviceID string, input ServiceInput) (domain.Service, error) {
	if !isCanonicalUUID(serviceID) {
		return domain.Service{}, domain.ErrNotFound
	}
	service, details := validateServiceInput(businessID, input, true)
	if len(details) > 0 {
		return domain.Service{}, &domain.ValidationError{Details: details}
	}
	service.ID = serviceID
	if input.TotalTables == nil || input.MaxGuests == nil {
		// Field meja absen pada PUT berarti pertahankan nilai tersimpan,
		// bukan mereset kapasitas ke default.
		existing, err := s.services.GetByIDAndBusiness(ctx, serviceID, businessID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return domain.Service{}, err
		}
		// ErrNotFound dibiarkan diputuskan Update di bawah (404 seragam).
		if input.TotalTables == nil {
			service.TotalTables = existing.TotalTables
		}
		if input.MaxGuests == nil {
			service.MaxGuests = existing.MaxGuests
		}
	}
	return s.services.Update(ctx, service)
}

// ToggleService membalikkan is_active layanan milik businessID dari JWT.
// Layanan nonaktif hilang dari endpoint publik tanpa menghapus riwayat booking.
func (s *ServiceService) ToggleService(ctx context.Context, businessID, serviceID string) (domain.Service, error) {
	if !isCanonicalUUID(serviceID) {
		return domain.Service{}, domain.ErrNotFound
	}
	return s.services.ToggleActive(ctx, serviceID, businessID)
}

// validateServiceInput memeriksa nama 1..120 setelah trim, harga integer
// 0..100.000.000, durasi 5..480 kelipatan 5, dan kewajiban is_active.
// Tipe JSON yang salah (desimal/string) sudah ditolak saat decode handler.
func validateServiceInput(businessID string, input ServiceInput, requireActive bool) (domain.Service, map[string]string) {
	details := map[string]string{}
	service := domain.Service{BusinessID: businessID, IsActive: true, TotalTables: 1}

	if input.NamaLayanan == nil {
		details["nama_layanan"] = "wajib diisi"
	} else {
		service.NamaLayanan = strings.TrimSpace(*input.NamaLayanan)
		if service.NamaLayanan == "" || utf8.RuneCountInString(service.NamaLayanan) > maxServiceNameLength {
			details["nama_layanan"] = "wajib 1 sampai 120 karakter setelah trim"
		}
	}
	if input.Harga == nil {
		details["harga"] = "wajib diisi"
	} else if *input.Harga < 0 || *input.Harga > maxServicePrice {
		details["harga"] = "harga harus integer 0 sampai 100000000"
	} else {
		service.Harga = *input.Harga
	}
	if input.DurasiMenit == nil {
		details["durasi_menit"] = "wajib diisi"
	} else if *input.DurasiMenit < minServiceDuration || *input.DurasiMenit > maxServiceDuration ||
		*input.DurasiMenit%serviceDurationStep != 0 {
		details["durasi_menit"] = "durasi harus 5 sampai 480 menit kelipatan 5"
	} else {
		service.DurasiMenit = *input.DurasiMenit
	}
	if input.TotalTables != nil {
		if *input.TotalTables < 1 || *input.TotalTables > 500 {
			details["total_tables"] = "total_tables harus 1 sampai 500"
		} else {
			service.TotalTables = *input.TotalTables
		}
	}
	if input.MaxGuests != nil {
		if *input.MaxGuests < 1 || *input.MaxGuests > 50 {
			details["max_guests"] = "max_guests harus 1 sampai 50"
		} else {
			maxGuests := *input.MaxGuests
			service.MaxGuests = &maxGuests
		}
	}
	if input.IsActive == nil {
		if requireActive {
			details["is_active"] = "wajib diisi pada update penuh"
		}
	} else {
		service.IsActive = *input.IsActive
	}
	return service, details
}

// isCanonicalUUID memeriksa format UUID kanonis 8-4-4-4-12 heksadesimal.
// ID di luar format ini diperlakukan tidak ditemukan agar tidak membocorkan
// perbedaan antara ID rusak dan ID tenant lain.
func isCanonicalUUID(value string) bool {
	if len(value) != uuidCanonicalLength {
		return false
	}
	for index, char := range value {
		switch index {
		case 8, 13, 18, 23:
			if char != '-' {
				return false
			}
		default:
			isDigit := char >= '0' && char <= '9'
			isLowerHex := char >= 'a' && char <= 'f'
			isUpperHex := char >= 'A' && char <= 'F'
			if !isDigit && !isLowerHex && !isUpperHex {
				return false
			}
		}
	}
	return true
}
