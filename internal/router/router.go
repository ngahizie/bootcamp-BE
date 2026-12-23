package router

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/ngahizie/bootcamp-be/internal/config"
	"github.com/ngahizie/bootcamp-be/internal/handler"
	"github.com/ngahizie/bootcamp-be/internal/middleware"
	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
)

// Dependencies berisi komponen yang dibutuhkan router.
type Dependencies struct {
	DB     handler.Pinger
	Config config.Config
	Logger *slog.Logger
}

// New merakit seluruh route dan urutan middleware aplikasi.
// Urutan middleware: RequestID -> RequestLogger -> Recovery -> route.
func New(deps Dependencies) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RequestLogger(deps.Logger))
	r.Use(middleware.Recovery(deps.Logger))

	health := handler.NewHealthHandler(deps.DB, deps.Config.AppTimezone, deps.Logger)
	r.Get("/healthz", health.ServeHTTP)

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
