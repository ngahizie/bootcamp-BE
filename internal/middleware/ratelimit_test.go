package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func rateLimitHandler(limit int, proxies []netip.Prefix) http.Handler {
	return RateLimit(limit, proxies)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
// dalam semenit ditolak 429 + Retry-After, untuk tiap nilai limit endpoint.
func TestRateLimit_PerEndpointLimits(t *testing.T) {
	for _, limit := range []int{10, 5, 60, 30} {
		handler := rateLimitHandler(limit, nil)
		for i := 1; i <= limit; i++ {
			if rec := doRateRequest(handler, "203.0.113.10:1234", ""); rec.Code != http.StatusOK {
				t.Fatalf("limit %d request %d status %d, want 200", limit, i, rec.Code)
			}
		}
		rec := doRateRequest(handler, "203.0.113.10:1234", "")
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("limit %d request ke-%d status %d, want 429", limit, limit+1, rec.Code)
		}
		if rec.Header().Get("Retry-After") == "" {
			t.Errorf("limit %d: 429 wajib menyertakan Retry-After", limit)
		}
		// IP lain tidak ikut terblokir.
		if rec := doRateRequest(handler, "203.0.113.11:1234", ""); rec.Code != http.StatusOK {
			t.Errorf("limit %d: IP lain status %d, want 200", limit, rec.Code)
		}
	}
}

// TestRateLimit_XForwardedForSpoof: tanpa TRUSTED_PROXIES, spoof
// X-Forwarded-For tidak mengubah identitas IP sehingga limit tetap kena.
func TestRateLimit_XForwardedForSpoof(t *testing.T) {
	handler := rateLimitHandler(2, nil)
	doRateRequest(handler, "203.0.113.10:1234", "")
	doRateRequest(handler, "203.0.113.10:1234", "198.51.100.99")
	if rec := doRateRequest(handler, "203.0.113.10:1234", "198.51.100.100"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("spoof XFF status %d, want 429", rec.Code)
	}
}

