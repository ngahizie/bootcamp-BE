package service

import (
	"context"
	"errors"
	"testing"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

type fakeCustomerStore struct {
	byID map[string]domain.Customer
	seq  int
}

func newFakeCustomerStore() *fakeCustomerStore {
	return &fakeCustomerStore{byID: map[string]domain.Customer{}}
}

func (f *fakeCustomerStore) Create(_ context.Context, c domain.Customer) (domain.Customer, error) {
	for _, existing := range f.byID {
		if existing.Email == c.Email ||
			(c.Telepon != nil && existing.Telepon != nil && *existing.Telepon == *c.Telepon) ||
			(c.GoogleSub != nil && existing.GoogleSub != nil && *existing.GoogleSub == *c.GoogleSub) {
			return domain.Customer{}, domain.ErrConflict
		}
	}
	f.seq++
	c.ID = "11111111-1111-4111-8111-11111111111" + string(rune('0'+f.seq))
	f.byID[c.ID] = c
	return c, nil
}

func (f *fakeCustomerStore) find(match func(domain.Customer) bool) (domain.Customer, error) {
	for _, c := range f.byID {
		if match(c) {
			return c, nil
		}
	}
	return domain.Customer{}, domain.ErrNotFound
}

func (f *fakeCustomerStore) FindByEmail(_ context.Context, email string) (domain.Customer, error) {
	return f.find(func(c domain.Customer) bool { return c.Email == email })
}
func (f *fakeCustomerStore) FindByTelepon(_ context.Context, telepon string) (domain.Customer, error) {
	return f.find(func(c domain.Customer) bool { return c.Telepon != nil && *c.Telepon == telepon })
}
func (f *fakeCustomerStore) FindByGoogleSub(_ context.Context, sub string) (domain.Customer, error) {
	return f.find(func(c domain.Customer) bool { return c.GoogleSub != nil && *c.GoogleSub == sub })
}
func (f *fakeCustomerStore) FindByID(_ context.Context, id string) (domain.Customer, error) {
	return f.find(func(c domain.Customer) bool { return c.ID == id })
}
func (f *fakeCustomerStore) LinkGoogle(_ context.Context, id, sub string) (domain.Customer, error) {
	c, ok := f.byID[id]
	if !ok || (c.GoogleSub != nil && *c.GoogleSub != sub) {
		return domain.Customer{}, domain.ErrConflict
	}
	for _, existing := range f.byID {
		if existing.ID != id && existing.GoogleSub != nil && *existing.GoogleSub == sub {
			return domain.Customer{}, domain.ErrConflict
		}
	}
	c.GoogleSub = &sub
	c.PasswordHash = nil
	c.Provider = "google"
	c.NeedsProfileCompletion = c.Telepon == nil || c.Kota == ""
	f.byID[id] = c
	return c, nil
}
func (f *fakeCustomerStore) UpdateProfile(_ context.Context, c domain.Customer) (domain.Customer, error) {
	for _, existing := range f.byID {
		if existing.ID == c.ID {
			continue
		}
		if existing.Email == c.Email ||
			(c.Telepon != nil && existing.Telepon != nil && *existing.Telepon == *c.Telepon) {
			return domain.Customer{}, domain.ErrConflict
		}
	}
	if _, ok := f.byID[c.ID]; !ok {
		return domain.Customer{}, domain.ErrNotFound
	}
	f.byID[c.ID] = c
	return c, nil
}

type fakeGoogle struct{ profile GoogleProfile }

func (f fakeGoogle) Exchange(context.Context, string, string) (GoogleProfile, error) {
	return f.profile, nil
}

func newCustomerService(t *testing.T, store CustomerStore, google GoogleExchanger) *CustomerService {
	t.Helper()
	svc, err := NewCustomerService(store, nil, "ganti-dengan-secret-uji-minimal-32-karakter", 24, google)
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestCustomerRegisterLoginMeLogoutFlow(t *testing.T) {
	ctx := context.Background()
	svc := newCustomerService(t, newFakeCustomerStore(), nil)

	if err := svc.Register(ctx, RegisterInput{
		Nama: "Sari", Email: "SARI@Example.com", Telepon: "0812-3456-7890",
		Kota: "Cianjur", Password: "password-kuat",
	}); err != nil {
		t.Fatal(err)
	}
	// Register tidak auto-login (anti-enumerasi #63); sesi dari login.
	result, err := svc.Login(ctx, "sari@example.com", "password-kuat")
	if err != nil {
		t.Fatal(err)
	}
	if result.Customer.Email != "sari@example.com" || result.Customer.Telepon == nil ||
		*result.Customer.Telepon != "6281234567890" || result.Customer.NeedsProfileCompletion {
		t.Fatalf("customer = %+v", result.Customer)
	}
	if result.Customer.PasswordHash != nil {
		t.Fatal("password hash bocor ke hasil register")
	}
	identity, err := svc.VerifyCustomerToken(result.Token)
	if err != nil || identity.CustomerID != result.Customer.ID {
		t.Fatalf("verify token: %v %+v", err, identity)
	}

	// Login via email dan via telepon sama-sama bisa.
	for _, identifier := range []string{"sari@example.com", "081234567890", "+6281234567890"} {
		if _, err := svc.Login(ctx, identifier, "password-kuat"); err != nil {
			t.Fatalf("login %s: %v", identifier, err)
		}
	}
	// Password salah dan identifier asing: error generik yang sama.
	for _, identifier := range []string{"sari@example.com", "asing@example.com", "089999999999"} {
		if _, err := svc.Login(ctx, identifier, "password-salah"); !errors.Is(err, domain.ErrInvalidCredentials) {
			t.Fatalf("login gagal %s: err = %v", identifier, err)
		}
	}
	me, err := svc.Me(ctx, identity)
	if err != nil || me.Email != "sari@example.com" {
		t.Fatalf("me: %v %+v", err, me)
	}
}

// TestCustomerRegisterAntiEnumeration adalah regresi issue #63
// (pentest P15-08): pendaftaran baru, email terdaftar, telepon
// terdaftar, dan keduanya terdaftar semuanya selesai tanpa error yang
// bisa dibedakan, akun existing tidak berubah, dan tidak ada akun baru
// tercipta dari percobaan duplikat. Validasi format tetap eksplisit.
func TestCustomerRegisterAntiEnumeration(t *testing.T) {
	ctx := context.Background()
	store := newFakeCustomerStore()
	svc := newCustomerService(t, store, nil)

	// Format salah tetap jelas per field, termasuk telepon & password.
	err := svc.Register(ctx, RegisterInput{
		Nama: "S", Email: "bukan-email", Telepon: "12345", Password: "pendek",
	})
	var validation *domain.ValidationError
	if !errors.As(err, &validation) {
		t.Fatalf("validasi: err = %v", err)
	}
	for _, field := range []string{"nama", "email", "telepon", "password"} {
		if validation.Details[field] == "" {
			t.Fatalf("detail validasi %q kosong: %+v", field, validation.Details)
		}
	}
	if len(store.byID) != 0 {
		t.Fatalf("input invalid tidak boleh membuat akun: %d", len(store.byID))
	}

	// Data baru: terdaftar dan bisa login email/telepon.
	if err := svc.Register(ctx, RegisterInput{
		Nama: "Sari", Email: "sari@example.com", Telepon: "081234567890",
		Kota: "Cianjur", Password: "password-kuat",
	}); err != nil {
		t.Fatal(err)
	}

	// Semua varian duplikat tidak terbedakan dari pendaftaran baru.
	duplicates := []RegisterInput{
		// Email terdaftar, telepon baru.
		{Nama: "Penyusup", Email: "SARI@example.com", Telepon: "081200000001",
			Kota: "Jakarta", Password: "password-penyusup"},
		// Telepon terdaftar (format +62), email baru.
		{Nama: "Penyusup", Email: "baru@example.com", Telepon: "+6281234567890",
			Kota: "Jakarta", Password: "password-penyusup"},
		// Email dan telepon keduanya terdaftar.
		{Nama: "Penyusup", Email: "sari@example.com", Telepon: "6281234567890",
			Kota: "Jakarta", Password: "password-penyusup"},
	}
	for i, in := range duplicates {
		if err := svc.Register(ctx, in); err != nil {
			t.Fatalf("duplikat %d harus generik tanpa error: %v", i, err)
		}
	}
	if len(store.byID) != 1 {
		t.Fatalf("duplikat tidak boleh membuat akun: %d akun", len(store.byID))
	}

	// Akun existing tidak ditimpa percobaan duplikat: password & profil
	// lama tetap berlaku, kredensial penyusup tidak bisa dipakai.
	owner, err := svc.Login(ctx, "sari@example.com", "password-kuat")
	if err != nil {
		t.Fatal(err)
	}
	if owner.Customer.Nama != "Sari" || owner.Customer.Kota != "Cianjur" {
		t.Fatalf("profil existing berubah: %+v", owner.Customer)
	}
	for _, identifier := range []string{"sari@example.com", "081234567890", "baru@example.com", "081200000001"} {
		if _, err := svc.Login(ctx, identifier, "password-penyusup"); !errors.Is(err, domain.ErrInvalidCredentials) {
			t.Fatalf("login penyusup %s: err = %v", identifier, err)
		}
	}

	// Validasi format tetap menang atas duplikat: email terdaftar tapi
	// format telepon salah -> 400 validasi, bukan bocoran keberadaan.
	err = svc.Register(ctx, RegisterInput{
		Nama: "Sari", Email: "sari@example.com", Telepon: "bukan-nomor",
		Password: "password-kuat",
	})
	if !errors.As(err, &validation) || validation.Details["telepon"] == "" {
		t.Fatalf("duplikat+format salah: err = %v", err)
	}
}

func TestCustomerGoogleDisabledAndNewUser(t *testing.T) {
	ctx := context.Background()
	disabled := newCustomerService(t, newFakeCustomerStore(), nil)
	if _, err := disabled.GoogleLogin(ctx, "code", "https://app.example/callback"); !errors.Is(err, domain.ErrGoogleNotConfigured) {
		t.Fatalf("google disabled: err = %v", err)
	}

	svc := newCustomerService(t, newFakeCustomerStore(), fakeGoogle{profile: GoogleProfile{
		Sub: "google-sub-1", Email: "budi@example.com", Nama: "Budi",
	}})
	result, err := svc.GoogleLogin(ctx, "code", "https://app.example/callback")
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsNew || !result.Customer.NeedsProfileCompletion || result.Customer.Provider != "google" {
		t.Fatalf("google new: %+v", result.Customer)
	}
	again, err := svc.GoogleLogin(ctx, "code", "https://app.example/callback")
	if err != nil || again.IsNew || again.Customer.ID != result.Customer.ID {
		t.Fatalf("google again: %v %+v", err, again.Customer)
	}
	// Akun Google tanpa password tidak bisa login password.
	if _, err := svc.Login(ctx, "budi@example.com", "password-apa-pun"); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("google password login: err = %v", err)
	}
	// Lengkapi profil -> needs_profile_completion false.
	telepon, kota := "081234567891", "Bandung"
	updated, err := svc.UpdateProfile(ctx, CustomerIdentity{CustomerID: result.Customer.ID},
		UpdateProfileInput{Telepon: &telepon, Kota: &kota})
	if err != nil || updated.NeedsProfileCompletion {
		t.Fatalf("update profile: %v %+v", err, updated)
	}
}

func TestCustomerTokenRejectsAdminToken(t *testing.T) {
	adminSvc, err := NewAuthService(fakeUserStore{}, "ganti-dengan-secret-uji-minimal-32-karakter", 24)
	if err != nil {
		t.Fatal(err)
	}
	adminToken, err := adminSvc.issueToken(domain.User{
		ID: "11111111-1111-4111-8111-111111111111", BusinessID: "22222222-2222-4222-8222-222222222222",
	})
	if err != nil {
		t.Fatal(err)
	}
	svc := newCustomerService(t, newFakeCustomerStore(), nil)
	if _, err := svc.VerifyCustomerToken(adminToken); err == nil {
		t.Fatal("token admin diterima sebagai token pelanggan")
	}
	// Sebaliknya token pelanggan ditolak verifikasi admin (tidak ada bid).
	if err := svc.Register(context.Background(), RegisterInput{
		Nama: "Sari", Email: "sari@example.com", Password: "password-kuat",
	}); err != nil {
		t.Fatal(err)
	}
	result, err := svc.Login(context.Background(), "sari@example.com", "password-kuat")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adminSvc.VerifyToken(result.Token); err == nil {
		t.Fatal("token pelanggan diterima sebagai token admin")
	}
}

func TestCustomerGoogleLinksLocalAccount(t *testing.T) {
	ctx := context.Background()
	store := newFakeCustomerStore()
	local := newCustomerService(t, store, nil)
	// Penyerang/pendaftar lokal memakai email korban lebih dulu.
	if err := local.Register(ctx, RegisterInput{
		Nama: "Bukan Budi", Email: "budi@example.com",
		Telepon: "081234567891", Kota: "Bandung", Password: "password-penyerang",
	}); err != nil {
		t.Fatal(err)
	}
	registered, err := local.Login(ctx, "budi@example.com", "password-penyerang")
	if err != nil {
		t.Fatal(err)
	}
	// Pemilik email asli masuk Google (email terverifikasi): tertaut,
	// bukan 409 permanen, dan profil lengkap -> needs_profile_completion false.
	svc := newCustomerService(t, store, fakeGoogle{profile: GoogleProfile{
		Sub: "google-sub-budi", Email: "budi@example.com", Nama: "Budi Asli",
	}})
	result, err := svc.GoogleLogin(ctx, "code", "https://app.example/callback")
	if err != nil {
		t.Fatal(err)
	}
	if result.IsNew || result.Customer.ID != registered.Customer.ID || result.Customer.NeedsProfileCompletion {
		t.Fatalf("linking: %+v", result.Customer)
	}
	// Password lokal lama (milik squatter) terinvalidasi saat linking:
	// login password gagal generik, akun menjadi google-only.
	if result.Customer.Provider != "google" || result.Customer.PasswordHash != nil {
		t.Fatalf("setelah linking harus google-only: %+v", result.Customer)
	}
	if _, err := svc.Login(ctx, "budi@example.com", "password-penyerang"); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("login password lama setelah linking: err = %v", err)
	}
	// Korban bisa mengganti telepon hasil squatting tanpa current_password
	// karena akun sudah google-only (tidak ada password untuk re-auth).
	teleponBaru := "081234567899"
	updated, err := svc.UpdateProfile(ctx, CustomerIdentity{CustomerID: registered.Customer.ID},
		UpdateProfileInput{Telepon: &teleponBaru})
	if err != nil || updated.Telepon == nil || *updated.Telepon != "6281234567899" {
		t.Fatalf("ganti telepon setelah linking: %v %+v", err, updated)
	}
	// Login Google berikutnya langsung ketemu via subject.
	again, err := svc.GoogleLogin(ctx, "code", "https://app.example/callback")
	if err != nil || again.Customer.ID != registered.Customer.ID {
		t.Fatalf("google after link: %v %+v", err, again.Customer)
	}
	// Subject Google lain dengan email sama ditolak konflik.
	other := newCustomerService(t, store, fakeGoogle{profile: GoogleProfile{
		Sub: "google-sub-lain", Email: "budi@example.com", Nama: "Orang Lain",
	}})
	// FindByGoogleSub tidak ketemu, FindByEmail ketemu tapi sudah tertaut
	// ke subject berbeda.
	if _, err := other.GoogleLogin(ctx, "code", "https://app.example/callback"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("subject lain: err = %v", err)
	}
}

