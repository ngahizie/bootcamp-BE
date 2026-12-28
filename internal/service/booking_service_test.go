package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/timeutil"
	"github.com/ngahizie/bootcamp-be/internal/repository"
)

type fakeBookingStore struct {
	createParams repository.CreateBookingParams
	createCalls  int
	summary      domain.BookingSummary
	bookings     []domain.Booking
	current      domain.Booking
	business     domain.Business
}

func (f *fakeBookingStore) CreateBooking(
	_ context.Context, params repository.CreateBookingParams,
) (domain.Booking, error) {
	f.createCalls++
	f.createParams = params
	// Jalankan validasi service seperti repository asli di dalam transaksi.
	business := f.business
	if business.ID == "" {
		business = testSlotBusiness()
	}
	service := domain.Service{ID: params.ServiceID, DurasiMenit: 30, IsActive: true}
	if err := params.Validate(business, service); err != nil {
		return domain.Booking{}, err
	}
	code, err := params.GenerateCode()
	if err != nil {
		return domain.Booking{}, err
	}
	return domain.Booking{
		KodeBooking: code, Tanggal: params.Tanggal,
		JamMulai: domain.FormatMinutes(params.StartMinutes),
		Status:   domain.BookingStatusPending, Sumber: params.Sumber,
		NoWA: params.NoWA, Catatan: params.Catatan,
	}, nil
}

func (f *fakeBookingStore) ListByBusinessDate(
	context.Context, string, string, domain.BookingStatus,
) ([]domain.Booking, error) {
	return f.bookings, nil
}

func (f *fakeBookingStore) SummaryByBusinessDate(
	context.Context, string, string,
) (domain.BookingSummary, error) {
	return f.summary, nil
}

func (f *fakeBookingStore) UpdateStatus(
	_ context.Context, _, _ string, newStatus domain.BookingStatus,
	validate func(current domain.Booking) error,
) (domain.Booking, error) {
	if err := validate(f.current); err != nil {
		return domain.Booking{}, err
	}
	updated := f.current
	updated.Status = newStatus
	return updated, nil
}

type fakeBookingBusinessStore struct{ business domain.Business }

func (f fakeBookingBusinessStore) GetByID(context.Context, string) (domain.Business, error) {
	return f.business, nil
}

func newTestBookingService(store *fakeBookingStore) *BookingService {
	return NewBookingService(
		store,
		fakeBookingBusinessStore{business: testSlotBusiness()},
		timeutil.ClockFunc(func() time.Time {
			return time.Date(2026, 12, 22, 8, 0, 0, 0, jakarta)
		}),
		15, 15, nil,
	)
}

func validWalkInInput() CreateBookingInput {
	return CreateBookingInput{
		ServiceID:     slotStrPtr(slotTestServiceID),
		Tanggal:       slotStrPtr("2026-12-23"),
		JamMulai:      slotStrPtr("10:00"),
		NamaPelanggan: slotStrPtr("Andi Pratama"),
	}
}

func TestBookingService_WalkInWithoutWhatsApp(t *testing.T) {
	store := &fakeBookingStore{}
	svc := newTestBookingService(store)
	booking, err := svc.CreateWalkInBooking(context.Background(), slotTestBusinessID, validWalkInInput())
	if err != nil {
		t.Fatal(err)
	}
	if booking.Sumber != domain.BookingSourceWalkIn || booking.NoWA != nil {
		t.Errorf("walk-in tanpa WA: sumber=%s no_wa=%v", booking.Sumber, booking.NoWA)
	}
	if store.createParams.NoWA != nil {
		t.Error("no_wa kosong harus diteruskan sebagai nil (NULL)")
	}
	if store.createParams.CustomerID != nil {
		t.Error("walk-in tidak boleh membawa customer_id")
	}
}

