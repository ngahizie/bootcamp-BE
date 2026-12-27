package middleware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func rateLimitHandler(limit int, trust ProxyTrust) http.Handler {
	return RateLimit(limit, trust)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
}

func doRateRequest(handler http.Handler, remoteAddr, forwardedFor string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = remoteAddr
	if forwardedFor != "" {
		req.Header.Set("X-Forwarded-For", forwardedFor)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestRateLimit_PerEndpointLimits membuktikan limit §6.1: request ke-N+1
// dalam semenit ditolak 429 RATE_LIMITED + Retry-After, untuk tiap nilai
// limit endpoint (booking 10, login/register 5, slots 60, tiket 30).
func TestRateLimit_PerEndpointLimits(t *testing.T) {
	for _, limit := range []int{10, 5, 60, 30} {
		handler := rateLimitHandler(limit, ProxyTrust{})
		for i := 1; i <= limit; i++ {
			if rec := doRateRequest(handler, "203.0.113.10:1234", ""); rec.Code != http.StatusOK {
				t.Fatalf("limit %d request %d status %d, want 200", limit, i, rec.Code)
			}
		}
		rec := doRateRequest(handler, "203.0.113.10:1234", "")
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("limit %d request ke-%d status %d, want 429", limit, limit+1, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `"RATE_LIMITED"`) {
			t.Errorf("limit %d: body 429 wajib berkode RATE_LIMITED: %s", limit, rec.Body.String())
		}
		retry, err := strconv.Atoi(rec.Header().Get("Retry-After"))
		if err != nil || retry < 1 || retry > 60 {
			t.Errorf("limit %d: Retry-After %q, want detik 1..60", limit, rec.Header().Get("Retry-After"))
		}
		// IP lain tidak ikut terblokir.
		if rec := doRateRequest(handler, "203.0.113.11:1234", ""); rec.Code != http.StatusOK {
			t.Errorf("limit %d: IP lain status %d, want 200", limit, rec.Code)
		}
	}
}

// TestRateLimit_XForwardedForSpoof: tanpa TRUSTED_PROXIES, spoof
// X-Forwarded-For tidak mengubah identitas IP sehingga limit tetap kena.
// Berlaku juga bila TRUSTED_PROXIES terisi tetapi RemoteAddr bukan proxy itu.
func TestRateLimit_XForwardedForSpoof(t *testing.T) {
	for name, trust := range map[string]ProxyTrust{
		"tanpa proxy tepercaya": {},
		"remote bukan proxy":    {Prefixes: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}},
	} {
		t.Run(name, func(t *testing.T) {
			handler := rateLimitHandler(2, trust)
			doRateRequest(handler, "203.0.113.10:1234", "")
			doRateRequest(handler, "203.0.113.10:1234", "198.51.100.99")
			if rec := doRateRequest(handler, "203.0.113.10:1234", "198.51.100.100"); rec.Code != http.StatusTooManyRequests {
				t.Errorf("spoof XFF status %d, want 429", rec.Code)
			}
		})
	}
}

// TestRateLimit_TrustedProxy: di belakang proxy tepercaya, IP asli dari
// X-Forwarded-For yang dipakai, sehingga klien berbeda kuotanya terpisah.
func TestRateLimit_TrustedProxy(t *testing.T) {
	trust := ProxyTrust{Prefixes: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}
	handler := rateLimitHandler(1, trust)
	if rec := doRateRequest(handler, "10.0.0.1:1234", "203.0.113.10"); rec.Code != http.StatusOK {
		t.Fatalf("klien A pertama status %d", rec.Code)
	}
	if rec := doRateRequest(handler, "10.0.0.1:1234", "203.0.113.11"); rec.Code != http.StatusOK {
		t.Errorf("klien B status %d, want 200 (kuota terpisah)", rec.Code)
	}
	if rec := doRateRequest(handler, "10.0.0.1:1234", "203.0.113.10"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("klien A kedua status %d, want 429", rec.Code)
	}
}

// TestClientIP_TrustedProxyChain membuktikan resolusi hop paling kanan
// non-tepercaya dan kegagalan tertutup pada hop rusak (issue #13).
func TestClientIP_TrustedProxyChain(t *testing.T) {
	trust := ProxyTrust{Prefixes: []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("2001:db8:ffff::/48"),
	}}
	cases := []struct {
		name       string
		remoteAddr string
		forwarded  string
		want       string
	}{
		{"rantai dua proxy", "10.0.0.1:1234", "198.51.100.7, 203.0.113.10, 10.0.0.2", "203.0.113.10"},
		{"klaim kiri klien diabaikan", "10.0.0.1:1234", "1.2.3.4, 203.0.113.10", "203.0.113.10"},
		{"semua hop tepercaya", "10.0.0.1:1234", "10.0.0.2, 10.0.0.3", "10.0.0.1"},
		{"hop kanan rusak gagal tertutup", "10.0.0.1:1234", "203.0.113.10, bukan-ip", "10.0.0.1"},
		{"tanpa header", "10.0.0.1:1234", "", "10.0.0.1"},
		{"ipv6 klien", "[2001:db8:ffff::1]:1234", "2001:db8:1234::5, 2001:db8:ffff::2", "2001:db8:1234::5"},
		{"ipv4-mapped remote", "[::ffff:10.0.0.1]:1234", "203.0.113.10", "203.0.113.10"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tc.remoteAddr
			if tc.forwarded != "" {
				req.Header.Set("X-Forwarded-For", tc.forwarded)
			}
			if got := clientIP(req, trust); got != tc.want {
				t.Errorf("clientIP = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestClientIP_VercelMode: mode Vercel hanya aktif lewat opt-in eksplisit;
// header platform yang ditimpa Vercel dipakai, tanpa opt-in header yang sama
// adalah spoof dan diabaikan.
func TestClientIP_VercelMode(t *testing.T) {
	newReq := func() *http.Request {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "10.9.9.9:1234"
		req.Header.Set("X-Vercel-Forwarded-For", "203.0.113.10")
		req.Header.Set("X-Real-Ip", "203.0.113.10")
		req.Header.Set("X-Forwarded-For", "203.0.113.10")
		return req
	}
	if got := clientIP(newReq(), ProxyTrust{Vercel: true}); got != "203.0.113.10" {
		t.Errorf("mode vercel clientIP = %q, want IP klien dari header platform", got)
	}
	if got := clientIP(newReq(), ProxyTrust{}); got != "10.9.9.9" {
		t.Errorf("tanpa opt-in clientIP = %q, want RemoteAddr (header diabaikan)", got)
	}
	// Header platform rusak -> kembali ke RemoteAddr, bukan menebak.
	req := newReq()
	req.Header.Set("X-Vercel-Forwarded-For", "bukan-ip")
	req.Header.Del("X-Real-Ip")
	req.Header.Del("X-Forwarded-For")
	if got := clientIP(req, ProxyTrust{Vercel: true}); got != "10.9.9.9" {
		t.Errorf("header platform rusak clientIP = %q, want RemoteAddr", got)
	}
}

// loginAttemptHandler meniru handler login: password "benar" -> 200,
// selain itu 401. Body diteruskan middleware apa adanya.
func loginAttemptHandler(limit int) http.Handler {
	return LoginRateLimit(limit, ProxyTrust{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := make([]byte, 4096)
		n, _ := r.Body.Read(body)
		if strings.Contains(string(body[:n]), `"benar"`) {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
}

func doLogin(handler http.Handler, remoteAddr, identifier, password string) *httptest.ResponseRecorder {
	field := "identifier"
	if strings.Contains(identifier, "@") {
		field = "email"
	}
	body := fmt.Sprintf(`{%q:%q,"password":%q}`, field, identifier, password)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/public/customers/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = remoteAddr
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestLoginRateLimit_SharedIPPerIdentifier membuktikan issue #48: IP bersama
// tidak cepat 429 — kegagalan satu identifier tidak menghabiskan kuota
// identifier lain, dan login sukses tidak mengonsumsi kuota sama sekali.
func TestLoginRateLimit_SharedIPPerIdentifier(t *testing.T) {
	handler := loginAttemptHandler(5)
	const sharedIP = "203.0.113.10:1234"

	// Banyak login sukses dari IP bersama (UAT satu jaringan) tidak pernah 429.
	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("siswa%d@example.test", i)
		if rec := doLogin(handler, sharedIP, id, "benar"); rec.Code != http.StatusOK {
			t.Fatalf("login sukses ke-%d status %d, want 200", i+1, rec.Code)
		}
	}

	// Lima kegagalan identifier A -> percobaan berikutnya 429, bahkan
	// dengan password benar, sampai token terisi lagi.
	for i := 1; i <= 5; i++ {
		if rec := doLogin(handler, sharedIP, "a@example.test", "salah"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("kegagalan A ke-%d status %d, want 401", i, rec.Code)
		}
	}
	rec := doLogin(handler, sharedIP, "a@example.test", "benar")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Errorf("A setelah 5 gagal status %d Retry-After %q, want 429 + Retry-After",
			rec.Code, rec.Header().Get("Retry-After"))
	}
	if !strings.Contains(rec.Body.String(), `"RATE_LIMITED"`) {
		t.Errorf("body 429 login wajib berkode RATE_LIMITED: %s", rec.Body.String())
	}

	// Identifier B di IP yang sama tetap bisa gagal dan sukses.
	if rec := doLogin(handler, sharedIP, "b@example.test", "salah"); rec.Code != http.StatusUnauthorized {
		t.Errorf("kegagalan B status %d, want 401 (kuota terpisah)", rec.Code)
	}
	if rec := doLogin(handler, sharedIP, "b@example.test", "benar"); rec.Code != http.StatusOK {
		t.Errorf("sukses B status %d, want 200", rec.Code)
	}
	// Identifier A dari IP lain tidak ikut terblokir.
	if rec := doLogin(handler, "203.0.113.11:1234", "a@example.test", "benar"); rec.Code != http.StatusOK {
		t.Errorf("A dari IP lain status %d, want 200", rec.Code)
	}
}

// TestLoginRateLimit_SuccessResetsFailures: sukses me-reset kuota kegagalan
// identifier itu, sehingga salah ketik berkala tidak menumpuk jadi blokir.
func TestLoginRateLimit_SuccessResetsFailures(t *testing.T) {
	handler := loginAttemptHandler(5)
	const ip = "203.0.113.10:1234"
	for round := 0; round < 3; round++ {
		for i := 0; i < 4; i++ {
			if rec := doLogin(handler, ip, "a@example.test", "salah"); rec.Code != http.StatusUnauthorized {
				t.Fatalf("ronde %d gagal ke-%d status %d, want 401", round, i+1, rec.Code)
			}
		}
		if rec := doLogin(handler, ip, "a@example.test", "benar"); rec.Code != http.StatusOK {
			t.Fatalf("ronde %d sukses status %d, want 200 (reset kuota)", round, rec.Code)
		}
	}
}

// TestLoginRateLimit_IdentifierNormalization: varian format identifier yang
// sama (huruf besar email; telepon 08/+62/628) berbagi satu kuota, jadi
// mengganti format tidak menggandakan jatah brute-force.
func TestLoginRateLimit_IdentifierNormalization(t *testing.T) {
	handler := loginAttemptHandler(3)
	const ip = "203.0.113.10:1234"
	for _, id := range []string{"A@Example.Test", "a@example.test", " a@example.test "} {
		if rec := doLogin(handler, ip, id, "salah"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("gagal %q status %d, want 401", id, rec.Code)
		}
	}
	if rec := doLogin(handler, ip, "a@example.test", "salah"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("varian email ke-4 status %d, want 429", rec.Code)
	}

	handler = loginAttemptHandler(3)
	for _, id := range []string{"0812-3456-7890", "+6281234567890", "6281234567890"} {
		if rec := doLogin(handler, ip, id, "salah"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("gagal %q status %d, want 401", id, rec.Code)
		}
	}
	if rec := doLogin(handler, ip, "081234567890", "salah"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("varian telepon ke-4 status %d, want 429", rec.Code)
	}
}

// TestLoginRateLimit_AggregateIPCap: password spraying lintas identifier
// dari satu IP tetap dipotong batas agregat (limit x 6 kegagalan/menit),
// sementara login sukses tidak mengonsumsi batas agregat itu.
func TestLoginRateLimit_AggregateIPCap(t *testing.T) {
	handler := loginAttemptHandler(2) // agregat = 12 kegagalan/menit/IP
	const ip = "203.0.113.10:1234"
	for i := 0; i < 20; i++ {
		if rec := doLogin(handler, ip, fmt.Sprintf("ok%d@example.test", i), "benar"); rec.Code != http.StatusOK {
			t.Fatalf("sukses ke-%d status %d, want 200", i+1, rec.Code)
		}
	}
	for i := 0; i < 12; i++ {
		id := fmt.Sprintf("spray%d@example.test", i)
		if rec := doLogin(handler, ip, id, "salah"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("spray ke-%d status %d, want 401", i+1, rec.Code)
		}
	}
	if rec := doLogin(handler, ip, "spray-baru@example.test", "salah"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("spray ke-13 status %d, want 429 batas agregat IP", rec.Code)
	}
	// IP lain tidak terpengaruh.
	if rec := doLogin(handler, "203.0.113.11:1234", "spray-baru@example.test", "salah"); rec.Code != http.StatusUnauthorized {
		t.Errorf("IP lain status %d, want 401", rec.Code)
	}
}

// TestLoginRateLimit_ConcurrentAttempts: slot percobaan yang ditahan membuat
// percobaan konkuren tidak bisa melewati batas bersama-sama.
func TestLoginRateLimit_ConcurrentAttempts(t *testing.T) {
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	handler := LoginRateLimit(2, ProxyTrust{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		<-release
		w.WriteHeader(http.StatusUnauthorized)
	}))

	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			doLogin(handler, "203.0.113.10:1234", "a@example.test", "salah")
		}()
	}
	<-entered
	<-entered
	// Dua slot tertahan: percobaan ketiga langsung 429 tanpa masuk handler.
	if rec := doLogin(handler, "203.0.113.10:1234", "a@example.test", "salah"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("percobaan konkuren ke-3 status %d, want 429", rec.Code)
	}
	close(release)
	wg.Wait()
	// Setelah keduanya gagal, kuota habis.
	if rec := doLogin(handler, "203.0.113.10:1234", "a@example.test", "benar"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("setelah 2 kegagalan konkuren status %d, want 429", rec.Code)
	}
}

// TestKeyedLimiter_BoundedMapAndCleanup: map dibatasi (kunci baru berbagi
// overflow) dan entry idle yang tokennya penuh dibersihkan.
func TestKeyedLimiter_BoundedMapAndCleanup(t *testing.T) {
	limiter := newKeyedLimiter(1)
	limiter.maxEntries = 3
	now := time.Now()
	limiter.now = func() time.Time { return now }

	for _, key := range []string{"a", "b", "c"} {
		if ok, _ := limiter.allow(key); !ok {
			t.Fatalf("allow %q pertama harus lolos", key)
		}
	}
	// Map penuh dan belum idle: kunci baru berbagi overflow (satu token).
	if ok, _ := limiter.allow("d"); !ok {
		t.Fatal("allow overflow pertama harus lolos")
	}
	if ok, _ := limiter.allow("e"); ok {
		t.Error("kunci baru lain harus berbagi bucket overflow yang habis")
	}
	if len(limiter.entries) > 4 {
		t.Errorf("ukuran map = %d, want <= maxEntries+overflow", len(limiter.entries))
	}

	// Setelah idle > 2 menit token penuh lagi; cleanup mengosongkan map.
	now = now.Add(3 * time.Minute)
	limiter.cleanupLocked(now)
	if len(limiter.entries) != 0 {
		t.Errorf("setelah cleanup idle map = %d entry, want 0", len(limiter.entries))
	}
}

// TestLoginRateLimit_PanicReleasesSlot: panic handler tidak membocorkan
// slot percobaan; percobaan berikutnya tetap bisa masuk.
func TestLoginRateLimit_PanicReleasesSlot(t *testing.T) {
	calls := 0
	handler := LoginRateLimit(1, ProxyTrust{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			panic("boom")
		}
		w.WriteHeader(http.StatusOK)
	}))
	func() {
		defer func() { _ = recover() }()
		doLogin(handler, "203.0.113.10:1234", "a@example.test", "benar")
	}()
	if rec := doLogin(handler, "203.0.113.10:1234", "a@example.test", "benar"); rec.Code != http.StatusOK {
		t.Errorf("setelah panic status %d, want 200 (slot terlepas)", rec.Code)
	}
}
