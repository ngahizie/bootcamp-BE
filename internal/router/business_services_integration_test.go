package router_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ngahizie/bootcamp-be/internal/config"
	"github.com/ngahizie/bootcamp-be/internal/router"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

const testOrigin = "http://localhost:5173"

// setupIntegrationRouter menyiapkan PostgreSQL nyata (schema sementara),
// dua tenant, satu admin tenant A, lalu mengembalikan router dan cookie sesi.
func setupIntegrationRouter(t *testing.T) (http.Handler, *pgxpool.Pool, *http.Cookie, string, string) {
	t.Helper()
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("test_router_%d", time.Now().UnixNano())
	poolCfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	poolCfg.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		t.Fatalf("create pool: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	migrations, err := filepath.Glob("../../migrations/*.up.sql")
	if err != nil || len(migrations) == 0 {
		t.Fatalf("glob migrations: %v", err)
	}
	sort.Strings(migrations)
	for _, path := range migrations {
		migration, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read migration %s: %v", path, err)
		}
		if _, err := pool.Exec(ctx, string(migration)); err != nil {
			t.Fatalf("run migration %s: %v", path, err)
		}
	}

	insert := func(query string, args ...any) string {
		var id string
		if err := pool.QueryRow(ctx, query, args...).Scan(&id); err != nil {
			t.Fatalf("seed %q: %v", query, err)
		}
		return id
	}
	businessA := insert(`INSERT INTO businesses (slug, nama_usaha, alamat, no_wa, jam_buka, jam_tutup,
		jam_istirahat_mulai, jam_istirahat_selesai)
		VALUES ('usaha-a', 'Usaha A', 'Jl. A', '6281234567890', '09:00', '20:00', '12:00', '13:00')
		RETURNING id::text`)
	businessB := insert(`INSERT INTO businesses (slug, nama_usaha, alamat, no_wa, jam_buka, jam_tutup)
		VALUES ('usaha-b', 'Usaha B', 'Jl. B', '6281234567891', '09:00', '20:00') RETURNING id::text`)
	activeServiceA := insert(`INSERT INTO services (business_id, nama_layanan, harga, durasi_menit, is_active)
		VALUES ($1, 'Potong Rambut', 35000, 30, true) RETURNING id::text`, businessA)
	insert(`INSERT INTO services (business_id, nama_layanan, harga, durasi_menit, is_active)
		VALUES ($1, 'Layanan Nonaktif', 10000, 15, false) RETURNING id::text`, businessA)
	serviceB := insert(`INSERT INTO services (business_id, nama_layanan, harga, durasi_menit, is_active)
		VALUES ($1, 'Layanan B', 20000, 30, true) RETURNING id::text`, businessB)
	if _, err := pool.Exec(ctx,
		`INSERT INTO business_weekly_holidays (business_id, weekday) VALUES ($1, 1)`, businessA); err != nil {
		t.Fatalf("seed holiday: %v", err)
	}
	hash, err := service.HashPassword("demo12345")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	insert(`INSERT INTO users (business_id, email, password_hash)
		VALUES ($1, 'owner@usaha-a.test', $2) RETURNING id::text`, businessA, hash)
	_ = businessB

	handler := router.New(router.Dependencies{
		DB:   pool,
		Pool: pool,
		Config: config.Config{
			AppTimezone:          "Asia/Jakarta",
			JWTSecret:            "integration-secret-yang-lebih-dari-32-byte",
			JWTExpiresHours:      24,
			CookieSameSite:       "Lax",
			CORSAllowedOrigins:   []string{testOrigin},
			RateLimitLoginPerMin: 100,
		},
		Logger: slog.New(slog.NewJSONHandler(io.Discard, nil)),
	})

	rec := doRequest(t, handler, http.MethodPost, "/api/v1/auth/login",
		`{"email":"owner@usaha-a.test","password":"demo12345"}`, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login status %d body %s", rec.Code, rec.Body.String())
	}
	var session *http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == service.SessionCookieName {
			session = cookie
		}
	}
	if session == nil {
		t.Fatal("cookie sesi tidak terpasang setelah login")
	}
	return handler, pool, session, activeServiceA, serviceB
}

func doRequest(t *testing.T, handler http.Handler, method, path, body string, cookie *http.Cookie, origin string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func validBusinessPayload() map[string]any {
	return map[string]any{
		"nama_usaha": "Usaha A Baru", "deskripsi": "Deskripsi baru.",
		"alamat": "Jl. A Baru", "link_gmaps": nil, "no_wa": "0812-9999-8888",
		"jam_buka": "08:00", "jam_tutup": "21:00",
		"jam_istirahat_mulai": nil, "jam_istirahat_selesai": nil,
		"hari_libur_rutin": []int{0}, "tanggal_libur_khusus": []string{"2027-01-01"},
		"enable_staff_selection": false,
	}
}

func marshalPayload(t *testing.T, payload map[string]any) string {
	t.Helper()
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return string(encoded)
}

// TestBusinessServicesEndpoints_EndToEnd membuktikan issue #5 dan #6 lewat
// HTTP penuh: profil publik, auth/CSRF, validasi, CRUD layanan, dan IDOR.
func TestBusinessServicesEndpoints_EndToEnd(t *testing.T) {
	handler, pool, session, activeServiceA, serviceB := setupIntegrationRouter(t)
	ctx := context.Background()

	// Publik: hanya layanan aktif; slug asing 404.
	rec := doRequest(t, handler, http.MethodGet, "/api/v1/businesses/usaha-a", "", nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Potong Rambut") ||
		strings.Contains(rec.Body.String(), "Layanan Nonaktif") {
		t.Fatalf("profil publik status %d body %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, handler, http.MethodGet, "/api/v1/businesses/tidak-ada", "", nil, "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("slug asing status %d, want 404", rec.Code)
	}

	// Admin tanpa cookie 401; mutasi Origin asing 403.
	rec = doRequest(t, handler, http.MethodGet, "/api/v1/admin/business", "", nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("admin tanpa cookie status %d, want 401", rec.Code)
	}
	validBody := marshalPayload(t, validBusinessPayload())
	rec = doRequest(t, handler, http.MethodPut, "/api/v1/admin/business", validBody, session, "https://evil.example.com")
	if rec.Code != http.StatusForbidden {
		t.Errorf("mutasi origin asing status %d, want 403", rec.Code)
	}
	rec = doRequest(t, handler, http.MethodPost, "/api/v1/admin/services",
		`{"nama_layanan":"X","harga":1000,"durasi_menit":15}`, nil, testOrigin)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("create tanpa cookie status %d, want 401", rec.Code)
	}

	// PUT pengaturan valid: libur lama terganti, WA ternormalisasi, istirahat null.
	rec = doRequest(t, handler, http.MethodPut, "/api/v1/admin/business", validBody, session, testOrigin)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT business status %d body %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, handler, http.MethodGet, "/api/v1/businesses/usaha-a", "", nil, "")
	body := rec.Body.String()
	for _, want := range []string{`"nama_usaha":"Usaha A Baru"`, `"no_wa":"6281299998888"`,
		`"jam_buka":"08:00"`, `"jam_istirahat_mulai":null`, `"hari_libur_rutin":[0]`,
		`"tanggal_libur_khusus":["2027-01-01"]`} {
		if !strings.Contains(body, want) {
			t.Errorf("profil setelah PUT tidak memuat %s: %s", want, body)
		}
	}

	// PUT tidak valid: semua harus 400 VALIDATION_ERROR.
	invalidPayloads := map[string]func(map[string]any){
		"jam tutup <= buka":   func(p map[string]any) { p["jam_tutup"] = "08:00" },
		"istirahat separuh":   func(p map[string]any) { p["jam_istirahat_mulai"] = "12:00" },
		"link javascript":     func(p map[string]any) { p["link_gmaps"] = "javascript:alert(1)" },
		"link host asing":     func(p map[string]any) { p["link_gmaps"] = "https://evil.example.com/" },
		"wa invalid":          func(p map[string]any) { p["no_wa"] = "0812" },
		"weekday 7":           func(p map[string]any) { p["hari_libur_rutin"] = []int{7} },
		"weekday duplikat":    func(p map[string]any) { p["hari_libur_rutin"] = []int{1, 1} },
		"tanggal invalid":     func(p map[string]any) { p["tanggal_libur_khusus"] = []string{"2027-02-30"} },
		"field tidak dikenal": func(p map[string]any) { p["business_id"] = "tenant-lain" },
		"staff true":          func(p map[string]any) { p["enable_staff_selection"] = true },
	}
	for name, mutate := range invalidPayloads {
		payload := validBusinessPayload()
		mutate(payload)
		rec = doRequest(t, handler, http.MethodPut, "/api/v1/admin/business",
			marshalPayload(t, payload), session, testOrigin)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "VALIDATION_ERROR") {
			t.Errorf("PUT %s status %d body %s, want 400 VALIDATION_ERROR", name, rec.Code, rec.Body.String())
		}
	}

	// Layanan admin: list menyertakan nonaktif, create 201, validasi 400.
	rec = doRequest(t, handler, http.MethodGet, "/api/v1/admin/services", "", session, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Layanan Nonaktif") {
		t.Fatalf("list admin status %d body %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, handler, http.MethodPost, "/api/v1/admin/services",
		`{"nama_layanan":"Creambath","harga":75000,"durasi_menit":45}`, session, testOrigin)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"is_active":true`) {
		t.Fatalf("create layanan status %d body %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Data struct {
			Service struct {
				ID string `json:"id"`
			} `json:"service"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.Data.Service.ID == "" {
		t.Fatalf("decode create: %v body %s", err, rec.Body.String())
	}
	for _, invalid := range []string{
		`{"nama_layanan":"X","harga":1000.5,"durasi_menit":15}`,
		`{"nama_layanan":"X","harga":"1000","durasi_menit":15}`,
		`{"nama_layanan":" ","harga":1000,"durasi_menit":15}`,
		`{"nama_layanan":"X","harga":-1,"durasi_menit":15}`,
		`{"nama_layanan":"X","harga":1000,"durasi_menit":3}`,
		`{"nama_layanan":"X","harga":1000,"durasi_menit":457}`,
	} {
		rec = doRequest(t, handler, http.MethodPost, "/api/v1/admin/services", invalid, session, testOrigin)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("create invalid %s status %d, want 400", invalid, rec.Code)
		}
	}

	// Update penuh layanan sendiri 200; tanpa is_active 400.
	createdID := created.Data.Service.ID
	rec = doRequest(t, handler, http.MethodPut, "/api/v1/admin/services/"+createdID,
		`{"nama_layanan":"Creambath Premium","harga":80000,"durasi_menit":45,"is_active":true}`, session, testOrigin)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Creambath Premium") {
		t.Fatalf("update layanan status %d body %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, handler, http.MethodPut, "/api/v1/admin/services/"+createdID,
		`{"nama_layanan":"Creambath","harga":80000,"durasi_menit":45}`, session, testOrigin)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("update tanpa is_active status %d, want 400", rec.Code)
	}

	// IDOR: layanan tenant B tidak bisa diubah/di-toggle admin A dan tidak berubah.
	rec = doRequest(t, handler, http.MethodPut, "/api/v1/admin/services/"+serviceB,
		`{"nama_layanan":"Dibajak","harga":1,"durasi_menit":15,"is_active":false}`, session, testOrigin)
	if rec.Code != http.StatusNotFound {
		t.Errorf("update lintas tenant status %d, want 404", rec.Code)
	}
	rec = doRequest(t, handler, http.MethodPatch, "/api/v1/admin/services/"+serviceB+"/toggle", "", session, testOrigin)
	if rec.Code != http.StatusNotFound {
		t.Errorf("toggle lintas tenant status %d, want 404", rec.Code)
	}
	var nameB string
	var activeB bool
	if err := pool.QueryRow(ctx,
		`SELECT nama_layanan, is_active FROM services WHERE id = $1`, serviceB).Scan(&nameB, &activeB); err != nil {
		t.Fatalf("cek layanan B: %v", err)
	}
	if nameB != "Layanan B" || !activeB {
		t.Errorf("layanan B berubah oleh tenant A: %q aktif=%v", nameB, activeB)
	}
	// ID rusak juga 404 seragam; DELETE tidak ada (405).
	rec = doRequest(t, handler, http.MethodPatch, "/api/v1/admin/services/bukan-uuid/toggle", "", session, testOrigin)
	if rec.Code != http.StatusNotFound {
		t.Errorf("toggle ID rusak status %d, want 404", rec.Code)
	}
	rec = doRequest(t, handler, http.MethodDelete, "/api/v1/admin/services/"+createdID, "", session, testOrigin)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("DELETE layanan status %d, want 405", rec.Code)
	}

	// Toggle layanan aktif A: hilang dari profil publik.
	rec = doRequest(t, handler, http.MethodPatch, "/api/v1/admin/services/"+activeServiceA+"/toggle", "", session, testOrigin)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"is_active":false`) {
		t.Fatalf("toggle status %d body %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, handler, http.MethodGet, "/api/v1/businesses/usaha-a", "", nil, "")
	if strings.Contains(rec.Body.String(), "Potong Rambut") {
		t.Errorf("layanan nonaktif masih tampil publik: %s", rec.Body.String())
	}
}
