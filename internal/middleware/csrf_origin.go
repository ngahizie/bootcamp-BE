package middleware

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/ngahizie/bootcamp-be/internal/handler"
)

// CSRFOrigin memvalidasi Origin (fallback Referer) request mutasi terhadap allowlist CORS.
// Method aman (GET/HEAD/OPTIONS) lolos; mutasi tanpa origin cocok ditolak 403.
func CSRFOrigin(allowedOrigins []string) func(http.Handler) http.Handler {
	allowed := make(map[string]bool, len(allowedOrigins))
	for _, origin := range allowedOrigins {
		allowed[strings.TrimSuffix(origin, "/")] = true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
				next.ServeHTTP(w, r)
				return
			}
			origin := strings.TrimSuffix(strings.TrimSpace(r.Header.Get("Origin")), "/")
			if origin == "" {
				origin = originFromReferer(r.Header.Get("Referer"))
			}
			if origin == "" || !allowed[origin] {
				handler.WriteError(w, http.StatusForbidden, "FORBIDDEN", "Origin request tidak diizinkan", nil)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func originFromReferer(referer string) string {
	if referer == "" {
		return ""
	}
	parsed, err := url.Parse(referer)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}