func TestBookingService_OnlineRequiresWhatsAppAndNormalizes(t *testing.T) {
	store := &fakeBookingStore{}
	svc := newTestBookingService(store)
	if _, err := svc.CreateOnlineBooking(context.Background(), slotTestBusinessID, nil, validWalkInInput()); err == nil {
		t.Error("booking online tanpa no_wa harus ditolak")
	}
	input := validWalkInInput()
	input.NoWA = slotStrPtr("0812-3456-7890")
	input.Catatan = slotStrPtr("  Potong tipis  ")
	customerID := "11111111-1111-4111-8111-111111111111"
	booking, err := svc.CreateOnlineBooking(context.Background(), slotTestBusinessID, &customerID, input)
	if err != nil {
		t.Fatal(err)
	}
	if booking.NoWA == nil || *booking.NoWA != "6281234567890" {
		t.Errorf("no_wa ternormalisasi = %v", booking.NoWA)
	}
	if booking.Catatan == nil || *booking.Catatan != "Potong tipis" {
		t.Errorf("catatan ter-trim = %v", booking.Catatan)
	}
	if store.createParams.CustomerID == nil || *store.createParams.CustomerID != customerID {
		t.Errorf("customer_id pelanggan login harus diteruskan ke repository: %v",
			store.createParams.CustomerID)
	}
	// customerID bukan UUID kanonis diperlakukan sebagai tamu, bukan error.
	invalidID := "bukan-uuid"
	if _, err := svc.CreateOnlineBooking(context.Background(), slotTestBusinessID, &invalidID, input); err != nil {
		t.Fatalf("customer_id invalid harus jatuh ke tamu: %v", err)
	}
	if store.createParams.CustomerID != nil {
		t.Errorf("customer_id invalid harus nil di repository, got %v", store.createParams.CustomerID)
	}
}

func TestBookingService_CreateValidation(t *testing.T) {
	cases := map[string]func(*CreateBookingInput){
		"nama terlalu pendek": func(i *CreateBookingInput) { i.NamaPelanggan = slotStrPtr("A") },
		"tanggal invalid":     func(i *CreateBookingInput) { i.Tanggal = slotStrPtr("2026-02-30") },
		"jam invalid":         func(i *CreateBookingInput) { i.JamMulai = slotStrPtr("25:00") },
		"wa invalid":          func(i *CreateBookingInput) { i.NoWA = slotStrPtr("0812") },
		"catatan terlalu panjang": func(i *CreateBookingInput) {
			long := make([]byte, 251)
			for j := range long {
				long[j] = 'a'
			}
			i.Catatan = slotStrPtr(string(long))
		},
		"service_id hilang": func(i *CreateBookingInput) { i.ServiceID = nil },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			store := &fakeBookingStore{}
			svc := newTestBookingService(store)
			input := validWalkInInput()
			mutate(&input)
			_, err := svc.CreateWalkInBooking(context.Background(), slotTestBusinessID, input)
			var validationErr *domain.ValidationError
			if !errors.As(err, &validationErr) {
				t.Errorf("err = %v, want ValidationError", err)
			}
			if store.createCalls != 0 {
				t.Error("store tidak boleh dipanggil saat input invalid")
			}
		})
	}

	// service_id bukan UUID: 404 seragam.
	svc := newTestBookingService(&fakeBookingStore{})
	input := validWalkInInput()
	input.ServiceID = slotStrPtr("bukan-uuid")
	if _, err := svc.CreateWalkInBooking(context.Background(), slotTestBusinessID, input); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
	// Di luar jam operasional: guard menolak.
	input = validWalkInInput()
	input.JamMulai = slotStrPtr("12:00") // jam istirahat
	if _, err := svc.CreateWalkInBooking(context.Background(), slotTestBusinessID, input); !errors.Is(err, domain.ErrOutsideOperationalHours) {
		t.Errorf("err = %v, want ErrOutsideOperationalHours", err)
	}
}

