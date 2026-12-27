package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCSRFOrigin_LoopbackException(t *testing.T) {
	handler := CSRFOrigin([]string{"https://vii.web.id", "http://localhost:5173"})(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }),
	)
	cases := []struct {
		origin string
		want   int
	}{
		{"http://localhost:5173", http.StatusOK},
		{"http://localhost:3000", http.StatusOK}, // port berapa pun
		{"http://127.0.0.1:5173", http.StatusOK},
		{"http://[::1]:5173", http.StatusOK},
		{"https://vii.web.id", http.StatusOK},
		{"https://jahat.example", http.StatusForbidden},
		{"http://evil.example", http.StatusForbidden},
		{"http://sub.localhost:5173", http.StatusForbidden},
		{"", http.StatusForbidden},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/public/customers/me", nil)
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("Origin %q: status = %d, want %d", tc.origin, rec.Code, tc.want)
		}
	}
}

func TestCSRFOrigin_LoopbackNeedsOptIn(t *testing.T) {
	// Tanpa origin loopback di allowlist, localhost tetap ditolak.
	handler := CSRFOrigin([]string{"https://vii.web.id"})(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }),
	)
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/public/customers/me", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403 tanpa opt-in loopback", rec.Code)
	}
}

func TestCORS_LoopbackException(t *testing.T) {
	handler := CORS([]string{"https://vii.web.id", "http://localhost:5173"})(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }),
	)
	req := httptest.NewRequest(http.MethodOptions, "/api/v1/public/customers/me", nil)
	req.Header.Set("Origin", "http://127.0.0.1:3000")
	req.Header.Set("Access-Control-Request-Method", http.MethodPatch)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("preflight loopback: status = %d, want 204", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://127.0.0.1:3000" {
		t.Errorf("Allow-Origin = %q", got)
	}

	req = httptest.NewRequest(http.MethodOptions, "/api/v1/public/customers/me", nil)
	req.Header.Set("Origin", "http://evil.example")
	req.Header.Set("Access-Control-Request-Method", http.MethodPatch)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("preflight asing: status = %d, want 403", rec.Code)
	}
}
