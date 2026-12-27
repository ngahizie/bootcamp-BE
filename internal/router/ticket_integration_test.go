package router_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ngahizie/bootcamp-be/internal/config"
	"github.com/ngahizie/bootcamp-be/internal/router"
)

type ticketEnvelope struct {
	Success bool `json:"success"`
	Data    struct {
		KodeBooking       string  `json:"kode_booking"`
		Status            string  `json:"status"`
		Sumber            string  `json:"sumber"`
		Tanggal           string  `json:"tanggal"`
		JamMulai          string  `json:"jam_mulai"`
		JamSelesai        string  `json:"jam_selesai"`
		EstimasiAntreanKe *int    `json:"estimasi_antrean_ke"`
		NamaPelanggan     string  `json:"nama_pelanggan"`
		NoWAMasked        *string `json:"no_wa_masked"`
		Catatan           *string `json:"catatan"`
		Service           struct {
			ID          string `json:"id"`
			NamaLayanan string `json:"nama_layanan"`
			Harga       int64  `json:"harga"`
			DurasiMenit int    `json:"durasi_menit"`
		} `json:"service"`
		Business struct {
			Slug      string  `json:"slug"`
			NamaUsaha string  `json:"nama_usaha"`
			Alamat    string  `json:"alamat"`
			LinkGmaps *string `json:"link_gmaps"`
		} `json:"business"`
	} `json:"data"`
	Error struct {
		Code    string         `json:"code"`
		Details map[string]any `json:"details"`
	} `json:"error"`
}

// ticketBookingSeed adalah data mentah satu baris bookings untuk tes tiket.
// createdAt diisi eksplisit agar urutan tie-break deterministik; id kosong
// memakai gen_random_uuid().
type ticketBookingSeed struct {
	ID         string
	Kode       string
	BusinessID string
	ServiceID  string
	Nama       string
	NoWA       *string
	Catatan    *string
	Date       string
	JamMulai   string
	JamSelesai string
	Status     string
	Sumber     string
	CreatedAt  time.Time
}

