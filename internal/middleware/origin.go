package middleware

import (
	"net/netip"
	"net/url"
	"strings"
)

// originAllowed melaporkan apakah origin boleh mengakses API dengan cookie:
// cocok persis dengan allowlist, atau origin loopback http (port berapa pun)
// bila allowlist secara eksplisit memuat minimal satu origin loopback.
// Opt-in lewat allowlist menjaga production tetap tertutup secara default;
// browser tidak bisa memalsukan Origin situs publik menjadi loopback,
// jadi pengecualian ini tidak menambah risiko CSRF dari web publik.
// Lihat docs/security.md §6.3.
func originAllowed(allowed map[string]bool, origin string) bool {
	if allowed[origin] {
		return true
	}
	if !isLoopbackOrigin(origin) {
		return false
	}
	for candidate := range allowed {
		if isLoopbackOrigin(candidate) {
			return true
		}
	}
	return false
}

// isLoopbackOrigin melaporkan apakah origin adalah http://localhost,
// http://127.0.0.0/8, atau http://[::1] dengan port berapa pun.
func isLoopbackOrigin(origin string) bool {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme != "http" || parsed.Host == "" {
		return false
	}
	hostname := parsed.Hostname()
	if strings.EqualFold(hostname, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(hostname)
	return err == nil && addr.IsLoopback()
}

func allowedOriginSet(allowedOrigins []string) map[string]bool {
	allowed := make(map[string]bool, len(allowedOrigins))
	for _, origin := range allowedOrigins {
		allowed[strings.TrimSuffix(origin, "/")] = true
	}
	return allowed
}
