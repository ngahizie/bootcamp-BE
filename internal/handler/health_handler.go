package handler

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/pkg/apiresponse"
	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
)

const healthCheckTimeout = 2 * time.Second

// Pinger adalah kontrak minimal untuk mengecek kesehatan database.
// Dipenuhi oleh *pgxpool.Pool dan memudahkan unit test dengan stub.
type Pinger interface {
	Ping(ctx context.Context) error
}

// HealthHandler melayani GET /healthz dengan mengecek koneksi database.
type HealthHandler struct {
	db       Pinger
	timezone string
	logger   *slog.Logger
}

// NewHealthHandler membuat handler health check dengan dependency yang diberikan.
func NewHealthHandler(db Pinger, timezone string, logger *slog.Logger) *HealthHandler {
	return &HealthHandler{db: db, timezone: timezone, logger: logger}
}

type healthResponse struct {
	Status   string `json:"status"`
	Database string `json:"database"`
	Timezone string `json:"timezone"`
}

// ServeHTTP membalas 200 jika database dapat di-ping dan 503 generik jika gagal.
// Detail error hanya dicatat di log server, tidak pernah dikirim ke client.
func (h *HealthHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), healthCheckTimeout)
	defer cancel()

	response := healthResponse{Status: "ok", Database: "up", Timezone: h.timezone}
	status := http.StatusOK

	if err := h.db.Ping(ctx); err != nil {
		status = http.StatusServiceUnavailable
		response.Status = "degraded"
		response.Database = "down"
		h.logger.WarnContext(r.Context(), "health check database failed",
			slog.String("request_id", reqctx.RequestID(r.Context())),
			slog.String("error", err.Error()),
		)
	}

	apiresponse.WriteJSON(w, status, response)
}
