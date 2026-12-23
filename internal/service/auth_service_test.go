package service

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

const (
	testUserID     = "11111111-1111-4111-8111-111111111111"
	testBusinessID = "22222222-2222-4222-8222-222222222222"
	testSecret     = "test-secret-yang-panjangnya-lebih-dari-32-byte"
)

type fakeUserStore struct {
	user     domain.User
	business domain.BusinessSummary
}

func (f fakeUserStore) FindByEmail(_ context.Context, email string) (domain.User, domain.BusinessSummary, error) {
	if email != f.user.Email {
		return domain.User{}, domain.BusinessSummary{}, domain.ErrNotFound
	}
	return f.user, f.business, nil
}

func (f fakeUserStore) FindByIDAndBusiness(_ context.Context, userID, businessID string) (domain.User, domain.BusinessSummary, error) {
	if userID != f.user.ID || businessID != f.user.BusinessID {
		return domain.User{}, domain.BusinessSummary{}, domain.ErrNotFound
	}
	return f.user, f.business, nil
}

func newTestAuthService(t *testing.T) *AuthService {
	t.Helper()
	hash, err := HashPassword("demo12345")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	svc, err := NewAuthService(fakeUserStore{
		user: domain.User{
			ID: testUserID, BusinessID: testBusinessID,
			Email: "owner@pangkasrapi.test", PasswordHash: hash,
		},
		business: domain.BusinessSummary{
			ID: testBusinessID, Slug: "pangkas-rapi-studio",
			NamaUsaha: "Pangkas Rapi Studio", Alamat: "Jl. Contoh",
		},
	}, testSecret, 24)
	if err != nil {
		t.Fatalf("new auth service: %v", err)
	}
	return svc
}

func TestLogin_SuccessIssuesVerifiableToken(t *testing.T) {
	svc := newTestAuthService(t)
	result, err := svc.Login(context.Background(), "  Owner@Pangkasrapi.Test ", "demo12345")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if result.User.PasswordHash != "" {
		t.Error("password hash tidak boleh ikut keluar dari service")
	}
	if result.ExpiresIn != 86400 {
		t.Errorf("ExpiresIn = %d, want 86400", result.ExpiresIn)
	}
	identity, err := svc.VerifyToken(result.Token)
	if err != nil {
		t.Fatalf("verify token hasil login: %v", err)
	}
	if identity.UserID != testUserID || identity.BusinessID != testBusinessID {
		t.Errorf("identity = %+v", identity)
	}
}

func TestLogin_UnknownEmailAndWrongPasswordIdentical(t *testing.T) {
	svc := newTestAuthService(t)
	_, errUnknown := svc.Login(context.Background(), "tidakada@example.test", "demo12345")
	_, errWrong := svc.Login(context.Background(), "owner@pangkasrapi.test", "password-salah")
	if !errors.Is(errUnknown, domain.ErrInvalidCredentials) {
		t.Errorf("email tidak dikenal err = %v", errUnknown)
	}
	if !errors.Is(errWrong, domain.ErrInvalidCredentials) {
		t.Errorf("password salah err = %v", errWrong)
	}
}

func TestVerifyToken_RejectsTamperedExpiredAndAlgConfusion(t *testing.T) {
	svc := newTestAuthService(t)
	result, err := svc.Login(context.Background(), "owner@pangkasrapi.test", "demo12345")
	if err != nil {
		t.Fatalf("login: %v", err)
	}

	// Signature dirusak.
	tampered := result.Token[:len(result.Token)-2] + "xx"
	if _, err := svc.VerifyToken(tampered); err == nil {
		t.Error("token dengan signature rusak harus ditolak")
	}

	// Secret berbeda.
	other, err := NewAuthService(fakeUserStore{}, "secret-lain-yang-juga-lebih-dari-32-byte!", 24)
	if err != nil {
		t.Fatalf("new other service: %v", err)
	}
	if _, err := other.VerifyToken(result.Token); err == nil {
		t.Error("token secret lain harus ditolak")
	}

	// Expired: terbitkan token dari masa lalu.
	svc.now = func() time.Time { return time.Now().Add(-48 * time.Hour) }
	expired, err := svc.issueToken(domain.User{ID: testUserID, BusinessID: testBusinessID})
	if err != nil {
		t.Fatalf("issue expired: %v", err)
	}
	svc.now = time.Now
	if _, err := svc.VerifyToken(expired); err == nil {
		t.Error("token expired harus ditolak")
	}

	claims := sessionClaims{
		BusinessID: testBusinessID,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   testUserID,
			Issuer:    Issuer,
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}

	// alg=none.
	noneToken, err := jwt.NewWithClaims(jwt.SigningMethodNone, claims).SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatalf("sign none: %v", err)
	}
	if _, err := svc.VerifyToken(noneToken); err == nil {
		t.Error("token alg=none harus ditolak")
	}

	// RS256 dengan kunci RSA penyerang.
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa: %v", err)
	}
	rsToken, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(rsaKey)
	if err != nil {
		t.Fatalf("sign rs256: %v", err)
	}
	if _, err := svc.VerifyToken(rsToken); err == nil {
		t.Error("token RS256 harus ditolak")
	}
}

func TestMe_TenantMismatchNotFound(t *testing.T) {
	svc := newTestAuthService(t)
	if _, _, err := svc.Me(context.Background(), Identity{
		UserID: testUserID, BusinessID: "33333333-3333-4333-8333-333333333333",
	}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("me tenant lain err = %v, want ErrNotFound", err)
	}
	user, business, err := svc.Me(context.Background(), Identity{UserID: testUserID, BusinessID: testBusinessID})
	if err != nil {
		t.Fatalf("me: %v", err)
	}
	if user.Email != "owner@pangkasrapi.test" || business.NamaUsaha != "Pangkas Rapi Studio" {
		t.Errorf("me = %+v / %+v", user, business)
	}
}
