package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/golang-jwt/jwt/v5"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/phone"
)

// CustomerSessionCookieName adalah cookie sesi pelanggan, terpisah dari admin.
const CustomerSessionCookieName = "customer_session"

// tokenTypeCustomer membedakan JWT pelanggan dari JWT admin. Token admin
// tidak punya klaim ini (dan wajib punya bid), token pelanggan tidak punya
// bid, sehingga keduanya tidak bisa saling dipakai.
const tokenTypeCustomer = "customer"

// CustomerStore adalah kontrak penyimpanan pelanggan yang dibutuhkan service.
type CustomerStore interface {
	Create(ctx context.Context, c domain.Customer) (domain.Customer, error)
	FindByEmail(ctx context.Context, email string) (domain.Customer, error)
	FindByTelepon(ctx context.Context, telepon string) (domain.Customer, error)
	FindByGoogleSub(ctx context.Context, sub string) (domain.Customer, error)
	FindByID(ctx context.Context, id string) (domain.Customer, error)
	LinkGoogle(ctx context.Context, id, sub string) (domain.Customer, error)
	UpdateProfile(ctx context.Context, c domain.Customer) (domain.Customer, error)
}

// CustomerBookingStore adalah kontrak riwayat booking pelanggan.
type CustomerBookingStore interface {
	ListBookingsByCustomerID(ctx context.Context, customerID string, limit, offset int) ([]domain.CustomerBooking, error)
}

// CustomerIdentity adalah identitas pelanggan terverifikasi dari JWT.
type CustomerIdentity struct {
	CustomerID string
}

// CustomerLoginResult berisi data sesi aman; token hanya untuk cookie.
type CustomerLoginResult struct {
	Customer  domain.Customer
	Token     string
	ExpiresIn int64
	IsNew     bool
}

// RegisterInput adalah data registrasi pelanggan lokal.
type RegisterInput struct {
	Nama     string
	Email    string
	Telepon  string
	Kota     string
	Password string
}

// UpdateProfileInput adalah field PATCH /me; pointer nil = tidak diubah.
type UpdateProfileInput struct {
	Nama    *string
	Email   *string
	Telepon *string
	Kota    *string
	// CurrentPassword wajib bila email/telepon berubah pada akun yang
	// punya password (re-auth, mencegah cookie curian mengunci pemilik).
	CurrentPassword string
}

type customerClaims struct {
	Type string `json:"typ"`
	jwt.RegisteredClaims
}

// CustomerService menangani register/login/Google/profil pelanggan.
type CustomerService struct {
	store     CustomerStore
	bookings  CustomerBookingStore
	secret    []byte
	expiresIn time.Duration
	dummyHash string
	google    GoogleExchanger
	now       func() time.Time
}

// NewCustomerService membuat service; google boleh nil (endpoint google 503).
func NewCustomerService(store CustomerStore, bookings CustomerBookingStore, secret string, expiresHours int, google GoogleExchanger) (*CustomerService, error) {
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return nil, fmt.Errorf("generate dummy password: %w", err)
	}
	dummyHash, err := HashPassword(hex.EncodeToString(random))
	if err != nil {
		return nil, fmt.Errorf("hash dummy password: %w", err)
	}
	return &CustomerService{
		store:     store,
		bookings:  bookings,
		secret:    []byte(secret),
		expiresIn: time.Duration(expiresHours) * time.Hour,
		dummyHash: dummyHash,
		google:    google,
		now:       time.Now,
	}, nil
}

func normalizeEmail(raw string) (string, bool) {
	email := strings.ToLower(strings.TrimSpace(raw))
	parsed, err := mail.ParseAddress(email)
	return email, err == nil && parsed.Address == email && len(email) <= 150
}

func validateNamaKota(nama, kota string, details map[string]string) {
	if n := utf8.RuneCountInString(strings.TrimSpace(nama)); n < 2 || n > 120 {
		details["nama"] = "nama wajib 2-120 karakter"
	}
	if utf8.RuneCountInString(strings.TrimSpace(kota)) > 100 {
		details["kota"] = "kota maksimal 100 karakter"
	}
}

