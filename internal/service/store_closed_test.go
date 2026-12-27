package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/timeutil"
)

func closedTestBusiness(status domain.StatusToko, tutup *string) domain.Business {
	business := testSlotBusiness()
	business.StatusToko = status
	business.TutupSampaiTanggal = tutup
	return business
}

func TestBookingService_RejectsBookingWhenStoreClosed(t *testing.T) {
	// newTestBookingService memakai clock 2026-12-22 08:00 Asia/Jakarta;
	// input validWalkInInput memesan 2026-12-23.
	tutupBesok := "2026-12-23"
	cases := []struct {
		name     string
		business domain.Business
		wantErr  error
	}{
		{"closed tanpa tanggal", closedTestBusiness(domain.StatusTokoClosed, nil), domain.ErrStoreClosed},
		{"closed tutup besok (memesan besok)", closedTestBusiness(domain.StatusTokoClosed, &tutupBesok), nil},
		{"closing_after_queue memesan besok", closedTestBusiness(domain.StatusTokoClosingAfterQueue, nil), nil},
		{"open", closedTestBusiness(domain.StatusTokoOpen, nil), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeBookingStore{business: tc.business}
			svc := newTestBookingService(store)
			input := validWalkInInput()
			_, err := svc.CreateWalkInBooking(context.Background(), slotTestBusinessID, input)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				if store.createCalls != 1 {
					t.Errorf("validasi harus terjadi dalam transaksi CreateBooking, calls=%d", store.createCalls)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
		})
	}
}

func TestBookingService_ClosingAfterQueueRejectsTodayOnly(t *testing.T) {
	// Clock 2026-12-22 08:00 Asia/Jakarta; hari ini 2026-12-22.
	store := &fakeBookingStore{business: closedTestBusiness(domain.StatusTokoClosingAfterQueue, nil)}
	svc := newTestBookingService(store)

	today := validWalkInInput()
	today.Tanggal = slotStrPtr("2026-12-22")
	today.JamMulai = slotStrPtr("10:00")
	if _, err := svc.CreateWalkInBooking(context.Background(), slotTestBusinessID, today); !errors.Is(err, domain.ErrStoreClosed) {
		t.Fatalf("booking hari ini saat closing_after_queue err = %v, want ErrStoreClosed", err)
	}

	tomorrow := validWalkInInput()
	tomorrow.Tanggal = slotStrPtr("2026-12-23")
	if _, err := svc.CreateWalkInBooking(context.Background(), slotTestBusinessID, tomorrow); err != nil {
		t.Fatalf("booking besok saat closing_after_queue harus diterima: %v", err)
	}
}

func TestBookingService_ClosedUntilDateReopensOnThatDate(t *testing.T) {
	tutup := "2026-12-23"
	store := &fakeBookingStore{business: closedTestBusiness(domain.StatusTokoClosed, &tutup)}
	svc := newTestBookingService(store)

	today := validWalkInInput()
	today.Tanggal = slotStrPtr("2026-12-22")
	if _, err := svc.CreateWalkInBooking(context.Background(), slotTestBusinessID, today); !errors.Is(err, domain.ErrStoreClosed) {
		t.Fatalf("tanggal sebelum tutup_sampai harus ditolak: %v", err)
	}
	onDate := validWalkInInput()
	onDate.Tanggal = slotStrPtr("2026-12-23")
	if _, err := svc.CreateWalkInBooking(context.Background(), slotTestBusinessID, onDate); err != nil {
		t.Fatalf("tanggal tutup_sampai harus menerima booking: %v", err)
	}
}

// TestBookingService_ClosingAfterQueueExpiresTomorrow membuktikan
// closing_after_queue yang disimpan dengan tutup_sampai_tanggal = besok
// (aksi close_finish_queue) otomatis menerima booking lagi pada tanggal itu
// tanpa admin harus reopen manual (review PR #39).
func TestBookingService_ClosingAfterQueueExpiresTomorrow(t *testing.T) {
	tutupBesok := "2026-12-23"
	// Clock 2026-12-22 08:00 Asia/Jakarta: hari ini 2026-12-22, besok 2026-12-23.
	store := &fakeBookingStore{business: closedTestBusiness(domain.StatusTokoClosingAfterQueue, &tutupBesok)}
	svc := newTestBookingService(store)

	today := validWalkInInput()
	today.Tanggal = slotStrPtr("2026-12-22")
	if _, err := svc.CreateWalkInBooking(context.Background(), slotTestBusinessID, today); !errors.Is(err, domain.ErrStoreClosed) {
		t.Fatalf("booking hari ini saat closing_after_queue harus ditolak: %v", err)
	}
	tomorrow := validWalkInInput()
	tomorrow.Tanggal = slotStrPtr("2026-12-23")
	if _, err := svc.CreateWalkInBooking(context.Background(), slotTestBusinessID, tomorrow); err != nil {
		t.Fatalf("booking besok saat closing_after_queue bertutup besok harus diterima: %v", err)
	}

	// Keesokan hari (clock 2026-12-23): tanggal yang sama kini "hari ini" dan
	// toko sudah efektif buka kembali.
	nextDayStore := &fakeBookingStore{business: closedTestBusiness(domain.StatusTokoClosingAfterQueue, &tutupBesok)}
	nextDaySvc := NewBookingService(
		nextDayStore,
		fakeBookingBusinessStore{business: closedTestBusiness(domain.StatusTokoClosingAfterQueue, &tutupBesok)},
		timeutil.ClockFunc(func() time.Time { return time.Date(2026, 12, 23, 8, 0, 0, 0, jakarta) }),
		15, 15, nil,
	)
	sameDay := validWalkInInput()
	sameDay.Tanggal = slotStrPtr("2026-12-23")
	if _, err := nextDaySvc.CreateWalkInBooking(context.Background(), slotTestBusinessID, sameDay); err != nil {
		t.Fatalf("keesokan hari closing_after_queue harus kedaluwarsa: %v", err)
	}
}
