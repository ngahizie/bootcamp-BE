package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type decodeTarget struct {
	Email string `json:"email"`
}

func decodeRequest(body, contentType string) (*httptest.ResponseRecorder, error) {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	var target decodeTarget
	err := decodeJSON(rec, req, &target)
	return rec, err
}

func TestDecodeJSON_Strict(t *testing.T) {
	if _, err := decodeRequest(`{"email":"a@b.test"}`, "application/json; charset=utf-8"); err != nil {
		t.Errorf("body valid harus lolos: %v", err)
	}
	cases := []struct {
		name        string
		body        string
		contentType string
	}{
		{"field tidak dikenal", `{"email":"a@b.test","business_id":"x"}`, "application/json"},
		{"trailing data", `{"email":"a@b.test"} {"email":"c@d.test"}`, "application/json"},
		{"tipe salah", `{"email":123}`, "application/json"},
		{"bukan json", `halo`, "application/json"},
		{"content type salah", `{"email":"a@b.test"}`, "text/plain"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decodeRequest(tc.body, tc.contentType); err == nil {
				t.Error("body tidak valid harus ditolak")
			}
		})
	}
}

func TestDecodeJSON_BodyTooLarge(t *testing.T) {
	big := `{"email":"` + strings.Repeat("a", 1<<20) + `"}`
	_, err := decodeRequest(big, "application/json")
	if err == nil {
		t.Fatal("body > 1 MB harus ditolak")
	}
	rec := httptest.NewRecorder()
	writeDecodeError(rec, err)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413", rec.Code)
	}
}

// Pentest #15 (issue #60): NUL literal maupun escape JSON ditolak.
func TestDecodeJSON_RejectsNUL(t *testing.T) {
	for _, body := range []string{
		"{\"email\":\"a@b.test\\u0000\"}",
		"{\"email\":\"a@b.test\x00\"}",
	} {
		if _, err := decodeRequest(body, "application/json"); err == nil {
			t.Errorf("body mengandung NUL harus ditolak: %q", body)
		}
	}
}
