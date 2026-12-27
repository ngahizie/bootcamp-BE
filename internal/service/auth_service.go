package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

// SessionCookieName adalah nama cookie sesi admin (ADR-003).
const SessionCookieName = "admin_session"

// Issuer adalah nilai klaim iss JWT sesi admin.
const Issuer = "reservasi-umkm-be"

// UserStore adalah kontrak baca user yang dibutuhkan AuthService.
type UserStore interface {
	FindByEmail(ctx context.Context, email string) (domain.User, domain.BusinessSummary, error)
	FindByIDAndBusiness(ctx context.Context, userID, businessID string) (domain.User, domain.BusinessSummary, error)
}

// Identity adalah identitas admin terverifikasi dari JWT.
type Identity struct {
	UserID     string
	BusinessID string
}

// LoginResult berisi data sesi yang aman dikirim ke client; token hanya untuk cookie.
type LoginResult struct {
	User      domain.User
	Business  domain.BusinessSummary
	Token     string
	ExpiresIn int64
}

type sessionClaims struct {
	BusinessID string `json:"bid"`
	jwt.RegisteredClaims
}

// AuthService menangani login admin, penerbitan/verifikasi JWT sesi, dan profil sesi.
type AuthService struct {
	users     UserStore
	secret    []byte
	expiresIn time.Duration
	dummyHash string
	now       func() time.Time
}

// NewAuthService membuat AuthService dari store user, secret JWT, dan masa berlaku sesi.
// Dummy hash dibuat sekali agar login email tidak dikenal tetap membayar biaya Argon2id.
func NewAuthService(users UserStore, secret string, expiresHours int) (*AuthService, error) {
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return nil, fmt.Errorf("generate dummy password: %w", err)
	}
	dummyHash, err := HashPassword(hex.EncodeToString(random))
	if err != nil {
		return nil, fmt.Errorf("hash dummy password: %w", err)
	}
	return &AuthService{
		users:     users,
		secret:    []byte(secret),
		expiresIn: time.Duration(expiresHours) * time.Hour,
		dummyHash: dummyHash,
		now:       time.Now,
	}, nil
}

// Login memverifikasi kredensial admin dan menerbitkan JWT sesi HS256.
// Email tidak dikenal dan password salah sama-sama menghasilkan ErrInvalidCredentials
// dengan biaya verifikasi Argon2id yang setara untuk mencegah enumerasi akun.
func (s *AuthService) Login(ctx context.Context, email, password string) (LoginResult, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	user, business, err := s.users.FindByEmail(ctx, email)
	if errors.Is(err, domain.ErrNotFound) {
		// Samakan waktu respons dengan jalur password salah.
		_, _ = VerifyPassword(password, s.dummyHash)
		return LoginResult{}, domain.ErrInvalidCredentials
	}
	if err != nil {
		return LoginResult{}, err
	}
	ok, err := VerifyPassword(password, user.PasswordHash)
	if err != nil {
		if errors.Is(err, ErrPasswordTooLong) {
			return LoginResult{}, domain.ErrInvalidCredentials
		}
		return LoginResult{}, fmt.Errorf("verify password: %w", err)
	}
	if !ok {
		return LoginResult{}, domain.ErrInvalidCredentials
	}
	token, err := s.issueToken(user)
	if err != nil {
		return LoginResult{}, err
	}
	user.PasswordHash = ""
	return LoginResult{
		User:      user,
		Business:  business,
		Token:     token,
		ExpiresIn: int64(s.expiresIn.Seconds()),
	}, nil
}

// Me mengambil user + ringkasan business untuk identitas dari JWT terverifikasi.
// Query terikat businessID dari token sehingga user tenant lain tidak terbaca.
func (s *AuthService) Me(ctx context.Context, identity Identity) (domain.User, domain.BusinessSummary, error) {
	user, business, err := s.users.FindByIDAndBusiness(ctx, identity.UserID, identity.BusinessID)
	if err != nil {
		return domain.User{}, domain.BusinessSummary{}, err
	}
	user.PasswordHash = ""
	return user, business, nil
}

// VerifySession memastikan subjek JWT admin masih ada dan masih milik
// business pada token. Dipanggil middleware Auth setiap request agar
// penghapusan/deprovisioning user langsung mencabut akses, bukan menunggu
// JWT exp (pentest #15, issue #58). User tidak ada menghasilkan
// ErrInvalidCredentials; error store lain diteruskan apa adanya.
func (s *AuthService) VerifySession(ctx context.Context, identity Identity) error {
	if _, _, err := s.users.FindByIDAndBusiness(ctx, identity.UserID, identity.BusinessID); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ErrInvalidCredentials
		}
		return err
	}
	return nil
}

func (s *AuthService) issueToken(user domain.User) (string, error) {
	now := s.now()
	claims := sessionClaims{
		BusinessID: user.BusinessID,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   user.ID,
			Issuer:    Issuer,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(s.expiresIn)),
		},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.secret)
	if err != nil {
		return "", fmt.Errorf("sign session token: %w", err)
	}
	return token, nil
}

// VerifyToken memverifikasi JWT sesi: hanya HS256, signature, exp, iat, iss,
// serta klaim sub/bid yang wajib berbentuk UUID.
func (s *AuthService) VerifyToken(token string) (Identity, error) {
	claims := &sessionClaims{}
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
	if err != nil || !parsed.Valid {
		return Identity{}, domain.ErrInvalidCredentials
	}
	if claims.IssuedAt == nil || !isUUID(claims.Subject) || !isUUID(claims.BusinessID) {
		return Identity{}, domain.ErrInvalidCredentials
	}
	return Identity{UserID: claims.Subject, BusinessID: claims.BusinessID}, nil
}

// isUUID memeriksa format UUID kanonis 8-4-4-4-12 heksadesimal.
func isUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i, c := range value {
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
			if !isHex {
				return false
			}
		}
	}
	return true
}
