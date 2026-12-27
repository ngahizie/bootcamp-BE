package middleware

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/handler"
)

// RejectNUL menolak request yang path atau query-nya mengandung NUL byte
// (mis. slug %00) dengan 400 sebelum mencapai handler/database.
// PostgreSQL menolak NUL pada parameter text, sehingga tanpa guard ini
// input tersebut menjadi 500 generik (pentest #15, issue #60).
func RejectNUL(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.ContainsRune(r.URL.Path, '\x00') || queryContainsNUL(r) {
			handler.WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR",
				"Request tidak valid", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// queryContainsNUL memeriksa kunci dan nilai query yang sudah ter-decode
// (mis. ?q=%00) mengandung NUL byte.
func queryContainsNUL(r *http.Request) bool {
	for key, values := range r.URL.Query() {
		if strings.ContainsRune(key, '\x00') {
			return true
		}
		for _, value := range values {
			if strings.ContainsRune(value, '\x00') {
				return true
			}
		}
	}
	return false
}

// RequestTimeout membatasi durasi pemrosesan satu request lewat context,
// sehingga query database/lock wait yang menggantung dibatalkan dan tidak
// menahan koneksi pool tanpa batas (docs/security.md §6.4, pentest #15).
// Handler yang selesai setelah timeout menulis error generik dari
// kegagalan context-nya; response yang sudah terkirim tidak diubah.
func RequestTimeout(timeout time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), timeout)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
