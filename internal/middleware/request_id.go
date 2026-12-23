package middleware

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strconv"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
)

const requestIDBytes = 16

// RequestID membuat request ID baru untuk setiap request, menyimpannya di context,
// dan mengembalikannya pada header response X-Request-ID.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := newRequestID()
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(reqctx.WithRequestID(r.Context(), id)))
	})
}

func newRequestID() string {
	buf := make([]byte, requestIDBytes)
	if _, err := rand.Read(buf); err == nil {
		return hex.EncodeToString(buf)
	}
	// Fallback praktis jika sumber acak OS gagal; tetap unik untuk korelasi log.
	return strconv.FormatInt(time.Now().UnixNano(), 16)
}
