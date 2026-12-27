package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/timeutil"
)

func fixedClock(now time.Time) timeutil.Clock {
	return timeutil.ClockFunc(func() time.Time { return now })
}

func statusTestBusiness() domain.Business {
	return domain.Business{
		ID:         testBusinessID,
		Timezone:   "Asia/Jakarta",
		StatusToko: domain.StatusTokoOpen,
	}
}

func TestBusinessService_UpdateMediaAndStatusFields(t *testing.T) {
	store := &fakeBusinessStore{business: statusTestBusiness()}
	svc := NewBusinessService(store, &fakeActiveServiceLister{}, nil)
	input := validBusinessInput()
	foto := "  https://cdn.example.com/tempat/utama.jpg  "
	galeri := []string{"https://cdn.example.com/1.jpg", " https://cdn.example.com/2.jpg "}
	status := "closed"
	tutup := "2026-12-30"
	input.FotoUtama = &foto
	input.GaleriFoto = &galeri
	input.StatusToko = &status
	input.TutupSampaiTanggal = &tutup

	updated, err := svc.UpdateAdminBusiness(context.Background(), testBusinessID, input)
	if err != nil {
		t.Fatalf("update media/status valid: %v", err)
	}
	if updated.FotoUtama == nil || *updated.FotoUtama != "https://cdn.example.com/tempat/utama.jpg" {
		t.Errorf("foto_utama tidak di-trim: %v", updated.FotoUtama)
	}
	if len(updated.GaleriFoto) != 2 || updated.GaleriFoto[1] != "https://cdn.example.com/2.jpg" {
		t.Errorf("galeri_foto = %v", updated.GaleriFoto)
	}
	if updated.StatusToko != domain.StatusTokoClosed {
		t.Errorf("status_toko = %q", updated.StatusToko)
	}
	if updated.TutupSampaiTanggal == nil || *updated.TutupSampaiTanggal != "2026-12-30" {
		t.Errorf("tutup_sampai_tanggal = %v", updated.TutupSampaiTanggal)
	}
}

func TestBusinessService_UpdateKeepsMediaAndStatusWhenOmitted(t *testing.T) {
	foto := "https://cdn.example.com/lama.jpg"
	tutup := "2026-12-31"
	store := &fakeBusinessStore{business: domain.Business{
		ID: testBusinessID, Timezone: "Asia/Jakarta",
		FotoUtama: &foto, GaleriFoto: []string{"https://cdn.example.com/lama-1.jpg"},
		StatusToko: domain.StatusTokoClosed, TutupSampaiTanggal: &tutup,
	}}
	svc := NewBusinessService(store, &fakeActiveServiceLister{}, nil)

	updated, err := svc.UpdateAdminBusiness(context.Background(), testBusinessID, validBusinessInput())
	if err != nil {
		t.Fatalf("update tanpa field media: %v", err)
	}
	if updated.FotoUtama == nil || *updated.FotoUtama != foto {
		t.Errorf("foto_utama lama harus dipertahankan, dapat %v", updated.FotoUtama)
	}
	if len(updated.GaleriFoto) != 1 || updated.GaleriFoto[0] != "https://cdn.example.com/lama-1.jpg" {
		t.Errorf("galeri_foto lama harus dipertahankan, dapat %v", updated.GaleriFoto)
	}
	if updated.StatusToko != domain.StatusTokoClosed {
		t.Errorf("status_toko lama harus dipertahankan, dapat %q", updated.StatusToko)
	}
	if updated.TutupSampaiTanggal == nil || *updated.TutupSampaiTanggal != tutup {
		t.Errorf("tutup_sampai_tanggal lama harus dipertahankan, dapat %v", updated.TutupSampaiTanggal)
	}
}

func TestBusinessService_UpdateDefaultsStatusAndGallery(t *testing.T) {
	store := &fakeBusinessStore{business: domain.Business{ID: testBusinessID, Timezone: "Asia/Jakarta"}}
	svc := NewBusinessService(store, &fakeActiveServiceLister{}, nil)

	updated, err := svc.UpdateAdminBusiness(context.Background(), testBusinessID, validBusinessInput())
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.StatusToko != domain.StatusTokoOpen {
		t.Errorf("status default = %q, want open", updated.StatusToko)
	}
	if updated.GaleriFoto == nil || len(updated.GaleriFoto) != 0 {
		t.Errorf("galeri default harus array kosong non-nil: %#v", updated.GaleriFoto)
	}
	if updated.FotoUtama != nil || updated.TutupSampaiTanggal != nil {
		t.Errorf("foto/tutup default harus nil: %v %v", updated.FotoUtama, updated.TutupSampaiTanggal)
	}
}

