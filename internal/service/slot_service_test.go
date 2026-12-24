package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/timeutil"
)

const (
	slotTestBusinessID = "11111111-1111-1111-1111-111111111111"
	slotTestServiceID  = "22222222-2222-2222-2222-222222222222"
)

type fakeSlotBusinessStore struct {
	business domain.Business
	err      error
}

func (f fakeSlotBusinessStore) GetBySlug(context.Context, string) (domain.Business, error) {
	return f.business, f.err
}

type fakeSlotServiceStore struct {
	service domain.Service
	err     error
}

func (f fakeSlotServiceStore) GetByIDAndBusiness(context.Context, string, string) (domain.Service, error) {
	return f.service, f.err
}

type fakeActiveBookingLister struct {
	bookings []domain.BookedInterval
	err      error
}

func (f fakeActiveBookingLister) ListActiveByBusinessDate(
	context.Context, string, string,
) ([]domain.BookedInterval, error) {
	return f.bookings, f.err
}

func newTestSlotService(service domain.Service, bookings []domain.BookedInterval) *SlotService {
	business := testSlotBusiness()
	business.ID = slotTestBusinessID
	return NewSlotService(
		fakeSlotBusinessStore{business: business},
		fakeSlotServiceStore{service: service},
		fakeActiveBookingLister{bookings: bookings},
		timeutil.ClockFunc(func() time.Time {
			return time.Date(2026, 12, 22, 8, 0, 0, 0, jakarta)
		}),
		15, 15,
	)
}

func activeSlotService() domain.Service {
	return domain.Service{
		ID: slotTestServiceID, BusinessID: slotTestBusinessID,
		NamaLayanan: "Potong Rambut", Harga: 35000, DurasiMenit: 30, IsActive: true,
	}
}

func TestSlotService_ListSlotsHappyPath(t *testing.T) {
	svc := newTestSlotService(activeSlotService(), []domain.BookedInterval{
		{StartMinutes: 10 * 60, EndMinutes: 10*60 + 30, Status: domain.BookingStatusPending},
	})
	result, err := svc.ListSlots(context.Background(), "usaha-a", slotTestServiceID, "2026-12-23")
	if err != nil {
		t.Fatal(err)
	}
	if result.Date != "2026-12-23" || result.ServiceID != slotTestServiceID || result.DurationMinutes != 30 {
		t.Errorf("result tidak sesuai kontrak: %+v", result)
	}
	if result.IsHoliday || result.HolidayReason != nil {
		t.Errorf("hari biasa tidak boleh libur: %+v", result)
	}
	starts := map[string]bool{}
	for _, slot := range result.Slots {
		starts[slot.JamMulai] = true
	}
	if starts["10:00"] {
		t.Error("slot 10:00 bentrok booking aktif harus hilang")
	}
	if !starts["09:30"] || !starts["10:30"] {
		t.Errorf("slot tetangga booking harus tampil: %v", result.Slots)
	}
}

func TestSlotService_InactiveService(t *testing.T) {
	service := activeSlotService()
	service.IsActive = false
	svc := newTestSlotService(service, nil)
	_, err := svc.ListSlots(context.Background(), "usaha-a", slotTestServiceID, "2026-12-23")
	if !errors.Is(err, domain.ErrServiceInactive) {
		t.Errorf("err = %v, want ErrServiceInactive", err)
	}
}

func TestSlotService_NotFoundUniform(t *testing.T) {
	// Layanan tenant lain / tidak ada: store mengembalikan ErrNotFound.
	business := testSlotBusiness()
	svc := NewSlotService(
		fakeSlotBusinessStore{business: business},
		fakeSlotServiceStore{err: domain.ErrNotFound},
		fakeActiveBookingLister{},
		nil, 15, 15,
	)
	if _, err := svc.ListSlots(context.Background(), "usaha-a", slotTestServiceID, "2026-12-23"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("layanan tenant lain err = %v, want ErrNotFound", err)
	}
	// service_id bukan UUID: ErrNotFound yang sama, bukan 400 pembeda.
	svc = newTestSlotService(activeSlotService(), nil)
	if _, err := svc.ListSlots(context.Background(), "usaha-a", "bukan-uuid", "2026-12-23"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("service_id invalid err = %v, want ErrNotFound", err)
	}
	// Slug tidak dikenal.
	svc = NewSlotService(
		fakeSlotBusinessStore{err: domain.ErrNotFound},
		fakeSlotServiceStore{}, fakeActiveBookingLister{}, nil, 15, 15,
	)
	if _, err := svc.ListSlots(context.Background(), "tidak-ada", slotTestServiceID, "2026-12-23"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("slug tidak ada err = %v, want ErrNotFound", err)
	}
}

func TestSlotService_InvalidDate(t *testing.T) {
	svc := newTestSlotService(activeSlotService(), nil)
	_, err := svc.ListSlots(context.Background(), "usaha-a", slotTestServiceID, "2026-13-01")
	var validationErr *domain.ValidationError
	if !errors.As(err, &validationErr) {
		t.Errorf("err = %v, want ValidationError", err)
	}
}
