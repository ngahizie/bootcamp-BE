package router_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/service"
)

type customerSessionEnvelope struct {
	Success bool `json:"success"`
	Data    struct {
		Customer struct {
			ID string `json:"id"`
		} `json:"customer"`
	} `json:"data"`
}

type customerHistoryEnvelope struct {
	Success bool `json:"success"`
	Data    struct {
		Bookings []struct {
			KodeBooking  string  `json:"kode_booking"`
			BusinessSlug string  `json:"business_slug"`
			NamaUsaha    string  `json:"nama_usaha"`
			BookingMode  *string `json:"booking_mode"`
			JumlahTamu   *int    `json:"jumlah_tamu"`
			ExpiresAt    *string `json:"expires_at"`
			CancelReason *string `json:"cancel_reason"`
		} `json:"bookings"`
		Limit  int `json:"limit"`
		Offset int `json:"offset"`
	} `json:"data"`
}

func customerCookieFrom(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == service.CustomerSessionCookieName && cookie.Value != "" {
			return cookie
		}
	}
	t.Fatalf("cookie %s tidak terpasang; body %s", service.CustomerSessionCookieName, rec.Body.String())
	return nil
}

// TestCustomerBookingLink_EndToEnd membuktikan issue #49 lewat HTTP penuh
// dengan PostgreSQL nyata: pelanggan login -> POST /api/v1/bookings ->
// booking langsung muncul di GET /api/v1/public/customers/bookings dengan
// business_slug. Booking tamu, cookie tidak valid, dan token admin di
// cookie pelanggan tetap 201 sebagai tamu (customer_id NULL) dan tidak
// muncul di riwayat pelanggan mana pun.
func TestCustomerBookingLink_EndToEnd(t *testing.T) {
	handler, pool, adminSession, activeServiceA, _ := setupIntegrationRouter(t)
	ctx := context.Background()
	date := futureDateNotWeekday(7, time.Monday)

	// Register membalas 202 generik tanpa sesi (anti-enumerasi #63);
	// sesi dan customer_id berasal dari login berikutnya.
	rec := doRequest(t, handler, http.MethodPost, "/api/v1/public/customers/register",
		`{"nama":"Sari Pelanggan","email":"sari@example.com","telepon":"081234567890",`+
			`"kota":"Cianjur","password":"password-kuat"}`, nil, "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("register status %d body %s", rec.Code, rec.Body.String())
	}
	if cookie := rec.Header().Get("Set-Cookie"); cookie != "" {
		t.Fatalf("register tidak boleh memasang cookie sesi: %s", cookie)
	}

	rec = doRequest(t, handler, http.MethodPost, "/api/v1/public/customers/login",
		`{"identifier":"sari@example.com","password":"password-kuat"}`, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login status %d body %s", rec.Code, rec.Body.String())
	}
	var registered customerSessionEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &registered); err != nil || registered.Data.Customer.ID == "" {
		t.Fatalf("decode login: %v body %s", err, rec.Body.String())
	}
	customerID := registered.Data.Customer.ID
	customerSession := customerCookieFrom(t, rec)

	postBooking := func(cookie *http.Cookie, jam, nama, wa string) (int, publicBookingEnvelope, string) {
		t.Helper()
		body, err := json.Marshal(publicBookingPayload("usaha-a", activeServiceA, date, jam, nama, wa))
		if err != nil {
			t.Fatalf("marshal booking: %v", err)
		}
		rec := doRequest(t, handler, http.MethodPost, "/api/v1/bookings", string(body), cookie, "")
		var envelope publicBookingEnvelope
		_ = json.Unmarshal(rec.Body.Bytes(), &envelope)
		return rec.Code, envelope, rec.Body.String()
	}
	storedCustomerID := func(kodeBooking string) *string {
		t.Helper()
		var stored *string
		if err := pool.QueryRow(ctx,
			`SELECT customer_id::text FROM bookings WHERE kode_booking = $1`,
			kodeBooking).Scan(&stored); err != nil {
			t.Fatalf("baca customer_id booking %s: %v", kodeBooking, err)
		}
		return stored
	}
	history := func(cookie *http.Cookie) (customerHistoryEnvelope, string) {
		t.Helper()
		rec := doRequest(t, handler, http.MethodGet, "/api/v1/public/customers/bookings", "", cookie, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("riwayat status %d body %s", rec.Code, rec.Body.String())
		}
		var envelope customerHistoryEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("decode riwayat: %v body %s", err, rec.Body.String())
		}
		return envelope, rec.Body.String()
	}

	// Pelanggan login: customer_id tersimpan dan riwayat langsung berisi
	// booking itu lengkap dengan business_slug + field nullable.
	code, mine, body := postBooking(customerSession, "10:00", "Sari Pelanggan", "081234567890")
	if code != http.StatusCreated || mine.Data.KodeBooking == "" {
		t.Fatalf("booking pelanggan login status %d body %s", code, body)
	}
	if stored := storedCustomerID(mine.Data.KodeBooking); stored == nil || *stored != customerID {
		t.Fatalf("customer_id tersimpan = %v, want %s", stored, customerID)
	}
	envelope, historyBody := history(customerSession)
	if len(envelope.Data.Bookings) != 1 ||
		envelope.Data.Bookings[0].KodeBooking != mine.Data.KodeBooking {
		t.Fatalf("riwayat harus langsung berisi booking pelanggan: %s", historyBody)
	}
	item := envelope.Data.Bookings[0]
	if item.BusinessSlug != "usaha-a" || item.NamaUsaha != "Usaha A" {
		t.Errorf("business_slug/nama_usaha riwayat = %q/%q", item.BusinessSlug, item.NamaUsaha)
	}
	if item.BookingMode == nil || *item.BookingMode != "time_slot" ||
		item.JumlahTamu != nil || item.ExpiresAt == nil || item.CancelReason != nil {
		t.Errorf("field booking riwayat tidak sesuai: %+v", item)
	}
	for _, want := range []string{
		`"business_slug":"usaha-a"`, `"booking_mode":"time_slot"`, `"jumlah_tamu":null`,
		`"cancel_reason":null`, `"limit":20`, `"offset":0`,
	} {
		if !strings.Contains(historyBody, want) {
			t.Errorf("riwayat tidak memuat %s: %s", want, historyBody)
		}
	}

	// Tamu, cookie tidak valid, dan token admin di cookie pelanggan:
	// semuanya tetap 201 dengan customer_id NULL (bukan 401).
	guestCases := []struct {
		name   string
		cookie *http.Cookie
		jam    string
		wa     string
	}{
		{name: "tamu tanpa cookie", jam: "10:30", wa: "081298765432"},
		{
			name: "cookie tidak valid",
			cookie: &http.Cookie{
				Name: service.CustomerSessionCookieName, Value: "token-ngaco",
			},
			jam: "11:00", wa: "081298765433",
		},
		{
			name: "token admin bukan sesi pelanggan",
			cookie: &http.Cookie{
				Name: service.CustomerSessionCookieName, Value: adminSession.Value,
			},
			jam: "11:30", wa: "081298765434",
		},
	}
	for _, tc := range guestCases {
		code, guest, body := postBooking(tc.cookie, tc.jam, "Tamu Booking", tc.wa)
		if code != http.StatusCreated || guest.Data.KodeBooking == "" {
			t.Fatalf("%s: status %d body %s, want 201 tamu", tc.name, code, body)
		}
		if stored := storedCustomerID(guest.Data.KodeBooking); stored != nil {
			t.Errorf("%s: customer_id = %v, want NULL", tc.name, *stored)
		}
		envelope, historyBody = history(customerSession)
		if len(envelope.Data.Bookings) != 1 ||
			strings.Contains(historyBody, guest.Data.KodeBooking) {
			t.Errorf("%s: booking tamu bocor ke riwayat pelanggan: %s", tc.name, historyBody)
		}
	}

	// Pelanggan lain tidak melihat booking siapa pun dari skenario di atas.
	rec = doRequest(t, handler, http.MethodPost, "/api/v1/public/customers/register",
		`{"nama":"Budi Lain","email":"budi@example.com","password":"password-kuat"}`, nil, "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("register pelanggan lain status %d body %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, handler, http.MethodPost, "/api/v1/public/customers/login",
		`{"identifier":"budi@example.com","password":"password-kuat"}`, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login pelanggan lain status %d body %s", rec.Code, rec.Body.String())
	}
	otherSession := customerCookieFrom(t, rec)
	envelope, historyBody = history(otherSession)
	if len(envelope.Data.Bookings) != 0 {
		t.Errorf("riwayat pelanggan lain harus kosong: %s", historyBody)
	}
}