func TestBusinessService_UpdateClearsMediaFields(t *testing.T) {
	foto := "https://cdn.example.com/lama.jpg"
	tutup := "2026-12-31"
	store := &fakeBusinessStore{business: domain.Business{
		ID: testBusinessID, Timezone: "Asia/Jakarta",
		FotoUtama: &foto, GaleriFoto: []string{"https://cdn.example.com/lama-1.jpg"},
		StatusToko: domain.StatusTokoClosed, TutupSampaiTanggal: &tutup,
	}}
	svc := NewBusinessService(store, &fakeActiveServiceLister{}, nil)
	input := validBusinessInput()
	empty := ""
	emptyGallery := []string{}
	input.FotoUtama = &empty
	input.GaleriFoto = &emptyGallery
	input.TutupSampaiTanggal = &empty

	updated, err := svc.UpdateAdminBusiness(context.Background(), testBusinessID, input)
	if err != nil {
		t.Fatalf("clear media: %v", err)
	}
	if updated.FotoUtama != nil {
		t.Errorf("foto_utama harus nil setelah dikosongkan: %v", *updated.FotoUtama)
	}
	if updated.GaleriFoto == nil || len(updated.GaleriFoto) != 0 {
		t.Errorf("galeri_foto harus [] setelah dikosongkan: %#v", updated.GaleriFoto)
	}
	if updated.TutupSampaiTanggal != nil {
		t.Errorf("tutup_sampai_tanggal harus nil: %v", *updated.TutupSampaiTanggal)
	}
}

// TestBusinessService_UpdateOpenStatusClearsTutupSampai membuktikan
// normalisasi constraint chk_business_status_tutup (#42): PUT status_toko=open
// selalu mengosongkan tutup_sampai_tanggal, sedangkan status non-open
// menyimpan tanggal yang dikirim.
func TestBusinessService_UpdateOpenStatusClearsTutupSampai(t *testing.T) {
	tutup := "2026-12-31"
	store := &fakeBusinessStore{business: domain.Business{
		ID: testBusinessID, Timezone: "Asia/Jakarta",
		StatusToko: domain.StatusTokoClosed, TutupSampaiTanggal: &tutup,
	}}
	svc := NewBusinessService(store, &fakeActiveServiceLister{}, nil)
	input := validBusinessInput()
	input.StatusToko = strPtr("open")
	input.TutupSampaiTanggal = strPtr(tutup)

	updated, err := svc.UpdateAdminBusiness(context.Background(), testBusinessID, input)
	if err != nil {
		t.Fatalf("update status open: %v", err)
	}
	if updated.StatusToko != domain.StatusTokoOpen {
		t.Errorf("status_toko = %q, want open", updated.StatusToko)
	}
	if updated.TutupSampaiTanggal != nil {
		t.Errorf("status open harus mengosongkan tutup_sampai_tanggal, dapat %v", *updated.TutupSampaiTanggal)
	}

	// Status tidak dikirim (tetap closed dari current) + tutup baru: disimpan.
	input = validBusinessInput()
	input.TutupSampaiTanggal = strPtr(tutup)
	updated, err = svc.UpdateAdminBusiness(context.Background(), testBusinessID, input)
	if err != nil {
		t.Fatalf("update tutup tanpa status: %v", err)
	}
	if updated.StatusToko != domain.StatusTokoClosed || updated.TutupSampaiTanggal == nil ||
		*updated.TutupSampaiTanggal != tutup {
		t.Errorf("status closed + tutup harus dipertahankan: status=%q tutup=%v",
			updated.StatusToko, updated.TutupSampaiTanggal)
	}
}

