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

// loginWindow adalah jendela tetap rate limit login per IP.
// Hardening penuh (semua endpoint) dikerjakan di issue #13; ini limiter sederhana khusus login.
const loginWindow = time.Minute

type loginBucket struct {
	windowStart time.Time
	count       int
}

// LoginRateLimit membatasi percobaan login per IP per menit dengan fixed window in-memory.
// IP klien hanya diambil dari X-Forwarded-For bila RemoteAddr adalah proxy tepercaya.
func LoginRateLimit(limit int, trustedProxies []netip.Prefix) func(http.Handler) http.Handler {
	var mu sync.Mutex
	buckets := make(map[string]*loginBucket)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if limit > 0 {
				ip := clientIP(r, trustedProxies)
				now := time.Now()
				mu.Lock()
				// Cleanup oportunistik agar map tidak tumbuh tanpa batas.
				if len(buckets) > 10000 {
					for key, bucket := range buckets {
						if now.Sub(bucket.windowStart) >= loginWindow {
							delete(buckets, key)
						}
					}
				}
				bucket, ok := buckets[ip]
				if !ok || now.Sub(bucket.windowStart) >= loginWindow {
					bucket = &loginBucket{windowStart: now}
					buckets[ip] = bucket
				}
				bucket.count++
				exceeded := bucket.count > limit
				retryAfter := int(time.Until(bucket.windowStart.Add(loginWindow)).Seconds()) + 1
				mu.Unlock()
				if exceeded {
					if retryAfter < 1 {
						retryAfter = 1
					}
					w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
					handler.WriteError(w, http.StatusTooManyRequests, "RATE_LIMITED", "Terlalu banyak percobaan login, coba lagi nanti", nil)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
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