func seedTicketBooking(t *testing.T, pool *pgxpool.Pool, seed ticketBookingSeed) {
	t.Helper()
	var id *string
	if seed.ID != "" {
		id = &seed.ID
	}
	if seed.Status == "" {
		seed.Status = "menunggu"
	}
	if seed.Sumber == "" {
		seed.Sumber = "online"
	}
	if seed.Nama == "" {
		seed.Nama = "Pelanggan Tes"
	}
	if seed.CreatedAt.IsZero() {
		seed.CreatedAt = time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC)
	}
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO bookings (id, business_id, service_id, kode_booking, nama_pelanggan, no_wa,
			catatan, tanggal, jam_mulai, jam_selesai, status, sumber, created_at, updated_at)
		VALUES (COALESCE($1::uuid, gen_random_uuid()), $2, $3, $4, $5, $6, $7,
			$8::date, $9::time, $10::time, $11, $12, $13, $13)`,
		id, seed.BusinessID, seed.ServiceID, seed.Kode, seed.Nama, seed.NoWA, seed.Catatan,
		seed.Date, seed.JamMulai, seed.JamSelesai, seed.Status, seed.Sumber, seed.CreatedAt); err != nil {
		t.Fatalf("seed booking %s: %v", seed.Kode, err)
	}
}

func getTicket(t *testing.T, handler http.Handler, kode string) (*ticketEnvelope, int, string) {
	t.Helper()
	rec := doRequest(t, handler, http.MethodGet, "/api/v1/bookings/"+kode, "", nil, "")
	var envelope ticketEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &envelope)
	return &envelope, rec.Code, rec.Body.String()
}

func strPtr(value string) *string { return &value }

// TestPublicTicketEndpoint_EndToEnd membuktikan GET /api/v1/bookings/{kode}:
// field kontrak §2.5, masking WA tanpa nomor penuh, estimasi antrean 1-based
// yang hanya menghitung booking aktif pada usaha & tanggal yang sama, status
// terminal → null, kode tak ada → 404, kode invalid → 400, dan walk-in tanpa
// WA → no_wa_masked null.
func TestPublicTicketEndpoint_EndToEnd(t *testing.T) {
	handler, pool, _, activeServiceA, serviceB := setupIntegrationRouter(t)
	ctx := context.Background()

	var businessA, businessB string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM businesses WHERE slug = 'usaha-a'`).Scan(&businessA); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT id::text FROM businesses WHERE slug = 'usaha-b'`).Scan(&businessB); err != nil {
		t.Fatal(err)
	}
	date := futureDateNotWeekday(7, time.Monday)
	otherDate := futureDateNotWeekday(9, time.Monday)
	base := time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC)

	wa := strPtr("6281234567890")
	catatan := strPtr("Potong samping tipis")
	seed := func(kode, businessID, serviceID, date, jamMulai, jamSelesai, status string, createdAt time.Time, noWA *string) {
		t.Helper()
		seedTicketBooking(t, pool, ticketBookingSeed{
			Kode: kode, BusinessID: businessID, ServiceID: serviceID, Nama: "Budi Santoso",
			NoWA: noWA, Catatan: catatan, Date: date, JamMulai: jamMulai, JamSelesai: jamSelesai,
			Status: status, CreatedAt: createdAt,
		})
	}

	// Urutan jam_mulai pada usaha A tanggal date:
	// 1: 09:00, 2: 09:30, 3: 10:00 (target), 4: 10:30, 5: 11:00 (sedang_dilayani).
	// Batal/selesai tidak dihitung; tanggal lain & usaha lain juga tidak.
	seed("INV-2AAAAB", businessA, activeServiceA, date, "09:00", "09:30", "menunggu", base.Add(1*time.Minute), wa)
	seed("INV-2AAAAC", businessA, activeServiceA, date, "09:30", "10:00", "menunggu", base.Add(2*time.Minute), wa)
	seed("INV-2AAAAD", businessA, activeServiceA, date, "10:00", "10:30", "menunggu", base.Add(3*time.Minute), wa)
	seed("INV-2AAAAE", businessA, activeServiceA, date, "10:30", "11:00", "menunggu", base.Add(4*time.Minute), wa)
	seed("INV-2AAAAF", businessA, activeServiceA, date, "11:00", "11:30", "sedang_dilayani", base.Add(5*time.Minute), wa)
	seed("INV-2AAAAG", businessA, activeServiceA, date, "12:00", "12:30", "batal", base.Add(6*time.Minute), wa)
	seed("INV-2AAAAH", businessA, activeServiceA, date, "12:30", "13:00", "selesai", base.Add(7*time.Minute), wa)
	// Tanggal lain dan usaha lain tidak boleh memengaruhi estimasi.
	seed("INV-2AAAAJ", businessA, activeServiceA, otherDate, "09:00", "09:30", "menunggu", base.Add(8*time.Minute), wa)
	seed("INV-2AAAAK", businessB, serviceB, date, "09:00", "09:30", "menunggu", base.Add(9*time.Minute), wa)

	// Booking target di posisi 3.
	envelope, code, body := getTicket(t, handler, "INV-2AAAAD")
	if code != http.StatusOK || !envelope.Success {
		t.Fatalf("tiket status %d body %s", code, body)
	}
	data := envelope.Data
	if data.KodeBooking != "INV-2AAAAD" || data.Status != "menunggu" || data.Sumber != "online" ||
		data.Tanggal != date || data.JamMulai != "10:00" || data.JamSelesai != "10:30" {
		t.Errorf("field booking tidak sesuai: %+v", data)
	}
	if data.EstimasiAntreanKe == nil || *data.EstimasiAntreanKe != 3 {
		t.Errorf("estimasi = %v, want 3", data.EstimasiAntreanKe)
	}
	if data.NamaPelanggan != "Budi Santoso" {
		t.Errorf("nama_pelanggan %q", data.NamaPelanggan)
	}
	if data.NoWAMasked == nil || *data.NoWAMasked != "0812-****-7890" {
		t.Errorf("no_wa_masked = %v", data.NoWAMasked)
	}
	if data.Catatan == nil || *data.Catatan != "Potong samping tipis" {
		t.Errorf("catatan = %v", data.Catatan)
	}
	if data.Service.ID != activeServiceA || data.Service.NamaLayanan != "Potong Rambut" ||
		data.Service.Harga != 35000 || data.Service.DurasiMenit != 30 {
		t.Errorf("service tidak sesuai: %+v", data.Service)
	}
	if data.Business.Slug != "usaha-a" || data.Business.NamaUsaha != "Usaha A" ||
		data.Business.Alamat != "Jl. A" || data.Business.LinkGmaps != nil {
		t.Errorf("business tidak sesuai: %+v", data.Business)
	}
	// Nomor WA penuh tidak pernah ada di response publik.
	for _, leaked := range []string{"6281234567890", "081234567890", `"no_wa":`} {
		if strings.Contains(body, leaked) {
			t.Errorf("response tiket membocorkan %q: %s", leaked, body)
		}
	}
	// Data internal usaha tidak ikut dikirim.
	for _, forbidden := range []string{
		"enable_staff_selection", "jam_buka", "jam_tutup", "jam_istirahat", "hari_libur_rutin",
		"tanggal_libur_khusus", "timezone", "created_at", "updated_at",
	} {
		if strings.Contains(body, forbidden) {
			t.Errorf("response tiket memuat field internal %q: %s", forbidden, body)
		}
	}

	// Tie jam_mulai tidak relevan di sini karena constraint; urutan jam_mulai:
	for kode, want := range map[string]int{
		"INV-2AAAAB": 1, "INV-2AAAAC": 2, "INV-2AAAAE": 4, "INV-2AAAAF": 5,
	} {
		env, status, raw := getTicket(t, handler, kode)
		if status != http.StatusOK || env.Data.EstimasiAntreanKe == nil || *env.Data.EstimasiAntreanKe != want {
			t.Errorf("%s: status %d estimasi %v, want %d; body %s", kode, status, env.Data.EstimasiAntreanKe, want, raw)
		}
	}

	// Status terminal → estimasi null.
	for _, kode := range []string{"INV-2AAAAG", "INV-2AAAAH"} {
		env, status, raw := getTicket(t, handler, kode)
		if status != http.StatusOK || env.Data.EstimasiAntreanKe != nil {
			t.Errorf("%s terminal: status %d estimasi %v, want null; body %s", kode, status, env.Data.EstimasiAntreanKe, raw)
		}
	}
	if env, _, _ := getTicket(t, handler, "INV-2AAAAG"); env.Data.Status != "batal" {
		t.Errorf("status batal tidak sesuai: %q", env.Data.Status)
	}

	// Booking baru di jam lebih awal → estimasi booking target bertambah.
	seed("INV-2AAAAN", businessA, activeServiceA, date, "08:30", "09:00", "menunggu", base.Add(10*time.Minute), wa)
	if env, _, raw := getTicket(t, handler, "INV-2AAAAD"); env.Data.EstimasiAntreanKe == nil ||
		*env.Data.EstimasiAntreanKe != 4 {
		t.Errorf("setelah booking lebih awal: estimasi %v, want 4; body %s", env.Data.EstimasiAntreanKe, raw)
	}
	if env, _, _ := getTicket(t, handler, "INV-2AAAAB"); env.Data.EstimasiAntreanKe == nil ||
		*env.Data.EstimasiAntreanKe != 2 {
		t.Errorf("booking terdahulu setelah sisipan: estimasi %v, want 2", env.Data.EstimasiAntreanKe)
	}

	// Walk-in tanpa nomor WA: no_wa_masked null dan tetap punya estimasi.
	walkInDate := futureDateNotWeekday(11, time.Monday)
	seedTicketBooking(t, pool, ticketBookingSeed{
		Kode: "INV-2AAAAP", BusinessID: businessA, ServiceID: activeServiceA, Nama: "Tamu Walkin",
		NoWA: nil, Date: walkInDate, JamMulai: "10:00", JamSelesai: "10:30",
		Status: "menunggu", Sumber: "walk_in", CreatedAt: base.Add(11 * time.Minute),
	})
	env, status, raw := getTicket(t, handler, "INV-2AAAAP")
	if status != http.StatusOK || env.Data.NoWAMasked != nil || env.Data.Sumber != "walk_in" ||
		env.Data.EstimasiAntreanKe == nil || *env.Data.EstimasiAntreanKe != 1 {
		t.Errorf("walk-in tanpa WA: status %d body %s", status, raw)
	}

	// Response tiket memuat data pribadi (masked): wajib no-store.
	rec := doRequest(t, handler, http.MethodGet, "/api/v1/bookings/INV-2AAAAD", "", nil, "")
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control tiket 200 = %q, want no-store", got)
	}
	// Access log tidak boleh memuat kode booking mentah (capability token).
	if strings.Contains(rec.Body.String(), "INV-2AAAAD") == false {
		t.Errorf("response 200 harus memuat kode_booking")
	}

	// Kode berformat benar tetapi tidak ada → 404 seragam.
	env, status, raw = getTicket(t, handler, "INV-2ZZZZZ")
	if status != http.StatusNotFound || env.Error.Code != "NOT_FOUND" {
		t.Errorf("kode tak ada: status %d body %s", status, raw)
	}
	rec = doRequest(t, handler, http.MethodGet, "/api/v1/bookings/INV-2ZZZZZ", "", nil, "")
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control tiket 404 = %q, want no-store", got)
	}

	// Kode berformat salah → 400 VALIDATION_ERROR dengan detail kode_booking.
	for _, kode := range []string{
		"inv-2aaaab", "INV-2AAAABX", "INV-2AAAA", "INV-0AAAAB", "INV-2AAAAL",
		"INV-2AAAAI", "INV-2AAAAO", "2AAAAB", "bukan-kode",
	} {
		env, status, raw = getTicket(t, handler, kode)
		if status != http.StatusBadRequest || env.Error.Code != "VALIDATION_ERROR" {
			t.Errorf("kode invalid %q: status %d body %s", kode, status, raw)
			continue
		}
		if _, ok := env.Error.Details["kode_booking"]; !ok {
			t.Errorf("kode invalid %q: details %v tidak memuat kode_booking", kode, env.Error.Details)
		}
	}
}

// TestPublicTicketEndpoint_QueueOrderTwelveBookings membuktikan estimasi
// 1-based untuk belasan booking aktif urut jam_mulai, sekaligus tie-break
// created_at lalu id. Constraint exclusion normalmente melarang dua booking
// aktif berjam_mulai sama, jadi pada schema tes sementara ini constraint
// tersebut di-drop khusus untuk menguji tie-break SQL.
func TestPublicTicketEndpoint_QueueOrderTwelveBookings(t *testing.T) {
	handler, pool, _, activeServiceA, _ := setupIntegrationRouter(t)
	ctx := context.Background()

	var businessA string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM businesses WHERE slug = 'usaha-a'`).Scan(&businessA); err != nil {
		t.Fatal(err)
	}
	date := futureDateNotWeekday(10, time.Monday)
	base := time.Date(2026, 12, 21, 1, 0, 0, 0, time.UTC)
	wa := strPtr("6281234567890")

	// 12 booking aktif berurutan 30 menit mulai 09:00, kode valid berurutan.
	kodeList := []string{
		"INV-2AAAAB", "INV-2AAAAC", "INV-2AAAAD", "INV-2AAAAE", "INV-2AAAAF", "INV-2AAAAG",
		"INV-2AAAAH", "INV-2AAAAJ", "INV-2AAAAK", "INV-2AAAAM", "INV-2AAAAN", "INV-2AAAAP",
	}
	for i, kode := range kodeList {
		start := 9*60 + i*30
		seedTicketBooking(t, pool, ticketBookingSeed{
			Kode: kode, BusinessID: businessA, ServiceID: activeServiceA, Nama: "Antrean",
			NoWA: wa, Date: date,
			JamMulai:   fmt.Sprintf("%02d:%02d", start/60, start%60),
			JamSelesai: fmt.Sprintf("%02d:%02d", (start+30)/60, (start+30)%60),
			Status:     "menunggu", CreatedAt: base.Add(time.Duration(i) * time.Minute),
		})
	}
	// Booking terminal yang beririsan jam tidak boleh menggeser estimasi.
	seedTicketBooking(t, pool, ticketBookingSeed{
		Kode: "INV-2AAAAQ", BusinessID: businessA, ServiceID: activeServiceA, Nama: "Batal",
		NoWA: wa, Date: date, JamMulai: "09:15", JamSelesai: "09:45",
		Status: "batal", CreatedAt: base.Add(-time.Hour),
	})

	for i, kode := range kodeList {
		env, status, raw := getTicket(t, handler, kode)
		want := i + 1
		if status != http.StatusOK || env.Data.EstimasiAntreanKe == nil || *env.Data.EstimasiAntreanKe != want {
			t.Errorf("%s: status %d estimasi %v, want %d; body %s", kode, status, env.Data.EstimasiAntreanKe, want, raw)
		}
	}

	// Tie-break: jam_mulai sama dan created_at sama → urut id ASC.
	if _, err := pool.Exec(ctx, `ALTER TABLE bookings DROP CONSTRAINT excl_bookings_no_overlap`); err != nil {
		t.Fatalf("drop exclusion constraint untuk uji tie-break: %v", err)
	}
	tieDate := futureDateNotWeekday(12, time.Monday)
	tieCreated := base.Add(2 * time.Hour)
	tieIDs := []string{
		"00000000-0000-0000-0000-000000000002",
		"00000000-0000-0000-0000-000000000001",
		"00000000-0000-0000-0000-000000000003",
	}
	tieKodes := []string{"INV-2AAAAR", "INV-2AAAAS", "INV-2AAAAT"}
	for i, id := range tieIDs {
		seedTicketBooking(t, pool, ticketBookingSeed{
			ID: id, Kode: tieKodes[i], BusinessID: businessA, ServiceID: activeServiceA,
			Nama: "Tie Break", NoWA: wa, Date: tieDate, JamMulai: "10:00", JamSelesai: "10:30",
			Status: "menunggu", CreatedAt: tieCreated,
		})
	}
	// id ...0001 → posisi 1, ...0002 → 2, ...0003 → 3 (jam 10:00, created sama).
	for kode, want := range map[string]int{"INV-2AAAAS": 1, "INV-2AAAAR": 2, "INV-2AAAAT": 3} {
		env, status, raw := getTicket(t, handler, kode)
		if status != http.StatusOK || env.Data.EstimasiAntreanKe == nil || *env.Data.EstimasiAntreanKe != want {
			t.Errorf("tie-break %s: status %d estimasi %v, want %d; body %s",
				kode, status, env.Data.EstimasiAntreanKe, want, raw)
		}
	}
	// Tie jam_mulai 11:00: created_at lebih awal menang walau id lebih besar.
	seedTicketBooking(t, pool, ticketBookingSeed{
		ID: "00000000-0000-0000-0000-000000000009", Kode: "INV-2AAAAU", BusinessID: businessA,
		ServiceID: activeServiceA, Nama: "Tie Created Lambat", NoWA: wa, Date: tieDate,
		JamMulai: "11:00", JamSelesai: "11:30", Status: "menunggu", CreatedAt: tieCreated,
	})
	seedTicketBooking(t, pool, ticketBookingSeed{
		ID: "00000000-0000-0000-0000-000000000005", Kode: "INV-2AAAAV", BusinessID: businessA,
		ServiceID: activeServiceA, Nama: "Tie Created Awal", NoWA: wa, Date: tieDate,
		JamMulai: "11:00", JamSelesai: "11:30", Status: "menunggu", CreatedAt: tieCreated.Add(-time.Minute),
	})
	for kode, want := range map[string]int{"INV-2AAAAV": 4, "INV-2AAAAU": 5} {
		env, status, raw := getTicket(t, handler, kode)
		if status != http.StatusOK || env.Data.EstimasiAntreanKe == nil || *env.Data.EstimasiAntreanKe != want {
			t.Errorf("tie created_at %s: status %d estimasi %v, want %d; body %s",
				kode, status, env.Data.EstimasiAntreanKe, want, raw)
		}
	}
}