func TestBusinessService_UpdateMediaAndStatusRejectsInvalidInput(t *testing.T) {
	tooMany := make([]string, 7)
	for i := range tooMany {
		tooMany[i] = "https://cdn.example.com/" + strings.Repeat("a", i+1) + ".jpg"
	}
	tooLong := "https://cdn.example.com/" + strings.Repeat("x", maxPhotoURLLength) + ".jpg"
	cases := []struct {
		name   string
		mutate func(*UpdateBusinessInput)
		field  string
	}{
		{"foto http", func(in *UpdateBusinessInput) { in.FotoUtama = strPtr("http://cdn.example.com/a.jpg") }, "foto_utama"},
		{"foto javascript", func(in *UpdateBusinessInput) { in.FotoUtama = strPtr("javascript:alert(1)") }, "foto_utama"},
		{"foto data", func(in *UpdateBusinessInput) { in.FotoUtama = strPtr("data:image/png;base64,AAAA") }, "foto_utama"},
		{"foto berspasi", func(in *UpdateBusinessInput) { in.FotoUtama = strPtr("https://cdn.example.com/a b.jpg") }, "foto_utama"},
		{"foto tanpa host", func(in *UpdateBusinessInput) { in.FotoUtama = strPtr("https:///a.jpg") }, "foto_utama"},
		{"foto userinfo", func(in *UpdateBusinessInput) { in.FotoUtama = strPtr("https://user@cdn.example.com/a.jpg") }, "foto_utama"},
		{"foto host metadata", func(in *UpdateBusinessInput) { in.FotoUtama = strPtr("https://169.254.169.254/latest/meta-data/") }, "foto_utama"},
		{"foto host privat", func(in *UpdateBusinessInput) { in.FotoUtama = strPtr("https://192.168.1.10/a.jpg") }, "foto_utama"},
		{"foto host localhost", func(in *UpdateBusinessInput) { in.FotoUtama = strPtr("https://localhost/a.jpg") }, "foto_utama"},
		{"foto host cgnat", func(in *UpdateBusinessInput) { in.FotoUtama = strPtr("https://100.64.0.1/a.jpg") }, "foto_utama"},
		{"foto terlalu panjang", func(in *UpdateBusinessInput) { in.FotoUtama = &tooLong }, "foto_utama"},
		{"galeri lebih dari 6", func(in *UpdateBusinessInput) { in.GaleriFoto = &tooMany }, "galeri_foto"},
		{"galeri elemen invalid", func(in *UpdateBusinessInput) {
			items := []string{"https://cdn.example.com/a.jpg", "http://cdn.example.com/b.jpg"}
			in.GaleriFoto = &items
		}, "galeri_foto"},
		{"galeri elemen kosong", func(in *UpdateBusinessInput) {
			items := []string{""}
			in.GaleriFoto = &items
		}, "galeri_foto"},
		{"status tidak dikenal", func(in *UpdateBusinessInput) { in.StatusToko = strPtr("tutup") }, "status_toko"},
		{"status kosong", func(in *UpdateBusinessInput) { in.StatusToko = strPtr("  ") }, "status_toko"},
		{"tutup tanggal invalid", func(in *UpdateBusinessInput) { in.TutupSampaiTanggal = strPtr("2026-02-30") }, "tutup_sampai_tanggal"},
		{"tutup format salah", func(in *UpdateBusinessInput) { in.TutupSampaiTanggal = strPtr("30-12-2026") }, "tutup_sampai_tanggal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeBusinessStore{business: statusTestBusiness()}
			svc := NewBusinessService(store, &fakeActiveServiceLister{}, nil)
			input := validBusinessInput()
			tc.mutate(&input)
			_, err := svc.UpdateAdminBusiness(context.Background(), testBusinessID, input)
			var validationErr *domain.ValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("err = %v, want ValidationError", err)
			}
			if _, ok := validationErr.Details[tc.field]; !ok {
				t.Errorf("details %v tidak memuat field %q", validationErr.Details, tc.field)
			}
			if store.updated != nil {
				t.Error("input invalid tidak boleh sampai ke store")
			}
		})
	}
}

func TestBusinessService_UpdateBusinessStatusActions(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, jakarta)
	cases := []struct {
		name       string
		input      BusinessStatusInput
		wantStatus domain.StatusToko
		wantTutup  string
		wantCancel string
		wantDelete string
	}{
		{
			name: "close_finish_queue", input: BusinessStatusInput{Action: "close_finish_queue"},
			wantStatus: domain.StatusTokoClosingAfterQueue, wantTutup: "2026-12-28",
		},
		{
			name: "close_cancel_all default hari ini", input: BusinessStatusInput{Action: "close_cancel_all"},
			wantStatus: domain.StatusTokoClosed, wantCancel: "2026-12-27",
		},
		{
			name: "close_cancel_all dengan tanggal", input: BusinessStatusInput{Action: "close_cancel_all", Date: "2026-12-29"},
			wantStatus: domain.StatusTokoClosed, wantCancel: "2026-12-29",
		},
		{
			name: "reopen_now", input: BusinessStatusInput{Action: "reopen_now"},
			wantStatus: domain.StatusTokoOpen, wantDelete: "2026-12-27",
		},
		{
			name: "reopen_tomorrow", input: BusinessStatusInput{Action: "reopen_tomorrow"},
			wantStatus: domain.StatusTokoClosed, wantTutup: "2026-12-28",
		},
		{
			name: "reopen_day_after_tomorrow", input: BusinessStatusInput{Action: "reopen_day_after_tomorrow"},
			wantStatus: domain.StatusTokoClosed, wantTutup: "2026-12-29",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeBusinessStore{business: statusTestBusiness(), statusCancelled: 2}
			svc := NewBusinessService(store, &fakeActiveServiceLister{}, fixedClock(now))
			result, err := svc.UpdateBusinessStatus(context.Background(), testBusinessID, tc.input)
			if err != nil {
				t.Fatalf("UpdateBusinessStatus: %v", err)
			}
			if store.statusChange == nil {
				t.Fatal("store UpdateBusinessStatus tidak dipanggil")
			}
			change := store.statusChange
			if change.BusinessID != testBusinessID {
				t.Errorf("business_id = %q", change.BusinessID)
			}
			if change.Status != tc.wantStatus {
				t.Errorf("status = %q, want %q", change.Status, tc.wantStatus)
			}
			gotTutup := ""
			if change.TutupSampaiTanggal != nil {
				gotTutup = *change.TutupSampaiTanggal
			}
			if gotTutup != tc.wantTutup {
				t.Errorf("tutup_sampai_tanggal = %q, want %q", gotTutup, tc.wantTutup)
			}
			if change.CancelBookingsDate != tc.wantCancel {
				t.Errorf("cancel date = %q, want %q", change.CancelBookingsDate, tc.wantCancel)
			}
			if change.DeleteSpecialHolidayDate != tc.wantDelete {
				t.Errorf("delete holiday date = %q, want %q", change.DeleteSpecialHolidayDate, tc.wantDelete)
			}
			if result.CancelledCount != 2 {
				t.Errorf("cancelled_count = %d, want 2", result.CancelledCount)
			}
		})
	}
}

