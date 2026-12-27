package middleware

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/ngahizie/bootcamp-be/internal/handler"
	"github.com/ngahizie/bootcamp-be/internal/pkg/phone"
	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
)

// maxRateLimitEntries membatasi ukuran map limiter per endpoint. Kunci baru
// di atas batas berbagi satu bucket overflow agar serangan spoof IP /
// identifier acak tidak bisa menghabiskan memori instance (issue #13).
const maxRateLimitEntries = 10000

const overflowKey = "\x00overflow"

// loginAggregateFactor adalah kelipatan batas agregat kegagalan login per IP
// terhadap batas per IP+identifier (issue #48): cukup longgar untuk UAT satu
// jaringan (login sukses tidak dihitung sama sekali), tetapi tetap memotong
// password spraying lintas akun dari satu IP.
const loginAggregateFactor = 6

// maxLoginBodyPeek membatasi body yang dibaca middleware login untuk
// mengambil identifier; sisanya diteruskan apa adanya ke handler yang
// menerapkan batas 1 MB sendiri.
const maxLoginBodyPeek = 1 << 20

// ProxyTrust menentukan kapan header forwarded boleh dipercaya.
//
//   - Prefixes: CIDR reverse proxy milik sendiri. X-Forwarded-For hanya
//     dibaca bila RemoteAddr termasuk salah satu CIDR ini.
//   - Vercel: opt-in eksplisit (TRUSTED_PROXIES=vercel) untuk deployment di
//     Vercel, yang menimpa X-Forwarded-For/x-real-ip dengan IP klien dan
//     tidak meneruskan nilai eksternal; fungsi hanya bisa dicapai lewat
//     proxy Vercel. Jangan aktifkan di luar Vercel (Railway/lokal/direct):
//     di sana header yang sama bisa dipalsukan klien.
//
// Nilai kosong = tidak percaya header apa pun, pakai RemoteAddr.
type ProxyTrust struct {
	Prefixes []netip.Prefix
	Vercel   bool
}

type limitEntry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
	inFlight int
}

// keyedLimiter adalah token bucket in-memory per kunci berbasis
// golang.org/x/time/rate: burst = limit, refill limit token per menit.
// Satu instance per endpoint agar kuota tiap endpoint terpisah. Limiter ini
// per instance proses; deployment multi-instance membutuhkan shared store
// (follow-up Redis di docs/decisions.md ADR-009).
type keyedLimiter struct {
	mu           sync.Mutex
	limit        int
	maxEntries   int
	entries      map[string]*limitEntry
	now          func() time.Time
	lastCleanup  time.Time
	cleanupEvery time.Duration
}

func newKeyedLimiter(limit int) *keyedLimiter {
	return &keyedLimiter{
		limit:        limit,
		maxEntries:   maxRateLimitEntries,
		entries:      make(map[string]*limitEntry),
		now:          time.Now,
		cleanupEvery: time.Minute,
	}
}

func (l *keyedLimiter) newEntry(now time.Time) *limitEntry {
	return &limitEntry{
		limiter:  rate.NewLimiter(rate.Limit(float64(l.limit)/60), l.limit),
		lastSeen: now,
	}
}

// entryFor mengambil/membuat entry untuk key. Pemanggil wajib memegang mu.
// Entry idle yang tokennya sudah penuh dibersihkan berkala; bila map tetap
// penuh, kunci baru berbagi bucket overflow.
func (l *keyedLimiter) entryFor(key string, now time.Time) *limitEntry {
	if entry, ok := l.entries[key]; ok {
		entry.lastSeen = now
		return entry
	}
	if len(l.entries) >= l.maxEntries {
		l.cleanupLocked(now)
	}
	if len(l.entries) >= l.maxEntries {
		key = overflowKey
		if entry, ok := l.entries[key]; ok {
			entry.lastSeen = now
			return entry
		}
	}
	entry := l.newEntry(now)
	l.entries[key] = entry
	return entry
}