func TestCustomerUpdateProfileReauth(t *testing.T) {
	ctx := context.Background()
	svc := newCustomerService(t, newFakeCustomerStore(), nil)
	if err := svc.Register(ctx, RegisterInput{
		Nama: "Sari", Email: "sari@example.com", Telepon: "081234567892",
		Kota: "Bogor", Password: "password-kuat",
	}); err != nil {
		t.Fatal(err)
	}
	registered, err := svc.Login(ctx, "sari@example.com", "password-kuat")
	if err != nil {
		t.Fatal(err)
	}
	id := CustomerIdentity{CustomerID: registered.Customer.ID}
	newEmail := "sari-baru@example.com"
	// Ganti email tanpa / dengan password salah ditolak.
	for _, pw := range []string{"", "password-salah"} {
		if _, err := svc.UpdateProfile(ctx, id, UpdateProfileInput{
			Email: &newEmail, CurrentPassword: pw,
		}); !errors.Is(err, domain.ErrInvalidCredentials) {
			t.Fatalf("reauth pw %q: err = %v", pw, err)
		}
	}
	// Password benar lulus.
	updated, err := svc.UpdateProfile(ctx, id, UpdateProfileInput{
		Email: &newEmail, CurrentPassword: "password-kuat",
	})
	if err != nil || updated.Email != newEmail {
		t.Fatalf("reauth ok: %v %+v", err, updated)
	}
	// Ganti nama/kota saja tidak butuh password.
	kota := "Depok"
	if _, err := svc.UpdateProfile(ctx, id, UpdateProfileInput{Kota: &kota}); err != nil {
		t.Fatalf("non-identifier update: %v", err)
	}
	// Email akun tertaut Google tidak bisa diganti.
	googleSvc := newCustomerService(t, newFakeCustomerStore(), fakeGoogle{profile: GoogleProfile{
		Sub: "sub-g", Email: "g@example.com", Nama: "Gita",
	}})
	g, err := googleSvc.GoogleLogin(ctx, "code", "https://app.example/callback")
	if err != nil {
		t.Fatal(err)
	}
	otherEmail := "lain@example.com"
	var validation *domain.ValidationError
	if _, err := googleSvc.UpdateProfile(ctx, CustomerIdentity{CustomerID: g.Customer.ID},
		UpdateProfileInput{Email: &otherEmail}); !errors.As(err, &validation) {
		t.Fatalf("google email change: err = %v", err)
	}
}