// Register membuat akun lokal baru bila email dan telepon belum dipakai.
//
// Anti-enumerasi (issue #63, pentest P15-08): email/telepon yang sudah
// terdaftar TIDAK dibedakan dari pendaftaran baru — keduanya selesai
// tanpa error dan tanpa sesi, sehingga handler selalu membalas respons
// generik yang sama (202). Akun existing tidak diubah sama sekali oleh
// percobaan duplikat (nama/password/telepon lama tetap berlaku), dan
// pengguna baru masuk lewat endpoint login seperti pengguna lama.
// Konsekuensi UX yang disengaja: register tidak lagi auto-login, karena
// sesi hanya untuk akun baru adalah pembeda yang membocorkan keberadaan
// identifier. Lihat docs/security.md §6.5 dan ADR-011.
//
// Validasi format tetap eksplisit (ValidationError per field): format
// adalah properti input pengirim sendiri, bukan keberadaan akun, jadi
// tidak membocorkan apa pun tentang data terdaftar.
func (s *CustomerService) Register(ctx context.Context, in RegisterInput) error {
	details := map[string]string{}
	nama := strings.TrimSpace(in.Nama)
	kota := strings.TrimSpace(in.Kota)
	validateNamaKota(nama, kota, details)
	email, ok := normalizeEmail(in.Email)
	if !ok {
		details["email"] = "format email tidak valid"
	}
	var telepon *string
	if strings.TrimSpace(in.Telepon) != "" {
		normalized, err := phone.NormalizeWhatsApp(in.Telepon)
		if err != nil {
			details["telepon"] = "nomor telepon tidak valid; gunakan nomor Indonesia 08xx atau 628xx"
		} else {
			telepon = &normalized
		}
	}
	if len(in.Password) < 8 {
		details["password"] = "password minimal 8 karakter"
	}
	if len(in.Password) > maxPasswordBytes {
		details["password"] = "password terlalu panjang"
	}
	if len(details) > 0 {
		return &domain.ValidationError{Details: details}
	}
	// Hash Argon2id selalu dibayar sebelum percobaan insert, termasuk
	// untuk identifier duplikat, agar waktu respons pendaftaran baru dan
	// duplikat setara (biaya dominan yang sama; jangan shortcut cek
	// keberadaan sebelum hashing).
	hash, err := HashPassword(in.Password)
	if err != nil {
		return err
	}
	_, err = s.store.Create(ctx, domain.Customer{
		Nama: nama, Email: email, Telepon: telepon, Kota: kota,
		PasswordHash: &hash, Provider: "local",
		NeedsProfileCompletion: telepon == nil || kota == "",
	})
	if errors.Is(err, domain.ErrConflict) {
		// Email dan/atau telepon sudah terdaftar: telan konfliknya agar
		// tidak terbedakan dari pendaftaran baru. Insert yang gagal tidak
		// mengubah akun existing.
		return nil
	}
	return err
}

// Login menerima identifier email atau nomor telepon + password.
// Identifier tidak dikenal, akun Google tanpa password, dan password salah
// semuanya ErrInvalidCredentials dengan biaya Argon2id setara.
func (s *CustomerService) Login(ctx context.Context, identifier, password string) (CustomerLoginResult, error) {
	identifier = strings.TrimSpace(identifier)
	var customer domain.Customer
	var err error
	if strings.Contains(identifier, "@") {
		email, ok := normalizeEmail(identifier)
		if !ok {
			_, _ = VerifyPassword(password, s.dummyHash)
			return CustomerLoginResult{}, domain.ErrInvalidCredentials
		}
		customer, err = s.store.FindByEmail(ctx, email)
	} else {
		telepon, normErr := phone.NormalizeWhatsApp(identifier)
		if normErr != nil {
			_, _ = VerifyPassword(password, s.dummyHash)
			return CustomerLoginResult{}, domain.ErrInvalidCredentials
		}
		customer, err = s.store.FindByTelepon(ctx, telepon)
	}
	if errors.Is(err, domain.ErrNotFound) {
		_, _ = VerifyPassword(password, s.dummyHash)
		return CustomerLoginResult{}, domain.ErrInvalidCredentials
	}
	if err != nil {
		return CustomerLoginResult{}, err
	}
	if customer.PasswordHash == nil {
		_, _ = VerifyPassword(password, s.dummyHash)
		return CustomerLoginResult{}, domain.ErrInvalidCredentials
	}
	ok, err := VerifyPassword(password, *customer.PasswordHash)
	if err != nil {
		if errors.Is(err, ErrPasswordTooLong) {
			return CustomerLoginResult{}, domain.ErrInvalidCredentials
		}
		return CustomerLoginResult{}, fmt.Errorf("verify password: %w", err)
	}
	if !ok {
		return CustomerLoginResult{}, domain.ErrInvalidCredentials
	}
	return s.issue(customer, false)
}

