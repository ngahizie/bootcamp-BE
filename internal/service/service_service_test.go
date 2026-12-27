package service

import (
	"context"
	"errors"
	"testing"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

type fakeServiceStore struct {
	created  *domain.Service
	updated  *domain.Service
	toggled  string
	listOnly *bool
}

func (f *fakeServiceStore) ListByBusiness(_ context.Context, _ string, activeOnly bool) ([]domain.Service, error) {
	f.listOnly = &activeOnly
	return []domain.Service{}, nil
}

func (f *fakeServiceStore) GetByIDAndBusiness(_ context.Context, _, _ string) (domain.Service, error) {
	return domain.Service{}, domain.ErrNotFound
}

func (f *fakeServiceStore) Create(_ context.Context, service domain.Service) (domain.Service, error) {
	f.created = &service
	service.ID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	return service, nil
}

func (f *fakeServiceStore) Update(_ context.Context, service domain.Service) (domain.Service, error) {
	f.updated = &service
	return service, nil
}

func (f *fakeServiceStore) ToggleActive(_ context.Context, serviceID, _ string) (domain.Service, error) {
	f.toggled = serviceID
	return domain.Service{ID: serviceID, IsActive: false}, nil
}

func int64Ptr(value int64) *int64 { return &value }
func intPtr(value int) *int       { return &value }

func validServiceInput() ServiceInput {
	return ServiceInput{
		NamaLayanan: strPtr("  Creambath  "),
		Harga:       int64Ptr(75000),
		DurasiMenit: intPtr(45),
	}
}

func TestServiceService_CreateDefaultsActive(t *testing.T) {
	store := &fakeServiceStore{}
	svc := NewServiceService(store)
	created, err := svc.CreateService(context.Background(), testBusinessID, validServiceInput())
	if err != nil {
		t.Fatalf("create valid: %v", err)
	}
	if !created.IsActive {
		t.Error("is_active absen saat create harus default true")
	}
	if created.NamaLayanan != "Creambath" || created.BusinessID != testBusinessID {
		t.Errorf("layanan tidak ternormalisasi/ter-scope tenant: %+v", created)
	}
	// Harga 0 sah (layanan gratis), berbeda dari harga absen.
	input := validServiceInput()
	input.Harga = int64Ptr(0)
	if _, err := svc.CreateService(context.Background(), testBusinessID, input); err != nil {
		t.Errorf("harga 0 harus diterima: %v", err)
	}
}

func TestServiceService_RejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*ServiceInput)
		field  string
	}{
		{"nama kosong", func(in *ServiceInput) { in.NamaLayanan = strPtr("  ") }, "nama_layanan"},
		{"nama absen", func(in *ServiceInput) { in.NamaLayanan = nil }, "nama_layanan"},
		{"harga negatif", func(in *ServiceInput) { in.Harga = int64Ptr(-1) }, "harga"},
		{"harga terlalu besar", func(in *ServiceInput) { in.Harga = int64Ptr(100_000_001) }, "harga"},
		{"harga absen", func(in *ServiceInput) { in.Harga = nil }, "harga"},
		{"durasi 0", func(in *ServiceInput) { in.DurasiMenit = intPtr(0) }, "durasi_menit"},
		{"durasi negatif", func(in *ServiceInput) { in.DurasiMenit = intPtr(-13) }, "durasi_menit"},
		{"durasi absen", func(in *ServiceInput) { in.DurasiMenit = nil }, "durasi_menit"},
		{"durasi 481", func(in *ServiceInput) { in.DurasiMenit = intPtr(481) }, "durasi_menit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeServiceStore{}
			svc := NewServiceService(store)
			input := validServiceInput()
			tc.mutate(&input)
			_, err := svc.CreateService(context.Background(), testBusinessID, input)
			var validationErr *domain.ValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("err = %v, want ValidationError", err)
			}
			if _, ok := validationErr.Details[tc.field]; !ok {
				t.Errorf("details %v tidak memuat field %q", validationErr.Details, tc.field)
			}
			if store.created != nil {
				t.Error("input invalid tidak boleh sampai ke store")
			}
		})
	}
}

func TestServiceService_UpdateRequiresActiveAndValidID(t *testing.T) {
	store := &fakeServiceStore{}
	svc := NewServiceService(store)
	validID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"

	// Update penuh tanpa is_active ditolak.
	if _, err := svc.UpdateService(context.Background(), testBusinessID, validID, validServiceInput()); err == nil {
		t.Error("update tanpa is_active harus ditolak")
	}
	input := validServiceInput()
	input.IsActive = boolPtr(false)
	updated, err := svc.UpdateService(context.Background(), testBusinessID, validID, input)
	if err != nil {
		t.Fatalf("update valid: %v", err)
	}
	if updated.ID != validID || updated.IsActive {
		t.Errorf("hasil update tidak sesuai: %+v", updated)
	}
	// ID rusak diperlakukan tidak ditemukan, sama seperti tenant lain.
	if _, err := svc.UpdateService(context.Background(), testBusinessID, "bukan-uuid", input); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("update ID rusak err = %v, want ErrNotFound", err)
	}
	if _, err := svc.ToggleService(context.Background(), testBusinessID, "bukan-uuid"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("toggle ID rusak err = %v, want ErrNotFound", err)
	}
	if store.toggled != "" {
		t.Error("toggle ID rusak tidak boleh sampai ke store")
	}
}

func TestServiceService_ListIncludesInactive(t *testing.T) {
	store := &fakeServiceStore{}
	svc := NewServiceService(store)
	if _, err := svc.ListServices(context.Background(), testBusinessID); err != nil {
		t.Fatalf("list: %v", err)
	}
	if store.listOnly == nil || *store.listOnly {
		t.Error("list admin wajib menyertakan layanan nonaktif (activeOnly=false)")
	}
}