// cleanupLocked menghapus entry idle (tidak dipakai >= 2 menit, tidak ada
// request berjalan, token sudah penuh lagi) agar map tidak tumbuh tanpa
// batas. Entry yang masih menahan utang token tidak dihapus supaya cleanup
// tidak bisa dipakai me-reset kuota. Pemanggil wajib memegang mu.
func (l *keyedLimiter) cleanupLocked(now time.Time) {
	// Pindai berkala tiap menit; saat map penuh pindai dibatasi 10 detik
	// sekali agar banjir kunci baru tidak memicu pindai 10 ribu entry
	// per request.
	if since := now.Sub(l.lastCleanup); since < l.cleanupEvery &&
		(len(l.entries) < l.maxEntries || since < 10*time.Second) {
		return
	}
	l.lastCleanup = now
	for key, entry := range l.entries {
		if entry.inFlight > 0 {
			continue
		}
		if now.Sub(entry.lastSeen) >= 2*time.Minute &&
			entry.limiter.TokensAt(now) >= float64(l.limit) {
			delete(l.entries, key)
		}
	}
}

// retryAfter menghitung detik sampai satu token tersedia lagi (min 1).
func (l *keyedLimiter) retryAfter(entry *limitEntry, now time.Time) int {
	tokens := entry.limiter.TokensAt(now) - float64(entry.inFlight)
	if tokens >= 1 {
		return 1
	}
	seconds := (1 - tokens) * 60 / float64(l.limit)
	retry := int(math.Ceil(seconds))
	if retry < 1 {
		retry = 1
	}
	return retry
}

// allow mengonsumsi satu token untuk key bila tersedia.
func (l *keyedLimiter) allow(key string) (bool, int) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cleanupLocked(now)
	entry := l.entryFor(key, now)
	if entry.limiter.AllowN(now, 1) {
		return true, 0
	}
	return false, l.retryAfter(entry, now)
}

// reserveSlot menahan satu slot percobaan tanpa mengonsumsi token: token
// baru dikonsumsi lewat commit bila percobaan benar-benar gagal, dan
// dilepas lewat release bila sukses/tidak relevan. Slot yang ditahan ikut
// dihitung agar percobaan konkuren tidak bisa melewati batas bersama-sama.
func (l *keyedLimiter) reserveSlot(key string) (entry *limitEntry, retry int, ok bool) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cleanupLocked(now)
	entry = l.entryFor(key, now)
	if entry.limiter.TokensAt(now)-float64(entry.inFlight) < 1 {
		return nil, l.retryAfter(entry, now), false
	}
	entry.inFlight++
	return entry, 0, true
}

// commit mengonsumsi token untuk slot yang ditahan (percobaan gagal).
func (l *keyedLimiter) commit(entry *limitEntry) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	entry.inFlight--
	entry.lastSeen = now
	// Slot sudah ditahan sejak reserveSlot, jadi token pasti tersedia;
	// ReserveN dipakai agar utang tetap tercatat bila jam bergeser.
	_ = entry.limiter.ReserveN(now, 1)
}

// release melepas slot tanpa mengonsumsi token (percobaan sukses atau
// ditolak sebelum cek kredensial).
func (l *keyedLimiter) release(entry *limitEntry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry.inFlight--
	entry.lastSeen = l.now()
}

// reset menghapus entry key sehingga kuota kegagalan sebelumnya bersih
// (login sukses, issue #48). Entry yang masih ditahan request konkuren
// menjadi yatim dan tidak memengaruhi entry baru.
func (l *keyedLimiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}