// GoogleLogin menukar authorization code, lalu mencari/membuat pelanggan.
// Pelanggan baru dari Google wajib melengkapi telepon+kota lewat PATCH /me.
func (s *CustomerService) GoogleLogin(ctx context.Context, code, redirectURI string) (CustomerLoginResult, error) {
	if s.google == nil {
		return CustomerLoginResult{}, domain.ErrGoogleNotConfigured
	}
	if strings.TrimSpace(code) == "" || strings.TrimSpace(redirectURI) == "" {
		return CustomerLoginResult{}, &domain.ValidationError{Details: map[string]string{
			"code": "code dan redirect_uri wajib diisi",
		}}
	}
	profile, err := s.google.Exchange(ctx, code, redirectURI)
	if err != nil {
		return CustomerLoginResult{}, err
	}
	customer, err := s.store.FindByGoogleSub(ctx, profile.Sub)
	if err == nil {
		return s.issue(customer, false)
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return CustomerLoginResult{}, err
	}
	// Email Google terverifikasi (email_verified=true divalidasi di
	// Exchange) adalah bukti kepemilikan yang lebih kuat daripada register
	// lokal tanpa verifikasi. Bila email sama dengan akun lokal, akun
	// DITAUTKAN ke Google ini: pemilik email asli yang jadi korban
	// squatting register bisa masuk lewat Google, bukan terkunci 409
	// permanen. Akun lokal tetap bisa login password seperti biasa.
	if existing, err := s.store.FindByEmail(ctx, profile.Email); err == nil {
		return s.linkGoogle(ctx, existing, profile.Sub)
	} else if !errors.Is(err, domain.ErrNotFound) {
		return CustomerLoginResult{}, err
	}
	sub := profile.Sub
	created, err := s.store.Create(ctx, domain.Customer{
		Nama: profile.Nama, Email: profile.Email, Provider: "google",
		GoogleSub: &sub, NeedsProfileCompletion: true,
	})
	if errors.Is(err, domain.ErrConflict) {
		// Race login Google pertama / register bersamaan: baca ulang
		// pemenangnya lalu tautkan/masuk sebagai akun itu.
		if winner, findErr := s.store.FindByGoogleSub(ctx, profile.Sub); findErr == nil {
			return s.issue(winner, false)
		}
		if winner, findErr := s.store.FindByEmail(ctx, profile.Email); findErr == nil {
			return s.linkGoogle(ctx, winner, profile.Sub)
		}
	}
	if err != nil {
		return CustomerLoginResult{}, err
	}
	return s.issue(created, true)
}

// linkGoogle menautkan akun existing ke subject Google terverifikasi.
// Akun yang sudah tertaut ke subject lain ditolak konflik.
func (s *CustomerService) linkGoogle(ctx context.Context, existing domain.Customer, sub string) (CustomerLoginResult, error) {
	if existing.GoogleSub != nil && *existing.GoogleSub != sub {
		return CustomerLoginResult{}, domain.ErrConflict
	}
	linked, err := s.store.LinkGoogle(ctx, existing.ID, sub)
	if err != nil {
		return CustomerLoginResult{}, err
	}
	return s.issue(linked, false)
}

// Me mengambil profil pelanggan dari identitas JWT terverifikasi.
func (s *CustomerService) Me(ctx context.Context, identity CustomerIdentity) (domain.Customer, error) {
	customer, err := s.store.FindByID(ctx, identity.CustomerID)
	if err != nil {
		return domain.Customer{}, err
	}
	return sanitizeCustomer(customer), nil
}

// VerifyCustomerSession memastikan subjek JWT pelanggan masih ada.
// Dipanggil middleware CustomerAuth setiap request agar penghapusan akun
// langsung mencabut akses (pentest #15, issue #58).
func (s *CustomerService) VerifyCustomerSession(ctx context.Context, identity CustomerIdentity) error {
	if _, err := s.store.FindByID(ctx, identity.CustomerID); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ErrInvalidCredentials
		}
		return err
	}
	return nil
}

