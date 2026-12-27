package service

import (
	"context"
	"strings"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/timeutil"
)

// SlotBusinessStore adalah kontrak baca usaha untuk daftar slot publik.
type SlotBusinessStore interface {
	GetBySlug(ctx context.Context, slug string) (domain.Business, error)
}

// SlotServiceStore adalah kontrak baca satu layanan milik usaha tertentu.
// Layanan tenant lain wajib menghasilkan domain.ErrNotFound.
type SlotServiceStore interface {
	GetByIDAndBusiness(ctx context.Context, serviceID, businessID string) (domain.Service, error)
}

// ActiveBookingLister adalah kontrak baca booking pengunci slot pada satu
// usaha dan tanggal.
type ActiveBookingLister interface {
	ListActiveByBusinessDate(ctx context.Context, businessID, date string) ([]domain.BookedInterval, error)
}

// SlotListResult adalah data response GET /businesses/{slug}/slots
// (api-contract.md §2.3). Slots tidak pernah nil.
type SlotListResult struct {
	Date            string
	IsHoliday       bool
	HolidayReason   *string
	ServiceID       string
	DurationMinutes int
	Slots           []domain.Slot
	// BookingMode/TotalTables/MaxGuests/AvailableTables untuk
	// table_capacity (issue #43); AvailableTables nil untuk time_slot.
	BookingMode     domain.BookingMode
	TotalTables     int
	MaxGuests       *int
	AvailableTables *int
}

// tableBookingCounter adalah kontrak opsional hitung meja terpakai yang
// beririsan dengan jendela kedatangan; repository produksi
// mengimplementasikannya.
type tableBookingCounter interface {
	CountActiveTableBookings(ctx context.Context, businessID, serviceID, date string, startMinutes, endMinutes int) (int, error)
}

// tableBookingLister adalah kontrak opsional daftar booking meja aktif
// untuk hitung sisa meja per slot.
type tableBookingLister interface {
	ListActiveTableBookings(ctx context.Context, businessID, serviceID, date string) ([]domain.BookedInterval, error)
}

// SlotService melayani daftar slot kosong publik: memvalidasi usaha dan
// layanan, mengambil booking aktif, lalu menjalankan slot engine murni.
type SlotService struct {
	businesses  SlotBusinessStore
	services    SlotServiceStore
	bookings    ActiveBookingLister
	clock       timeutil.Clock
	granularity int
	buffer      int
}

// NewSlotService membuat SlotService. Clock nil memakai jam sistem;
// granularitas/buffer tidak valid jatuh ke default prd.md §4.1 (konfigurasi
// produksi sudah divalidasi saat load, ini hanya pengaman wiring).
func NewSlotService(
	businesses SlotBusinessStore,
	services SlotServiceStore,
	bookings ActiveBookingLister,
	clock timeutil.Clock,
	granularityMinutes, bufferMinutes int,
) *SlotService {
	if clock == nil {
		clock = timeutil.SystemClock{}
	}
	if granularityMinutes <= 0 {
		granularityMinutes = DefaultSlotGranularityMinutes
	}
	if bufferMinutes < 0 {
		bufferMinutes = DefaultBookingBufferMinutes
	}
	return &SlotService{
		businesses:  businesses,
		services:    services,
		bookings:    bookings,
		clock:       clock,
		granularity: granularityMinutes,
		buffer:      bufferMinutes,
	}
}