func writeRateLimited(w http.ResponseWriter, retryAfter int) {
	if retryAfter < 1 {
		retryAfter = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	handler.WriteError(w, http.StatusTooManyRequests, "RATE_LIMITED",
		"Terlalu banyak permintaan, coba lagi nanti", nil)
}

// RateLimit membatasi request per IP sesuai docs/security.md §6.1
// (booking 10/menit, slots 60/menit, tiket 30/menit, register 5/menit).
// IP klien ditentukan clientIP: header forwarded hanya dipercaya dari
// proxy tepercaya, spoof dari klien langsung tidak mengubah identitas.
func RateLimit(limit int, trust ProxyTrust) func(http.Handler) http.Handler {
	limiter := newKeyedLimiter(limit)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if limit > 0 {
				if ok, retry := limiter.allow(clientIP(r, trust)); !ok {
					writeRateLimited(w, retry)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// LoginRateLimit membatasi kegagalan login (issue #13 + #48):
//
//   - Kunci utama per IP+identifier (email/telepon ternormalisasi, di-hash
//     agar PII tidak tersimpan di map): maks limit kegagalan/menit. Pengguna
//     berbeda di IP bersama (NAT kampus/kantor, UAT satu jaringan) tidak
//     saling menghabiskan kuota.
//   - Login sukses tidak mengonsumsi kuota dan me-reset kegagalan
//     identifier itu; hanya respons 401 yang mengonsumsi token.
//   - Batas agregat kegagalan per IP (limit x loginAggregateFactor) tetap
//     memotong password spraying lintas akun dari satu IP; sukses juga
//     tidak mengonsumsi batas agregat ini.
//   - Respons 400/413/415 (ditolak sebelum cek kredensial) hanya
//     mengonsumsi batas agregat sebagai perlindungan banjir request rusak;
//     5xx tidak mengonsumsi apa pun (kesalahan server bukan kesalahan user).
//
// Pola yang sama dipakai login admin, login pelanggan, dan login Google
// (tanpa identifier di body, kuncinya per IP dan sukses me-resetnya).
func LoginRateLimit(limit int, trust ProxyTrust) func(http.Handler) http.Handler {
	byIdentifier := newKeyedLimiter(limit)
	byIP := newKeyedLimiter(limit * loginAggregateFactor)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if limit <= 0 {
				next.ServeHTTP(w, r)
				return
			}
			ip := clientIP(r, trust)
			identifier := loginIdentifier(r)
			key := ip + "\x00" + identifier

			idEntry, idRetry, idOK := byIdentifier.reserveSlot(key)
			if !idOK {
				writeRateLimited(w, idRetry)
				return
			}
			ipEntry, ipRetry, ipOK := byIP.reserveSlot(ip)
			if !ipOK {
				byIdentifier.release(idEntry)
				writeRateLimited(w, ipRetry)
				return
			}

			recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			settled := false
			defer func() {
				// Panic handler: lepas slot agar kuota tidak bocor permanen,
				// lalu teruskan panic ke middleware Recovery.
				if !settled {
					byIdentifier.release(idEntry)
					byIP.release(ipEntry)
				}
			}()
			next.ServeHTTP(recorder, r)
			settled = true

			switch {
			case recorder.status >= 200 && recorder.status < 300:
				byIdentifier.release(idEntry)
				byIdentifier.reset(key)
				byIP.release(ipEntry)
			case recorder.status == http.StatusUnauthorized:
				byIdentifier.commit(idEntry)
				byIP.commit(ipEntry)
			case recorder.status == http.StatusBadRequest ||
				recorder.status == http.StatusRequestEntityTooLarge ||
				recorder.status == http.StatusUnsupportedMediaType:
				byIdentifier.release(idEntry)
				byIP.commit(ipEntry)
			default:
				byIdentifier.release(idEntry)
				byIP.release(ipEntry)
			}
		})
	}
}

// SessionFailureRateLimit membatasi kegagalan 401 pada endpoint
// terautentikasi yang memverifikasi ulang password (PATCH
// /customers/me current_password), dikunci ke customer_id dari sesi
// terverifikasi — bukan identifier body, yang bisa diganti penyerang
// setiap tebakan (pentest #15, issue #62). Sukses me-reset kuota;
// respons selain 401 tidak mengonsumsi token. Wajib dipasang setelah
// CustomerAuth; tanpa identitas, kunci jatuh ke IP.
func SessionFailureRateLimit(limit int, trust ProxyTrust) func(http.Handler) http.Handler {
	limiter := newKeyedLimiter(limit)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if limit <= 0 {
				next.ServeHTTP(w, r)
				return
			}
			key := clientIP(r, trust)
			if identity, ok := reqctx.CustomerIdentityFromContext(r.Context()); ok {
				sum := sha256.Sum256([]byte(identity.CustomerID))
				key = "customer\x00" + hex.EncodeToString(sum[:])
			}
			entry, retry, ok := limiter.reserveSlot(key)
			if !ok {
				writeRateLimited(w, retry)
				return
			}
			recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			settled := false
			defer func() {
				if !settled {
					limiter.release(entry)
				}
			}()
			next.ServeHTTP(recorder, r)
			settled = true
			switch {
			case recorder.status >= 200 && recorder.status < 300:
				limiter.release(entry)
				limiter.reset(key)
			case recorder.status == http.StatusUnauthorized:
				limiter.commit(entry)
			default:
				limiter.release(entry)
			}
		})
	}
}

