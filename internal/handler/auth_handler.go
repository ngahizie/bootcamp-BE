package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/config"
	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

// AuthService adalah kontrak layanan auth yang dibutuhkan AuthHandler.
type AuthService interface {
	Login(ctx context.Context, email, password string) (service.LoginResult, error)
	Me(ctx context.Context, identity service.Identity) (domain.User, domain.BusinessSummary, error)
}

// AuthHandler melayani login, cek sesi, dan logout admin.
type AuthHandler struct {
	auth   AuthService
	config config.Config
	logger *slog.Logger
}

// NewAuthHandler membuat handler auth dengan service dan konfigurasi cookie sesi.
func NewAuthHandler(auth AuthService, cfg config.Config, logger *slog.Logger) *AuthHandler {
	return &AuthHandler{auth: auth, config: cfg, logger: logger}
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type userResponse struct {
	ID         string `json:"id"`
	Email      string `json:"email"`
	BusinessID string `json:"business_id"`
	NamaUsaha  string `json:"nama_usaha"`
}

type businessResponse struct {
	ID        string  `json:"id"`
	Slug      string  `json:"slug"`
	NamaUsaha string  `json:"nama_usaha"`
	Alamat    string  `json:"alamat"`
	LinkGmaps *string `json:"link_gmaps"`
}

func toUserResponse(user domain.User, business domain.BusinessSummary) userResponse {
	return userResponse{
		ID:         user.ID,
		Email:      user.Email,
		BusinessID: user.BusinessID,
		NamaUsaha:  business.NamaUsaha,
	}
}

func toBusinessResponse(business domain.BusinessSummary) businessResponse {
	return businessResponse{
		ID:        business.ID,
		Slug:      business.Slug,
		NamaUsaha: business.NamaUsaha,
		Alamat:    business.Alamat,
		LinkGmaps: business.LinkGmaps,
	}
}

// Login memvalidasi kredensial, memasang cookie admin_session HttpOnly, dan
// mengembalikan data user tanpa token apa pun di body (ADR-003).
func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req loginRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	parsedEmail, err := mail.ParseAddress(email)
	if err != nil || parsedEmail.Address != email || len(email) > 150 || req.Password == "" {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Email dan password wajib diisi dengan format yang benar", nil)
		return
	}
	result, err := h.auth.Login(r.Context(), email, req.Password)
	if errors.Is(err, domain.ErrInvalidCredentials) {
		h.logger.InfoContext(r.Context(), "admin login failed",
			slog.String("request_id", reqctx.RequestID(r.Context())))
		WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Email atau password salah", nil)
		return
	}
	if err != nil {
		h.writeInternalError(w, r, "admin login error", err)
		return
	}
	http.SetCookie(w, h.sessionCookie(result.Token, int(result.ExpiresIn)))
	h.logger.InfoContext(r.Context(), "admin login succeeded",
		slog.String("request_id", reqctx.RequestID(r.Context())),
		slog.String("user_id", result.User.ID),
		slog.String("business_id", result.User.BusinessID),
	)
	WriteSuccess(w, http.StatusOK, map[string]any{
		"user":       toUserResponse(result.User, result.Business),
		"expires_in": result.ExpiresIn,
	}, nil)
}

// Me mengembalikan user + ringkasan business dari identitas JWT terverifikasi middleware Auth.
func (h *AuthHandler) Me(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	identity, ok := reqctx.IdentityFromContext(r.Context())
	if !ok {
		WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Sesi tidak valid atau sudah berakhir", nil)
		return
	}
	user, business, err := h.auth.Me(r.Context(), service.Identity{
		UserID:     identity.UserID,
		BusinessID: identity.BusinessID,
	})
	if errors.Is(err, domain.ErrNotFound) {
		WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Sesi tidak valid atau sudah berakhir", nil)
		return
	}
	if err != nil {
		h.writeInternalError(w, r, "admin me error", err)
		return
	}
	WriteSuccess(w, http.StatusOK, map[string]any{
		"user":     toUserResponse(user, business),
		"business": toBusinessResponse(business),
	}, nil)
}

// Logout meng-expire cookie sesi. JWT stateless lama tetap valid sampai exp
// bila dicuri; revocation adalah OD-04 dan tidak diklaim di sini.
func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cookie := h.sessionCookie("", -1)
	cookie.Expires = time.Unix(0, 0)
	http.SetCookie(w, cookie)
	WriteSuccess(w, http.StatusOK, map[string]any{"message": "Berhasil keluar"}, nil)
}

func (h *AuthHandler) sessionCookie(value string, maxAge int) *http.Cookie {
	cookie := &http.Cookie{
		Name:     service.SessionCookieName,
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

func (h *AuthHandler) writeInternalError(w http.ResponseWriter, r *http.Request, message string, err error) {
	h.logger.ErrorContext(r.Context(), message,
		slog.String("request_id", reqctx.RequestID(r.Context())),
		slog.String("error", err.Error()),
	)
	WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Terjadi kesalahan pada server", map[string]any{
		"request_id": reqctx.RequestID(r.Context()),
	})
}
