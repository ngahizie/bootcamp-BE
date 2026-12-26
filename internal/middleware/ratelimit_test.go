package middleware

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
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
