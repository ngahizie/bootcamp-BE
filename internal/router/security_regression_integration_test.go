package router_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/service"
)

// TestSecurityRegression_AdminEndpointsTenantIsolation melengkapi tes IDOR
// yang sudah ada (PUT/toggle layanan tenant lain, PATCH booking tenant
// lain, walk-in layanan tenant lain, PATCH status tidak menyentuh tenant
// lain) dengan endpoint admin yang belum tercakup: GET business/services/
// bookings hanya memuat tenant sendiri, PUT business tidak mengubah tenant
// lain, dan POST services selalu terikat tenant dari JWT (docs/security.md
// §9.2, OWASP A01).
func TestSecurityRegression_AdminEndpointsTenantIsolation(t *testing.T) {
	handler, pool, session, activeServiceA, serviceB := setupIntegrationRouter(t)
	ctx := context.Background()
	date := futureDateNotWeekday(7, time.Monday)

	var businessA, businessB string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM businesses WHERE slug='usaha-a'`).Scan(&businessA); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT id::text FROM businesses WHERE slug='usaha-b'`).Scan(&businessB); err != nil {
		t.Fatal(err)
	}
	var bookingB string
	if err := pool.QueryRow(ctx, `
		INSERT INTO bookings (business_id, service_id, kode_booking, nama_pelanggan,
			tanggal, jam_mulai, jam_selesai, status, sumber)
		VALUES ($1, $2, 'INV-TENANTB', 'Tamu Tenant B', $3::date, '10:00', '10:30', 'menunggu', 'walk_in')
		RETURNING id::text`, businessB, serviceB, date).Scan(&bookingB); err != nil {
		t.Fatal(err)
	}

	// GET /admin/business: hanya usaha A.
	rec := doRequest(t, handler, http.MethodGet, "/api/v1/admin/business", "", session, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"slug":"usaha-a"`) ||
		strings.Contains(rec.Body.String(), "usaha-b") || strings.Contains(rec.Body.String(), businessB) {
		t.Errorf("GET admin business bocor tenant lain: status %d body %s", rec.Code, rec.Body.String())
	}

	// GET /admin/services: layanan B tidak tampil.
	rec = doRequest(t, handler, http.MethodGet, "/api/v1/admin/services", "", session, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Potong Rambut") ||
		strings.Contains(rec.Body.String(), "Layanan B") || strings.Contains(rec.Body.String(), serviceB) {
		t.Errorf("GET admin services bocor tenant lain: status %d body %s", rec.Code, rec.Body.String())
	}

	// GET /admin/bookings: booking B tidak tampil di antrean A.
	rec = doRequest(t, handler, http.MethodGet, "/api/v1/admin/bookings?date="+date, "", session, "")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), bookingB) ||
		strings.Contains(rec.Body.String(), "Tamu Tenant B") {
		t.Errorf("GET admin bookings bocor tenant lain: status %d body %s", rec.Code, rec.Body.String())
	}

	// PUT /admin/business hanya mengubah A; nama B di DB tetap.
	rec = doRequest(t, handler, http.MethodPut, "/api/v1/admin/business",
		marshalPayload(t, validBusinessPayload()), session, testOrigin)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT admin business status %d body %s", rec.Code, rec.Body.String())
	}
	var namaB string
	if err := pool.QueryRow(ctx, `SELECT nama_usaha FROM businesses WHERE id=$1`, businessB).Scan(&namaB); err != nil {
		t.Fatal(err)
	}
	if namaB != "Usaha B" {
		t.Errorf("PUT business admin A mengubah tenant B menjadi %q", namaB)
	}

	// Admin tenant B (admin kedua): melihat usahanya sendiri dan tidak bisa
	// mengubah layanan tenant A.
	hash, err := service.HashPassword("demo12345")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO users (business_id, email, password_hash) VALUES ($1, 'owner@usaha-b.test', $2)`,
		businessB, hash); err != nil {
		t.Fatal(err)
	}
	rec = doRequest(t, handler, http.MethodPost, "/api/v1/auth/login",
		`{"email":"owner@usaha-b.test","password":"demo12345"}`, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login admin B status %d body %s", rec.Code, rec.Body.String())
	}
	var sessionB *http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == service.SessionCookieName {
			sessionB = cookie
		}
	}
	if sessionB == nil {
		t.Fatal("cookie sesi admin B tidak terpasang")
	}
	rec = doRequest(t, handler, http.MethodGet, "/api/v1/admin/business", "", sessionB, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"slug":"usaha-b"`) ||
		strings.Contains(rec.Body.String(), "usaha-a") {
		t.Errorf("GET admin business B bocor tenant lain: status %d body %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, handler, http.MethodGet, "/api/v1/admin/bookings?date="+date, "", sessionB, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), bookingB) {
		t.Errorf("antrean B harus memuat booking B sendiri: status %d body %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, handler, http.MethodPut, "/api/v1/admin/services/"+activeServiceA,
		`{"nama_layanan":"Dibajak B","harga":1,"durasi_menit":15,"is_active":false}`, sessionB, testOrigin)
	if rec.Code != http.StatusNotFound {
		t.Errorf("admin B mengubah layanan A status %d, want 404", rec.Code)
	}

	// POST /admin/services: layanan baru terikat tenant A dari JWT, bukan B.
	rec = doRequest(t, handler, http.MethodPost, "/api/v1/admin/services",
		`{"nama_layanan":"Layanan Baru A","harga":1000,"durasi_menit":15}`, session, testOrigin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST admin services status %d body %s", rec.Code, rec.Body.String())
	}
	var ownerID string
	if err := pool.QueryRow(ctx,
		`SELECT business_id::text FROM services WHERE nama_layanan='Layanan Baru A'`).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if ownerID != businessA {
		t.Errorf("layanan baru milik %s, want tenant A %s", ownerID, businessA)
	}
}

// TestSecurityRegression_MaliciousInputStoredSafely membuktikan payload
// SQLi/XSS pada field bebas tersimpan literal lewat parameterized query,
// tidak merusak tabel, tidak bocor sebagai markup mentah di JSON, dan tidak
// menjadi error 500 (docs/security.md §9.3, OWASP A05).
func TestSecurityRegression_MaliciousInputStoredSafely(t *testing.T) {
	handler, pool, session, activeServiceA, _ := setupIntegrationRouter(t)
	ctx := context.Background()
	date := futureDateNotWeekday(7, time.Monday)

	nama := "Budi ' OR 1=1-- <script>alert(1)</script>"
	catatan := "x'); DROP TABLE bookings;-- <img src=x onerror=alert(1)>"
	payload := publicBookingPayload("usaha-a", activeServiceA, date, "10:00", nama, "081234567890")
	payload["catatan"] = catatan
	rec, envelope := postPublicBooking(t, handler, payload)
	if rec.Code != http.StatusCreated {
		t.Fatalf("booking payload jahat status %d body %s, want 201 tersimpan aman", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "<script>") || strings.Contains(body, "6281234567890") {
		t.Errorf("response booking memuat markup mentah/WA penuh: %s", body)
	}

	var dbNama, dbCatatan string
	if err := pool.QueryRow(ctx,
		`SELECT nama_pelanggan, catatan FROM bookings WHERE kode_booking=$1`,
		envelope.Data.KodeBooking).Scan(&dbNama, &dbCatatan); err != nil {
		t.Fatalf("tabel bookings rusak setelah payload DROP: %v", err)
	}
	if dbNama != nama || dbCatatan != catatan {
		t.Errorf("payload tidak tersimpan literal: nama=%q catatan=%q", dbNama, dbCatatan)
	}

	// Tiket publik untuk booking itu: WA termasking, markup ter-escape JSON.
	rec = doRequest(t, handler, http.MethodGet, "/api/v1/bookings/"+envelope.Data.KodeBooking, "", nil, "")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "<script>") ||
		strings.Contains(rec.Body.String(), "6281234567890") ||
		!strings.Contains(rec.Body.String(), "0812-****-7890") {
		t.Errorf("tiket payload jahat status %d body %s", rec.Code, rec.Body.String())
	}

	// Nama layanan admin berisi payload yang sama juga aman.
	rec = doRequest(t, handler, http.MethodPost, "/api/v1/admin/services",
		`{"nama_layanan":"<script>alert(1)</script>' OR 1=1--","harga":1000,"durasi_menit":15}`,
		session, testOrigin)
	if rec.Code != http.StatusCreated || strings.Contains(rec.Body.String(), "<script>") {
		t.Errorf("create layanan payload jahat status %d body %s", rec.Code, rec.Body.String())
	}
	var total int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM services`).Scan(&total); err != nil || total == 0 {
		t.Errorf("tabel services rusak setelah payload: count=%d err=%v", total, err)
	}
}
