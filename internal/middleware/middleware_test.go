package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ngahizie/bootcamp-be/internal/pkg/reqctx"
)

func TestRequestID_HeaderAndContext(t *testing.T) {
	var got string
	handler := RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = reqctx.RequestID(r.Context())
		w.WriteHeader(http.StatusNoContent)
	}))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	header := rec.Header().Get("X-Request-ID")
	if header == "" || len(header) != 32 {
		t.Fatalf("X-Request-ID = %q, want 32-char hex", header)
	}
	if got != header {
		t.Fatalf("context request id = %q, header = %q", got, header)
	}
}

func TestRequestLogger_LogsStructuredFields(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	handler := RequestID(RequestLogger(logger)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})))

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/bookings?no_wa=6281234567890", nil)
	handler.ServeHTTP(rec, req)

	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("log bukan JSON valid: %v (%s)", err, buf.String())
	}
	if entry["msg"] != "http_request" {
		t.Errorf("msg = %v", entry["msg"])
	}
	if entry["method"] != "POST" || entry["path"] != "/api/v1/bookings" {
		t.Errorf("method/path salah: %v/%v", entry["method"], entry["path"])
	}
	if entry["status"] != float64(http.StatusCreated) {
		t.Errorf("status = %v, want 201", entry["status"])
	}
	if entry["request_id"] == "" || entry["request_id"] != rec.Header().Get("X-Request-ID") {
		t.Errorf("request_id log = %v, header = %q", entry["request_id"], rec.Header().Get("X-Request-ID"))
	}
	if strings.Contains(buf.String(), "6281234567890") {
		t.Error("log tidak boleh memuat query string/no WA mentah")
	}
}

func TestRecovery_ReturnsGeneric500AndLogsPanic(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	handler := RequestID(Recovery(logger)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("secret internal detail")
	})))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/panic", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("response bukan JSON valid: %v", err)
	}
	if body["success"] != false {
		t.Errorf("success = %v, want false", body["success"])
	}
	errBody, _ := body["error"].(map[string]any)
	if errBody["code"] != "INTERNAL_ERROR" {
		t.Errorf("error.code = %v", errBody["code"])
	}
	if strings.Contains(rec.Body.String(), "secret internal detail") {
		t.Errorf("response membocorkan detail panic: %s", rec.Body.String())
	}
	details, _ := errBody["details"].(map[string]any)
	if details["request_id"] == "" || details["request_id"] != rec.Header().Get("X-Request-ID") {
		t.Errorf("details.request_id = %v, header = %q", details["request_id"], rec.Header().Get("X-Request-ID"))
	}
	if !strings.Contains(buf.String(), "panic recovered") || !strings.Contains(buf.String(), "stack") {
		t.Errorf("log server harus mencatat panic + stack: %s", buf.String())
	}
}

func TestRequestLogger_RedactsBookingCodeInPath(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	handler := RequestID(RequestLogger(logger)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/bookings/INV-7K4M92", nil))

	if strings.Contains(buf.String(), "INV-7K4M92") {
		t.Fatalf("access log membocorkan kode booking: %s", buf.String())
	}
	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("log bukan JSON valid: %v (%s)", err, buf.String())
	}
	if entry["path"] != "/api/v1/bookings/[REDACTED]" {
		t.Errorf("path log = %v, want /api/v1/bookings/[REDACTED]", entry["path"])
	}
}

func TestRecovery_RedactsBookingCodeInPath(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	handler := RequestID(Recovery(logger)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	})))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/bookings/INV-7K4M92", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(buf.String(), "INV-7K4M92") {
		t.Fatalf("log panic membocorkan kode booking: %s", buf.String())
	}
	if !strings.Contains(buf.String(), "/api/v1/bookings/[REDACTED]") {
		t.Errorf("log panic harus memuat path teredaksi: %s", buf.String())
	}
}