// ListSlots mengembalikan slot kosong layanan serviceID pada usaha slug
// untuk tanggal date ("YYYY-MM-DD").
//
// Usaha tidak ada, layanan tidak ada, layanan milik tenant lain, dan
// service_id bukan UUID semuanya domain.ErrNotFound seragam agar tidak
// membocorkan keberadaan resource tenant lain. Layanan milik usaha ini
// tetapi nonaktif menghasilkan domain.ErrServiceInactive.
func (s *SlotService) ListSlots(ctx context.Context, slug, serviceID, date string) (SlotListResult, error) {
	if _, err := timeutil.ParseDate(date); err != nil {
		return SlotListResult{}, &domain.ValidationError{Details: map[string]string{
			"date": "format tanggal harus YYYY-MM-DD yang valid",
		}}
	}
	business, err := s.businesses.GetBySlug(ctx, strings.TrimSpace(slug))
	if err != nil {
		return SlotListResult{}, err
	}
	if !isCanonicalUUID(serviceID) {
		return SlotListResult{}, domain.ErrNotFound
	}
	service, err := s.services.GetByIDAndBusiness(ctx, serviceID, business.ID)
	if err != nil {
		return SlotListResult{}, err
	}
	if !service.IsActive {
		return SlotListResult{}, domain.ErrServiceInactive
	}
	bookings, err := s.bookings.ListActiveByBusinessDate(ctx, business.ID, date)
	if err != nil {
		return SlotListResult{}, err
	}
	bookingMode := business.BookingMode
	if bookingMode == "" {
		bookingMode = domain.BookingModeTimeSlot
	}
	var tableBookings []domain.BookedInterval
	if bookingMode == domain.BookingModeTableCapacity {
		// Booking meja paralel tidak mengunci slot waktu; ketersediaan
		// per slot ditentukan sisa meja yang beririsan dengan jendela
		// kedatangan slot tersebut (issue #43). Lazy sweep sudah berjalan
		// sekali lewat ListActiveByBusinessDate di atas.
		bookings = nil
		if lister, ok := s.bookings.(tableBookingLister); ok {
			tableBookings, err = lister.ListActiveTableBookings(ctx, business.ID, service.ID, date)
			if err != nil {
				return SlotListResult{}, err
			}
		}
	}
	computed, err := ComputeSlots(SlotEngineInput{
		Business:               business,
		ServiceDurationMinutes: service.DurasiMenit,
		Date:                   date,
		Bookings:               bookings,
		Now:                    s.clock.Now(),
		GranularityMinutes:     s.granularity,
		BufferMinutes:          s.buffer,
		BookingMode:            bookingMode,
	})
	if err != nil {
		return SlotListResult{}, err
	}
	slots := computed.Slots
	var availableTables *int
	if bookingMode == domain.BookingModeTableCapacity {
		// Sisa meja per slot; field tingkat atas adalah nilai minimum
		// antar-slot hari itu agar FE lama tetap dapat angka konservatif.
		for i := range slots {
			start, parseErr := parseClockMinutes(slots[i].JamMulai)
			if parseErr != nil {
				return SlotListResult{}, parseErr
			}
			active := countTableOverlap(start, start+service.DurasiMenit, tableBookings)
			available := service.TotalTables - active
			if available < 0 {
				available = 0
			}
			slots[i].AvailableTables = &available
			if availableTables == nil || available < *availableTables {
				minimum := available
				availableTables = &minimum
			}
		}
		if availableTables == nil {
			available := service.TotalTables
			availableTables = &available
		}
	}
	return SlotListResult{
		Date:            date,
		IsHoliday:       computed.IsHoliday,
		HolidayReason:   computed.HolidayReason,
		ServiceID:       service.ID,
		DurationMinutes: service.DurasiMenit,
		Slots:           slots,
		BookingMode:     bookingMode,
		TotalTables:     service.TotalTables,
		MaxGuests:       service.MaxGuests,
		AvailableTables: availableTables,
	}, nil
}

// countTableOverlap menghitung booking meja aktif yang beririsan dengan
// jendela kedatangan [start,end): menunggu hanya mengunci jendela jamnya,
// sedang_dilayani yang sudah mulai tetap mengunci sampai selesai/batal.
func countTableOverlap(start, end int, bookings []domain.BookedInterval) int {
	count := 0
	for _, booking := range bookings {
		if !booking.Status.LocksSlot() {
			continue
		}
		if booking.StartMinutes < end &&
			(booking.EndMinutes > start ||
				(booking.Status == domain.BookingStatusInService && booking.StartMinutes <= start)) {
			count++
		}
	}
	return count
}
