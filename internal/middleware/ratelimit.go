package middleware

import (
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/handler"
)

// rateLimitWindow adalah jendela tetap rate limit per IP (docs/security.md §6.1:
// limit dinyatakan per menit untuk tiap endpoint).
const rateLimitWindow = time.Minute

// maxRateLimitBuckets membatasi ukuran map limiter; IP baru di atas batas
// berbagi satu bucket overflow agar memori tidak tumbuh tanpa batas
// (serangan spoof IP tidak bisa menghabiskan memori instance).
const maxRateLimitBuckets = 10000

const overflowBucketKey = "\x00overflow"

type rateBucket struct {
	windowStart time.Time
	count       int
}

// RateLimit membatasi request per IP per menit dengan fixed window
// in-memory (issue #13). Satu instance middleware per endpoint agar
// kuota tiap endpoint terpisah. IP klien hanya diambil dari
// X-Forwarded-For bila RemoteAddr adalah proxy tepercaya; spoof header
// dari klien non-proxy tidak mengubah identitas. Catatan: limiter ini
// per instance — deployment multi-instance membutuhkan shared store
// (follow-up di docs/decisions.md).
func RateLimit(limit int, trustedProxies []netip.Prefix) func(http.Handler) http.Handler {
	var mu sync.Mutex
	buckets := make(map[string]*rateBucket)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if limit > 0 {
				ip := clientIP(r, trustedProxies)
				now := time.Now()
				mu.Lock()
				// Cleanup oportunistik entry kedaluwarsa agar map tidak
				// tumbuh tanpa batas.
				if len(buckets) > maxRateLimitBuckets {
					for key, bucket := range buckets {
						if now.Sub(bucket.windowStart) >= rateLimitWindow {
							delete(buckets, key)
						}
					}
				}
				key := ip
				if _, ok := buckets[key]; !ok && len(buckets) >= maxRateLimitBuckets {
					key = overflowBucketKey
				}
				bucket, ok := buckets[key]
				if !ok || now.Sub(bucket.windowStart) >= rateLimitWindow {
					bucket = &rateBucket{windowStart: now}
					buckets[key] = bucket
				}
				bucket.count++
				exceeded := bucket.count > limit
				retryAfter := int(time.Until(bucket.windowStart.Add(rateLimitWindow)).Seconds()) + 1
				mu.Unlock()
				if exceeded {
					if retryAfter < 1 {
						retryAfter = 1
					}
					w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
					handler.WriteError(w, http.StatusTooManyRequests, "RATE_LIMITED", "Terlalu banyak permintaan, coba lagi nanti", nil)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// LoginRateLimit adalah RateLimit untuk endpoint login (5/menit, §6.1).
func LoginRateLimit(limit int, trustedProxies []netip.Prefix) func(http.Handler) http.Handler {
	return RateLimit(limit, trustedProxies)
}

// clientIP menentukan IP klien: RemoteAddr, kecuali ia proxy tepercaya maka
// hop X-Forwarded-For paling kanan yang bukan proxy tepercaya.
func clientIP(r *http.Request, trustedProxies []netip.Prefix) string {
	remote := remoteAddrIP(r.RemoteAddr)
	if remote == "" || !isTrustedProxy(remote, trustedProxies) {
		return remote
	}
	forwarded := r.Header.Get("X-Forwarded-For")
	if forwarded == "" {
		return remote
	}
	hops := strings.Split(forwarded, ",")
	for i := len(hops) - 1; i >= 0; i-- {
		ip := strings.TrimSpace(hops[i])
		if net.ParseIP(ip) == nil {
			continue
		}
		if !isTrustedProxy(ip, trustedProxies) {
			return ip
		}
	}
	return remote
}

func remoteAddrIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	return host
}

func isTrustedProxy(ip string, trustedProxies []netip.Prefix) bool {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	for _, prefix := range trustedProxies {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}
