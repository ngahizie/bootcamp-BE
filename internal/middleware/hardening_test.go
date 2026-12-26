package middleware

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSecurityHeaders_PresentAndHSTSOnlyProduction(t *testing.T) {
	handler := SecurityHeaders(false)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	for header, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "strict-origin-when-cross-origin",
		"Permissions-Policy":     "camera=(), microphone=(), geolocation=()",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
	if rec.Header().Get("Strict-Transport-Security") != "" {
		t.Error("HSTS tidak boleh dikirim di dev non-HTTPS")
	}

	prod := SecurityHeaders(true)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	rec = httptest.NewRecorder()
	prod.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if !strings.Contains(rec.Header().Get("Strict-Transport-Security"), "max-age=31536000") {
		t.Error("HSTS wajib ada di production")
	}
}

func TestCORS_PreflightWhitelistAndForeign(t *testing.T) {
	handler := CORS([]string{"https://vii.web.id"})(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))

	preflight := func(origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodOptions, "/api/v1/auth/login", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", "POST")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	rec := preflight("https://vii.web.id")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("preflight whitelist status = %d, want 204", rec.Code)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "https://vii.web.id" {
		t.Error("preflight whitelist wajib Allow-Origin eksplisit")
	}
	if rec.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Error("preflight whitelist wajib Allow-Credentials")
	}

	rec = preflight("https://jahat.example")
	if rec.Code != http.StatusForbidden {
		t.Errorf("preflight asing status = %d, want 403", rec.Code)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Error("preflight asing tidak boleh menerima header CORS")
	}
	if strings.Contains(rec.Body.String(), "vii.web.id") {
		t.Error("penolakan CORS tidak boleh membocorkan allowlist")
	}

	// Request aktual origin whitelist mendapat header CORS; origin asing tidak.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.Header.Set("Origin", "https://vii.web.id")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Header().Get("Access-Control-Allow-Origin") != "https://vii.web.id" {
		t.Error("request aktual whitelist wajib Allow-Origin")
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.Header.Set("Origin", "https://jahat.example")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Error("request aktual asing tidak boleh menerima Allow-Origin")
	}
}

func TestLogRedaction_SecretsNeverInOutput(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{ReplaceAttr: RedactLogAttr}))
	logger.Info("admin login failed",
		slog.String("request_id", "req-1"),
		slog.String("password", "demo12345"),
		slog.String("token", "jwt-rahasia"),
		slog.String("Cookie", "admin_session=jwt-rahasia"),
		slog.String("Authorization", "Bearer jwt-rahasia"),
		slog.String("no_wa", "6281234567890"),
		slog.String("database_url", "postgres://user:pass@host/db"),
	)
	output := buf.String()
	for _, secret := range []string{"demo12345", "jwt-rahasia", "6281234567890", "postgres://"} {
		if strings.Contains(output, secret) {
			t.Errorf("output log membocorkan %q: %s", secret, output)
		}
	}
	if !strings.Contains(output, "[REDACTED]") || !strings.Contains(output, "req-1") {
		t.Errorf("redaksi/request_id tidak sesuai: %s", output)
	}
}
