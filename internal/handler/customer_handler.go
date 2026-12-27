package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/config"
	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

// CustomerService adalah kontrak layanan pelanggan yang dibutuhkan handler.
type CustomerService interface {
	Register(ctx context.Context, in service.RegisterInput) (service.CustomerLoginResult, error)
	Login(ctx context.Context, identifier, password string) (service.CustomerLoginResult, error)
	GoogleLogin(ctx context.Context, code, redirectURI string) (service.CustomerLoginResult, error)
	Me(ctx context.Context, identity service.CustomerIdentity) (domain.Customer, error)
	UpdateProfile(ctx context.Context, identity service.CustomerIdentity, in service.UpdateProfileInput) (domain.Customer, error)
}

// CustomerHandler melayani register/login/Google/me/logout pelanggan.
type CustomerHandler struct {
	customers CustomerService
	config    config.Config
	logger    *slog.Logger
}

// NewCustomerHandler membuat handler pelanggan.
func NewCustomerHandler(customers CustomerService, cfg config.Config, logger *slog.Logger) *CustomerHandler {
	return &CustomerHandler{customers: customers, config: cfg, logger: logger}
}

type customerResponse struct {
	ID                     string  `json:"id"`
	Nama                   string  `json:"nama"`
	Email                  string  `json:"email"`
	Telepon                *string `json:"telepon"`
	Kota                   string  `json:"kota"`
	Provider               string  `json:"provider"`
	NeedsProfileCompletion bool    `json:"needs_profile_completion"`
}

func toCustomerResponse(c domain.Customer) customerResponse {
	return customerResponse{
		ID: c.ID, Nama: c.Nama, Email: c.Email, Telepon: c.Telepon,
		Kota: c.Kota, Provider: c.Provider,
		NeedsProfileCompletion: c.NeedsProfileCompletion,
	}
}

type registerRequest struct {
	Nama     string `json:"nama"`
	Email    string `json:"email"`
	Telepon  string `json:"telepon"`
	Kota     string `json:"kota"`
	Password string `json:"password"`
}

type customerLoginRequest struct {
	Identifier string `json:"identifier"`
	Password   string `json:"password"`
}

type googleLoginRequest struct {
	Code        string `json:"code"`
	RedirectURI string `json:"redirect_uri"`
}

type updateProfileRequest struct {
	Nama    *string `json:"nama"`
	Email   *string `json:"email"`
	Telepon *string `json:"telepon"`
	Kota    *string `json:"kota"`
}

func (h *CustomerHandler) writeSession(w http.ResponseWriter, status int, result service.CustomerLoginResult) {
	http.SetCookie(w, h.sessionCookie(result.Token, int(result.ExpiresIn)))
	WriteSuccess(w, status, map[string]any{
		"customer":   toCustomerResponse(result.Customer),
		"expires_in": result.ExpiresIn,
		"is_new":     result.IsNew,
	}, nil)
}

// Register membuat akun pelanggan lokal dan langsung memasang sesi.
func (h *CustomerHandler) Register(w http.ResponseWriter, r *http.Request) {
	NoStore(w)
	var req registerRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	result, err := h.customers.Register(r.Context(), service.RegisterInput{
		Nama: req.Nama, Email: req.Email, Telepon: req.Telepon,
		Kota: req.Kota, Password: req.Password,
	})
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	h.writeSession(w, http.StatusCreated, result)
}

// Login masuk dengan identifier email/telepon + password.
func (h *CustomerHandler) Login(w http.ResponseWriter, r *http.Request) {
	NoStore(w)
	var req customerLoginRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	if req.Identifier == "" || req.Password == "" {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Identifier dan password wajib diisi", nil)
		return
	}
	result, err := h.customers.Login(r.Context(), req.Identifier, req.Password)
	if errors.Is(err, domain.ErrInvalidCredentials) {
		WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Identifier atau password salah", nil)
		return
	}
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	h.writeSession(w, http.StatusOK, result)
}

// GoogleLogin menukar authorization code Google menjadi sesi pelanggan.
func (h *CustomerHandler) GoogleLogin(w http.ResponseWriter, r *http.Request) {
	NoStore(w)
	var req googleLoginRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	result, err := h.customers.GoogleLogin(r.Context(), req.Code, req.RedirectURI)
	if errors.Is(err, service.ErrGoogleAuthFailed) {
		WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Login Google gagal, silakan coba lagi", nil)
		return
	}
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	status := http.StatusOK
	if result.IsNew {
		status = http.StatusCreated
	}
	h.writeSession(w, status, result)
}

func customerIdentity(w http.ResponseWriter, r *http.Request) (service.CustomerIdentity, bool) {
	identity, ok := reqctx.CustomerIdentityFromContext(r.Context())
	if !ok {
		WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Sesi tidak valid atau sudah berakhir", nil)
		return service.CustomerIdentity{}, false
	}
	return service.CustomerIdentity{CustomerID: identity.CustomerID}, true
}

// Me mengembalikan profil pelanggan dari sesi terverifikasi.
func (h *CustomerHandler) Me(w http.ResponseWriter, r *http.Request) {
	NoStore(w)
	identity, ok := customerIdentity(w, r)
	if !ok {
		return
	}
	customer, err := h.customers.Me(r.Context(), identity)
	if errors.Is(err, domain.ErrNotFound) {
		WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Sesi tidak valid atau sudah berakhir", nil)
		return
	}
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	WriteSuccess(w, http.StatusOK, map[string]any{"customer": toCustomerResponse(customer)}, nil)
}

// UpdateMe menerapkan PATCH profil pelanggan.
func (h *CustomerHandler) UpdateMe(w http.ResponseWriter, r *http.Request) {
	NoStore(w)
	identity, ok := customerIdentity(w, r)
	if !ok {
		return
	}
	var req updateProfileRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	customer, err := h.customers.UpdateProfile(r.Context(), identity, service.UpdateProfileInput{
		Nama: req.Nama, Email: req.Email, Telepon: req.Telepon, Kota: req.Kota,
	})
	if errors.Is(err, domain.ErrNotFound) {
		WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Sesi tidak valid atau sudah berakhir", nil)
		return
	}
	if err != nil {
		writeServiceError(w, r, h.logger, err)
		return
	}
	WriteSuccess(w, http.StatusOK, map[string]any{"customer": toCustomerResponse(customer)}, nil)
}

// Logout meng-expire cookie sesi pelanggan.
func (h *CustomerHandler) Logout(w http.ResponseWriter, r *http.Request) {
	NoStore(w)
	cookie := h.sessionCookie("", -1)
	cookie.Expires = time.Unix(0, 0)
	http.SetCookie(w, cookie)
	WriteSuccess(w, http.StatusOK, map[string]any{"message": "Berhasil keluar"}, nil)
}

func (h *CustomerHandler) sessionCookie(value string, maxAge int) *http.Cookie {
	cookie := &http.Cookie{
		Name:     service.CustomerSessionCookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   h.config.CookieSecure,
	}
	switch h.config.CookieSameSite {
	case "Strict":
		cookie.SameSite = http.SameSiteStrictMode
	case "None":
		cookie.SameSite = http.SameSiteNoneMode
	default:
		cookie.SameSite = http.SameSiteLaxMode
	}
	return cookie
}