// UpdateProfile menerapkan PATCH /me. needs_profile_completion menjadi
// false hanya bila telepon dan kota sama-sama terisi setelah update.
//
// Ganti email/telepon adalah perubahan identifier login, jadi:
//   - akun berpassword wajib membuktikan current_password (re-auth),
//     agar cookie yang dicuri tidak bisa mengunci pemilik akun;
//   - email akun tertaut Google tidak bisa diganti di sini (terikat
//     identitas Google terverifikasi; ganti lewat akun Google-nya);
//   - telepon akun Google-only boleh diganti dengan sesi saja karena
//     tidak ada password untuk re-auth dan telepon bukan bukti
//     kepemilikan terverifikasi di sistem ini (residual risk tercatat
//     di docs/security.md).
func (s *CustomerService) UpdateProfile(ctx context.Context, identity CustomerIdentity, in UpdateProfileInput) (domain.Customer, error) {
	current, err := s.store.FindByID(ctx, identity.CustomerID)
	if err != nil {
		return domain.Customer{}, err
	}
	details := map[string]string{}
	updated := current
	if in.Nama != nil {
		updated.Nama = strings.TrimSpace(*in.Nama)
	}
	if in.Kota != nil {
		updated.Kota = strings.TrimSpace(*in.Kota)
	}
	validateNamaKota(updated.Nama, updated.Kota, details)
	emailChanged := false
	if in.Email != nil {
		email, ok := normalizeEmail(*in.Email)
		if !ok {
			details["email"] = "format email tidak valid"
		} else if email != current.Email {
			emailChanged = true
			updated.Email = email
		}
	}
	teleponChanged := false
	if in.Telepon != nil {
		if strings.TrimSpace(*in.Telepon) == "" {
			if current.Telepon != nil {
				teleponChanged = true
			}
			updated.Telepon = nil
		} else if normalized, err := phone.NormalizeWhatsApp(*in.Telepon); err != nil {
			details["telepon"] = "nomor telepon tidak valid; gunakan nomor Indonesia 08xx atau 628xx"
		} else {
			if current.Telepon == nil || *current.Telepon != normalized {
				teleponChanged = true
			}
			updated.Telepon = &normalized
		}
	}
	if len(details) > 0 {
		return domain.Customer{}, &domain.ValidationError{Details: details}
	}
	if emailChanged && current.GoogleSub != nil {
		return domain.Customer{}, &domain.ValidationError{Details: map[string]string{
			"email": "email akun Google tidak dapat diubah",
		}}
	}
	if (emailChanged || teleponChanged) && current.PasswordHash != nil {
		ok, err := VerifyPassword(in.CurrentPassword, *current.PasswordHash)
		if err != nil && !errors.Is(err, ErrPasswordTooLong) {
			return domain.Customer{}, fmt.Errorf("verify current password: %w", err)
		}
		if !ok {
			return domain.Customer{}, domain.ErrInvalidCredentials
		}
	}
	updated.NeedsProfileCompletion = updated.Telepon == nil || updated.Kota == ""
	saved, err := s.store.UpdateProfile(ctx, updated)
	if err != nil {
		return domain.Customer{}, err
	}
	return sanitizeCustomer(saved), nil
}

func sanitizeCustomer(c domain.Customer) domain.Customer {
	c.PasswordHash = nil
	c.GoogleSub = nil
	return c
}

func (s *CustomerService) issue(customer domain.Customer, isNew bool) (CustomerLoginResult, error) {
	now := s.now()
	claims := customerClaims{
		Type: tokenTypeCustomer,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   customer.ID,
			Issuer:    Issuer,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(s.expiresIn)),
		},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.secret)
	if err != nil {
		return CustomerLoginResult{}, fmt.Errorf("sign customer token: %w", err)
	}
	return CustomerLoginResult{
		Customer: sanitizeCustomer(customer), Token: token,
		ExpiresIn: int64(s.expiresIn.Seconds()), IsNew: isNew,
	}, nil
}

// VerifyCustomerToken memverifikasi JWT pelanggan: HS256, iss, exp, iat,
// klaim typ=customer, dan sub UUID. Token admin ditolak di sini.
func (s *CustomerService) VerifyCustomerToken(token string) (CustomerIdentity, error) {
	claims := &customerClaims{}
	parsed, err := jwt.ParseWithClaims(token, claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method %q", t.Header["alg"])
		}
		return s.secret, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(Issuer),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
	)
	if err != nil || !parsed.Valid || claims.Type != tokenTypeCustomer ||
		claims.IssuedAt == nil || !isUUID(claims.Subject) {
		return CustomerIdentity{}, domain.ErrInvalidCredentials
	}
	return CustomerIdentity{CustomerID: claims.Subject}, nil
}

// Batas pagination riwayat booking pelanggan (issue #28).
const (
	DefaultCustomerBookingsLimit = 20
	MaxCustomerBookingsLimit     = 100
)

// ListBookings mengembalikan riwayat reservasi pelanggan dari sesi.
// customer_id selalu dari identity terverifikasi, tidak pernah dari client,
// sehingga pelanggan tidak bisa membaca riwayat orang lain (IDOR).
func (s *CustomerService) ListBookings(
	ctx context.Context, identity CustomerIdentity, limit, offset int,
) ([]domain.CustomerBooking, error) {
	if s.bookings == nil {
		return []domain.CustomerBooking{}, nil
	}
	if limit <= 0 {
		limit = DefaultCustomerBookingsLimit
	}
	if limit > MaxCustomerBookingsLimit {
		limit = MaxCustomerBookingsLimit
	}
	if offset < 0 {
		offset = 0
	}
	return s.bookings.ListBookingsByCustomerID(ctx, identity.CustomerID, limit, offset)
}
