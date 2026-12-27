package redact

import "testing"

func TestPath(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"/api/v1/bookings/INV-7K4M92", "/api/v1/bookings/[REDACTED]"},
		{"/api/v1/bookings/INV-7K4M92/", "/api/v1/bookings/[REDACTED]/"},
		{"/api/v1/bookings/INV-7K4M92/extra", "/api/v1/bookings/[REDACTED]/extra"},
		// Segmen setelah /api/v1/bookings/ selalu dianggap kode walau formatnya salah.
		{"/api/v1/bookings/bukan-kode", "/api/v1/bookings/[REDACTED]"},
		{"/api/v1/bookings/inv-7k4m92", "/api/v1/bookings/[REDACTED]"},
		{"/INV-2AAAAB", "/[REDACTED]"},
		// Rute lain tidak berubah.
		{"/api/v1/bookings", "/api/v1/bookings"},
		{"/api/v1/bookings/", "/api/v1/bookings/"},
		{"/api/v1/businesses/usaha-a", "/api/v1/businesses/usaha-a"},
		{"/api/v1/admin/bookings/33333333-3333-3333-3333-333333333333/status",
			"/api/v1/admin/bookings/33333333-3333-3333-3333-333333333333/status"},
		{"/healthz", "/healthz"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := Path(tc.path); got != tc.want {
			t.Errorf("Path(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}
