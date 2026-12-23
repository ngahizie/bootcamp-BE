package router

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ngahizie/bootcamp-be/internal/config"
)

type pingerStub struct {
	err error
}

func (p pingerStub) Ping(context.Context) error { return p.err }

func testRouter(p pingerStub) http.Handler {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	return New(Dependencies{
		DB:     p,
		Config: config.Config{AppTimezone: "Asia/Jakarta"},
		Logger: logger,
	})
}

func TestRouter_Healthz(t *testing.T) {
	rec := httptest.NewRecorder()
	testRouter(pingerStub{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Error("X-Request-ID header wajib ada")
	}
}

func TestRouter_NotFoundEnvelope(t *testing.T) {
	rec := httptest.NewRecorder()
	testRouter(pingerStub{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tidak-ada", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	assertErrorCode(t, rec, "NOT_FOUND")
}

func TestRouter_MethodNotAllowedEnvelope(t *testing.T) {
	rec := httptest.NewRecorder()
	testRouter(pingerStub{}).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/healthz", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	assertErrorCode(t, rec, "METHOD_NOT_ALLOWED")
}

func assertErrorCode(t *testing.T, rec *httptest.ResponseRecorder, want string) {
	t.Helper()
	var body struct {
		Success bool `json:"success"`
		Error   struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v (%s)", err, rec.Body.String())
	}
	if body.Success {
		t.Error("success harus false")
	}
	if body.Error.Code != want {
		t.Errorf("error.code = %q, want %q", body.Error.Code, want)
	}
}