func TestBusinessService_UpdateBusinessStatusUsesBusinessTimezone(t *testing.T) {
	// 18:30 UTC = 01:30 Asia/Jakarta tanggal 28 -> "hari ini" adalah 2026-12-28.
	now := time.Date(2026, 12, 27, 18, 30, 0, 0, time.UTC)
	store := &fakeBusinessStore{business: statusTestBusiness()}
	svc := NewBusinessService(store, &fakeActiveServiceLister{}, fixedClock(now))

	if _, err := svc.UpdateBusinessStatus(context.Background(), testBusinessID,
		BusinessStatusInput{Action: "reopen_tomorrow"}); err != nil {
		t.Fatalf("reopen_tomorrow: %v", err)
	}
	if store.statusChange == nil || store.statusChange.TutupSampaiTanggal == nil ||
		*store.statusChange.TutupSampaiTanggal != "2026-12-29" {
		t.Errorf("tutup_sampai_tanggal = %v, want 2026-12-29", store.statusChange)
	}

	store.statusChange = nil
	if _, err := svc.UpdateBusinessStatus(context.Background(), testBusinessID,
		BusinessStatusInput{Action: "close_cancel_all"}); err != nil {
		t.Fatalf("close_cancel_all: %v", err)
	}
	if store.statusChange == nil || store.statusChange.CancelBookingsDate != "2026-12-28" {
		t.Errorf("cancel date = %v, want 2026-12-28", store.statusChange)
	}
}

func TestBusinessService_UpdateBusinessStatusRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name  string
		input BusinessStatusInput
		field string
	}{
		{"action kosong", BusinessStatusInput{}, "action"},
		{"action tidak dikenal", BusinessStatusInput{Action: "tutup_toko"}, "action"},
		{"action case salah", BusinessStatusInput{Action: "CLOSE_FINISH_QUEUE"}, "action"},
		{"date kalender invalid", BusinessStatusInput{Action: "close_cancel_all", Date: "2026-02-30"}, "date"},
		{"date format salah", BusinessStatusInput{Action: "close_cancel_all", Date: "27-12-2026"}, "date"},
		{"action dan date salah", BusinessStatusInput{Action: "x", Date: "x"}, "action"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeBusinessStore{business: statusTestBusiness()}
			svc := NewBusinessService(store, &fakeActiveServiceLister{}, fixedClock(time.Now()))
			_, err := svc.UpdateBusinessStatus(context.Background(), testBusinessID, tc.input)
			var validationErr *domain.ValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("err = %v, want ValidationError", err)
			}
			if _, ok := validationErr.Details[tc.field]; !ok {
				t.Errorf("details %v tidak memuat field %q", validationErr.Details, tc.field)
			}
			if tc.name == "action dan date salah" {
				if _, ok := validationErr.Details["date"]; !ok {
					t.Errorf("details %v harus memuat date juga", validationErr.Details)
				}
			}
			if store.statusChange != nil {
				t.Error("input invalid tidak boleh sampai ke store")
			}
		})
	}
}

func TestBusinessService_UpdateBusinessStatusPropagatesStoreErrors(t *testing.T) {
	store := &fakeBusinessStore{err: domain.ErrNotFound}
	svc := NewBusinessService(store, &fakeActiveServiceLister{}, fixedClock(time.Now()))
	_, err := svc.UpdateBusinessStatus(context.Background(), testBusinessID,
		BusinessStatusInput{Action: "reopen_now"})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
	if store.statusChange != nil {
		t.Error("GetByID gagal tidak boleh memanggil UpdateBusinessStatus")
	}
}
