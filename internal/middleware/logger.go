package middleware

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/pkg/redact"
	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
)

// statusRecorder menangkap status code dan jumlah byte response untuk logging.
type statusRecorder struct {
	http.ResponseWriter
	status      int
	bytes       int
	wroteHeader bool
}

// WriteHeader mencatat status pertama yang dikirim handler (pemanggilan berikutnya diabaikan).
func (r *statusRecorder) WriteHeader(status int) {
	if r.wroteHeader {
		return
	}
	r.status = status
	r.wroteHeader = true
	r.ResponseWriter.WriteHeader(status)
}

// Write mencatat body response; jika handler belum memanggil WriteHeader, status dianggap 200.
func (r *statusRecorder) Write(body []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	n, err := r.ResponseWriter.Write(body)
	r.bytes += n
	return n, err
}

// Unwrap mengembalikan ResponseWriter asli agar http.ResponseController tetap bekerja.
func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

// RequestLogger mencatat setiap request selesai dalam format terstruktur tanpa body/query/header sensitif.
func RequestLogger(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(recorder, r)

			logger.LogAttrs(r.Context(), slog.LevelInfo, "http_request",
				slog.String("request_id", reqctx.RequestID(r.Context())),
				slog.String("method", r.Method),
				slog.String("path", redact.Path(r.URL.Path)),
				slog.Int("status", recorder.status),
				slog.Int("bytes", recorder.bytes),
				slog.Int64("duration_ms", time.Since(start).Milliseconds()),
			)
		})
	}
}

// redactedLogKeys adalah nama atribut log yang nilainya tidak boleh pernah muncul di output.
// Pencocokan tidak peka huruf besar/kecil dan mencakup varian nama header.
var redactedLogKeys = map[string]bool{
	"authorization":      true,
	"cookie":             true,
	"set-cookie":         true,
	"set_cookie":         true,
	"password":           true,
	"password_hash":      true,
	"token":              true,
	"access_token":       true,
	"jwt":                true,
	"secret":             true,
	"jwt_secret":         true,
	"id_token":           true,
	"client_secret":      true,
	"authorization_code": true,
	"database_url":       true,
	"dsn":                true,
	"no_wa":              true,
	"catatan":            true,
}

// RedactLogAttr adalah ReplaceAttr slog yang mengganti nilai atribut sensitif
// dengan "[REDACTED]" sebelum ditulis ke output log.
func RedactLogAttr(_ []string, attr slog.Attr) slog.Attr {
	if redactedLogKeys[strings.ToLower(attr.Key)] {
		return slog.String(attr.Key, "[REDACTED]")
	}
	return attr
}
