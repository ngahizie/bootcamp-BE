package middleware

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/handler"
	"github.com/ngahizie/bootcamp-be/internal/pkg/phone"
)

// rateLimitWindow adalah jendela tetap rate limit (docs/security.md §6.1:
// limit dinyatakan per menit untuk tiap endpoint).
const rateLimitWindow = time.Minute

// maxRateLimitBuckets membatasi ukuran map limiter; kunci baru di atas batas
// berbagi satu bucket overflow agar memori tidak tumbuh tanpa batas
// (serangan spoof IP/identifier tidak bisa menghabiskan memori instance).
const maxRateLimitBuckets = 10000

const overflowBucketKey = "\x00overflow"

// maxLoginBodyBytes membatasi body yang dibaca LoginRateLimit untuk
// mengambil identifier; body yang lebih besar diteruskan utuh ke handler
// (yang menegakkan batas 1 MB) dengan kunci fallback per IP saja.
const maxLoginBodyBytes = 64 << 10

type rateBucket struct {
	windowStart time.Time
	count       int
}

// rateLimiter adalah fixed-window counter in-memory yang dipakai bersama
// RateLimit dan LoginRateLimit. Satu instance per endpoint agar kuota tiap
// endpoint terpisah. Catatan: counter ini per instance proses — deployment
// multi-instance (mis. serverless) memberi tiap instance kuotanya sendiri
// sehingga batas efektif adalah limit × jumlah instance aktif dan counter
// hilang saat instance mati/cold start. Batas ketat lintas instance
// membutuhkan shared store (follow-up di docs/security.md §6.1).
type rateLimiter struct {
	limit   int
	mu      sync.Mutex
	buckets map[string]*rateBucket
}

func newRateLimiter(limit int) *rateLimiter {
	return &rateLimiter{limit: limit, buckets: make(map[string]*rateBucket)}
}

// allow mencatat satu percobaan untuk key dan melaporkan apakah percobaan
// itu melewati limit beserta sisa detik jendelanya (Retry-After). Bucket
// yang dipakai dikembalikan agar pemanggil bisa me-reset bucket yang sama
// persis (bukan bucket jendela berikutnya) lewat reset.
func (l *rateLimiter) allow(key string) (bucket *rateBucket, exceeded bool, retryAfter int) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	// Cleanup oportunistik entry kedaluwarsa agar map tidak tumbuh tanpa batas.
	if len(l.buckets) > maxRateLimitBuckets {
		for k, b := range l.buckets {
			if now.Sub(b.windowStart) >= rateLimitWindow {
				delete(l.buckets, k)
			}
		}
	}
	if _, ok := l.buckets[key]; !ok && len(l.buckets) >= maxRateLimitBuckets {
		key = overflowBucketKey
	}
	bucket, ok := l.buckets[key]
	if !ok || now.Sub(bucket.windowStart) >= rateLimitWindow {
		bucket = &rateBucket{windowStart: now}
		l.buckets[key] = bucket
	}
	bucket.count++
	retryAfter = int(time.Until(bucket.windowStart.Add(rateLimitWindow)).Seconds()) + 1
	if retryAfter < 1 {
		retryAfter = 1
	}
	return bucket, bucket.count > l.limit, retryAfter
}

// reset menghapus bucket key hanya bila bucket itu masih bucket yang sama
// dengan yang dicatat allow; bucket jendela baru tidak ikut terhapus.
func (l *rateLimiter) reset(key string, bucket *rateBucket) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.buckets[key] == bucket {
		delete(l.buckets, key)
	}
}

func writeRateLimited(w http.ResponseWriter, retryAfter int) {
	w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	handler.WriteError(w, http.StatusTooManyRequests, "RATE_LIMITED", "Terlalu banyak permintaan, coba lagi nanti", nil)
}

// RateLimit membatasi request per IP per menit dengan fixed window
// in-memory (issue #13). IP klien hanya diambil dari X-Forwarded-For bila
// RemoteAddr adalah proxy tepercaya; spoof header dari klien non-proxy
// tidak mengubah identitas.
func RateLimit(limit int, trustedProxies []netip.Prefix) func(http.Handler) http.Handler {
	limiter := newRateLimiter(limit)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if limit > 0 {
				_, exceeded, retryAfter := limiter.allow(clientIP(r, trustedProxies))
				if exceeded {
					writeRateLimited(w, retryAfter)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// LoginRateLimit membatasi percobaan login gagal per menit dengan kunci
// IP+identifier (issue #48), bukan IP saja: pengguna berbeda di jaringan
// yang sama (NAT sekolah/kantor, UAT/demo) tidak saling menghabiskan
// kuota, sementara brute-force ke satu akun dari satu IP tetap dibatasi.
// Identifier diambil dari field JSON "identifier" (login pelanggan) atau
// "email" (login admin), dinormalisasi seperti service (email lowercase,
// telepon ke format 628xxx), lalu di-hash agar PII tidak tersimpan sebagai
// kunci map. Body diteruskan utuh ke handler. Login sukses (2xx) me-reset
// counter kunci itu sehingga login benar tidak pernah menghabiskan kuota
// brute-force; request tanpa identifier yang terbaca memakai kunci
// fallback per IP saja. Batas in-memory per instance sama seperti
// RateLimit (lihat rateLimiter).
func LoginRateLimit(limit int, trustedProxies []netip.Prefix) func(http.Handler) http.Handler {
	limiter := newRateLimiter(limit)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if limit <= 0 {
				next.ServeHTTP(w, r)
				return
			}
			key := clientIP(r, trustedProxies) + "\x00" + loginIdentifierKey(r)
			bucket, exceeded, retryAfter := limiter.allow(key)
			if exceeded {
				writeRateLimited(w, retryAfter)
				return
			}
			recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(recorder, r)
			if recorder.status >= 200 && recorder.status < 300 {
				limiter.reset(key, bucket)
			}
		})
	}
}

// loginIdentifierKey membaca body JSON request login, mengembalikan hash
// identifier ternormalisasi ("" bila tidak terbaca), dan memulihkan body
// agar handler membaca request yang sama persis.
func loginIdentifierKey(r *http.Request) string {
	if r.Body == nil {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxLoginBodyBytes+1))
	if err != nil {
		// Body rusak diteruskan apa adanya; handler yang menolaknya.
		r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), r.Body))
		return ""
	}
	if len(body) > maxLoginBodyBytes {
		r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), r.Body))
		return ""
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	var payload struct {
		Identifier string `json:"identifier"`
		Email      string `json:"email"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return ""
	}
	identifier := strings.TrimSpace(payload.Identifier)
	if identifier == "" {
		identifier = strings.TrimSpace(payload.Email)
	}
	if identifier == "" {
		return ""
	}
	if strings.Contains(identifier, "@") {
		identifier = strings.ToLower(identifier)
	} else if normalized, err := phone.NormalizeWhatsApp(identifier); err == nil {
		identifier = normalized
	} else {
		identifier = strings.ToLower(identifier)
	}
	sum := sha256.Sum256([]byte(identifier))
	return hex.EncodeToString(sum[:])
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