// TestRateLimit_TrustedProxy: di belakang proxy tepercaya, IP asli dari
// X-Forwarded-For yang dipakai, sehingga klien berbeda kuotanya terpisah.
func TestRateLimit_TrustedProxy(t *testing.T) {
	proxies := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	handler := rateLimitHandler(1, proxies)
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

// loginAttemptHandler meniru handler login: password "benar" -> 200,
// selain itu 401. Body yang diterima handler dicatat agar tes bisa
// membuktikan body diteruskan utuh oleh middleware.
func loginAttemptHandler(limit int, seenBody *string) http.Handler {
	return LoginRateLimit(limit, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if seenBody != nil {
			*seenBody = string(body)
		}
		if strings.Contains(string(body), `"password":"benar"`) {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
}

func doLoginRequest(handler http.Handler, remoteAddr, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/public/customers/login", strings.NewReader(body))
	req.RemoteAddr = remoteAddr
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestLoginRateLimit_SharedIPSeparateIdentifiers (issue #48): identifier
// berbeda dari IP yang sama punya kuota gagal sendiri-sendiri, sehingga
// tim UAT/demo di satu jaringan tidak saling memblokir.
func TestLoginRateLimit_SharedIPSeparateIdentifiers(t *testing.T) {
	handler := loginAttemptHandler(2, nil)
	const ip = "203.0.113.10:1234"
	alice := `{"identifier":"alice@example.com","password":"salah"}`
	bob := `{"identifier":"bob@example.com","password":"salah"}`
	for i := 1; i <= 2; i++ {
		if rec := doLoginRequest(handler, ip, alice); rec.Code != http.StatusUnauthorized {
			t.Fatalf("alice gagal %d status %d, want 401", i, rec.Code)
		}
	}
	// Bob dari IP yang sama tidak ikut terblokir kuota alice.
	if rec := doLoginRequest(handler, ip, bob); rec.Code != http.StatusUnauthorized {
		t.Errorf("bob status %d, want 401 (bukan 429)", rec.Code)
	}
	// Percobaan gagal alice berikutnya tetap dibatasi.
	rec := doLoginRequest(handler, ip, alice)
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("alice gagal ke-3 status %d, want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("429 wajib menyertakan Retry-After")
	}
	// Identifier yang sama dari IP lain kuotanya terpisah.
	if rec := doLoginRequest(handler, "203.0.113.11:1234", alice); rec.Code != http.StatusUnauthorized {
		t.Errorf("alice IP lain status %d, want 401", rec.Code)
	}
}

// TestLoginRateLimit_SuccessResetsCounter (issue #48): login sukses tidak
// menghabiskan kuota brute-force dan me-reset hitungan gagal sebelumnya.
func TestLoginRateLimit_SuccessResetsCounter(t *testing.T) {
	handler := loginAttemptHandler(2, nil)
	const ip = "203.0.113.10:1234"
	wrong := `{"identifier":"alice@example.com","password":"salah"}`
	right := `{"identifier":"alice@example.com","password":"benar"}`
	// Login benar berulang tidak pernah kena 429.
	for i := 1; i <= 5; i++ {
		if rec := doLoginRequest(handler, ip, right); rec.Code != http.StatusOK {
			t.Fatalf("login benar %d status %d, want 200", i, rec.Code)
		}
	}
	// Gagal, lalu sukses me-reset: dua gagal berikutnya masih 401,
	// gagal ketiga baru 429.
	sequence := []struct {
		body string
		want int
	}{
		{wrong, http.StatusUnauthorized},
		{right, http.StatusOK},
		{wrong, http.StatusUnauthorized},
		{wrong, http.StatusUnauthorized},
		{wrong, http.StatusTooManyRequests},
	}
	for i, step := range sequence {
		if rec := doLoginRequest(handler, ip, step.body); rec.Code != step.want {
			t.Errorf("langkah %d status %d, want %d", i+1, rec.Code, step.want)
		}
	}
}

// TestLoginRateLimit_IdentifierNormalization: varian penulisan identifier
// yang sama (huruf besar/spasi email, 08xx vs +62xx telepon, field email
// admin) berbagi bucket yang sama agar normalisasi tidak bisa dipakai
// mengakali limit.
func TestLoginRateLimit_IdentifierNormalization(t *testing.T) {
	handler := loginAttemptHandler(1, nil)
	const ip = "203.0.113.10:1234"
	if rec := doLoginRequest(handler, ip, `{"identifier":" Alice@Example.com ","password":"salah"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("alice varian 1 status %d, want 401", rec.Code)
	}
	if rec := doLoginRequest(handler, ip, `{"email":"alice@example.com","password":"salah"}`); rec.Code != http.StatusTooManyRequests {
		t.Errorf("alice varian email status %d, want 429", rec.Code)
	}
	if rec := doLoginRequest(handler, ip, `{"identifier":"0812-3456-7890","password":"salah"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("telepon 08xx status %d, want 401", rec.Code)
	}
	if rec := doLoginRequest(handler, ip, `{"identifier":"+62 812 3456 7890","password":"salah"}`); rec.Code != http.StatusTooManyRequests {
		t.Errorf("telepon +62xx status %d, want 429", rec.Code)
	}
}

// TestLoginRateLimit_BodyRestoredAndFallback: handler menerima body utuh,
// dan request tanpa identifier terbaca tetap dibatasi per IP.
func TestLoginRateLimit_BodyRestoredAndFallback(t *testing.T) {
	var seen string
	handler := loginAttemptHandler(1, &seen)
	const ip = "203.0.113.10:1234"
	body := `{"identifier":"alice@example.com","password":"benar"}`
	if rec := doLoginRequest(handler, ip, body); rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	if seen != body {
		t.Errorf("body handler %q, want utuh %q", seen, body)
	}
	// JSON rusak: kunci fallback per IP, gagal kedua kena 429.
	if rec := doLoginRequest(handler, ip, `bukan json`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("body rusak status %d, want 401", rec.Code)
	}
	if rec := doLoginRequest(handler, ip, `{"password":"salah"}`); rec.Code != http.StatusTooManyRequests {
		t.Errorf("tanpa identifier status %d, want 429", rec.Code)
	}
}
