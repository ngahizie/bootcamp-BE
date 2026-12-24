package service

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/phone"
	"github.com/ngahizie/bootcamp-be/internal/pkg/timeutil"
)

const (
	minCustomerNameLength = 2
	maxCustomerNameLength = 120
	maxBookingNoteLength  = 250
)

// BookingBusinessStore adalah kontrak baca usaha berdasarkan slug publik.
type BookingBusinessStore interface {
	GetBySlug(ctx context.Context, slug string) (domain.Business, error)
}

// BookingServiceStore adalah kontrak baca satu layanan milik usaha tertentu.
// Layanan tenant lain wajib menghasilkan domain.ErrNotFound.
type BookingServiceStore interface {
	GetByIDAndBusiness(ctx context.Context, serviceID, businessID string) (domain.Service, error)
}

// BookingWriter adalah kontrak penyimpanan booking online atomik
// (advisory lock + cek overlap + batas WA + insert dalam satu transaksi).
type BookingWriter interface {
	CreateOnline(ctx context.Context, params domain.BookingCreate) (domain.Booking, error)
}

// OnlineBookingInput adalah body POST /api/v1/bookings (api-contract.md §2.4).
// JamSelesai sengaja tidak ada: nilainya selalu dihitung server.
type OnlineBookingInput struct {
	BusinessSlug  string
	ServiceID     string
	Tanggal       string
	JamMulai      string
	NamaPelanggan string
	NoWA          string
	Catatan       *string
}

// OnlineBookingResult membawa booking tersimpan beserta data usaha/layanan
// untuk response publik. NoWAMasked sudah dalam format 0812-****-7890.
type OnlineBookingResult struct {
	Booking    domain.Booking
	Service    domain.Service
	Business   domain.Business
	NoWAMasked string
}

// BookingService membuat booking online tanpa login dengan urutan validasi
// prd.md §4.2: layanan → format input → aturan waktu → simpan atomik
// (bentrok slot → batas WA).
type BookingService struct {
	businesses  BookingBusinessStore
	services    BookingServiceStore
	bookings    BookingWriter
	clock       timeutil.Clock
	granularity int
	buffer      int
}

// NewBookingService membuat BookingService. Clock nil memakai jam sistem;
// granularitas/buffer tidak valid jatuh ke default prd.md §4.1 (konfigurasi
// produksi sudah divalidasi saat load, ini hanya pengaman wiring).
func NewBookingService(
	businesses BookingBusinessStore,
	services BookingServiceStore,
	bookings BookingWriter,
	clock timeutil.Clock,
	granularityMinutes, bufferMinutes int,
) *BookingService {
	if clock == nil {
		clock = timeutil.SystemClock{}
	}
	if granularityMinutes <= 0 {
		granularityMinutes = DefaultSlotGranularityMinutes
	}
	if bufferMinutes < 0 {
		bufferMinutes = DefaultBookingBufferMinutes
	}
	return &BookingService{
		businesses:  businesses,
		services:    services,
		bookings:    bookings,
		clock:       clock,
		granularity: granularityMinutes,
		buffer:      bufferMinutes,
	}
}

