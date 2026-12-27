package router

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ngahizie/bootcamp-be/internal/config"
	"github.com/ngahizie/bootcamp-be/internal/handler"
	"github.com/ngahizie/bootcamp-be/internal/middleware"
	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
	"github.com/ngahizie/bootcamp-be/internal/pkg/timeutil"
	"github.com/ngahizie/bootcamp-be/internal/repository"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

// Dependencies berisi komponen yang dibutuhkan router.
type Dependencies struct {
	DB     handler.Pinger
	Pool   *pgxpool.Pool
	Config config.Config
	Logger *slog.Logger
}

// New merakit seluruh route dan urutan middleware aplikasi.
// Urutan middleware: RequestID -> SecurityHeaders -> CORS -> RequestLogger -> Recovery -> route.
func New(deps Dependencies) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.SecurityHeaders(deps.Config.IsProduction()))
	r.Use(middleware.CORS(deps.Config.CORSAllowedOrigins))
	r.Use(middleware.RequestLogger(deps.Logger))
	r.Use(middleware.Recovery(deps.Logger))

	proxyTrust := middleware.ProxyTrust{
		Prefixes: deps.Config.TrustedProxies,
		Vercel:   deps.Config.TrustedProxyVercel,
	}

	health := handler.NewHealthHandler(deps.DB, deps.Config.AppTimezone, deps.Logger)
	r.Get("/healthz", health.ServeHTTP)

	if deps.Pool != nil {
		authService, err := service.NewAuthService(
			repository.NewUserRepository(deps.Pool),
			deps.Config.JWTSecret,
			deps.Config.JWTExpiresHours,
		)
		if err != nil {
			// Tanpa auth service aplikasi tidak boleh melayani endpoint admin;
			// kegagalan inisialisasi adalah kesalahan konfigurasi fatal.
			panic(err)
		}
		authHandler := handler.NewAuthHandler(authService, deps.Config, deps.Logger)

		var googleExchanger service.GoogleExchanger
		if client := service.NewGoogleOAuthClient(deps.Config.GoogleClientID, deps.Config.GoogleClientSecret); client != nil {
			googleExchanger = client
		}
		customerRepository := repository.NewCustomerRepository(deps.Pool)
		customerService, err := service.NewCustomerService(
			customerRepository,
			customerRepository,
			deps.Config.JWTSecret,
			deps.Config.JWTExpiresHours,
			googleExchanger,
		)
		if err != nil {
			panic(err)
		}
		customerHandler := handler.NewCustomerHandler(customerService, deps.Config, deps.Logger)

		businessRepository := repository.NewBusinessRepository(deps.Pool)
		serviceRepository := repository.NewServiceRepository(deps.Pool)
		businessService := service.NewBusinessService(businessRepository, serviceRepository, nil)
		serviceService := service.NewServiceService(serviceRepository)
		publicHandler := handler.NewPublicHandler(businessService, deps.Logger)
		adminHandler := handler.NewAdminHandler(businessService, serviceService, deps.Logger)
		slotService := service.NewSlotService(
			businessRepository,
			serviceRepository,
			repository.NewBookingRepository(deps.Pool),
			timeutil.SystemClock{},
			deps.Config.SlotGranularityMinutes,
			deps.Config.BookingBufferMinutes,
		)
		slotHandler := handler.NewSlotHandler(slotService, deps.Logger)
		bookingService := service.NewBookingService(
			repository.NewBookingRepository(deps.Pool),
			businessRepository,
			timeutil.SystemClock{},
			deps.Config.SlotGranularityMinutes,
			deps.Config.BookingBufferMinutes,
			nil,
		)
		adminBookingHandler := handler.NewAdminBookingHandler(bookingService, deps.Logger)
		publicBookingHandler := handler.NewPublicBookingHandler(businessService, bookingService, customerService, deps.Logger)
		ticketService := service.NewTicketService(repository.NewBookingRepository(deps.Pool))
		ticketHandler := handler.NewTicketHandler(ticketService, deps.Logger)
		directoryService := service.NewDirectoryService(businessRepository)
		directoryHandler := handler.NewDirectoryHandler(directoryService, deps.Logger)

		// Profil usaha publik: tanpa auth, hanya layanan aktif.
		r.Get("/api/v1/businesses/{slug}", publicHandler.GetBusinessProfile)
		// Direktori UMKM publik: search, filter kategori, urut rating/jarak,
		// paginasi page/limit, rate limit per IP (issue #38).
		r.With(middleware.RateLimit(deps.Config.RateLimitDirectoryPerMin, deps.Config.TrustedProxies)).
			Get("/api/v1/public/businesses", directoryHandler.List)
		// Daftar slot kosong publik, rate limit per IP (issue #13).
		r.With(middleware.RateLimit(deps.Config.RateLimitSlotsPerMin, proxyTrust)).
			Get("/api/v1/businesses/{slug}/slots", slotHandler.ListSlots)
		// Booking online publik atomik, rate limit per IP (issue #13).
		r.With(middleware.RateLimit(deps.Config.RateLimitBookingPerMin, proxyTrust)).
			Post("/api/v1/bookings", publicBookingHandler.CreateBooking)
		// Tiket & status antrean publik berdasarkan kode booking (capability
		// token), rate limit per IP (issue #13).
		r.With(middleware.RateLimit(deps.Config.RateLimitTicketPerMin, proxyTrust)).
			Get("/api/v1/bookings/{kode_booking}", ticketHandler.GetTicket)

		r.Route("/api/v1/auth", func(r chi.Router) {
			r.With(middleware.LoginRateLimit(deps.Config.RateLimitLoginPerMin, proxyTrust)).
				Post("/login", authHandler.Login)
			r.With(middleware.Auth(authService)).Get("/me", authHandler.Me)
			r.With(
				middleware.Auth(authService),
				middleware.CSRFOrigin(deps.Config.CORSAllowedOrigins),
			).Post("/logout", authHandler.Logout)
		})

		// Endpoint admin: Auth wajib untuk semua method, CSRFOrigin menolak
		// mutasi dengan Origin asing (method aman lolos di middleware).
		// Auth pelanggan publik (issue #33): cookie customer_session
		// terpisah dari admin; mutasi ber-cookie dilindungi CSRFOrigin,
		// register di-rate-limit per IP; login pelanggan/Google memakai
		// LoginRateLimit kegagalan per IP+identifier seperti login admin (#48).
		r.Route("/api/v1/public/customers", func(r chi.Router) {
			r.With(middleware.RateLimit(deps.Config.RateLimitLoginPerMin, proxyTrust)).
				Post("/register", customerHandler.Register)
			r.With(middleware.LoginRateLimit(deps.Config.RateLimitLoginPerMin, proxyTrust)).
				Post("/login", customerHandler.Login)
			r.With(middleware.LoginRateLimit(deps.Config.RateLimitLoginPerMin, proxyTrust)).
				Post("/google", customerHandler.GoogleLogin)
			r.With(middleware.CustomerAuth(customerService)).Get("/me", customerHandler.Me)
			r.With(middleware.CustomerAuth(customerService)).Get("/bookings", customerHandler.ListBookings)
			r.With(
				middleware.CustomerAuth(customerService),
				middleware.CSRFOrigin(deps.Config.CORSAllowedOrigins),
			).Patch("/me", customerHandler.UpdateMe)
			r.With(
				middleware.CustomerAuth(customerService),
				middleware.CSRFOrigin(deps.Config.CORSAllowedOrigins),
			).Post("/logout", customerHandler.Logout)
		})

		r.Route("/api/v1/admin", func(r chi.Router) {
			r.Use(middleware.Auth(authService))
			r.Use(middleware.CSRFOrigin(deps.Config.CORSAllowedOrigins))
			r.Get("/business", adminHandler.GetBusiness)
			r.Put("/business", adminHandler.UpdateBusiness)
			r.Patch("/business/status", adminHandler.UpdateBusinessStatus)
			r.Get("/services", adminHandler.ListServices)
			r.Post("/services", adminHandler.CreateService)
			r.Put("/services/{id}", adminHandler.UpdateService)
			r.Patch("/services/{id}/toggle", adminHandler.ToggleService)
			r.Get("/bookings", adminBookingHandler.ListQueue)
			r.Post("/bookings/walk-in", adminBookingHandler.CreateWalkIn)
			r.Patch("/bookings/{id}/status", adminBookingHandler.UpdateStatus)
		})
	}

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		handler.WriteError(w, http.StatusNotFound, "NOT_FOUND", "Resource tidak ditemukan", nil)
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		handler.WriteError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method tidak diizinkan", map[string]any{
			"request_id": reqctx.RequestID(r.Context()),
		})
	})

	return r
}
