package middleware

import (
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"

	"github.com/ngahizie/bootcamp-be/internal/pkg/apiresponse"
	"github.com/ngahizie/bootcamp-be/internal/pkg/redact"
	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
)

// Recovery menangkap panic dari handler, mencatat detail + stack hanya di log server,
// lalu mengirim response 500 generik dengan request_id tanpa membocorkan detail internal.
func Recovery(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				recovered := recover()
				if recovered == nil {
					return
				}
				if recovered == http.ErrAbortHandler {
					panic(recovered)
				}

				requestID := reqctx.RequestID(r.Context())
				logger.ErrorContext(r.Context(), "panic recovered",
					slog.String("request_id", requestID),
					slog.String("method", r.Method),
					slog.String("path", redact.Path(r.URL.Path)),
					slog.String("panic", fmt.Sprint(recovered)),
					slog.String("stack", string(debug.Stack())),
				)
				apiresponse.WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR",
					"Terjadi kesalahan pada server", map[string]any{"request_id": requestID})
			}()

			next.ServeHTTP(w, r)
		})
	}
}