// TestPublicTicketEndpoint_RateLimited membuktikan limiter per IP untuk
// endpoint tiket (security.md §6.1): dengan batas 1 request/menit, request
// kedua 429 RATE_LIMITED + Retry-After dan tidak memuat data tiket.
func TestPublicTicketEndpoint_RateLimited(t *testing.T) {
	_, pool, _, activeServiceA, _ := setupIntegrationRouter(t)
	ctx := context.Background()

	var businessA string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM businesses WHERE slug = 'usaha-a'`).Scan(&businessA); err != nil {
		t.Fatal(err)
	}
	date := futureDateNotWeekday(7, time.Monday)
	seedTicketBooking(t, pool, ticketBookingSeed{
		Kode: "INV-2AAAAQ", BusinessID: businessA, ServiceID: activeServiceA, Nama: "Rate Limit",
		NoWA: strPtr("6281234567890"), Date: date, JamMulai: "09:00", JamSelesai: "09:30",
		Status: "menunggu", CreatedAt: time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC),
	})

	handler := router.New(router.Dependencies{
		DB:   pool,
		Pool: pool,
		Config: config.Config{
			AppTimezone:           "Asia/Jakarta",
			JWTSecret:             "integration-secret-yang-lebih-dari-32-byte",
			JWTExpiresHours:       24,
			CookieSameSite:        "Lax",
			CORSAllowedOrigins:    []string{testOrigin},
			RateLimitLoginPerMin:  100,
			RateLimitTicketPerMin: 1,
		},
		Logger: slog.New(slog.NewJSONHandler(io.Discard, nil)),
	})

	first := doRequest(t, handler, http.MethodGet, "/api/v1/bookings/INV-2AAAAQ", "", nil, "")
	if first.Code != http.StatusOK {
		t.Fatalf("request pertama status %d body %s", first.Code, first.Body.String())
	}
	second := doRequest(t, handler, http.MethodGet, "/api/v1/bookings/INV-2AAAAQ", "", nil, "")
	if second.Code != http.StatusTooManyRequests || !strings.Contains(second.Body.String(), "RATE_LIMITED") {
		t.Fatalf("request kedua status %d body %s", second.Code, second.Body.String())
	}
	if second.Header().Get("Retry-After") == "" {
		t.Error("429 tiket wajib menyertakan Retry-After")
	}
	if strings.Contains(second.Body.String(), "INV-2AAAAQ") || strings.Contains(second.Body.String(), "Budi") {
		t.Errorf("429 tidak boleh memuat data tiket: %s", second.Body.String())
	}
}

// TestPublicTicketEndpoint_LogsRedactBookingCode membuktikan access log
// router nyata tidak pernah memuat kode booking mentah (capability token),
// sementara response tetap normal.
func TestPublicTicketEndpoint_LogsRedactBookingCode(t *testing.T) {
	_, pool, _, activeServiceA, _ := setupIntegrationRouter(t)
	ctx := context.Background()

	var businessA string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM businesses WHERE slug = 'usaha-a'`).Scan(&businessA); err != nil {
		t.Fatal(err)
	}
	date := futureDateNotWeekday(7, time.Monday)
	seedTicketBooking(t, pool, ticketBookingSeed{
		Kode: "INV-2AAAAR", BusinessID: businessA, ServiceID: activeServiceA, Nama: "Log Redaksi",
		NoWA: strPtr("6281234567890"), Date: date, JamMulai: "09:00", JamSelesai: "09:30",
		Status: "menunggu", CreatedAt: time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC),
	})

	var logBuf bytes.Buffer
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
		Logger: slog.New(slog.NewJSONHandler(&logBuf, nil)),
	})

	rec := doRequest(t, handler, http.MethodGet, "/api/v1/bookings/INV-2AAAAR", "", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	logs := logBuf.String()
	if strings.Contains(logs, "INV-2AAAAR") {
		t.Errorf("access log membocorkan kode booking mentah: %s", logs)
	}
	if !strings.Contains(logs, "/api/v1/bookings/[REDACTED]") {
		t.Errorf("access log harus memuat path teredaksi: %s", logs)
	}
	if strings.Contains(logs, "6281234567890") || strings.Contains(logs, "0812-****-7890") {
		t.Errorf("access log tidak boleh memuat nomor WA: %s", logs)
	}
}
