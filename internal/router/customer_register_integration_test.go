package router_test

import (
	"net/http"
	"strings"
	"testing"
)

// TestCustomerRegisterAntiEnumeration_EndToEnd adalah regresi issue #63
// (pentest P15-08) lewat HTTP penuh + PostgreSQL nyata: pendaftaran baru,
// email terdaftar, telepon terdaftar, dan keduanya terdaftar membalas
// status dan body yang persis sama tanpa cookie sesi, sehingga register
// tidak bisa dipakai menguji keberadaan identifier. Format salah tetap
// 400 eksplisit, dan akun existing tidak ditimpa percobaan duplikat.
func TestCustomerRegisterAntiEnumeration_EndToEnd(t *testing.T) {
	handler, _, _, _, _ := setupIntegrationRouter(t)
	const registerPath = "/api/v1/public/customers/register"

	cases := []struct{ name, body string }{
		{"data baru", `{"nama":"Sari","email":"sari@example.com","telepon":"081234567890","kota":"Cianjur","password":"password-kuat"}`},
		{"email terdaftar", `{"nama":"Penyusup","email":"SARI@example.com","telepon":"081200000001","password":"password-penyusup"}`},
		{"telepon terdaftar", `{"nama":"Penyusup","email":"baru@example.com","telepon":"+6281234567890","password":"password-penyusup"}`},
		{"keduanya terdaftar", `{"nama":"Penyusup","email":"sari@example.com","telepon":"6281234567890","password":"password-penyusup"}`},
	}
	var wantBody string
	for _, tc := range cases {
		rec := doRequest(t, handler, http.MethodPost, registerPath, tc.body, nil, "")
		if rec.Code != http.StatusAccepted {
			t.Fatalf("%s: status %d body %s, want 202", tc.name, rec.Code, rec.Body.String())
		}
		if cookie := rec.Header().Get("Set-Cookie"); cookie != "" {
			t.Fatalf("%s: register memasang cookie sesi: %s", tc.name, cookie)
		}
		if wantBody == "" {
			wantBody = rec.Body.String()
		} else if rec.Body.String() != wantBody {
			t.Fatalf("%s: body %q berbeda dari pendaftaran baru %q",
				tc.name, rec.Body.String(), wantBody)
		}
	}

	// Format salah tetap jelas per field, bukan generik.
	rec := doRequest(t, handler, http.MethodPost, registerPath,
		`{"nama":"Sari","email":"bukan-email","telepon":"12345","password":"pendek"}`, nil, "")
	if rec.Code != http.StatusBadRequest ||
		!strings.Contains(rec.Body.String(), `"code":"VALIDATION_ERROR"`) ||
		!strings.Contains(rec.Body.String(), `"email":`) ||
		!strings.Contains(rec.Body.String(), `"telepon":`) ||
		!strings.Contains(rec.Body.String(), `"password":`) {
		t.Fatalf("validasi: status %d body %s", rec.Code, rec.Body.String())
	}

	// Pemilik asli tetap bisa login; kredensial percobaan duplikat tidak.
	rec = doRequest(t, handler, http.MethodPost, "/api/v1/public/customers/login",
		`{"identifier":"sari@example.com","password":"password-kuat"}`, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login pemilik: status %d body %s", rec.Code, rec.Body.String())
	}
	for _, identifier := range []string{"sari@example.com", "baru@example.com", "081200000001"} {
		rec = doRequest(t, handler, http.MethodPost, "/api/v1/public/customers/login",
			`{"identifier":"`+identifier+`","password":"password-penyusup"}`, nil, "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("login penyusup %s: status %d body %s", identifier, rec.Code, rec.Body.String())
		}
	}
}