// loginIdentifier membaca identifier/email dari body JSON tanpa mengonsumsi
// body untuk handler, menormalisasikannya (email lowercase; telepon format
// 08/+62/628 menjadi satu), lalu meng-hash-nya. Body rusak/tanpa identifier
// menghasilkan penanda tetap sehingga banjir request rusak tetap terbatas
// per IP.
func loginIdentifier(r *http.Request) string {
	if r.Body == nil {
		return "no-identifier"
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxLoginBodyPeek+1))
	// Kembalikan body utuh ke handler, termasuk sisa di atas batas peek
	// dan potongan yang terbaca sebelum error.
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), r.Body))
	if err != nil {
		return "no-identifier"
	}
	if len(body) > maxLoginBodyPeek {
		return "no-identifier"
	}
	var payload struct {
		Email      string `json:"email"`
		Identifier string `json:"identifier"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "no-identifier"
	}
	raw := strings.TrimSpace(payload.Identifier)
	if raw == "" {
		raw = strings.TrimSpace(payload.Email)
	}
	if raw == "" {
		return "no-identifier"
	}
	normalized := strings.ToLower(raw)
	if !strings.Contains(raw, "@") {
		if telepon, err := phone.NormalizeWhatsApp(raw); err == nil {
			normalized = telepon
		}
	}
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])
}

// clientIP menentukan IP klien untuk kunci rate limit.
//
// Tanpa proxy tepercaya: RemoteAddr, header forwarded diabaikan total.
// Dengan CIDR tepercaya dan RemoteAddr termasuk di dalamnya: hop
// X-Forwarded-For paling kanan yang bukan proxy tepercaya; hop rusak di
// posisi itu membuat resolusi gagal tertutup ke RemoteAddr (bukan melompat
// ke hop kiri yang bisa dikarang klien). Dengan mode Vercel: header yang
// ditimpa platform (x-vercel-forwarded-for, fallback x-real-ip /
// x-forwarded-for) diambil hop paling kanannya.
func clientIP(r *http.Request, trust ProxyTrust) string {
	remote := remoteAddrIP(r.RemoteAddr)
	if trust.Vercel {
		for _, header := range []string{"X-Vercel-Forwarded-For", "X-Real-Ip", "X-Forwarded-For"} {
			if ip, ok := rightmostForwardedIP(r.Header.Values(header)); ok {
				return ip
			}
		}
		return remote
	}
	if remote == "" || !isTrustedProxy(remote, trust.Prefixes) {
		return remote
	}
	hops := forwardedHops(r.Header.Values("X-Forwarded-For"))
	for i := len(hops) - 1; i >= 0; i-- {
		addr, err := netip.ParseAddr(hops[i])
		if err != nil {
			return remote
		}
		addr = addr.Unmap()
		if !isTrustedProxy(addr.String(), trust.Prefixes) {
			return addr.String()
		}
	}
	return remote
}

// forwardedHops menggabungkan semua nilai header X-Forwarded-For menjadi
// daftar hop berurutan.
func forwardedHops(values []string) []string {
	var hops []string
	for _, value := range values {
		for _, hop := range strings.Split(value, ",") {
			if hop = strings.TrimSpace(hop); hop != "" {
				hops = append(hops, hop)
			}
		}
	}
	return hops
}

// rightmostForwardedIP mengambil hop paling kanan yang valid dari header
// platform; hop paling kanan yang rusak berarti header tidak bisa dipercaya.
func rightmostForwardedIP(values []string) (string, bool) {
	hops := forwardedHops(values)
	if len(hops) == 0 {
		return "", false
	}
	addr, err := netip.ParseAddr(hops[len(hops)-1])
	if err != nil {
		return "", false
	}
	return addr.Unmap().String(), true
}

func remoteAddrIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	if addr, err := netip.ParseAddr(strings.TrimSpace(host)); err == nil {
		return addr.Unmap().String()
	}
	return host
}

func isTrustedProxy(ip string, prefixes []netip.Prefix) bool {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, prefix := range prefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}
