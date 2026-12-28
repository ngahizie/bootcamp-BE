package middleware

import "net/http"

// SecurityHeaders memasang header keamanan pada semua response.
// HSTS hanya dikirim di production agar dev HTTP lokal tidak terkunci HTTPS.
func SecurityHeaders(production bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			header := w.Header()
			header.Set("X-Content-Type-Options", "nosniff")
			header.Set("X-Frame-Options", "DENY")
			header.Set("Referrer-Policy", "strict-origin-when-cross-origin")
			header.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
			header.Set("Cross-Origin-Opener-Policy", "same-origin")
			// API hanya mengirim JSON; CSP paling ketat mencegah response
			// disalahgunakan sebagai dokumen aktif (pentest #15, issue #65).
			header.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
			if production || r.TLS != nil {
				header.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
			}
			next.ServeHTTP(w, r)
		})
	}
}