// CreateOnlineBooking memvalidasi lalu menyimpan booking online.
//
// Urutan validasi (prd.md §4.2): usaha → layanan ada & aktif → format input
// → aturan waktu (guard slot engine) → transaksi atomik (overlap, batas 3
// booking aktif per WA, insert). Error yang keluar mengikuti kontrak:
// domain.ErrNotFound, domain.ErrServiceInactive, *domain.ValidationError,
// domain.ErrOutsideOperationalHours, domain.ErrSlotConflict, domain.ErrBookingLimit.
func (s *BookingService) CreateOnlineBooking(ctx context.Context, input OnlineBookingInput) (OnlineBookingResult, error) {
	slug := strings.TrimSpace(input.BusinessSlug)
	if slug == "" {
		return OnlineBookingResult{}, &domain.ValidationError{Details: map[string]string{
			"business_slug": "wajib diisi",
		}}
	}
	business, err := s.businesses.GetBySlug(ctx, slug)
	if err != nil {
		return OnlineBookingResult{}, err
	}

	serviceID := strings.TrimSpace(input.ServiceID)
	if serviceID == "" {
		return OnlineBookingResult{}, &domain.ValidationError{Details: map[string]string{
			"service_id": "wajib diisi",
		}}
	}
	if !isCanonicalUUID(serviceID) {
		return OnlineBookingResult{}, domain.ErrNotFound
	}
	service, err := s.services.GetByIDAndBusiness(ctx, serviceID, business.ID)
	if err != nil {
		return OnlineBookingResult{}, err
	}
	if !service.IsActive {
		return OnlineBookingResult{}, domain.ErrServiceInactive
	}

	// Langkah 2: format input identitas & normalisasi WA.
	details := map[string]string{}
	nama := strings.TrimSpace(input.NamaPelanggan)
	if length := utf8.RuneCountInString(nama); length < minCustomerNameLength || length > maxCustomerNameLength {
		details["nama_pelanggan"] = "wajib 2 sampai 120 karakter setelah trim"
	}
	noWA, err := phone.NormalizeWhatsApp(input.NoWA)
	if err != nil {
		details["no_wa"] = "nomor WhatsApp tidak valid; gunakan nomor Indonesia 08xx atau 628xx"
	}
	var catatan *string
	if input.Catatan != nil {
		trimmed := strings.TrimSpace(*input.Catatan)
		if utf8.RuneCountInString(trimmed) > maxBookingNoteLength {
			details["catatan"] = "maksimal 250 karakter"
		} else if trimmed != "" {
			catatan = &trimmed
		}
	}
	if _, err := timeutil.ParseDate(input.Tanggal); err != nil {
		details["tanggal"] = "format tanggal harus YYYY-MM-DD yang valid"
	}
	parsedTime, timeErr := timeutil.ParseTime(input.JamMulai)
	if timeErr != nil {
		details["jam_mulai"] = "format jam harus HH:MM 24-jam"
	}
	if len(details) > 0 {
		return OnlineBookingResult{}, &domain.ValidationError{Details: details}
	}

	// Langkah 3: aturan waktu memakai guard yang sama dengan slot engine.
	now := s.clock.Now()
	startMinutes := timeutil.MinutesSinceMidnight(parsedTime)
	endMinutes := startMinutes + service.DurasiMenit
	if err := ValidateBookingWindow(BookingWindowInput{
		Business:               business,
		ServiceDurationMinutes: service.DurasiMenit,
		Date:                   input.Tanggal,
		StartMinutes:           startMinutes,
		Now:                    now,
		GranularityMinutes:     s.granularity,
		BufferMinutes:          s.buffer,
	}); err != nil {
		return OnlineBookingResult{}, err
	}

	// Langkah 4-5: overlap, batas WA, dan insert dalam satu transaksi atomik.
	booking, err := s.bookings.CreateOnline(ctx, domain.BookingCreate{
		BusinessID:    business.ID,
		ServiceID:     service.ID,
		Tanggal:       input.Tanggal,
		StartMinutes:  startMinutes,
		EndMinutes:    endMinutes,
		NamaPelanggan: nama,
		NoWA:          noWA,
		Catatan:       catatan,
	})
	if err != nil {
		return OnlineBookingResult{}, err
	}

	// noWA sudah tervalidasi regex ^628[0-9]{8,12}$, sehingga masking tidak
	// boleh gagal; tetap dikembalikan sebagai error internal bila berubah.
	masked, err := phone.MaskWhatsApp(noWA)
	if err != nil {
		return OnlineBookingResult{}, fmt.Errorf("mask no_wa: %w", err)
	}
	return OnlineBookingResult{
		Booking:    booking,
		Service:    service,
		Business:   business,
		NoWAMasked: masked,
	}, nil
}