func TestBookingService_ListQueueDefaultsAndValidation(t *testing.T) {
	store := &fakeBookingStore{
		summary:  domain.BookingSummary{Total: 2, Menunggu: 2},
		bookings: []domain.Booking{{KodeBooking: "INV-AAAAAA"}},
	}
	svc := newTestBookingService(store)
	result, err := svc.ListQueue(context.Background(), slotTestBusinessID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if result.Date != "2026-12-22" { // hari ini menurut clock + zona usaha
		t.Errorf("tanggal default = %s, want 2026-12-22", result.Date)
	}
	if result.Summary.Total != 2 || len(result.Bookings) != 1 {
		t.Errorf("hasil antrean tidak sesuai: %+v", result)
	}
	if _, err := svc.ListQueue(context.Background(), slotTestBusinessID, "bukan-tanggal", ""); err == nil {
		t.Error("tanggal invalid harus ditolak")
	}
	if _, err := svc.ListQueue(context.Background(), slotTestBusinessID, "", "aneh"); err == nil {
		t.Error("status invalid harus ditolak")
	}
}

func TestBookingService_UpdateStatusStateMachine(t *testing.T) {
	store := &fakeBookingStore{current: domain.Booking{Status: domain.BookingStatusPending}}
	svc := newTestBookingService(store)
	bookingID := "33333333-3333-3333-3333-333333333333"

	updated, err := svc.UpdateBookingStatus(context.Background(), slotTestBusinessID, bookingID, "sedang_dilayani")
	if err != nil || updated.Status != domain.BookingStatusInService {
		t.Errorf("menunggu -> sedang_dilayani: %v %+v", err, updated)
	}
	if _, err := svc.UpdateBookingStatus(context.Background(), slotTestBusinessID, bookingID, "selesai"); !errors.Is(err, domain.ErrInvalidStatusTransition) {
		t.Errorf("menunggu -> selesai err = %v, want ErrInvalidStatusTransition", err)
	}
	if _, err := svc.UpdateBookingStatus(context.Background(), slotTestBusinessID, bookingID, "menunggu"); !errors.Is(err, domain.ErrInvalidStatusTransition) {
		t.Errorf("target menunggu err = %v, want ErrInvalidStatusTransition", err)
	}
	if _, err := svc.UpdateBookingStatus(context.Background(), slotTestBusinessID, bookingID, "aneh"); err == nil {
		t.Error("status tidak dikenal harus error validasi")
	}
	if _, err := svc.UpdateBookingStatus(context.Background(), slotTestBusinessID, "bukan-uuid", "batal"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("id rusak err = %v, want ErrNotFound", err)
	}
}

// Pentest #15 (issue #59): booking online dibatasi horizon 90 hari dari
// hari ini (clock tes 2026-12-22); walk-in admin tidak dibatasi horizon.
func TestBookingService_OnlineHorizon(t *testing.T) {
	svc := newTestBookingService(&fakeBookingStore{})
	input := validWalkInInput()
	input.NoWA = slotStrPtr("0812-3456-7890")

	input.Tanggal = slotStrPtr("2027-03-21") // +89 hari, Minggu (bukan libur)
	if _, err := svc.CreateOnlineBooking(context.Background(), slotTestBusinessID, nil, input); err != nil {
		t.Errorf("booking online dalam horizon harus lolos: %v", err)
	}
	input.Tanggal = slotStrPtr("2027-03-23") // +91 hari
	_, err := svc.CreateOnlineBooking(context.Background(), slotTestBusinessID, nil, input)
	var validationErr *domain.ValidationError
	if !errors.As(err, &validationErr) || validationErr.Details["tanggal"] == "" {
		t.Errorf("booking online lewat horizon err = %v, want ValidationError tanggal", err)
	}
	input.Tanggal = slotStrPtr("9999-12-31")
	if _, err := svc.CreateOnlineBooking(context.Background(), slotTestBusinessID, nil, input); err == nil {
		t.Error("booking online tahun 9999 harus ditolak")
	}
	// Walk-in tanggal jauh tetap boleh (operator tepercaya).
	input.Tanggal = slotStrPtr("2027-03-23")
	if _, err := svc.CreateWalkInBooking(context.Background(), slotTestBusinessID, input); err != nil {
		t.Errorf("walk-in lewat horizon online harus tetap lolos: %v", err)
	}
}
