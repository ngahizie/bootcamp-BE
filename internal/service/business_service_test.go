package service

import (
	"context"
	"errors"
	"testing"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

type fakeBusinessStore struct {
	business        domain.Business
	err             error
	updated         *domain.Business
	statusChange    *domain.BusinessStatusChange
	statusCancelled int
	statusResult    domain.Business
}

func (f *fakeBusinessStore) UpdateBusinessStatus(_ context.Context, change domain.BusinessStatusChange) (domain.Business, int, error) {
	if f.err != nil {
		return domain.Business{}, 0, f.err
	}
	f.statusChange = &change
	result := f.statusResult
	if result.ID == "" {
		result = f.business
	}
	return result, f.statusCancelled, nil
}

func (f *fakeBusinessStore) GetBySlug(_ context.Context, _ string) (domain.Business, error) {
	return f.business, f.err
}

func (f *fakeBusinessStore) GetByID(_ context.Context, _ string) (domain.Business, error) {
	return f.business, f.err
}

func (f *fakeBusinessStore) UpdateSettings(_ context.Context, business domain.Business) (domain.Business, error) {
	if f.err != nil {
		return domain.Business{}, f.err
	}
	f.updated = &business
	return business, nil
}

func (f *fakeBusinessStore) UpdateSettingsLocked(
	ctx context.Context, _ string, prepare func(domain.Business) (domain.Business, error),
) (domain.Business, error) {
	if f.err != nil {
		return domain.Business{}, f.err
	}
	business, err := prepare(f.business)
	if err != nil {
		return domain.Business{}, err
	}
	return f.UpdateSettings(ctx, business)
}

type fakeActiveServiceLister struct {
	services   []domain.Service
	activeOnly bool
}

func (f *fakeActiveServiceLister) ListByBusiness(_ context.Context, _ string, activeOnly bool) ([]domain.Service, error) {
	f.activeOnly = activeOnly
	return f.services, nil
}

func strPtr(value string) *string { return &value }
func boolPtr(value bool) *bool    { return &value }

func validBusinessInput() UpdateBusinessInput {
	weekly := []int{1}
	special := []string{"2026-12-25"}
	return UpdateBusinessInput{
		NamaUsaha:            strPtr("  Pangkas Rapi Studio  "),
		Deskripsi:            strPtr("Barbershop lokal."),
		Alamat:               strPtr("Jl. Buah Batu No. 128, Bandung"),
		LinkGmaps:            strPtr("https://maps.google.com/?q=Pangkas+Rapi+Studio+Bandung"),
		NoWA:                 strPtr("0812-3456-7890"),
		JamBuka:              strPtr("09:00"),
		JamTutup:             strPtr("20:00"),
		JamIstirahatMulai:    strPtr("12:00"),
		JamIstirahatSelesai:  strPtr("13:00"),
		HariLiburRutin:       &weekly,
		TanggalLiburKhusus:   &special,
		EnableStaffSelection: boolPtr(false),
	}
}

func TestBusinessService_UpdateNormalizesInput(t *testing.T) {
	store := &fakeBusinessStore{}
	svc := NewBusinessService(store, &fakeActiveServiceLister{}, nil)
	input := validBusinessInput()
	weekly := []int{6, 1}
	special := []string{"2026-12-31", "2026-12-25"}
	input.HariLiburRutin = &weekly
	input.TanggalLiburKhusus = &special

	updated, err := svc.UpdateAdminBusiness(context.Background(), testBusinessID, input)
	if err != nil {
		t.Fatalf("update valid: %v", err)
	}
	if updated.NamaUsaha != "Pangkas Rapi Studio" {
		t.Errorf("nama_usaha tidak di-trim: %q", updated.NamaUsaha)
	}
	if updated.NoWA != "6281234567890" {
		t.Errorf("no_wa = %q, want 6281234567890", updated.NoWA)
	}
	if len(updated.HariLiburRutin) != 2 || updated.HariLiburRutin[0] != 1 || updated.HariLiburRutin[1] != 6 {
		t.Errorf("hari_libur_rutin tidak terurut: %v", updated.HariLiburRutin)
	}
	if updated.TanggalLiburKhusus[0] != "2026-12-25" {
		t.Errorf("tanggal_libur_khusus tidak terurut: %v", updated.TanggalLiburKhusus)
	}
	if store.updated == nil || store.updated.ID != testBusinessID {
		t.Error("business_id untuk update harus dari parameter tenant, bukan body")
	}
}

func TestBusinessService_UpdateAcceptsNullBreakAndMaps(t *testing.T) {
	svc := NewBusinessService(&fakeBusinessStore{}, &fakeActiveServiceLister{}, nil)
	input := validBusinessInput()
	input.LinkGmaps = nil
	input.JamIstirahatMulai = nil
	input.JamIstirahatSelesai = nil
	emptyWeekly := []int{}
	emptySpecial := []string{}
	input.HariLiburRutin = &emptyWeekly
	input.TanggalLiburKhusus = &emptySpecial
	input.NoWA = strPtr("+62 812 3456 7890")

	updated, err := svc.UpdateAdminBusiness(context.Background(), testBusinessID, input)
	if err != nil {
		t.Fatalf("istirahat/link null harus diterima: %v", err)
	}
	if updated.LinkGmaps != nil || updated.JamIstirahatMulai != nil || updated.JamIstirahatSelesai != nil {
		t.Error("field null harus tetap null")
	}
	if updated.HariLiburRutin == nil || updated.TanggalLiburKhusus == nil {
		t.Error("array libur kosong tidak boleh nil")
	}
}

func TestBusinessService_UpdateRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*UpdateBusinessInput)
		field  string
	}{
		{"jam tutup sebelum buka", func(in *UpdateBusinessInput) { in.JamTutup = strPtr("09:00") }, "jam_tutup"},
		{"jam format salah", func(in *UpdateBusinessInput) { in.JamBuka = strPtr("9:00") }, "jam_buka"},
		{"istirahat separuh null", func(in *UpdateBusinessInput) { in.JamIstirahatSelesai = nil }, "jam_istirahat_mulai"},
		{"istirahat di luar jam", func(in *UpdateBusinessInput) { in.JamIstirahatMulai = strPtr("08:00") }, "jam_istirahat_mulai"},
		{"istirahat terbalik", func(in *UpdateBusinessInput) { in.JamIstirahatSelesai = strPtr("12:00") }, "jam_istirahat_mulai"},
		{"link javascript", func(in *UpdateBusinessInput) { in.LinkGmaps = strPtr("javascript:alert(1)") }, "link_gmaps"},
		{"link data", func(in *UpdateBusinessInput) { in.LinkGmaps = strPtr("data:text/html,halo") }, "link_gmaps"},
		{"link host asing", func(in *UpdateBusinessInput) { in.LinkGmaps = strPtr("https://evil.example.com/maps") }, "link_gmaps"},
		{"link http", func(in *UpdateBusinessInput) { in.LinkGmaps = strPtr("http://maps.google.com/?q=x") }, "link_gmaps"},
		{"link userinfo", func(in *UpdateBusinessInput) { in.LinkGmaps = strPtr("https://user@maps.google.com/?q=x") }, "link_gmaps"},
		{"wa invalid", func(in *UpdateBusinessInput) { in.NoWA = strPtr("0812") }, "no_wa"},
		{"wa huruf", func(in *UpdateBusinessInput) { in.NoWA = strPtr("0812-abcd-7890") }, "no_wa"},
		{"weekday 7", func(in *UpdateBusinessInput) { v := []int{7}; in.HariLiburRutin = &v }, "hari_libur_rutin"},
		{"weekday duplikat", func(in *UpdateBusinessInput) { v := []int{1, 1}; in.HariLiburRutin = &v }, "hari_libur_rutin"},
		{"weekday absen", func(in *UpdateBusinessInput) { in.HariLiburRutin = nil }, "hari_libur_rutin"},
		{"tanggal invalid", func(in *UpdateBusinessInput) { v := []string{"2026-02-30"}; in.TanggalLiburKhusus = &v }, "tanggal_libur_khusus"},
		{"tanggal duplikat", func(in *UpdateBusinessInput) {
			v := []string{"2026-12-25", "2026-12-25"}
			in.TanggalLiburKhusus = &v
		}, "tanggal_libur_khusus"},
		{"staff selection true", func(in *UpdateBusinessInput) { in.EnableStaffSelection = boolPtr(true) }, "enable_staff_selection"},
		{"nama kosong", func(in *UpdateBusinessInput) { in.NamaUsaha = strPtr("   ") }, "nama_usaha"},
		{"alamat absen", func(in *UpdateBusinessInput) { in.Alamat = nil }, "alamat"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeBusinessStore{}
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

func TestBusinessService_PublicProfileOnlyActiveServices(t *testing.T) {
	lister := &fakeActiveServiceLister{services: []domain.Service{{ID: "svc-1", IsActive: true}}}
	svc := NewBusinessService(
		&fakeBusinessStore{business: domain.Business{ID: testBusinessID, Slug: "usaha-a"}},
		lister,
		nil,
	)
	business, services, err := svc.GetPublicProfile(context.Background(), "usaha-a")
	if err != nil {
		t.Fatalf("profil publik: %v", err)
	}
	if business.Slug != "usaha-a" || len(services) != 1 {
		t.Errorf("hasil profil tidak sesuai: %+v %v", business, services)
	}
	if !lister.activeOnly {
		t.Error("profil publik wajib meminta hanya layanan aktif")
	}
	if _, _, err := svc.GetPublicProfile(context.Background(), "  "); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("slug kosong err = %v, want ErrNotFound", err)
	}
}

func TestNormalizeWhatsAppNumber(t *testing.T) {
	valid := map[string]string{
		"081234567890":      "6281234567890",
		"0812-3456-7890":    "6281234567890",
		"+62 812 3456 7890": "6281234567890",
		"6281234567890":     "6281234567890",
		"(0812) 3456.7890":  "6281234567890",
	}
	for input, want := range valid {
		got, ok := normalizeWhatsAppNumber(input)
		if !ok || got != want {
			t.Errorf("normalizeWhatsAppNumber(%q) = %q,%v want %q,true", input, got, ok, want)
		}
	}
	for _, input := range []string{"", "0812", "0215551234", "628123", "+14155552671", "0812-abcd"} {
		if _, ok := normalizeWhatsAppNumber(input); ok {
			t.Errorf("normalizeWhatsAppNumber(%q) harus ditolak", input)
		}
	}
}
