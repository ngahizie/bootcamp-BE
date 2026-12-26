package router_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

type publicBookingEnvelope struct {
	Success bool `json:"success"`
	Data    struct {
		KodeBooking   string `json:"kode_booking"`
		Status        string `json:"status"`
		Sumber        string `json:"sumber"`
		Tanggal       string `json:"tanggal"`
		JamMulai      string `json:"jam_mulai"`
		JamSelesai    string `json:"jam_selesai"`
		NamaPelanggan string `json:"nama_pelanggan"`
		NoWAMasked    string `json:"no_wa_masked"`
		Service       struct {
			ID          string `json:"id"`
			NamaLayanan string `json:"nama_layanan"`
			Harga       int64  `json:"harga"`
			DurasiMenit int    `json:"durasi_menit"`
		} `json:"service"`
		NamaUsaha string `json:"nama_usaha"`
	} `json:"data"`
	Error struct {
		Code    string         `json:"code"`
		Details map[string]any `json:"details"`
	} `json:"error"`
}

var publicKodeBookingPattern = regexp.MustCompile(`^INV-[2-9A-HJKMNP-Z]{6}$`)

func publicBookingPayload(slug, serviceID, date, jam, nama, wa string) map[string]any {
	return map[string]any{
		"business_slug":  slug,
		"service_id":     serviceID,
		"tanggal":        date,
		"jam_mulai":      jam,
		"nama_pelanggan": nama,
		"no_wa":          wa,
	}
}

func postPublicBooking(t *testing.T, handler http.Handler, payload any) (*httptest.ResponseRecorder, publicBookingEnvelope) {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	rec := doRequest(t, handler, http.MethodPost, "/api/v1/bookings", string(body), nil, "")
	var envelope publicBookingEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &envelope)
	return rec, envelope
}

// TestPublicBookingEndpoint_HappyPath membuktikan POST /api/v1/bookings lewat
// HTTP penuh: booking tersimpan dengan field benar, jam_selesai dari server,
// no_wa ternormalisasi & termasking (nomor penuh tidak pernah dikirim), slot
// hilang dari /slots, dan booking kedua di slot sama 409.
func TestPublicBookingEndpoint_HappyPath(t *testing.T) {
	handler, pool, _, activeServiceA, _ := setupIntegrationRouter(t)
	ctx := context.Background()

	var businessA string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM businesses WHERE slug = 'usaha-a'`).Scan(&businessA); err != nil {
		t.Fatalf("ambil business A: %v", err)
	}
	date := futureDateNotWeekday(7, time.Monday)

	payload := publicBookingPayload("usaha-a", activeServiceA, date, "10:00", "  Budi Santoso  ", "+62 812-3456-7890")
	payload["catatan"] = "  Potong samping tipis  "

	rec, envelope := postPublicBooking(t, handler, payload)
	body := rec.Body.String()
	if rec.Code != http.StatusCreated || !envelope.Success {
		t.Fatalf("status %d body %s", rec.Code, body)
	}
	data := envelope.Data
	if len(data.KodeBooking) != 10 || !publicKodeBookingPattern.MatchString(data.KodeBooking) {
		t.Errorf("kode_booking %q tidak sesuai format", data.KodeBooking)
	}
	if data.Status != "menunggu" || data.Sumber != "online" {
		t.Errorf("status=%q sumber=%q", data.Status, data.Sumber)
	}
	if data.Tanggal != date || data.JamMulai != "10:00" || data.JamSelesai != "10:30" {
		t.Errorf("tanggal/jam salah: %s %s-%s", data.Tanggal, data.JamMulai, data.JamSelesai)
	}
	if data.NamaPelanggan != "Budi Santoso" {
		t.Errorf("nama_pelanggan %q", data.NamaPelanggan)
	}
	if data.NoWAMasked != "0812-****-7890" {
		t.Errorf("no_wa_masked %q", data.NoWAMasked)
	}
	if data.Service.ID != activeServiceA || data.Service.NamaLayanan != "Potong Rambut" ||
		data.Service.Harga != 35000 || data.Service.DurasiMenit != 30 {
		t.Errorf("service tidak sesuai: %+v", data.Service)
	}
	if data.NamaUsaha != "Usaha A" {
		t.Errorf("nama_usaha %q", data.NamaUsaha)
	}
	// Response publik tidak boleh memuat nomor WA penuh dalam bentuk apa pun.
	for _, leaked := range []string{"6281234567890", "081234567890", "812-3456-7890", `"no_wa"`} {
		if strings.Contains(body, leaked) {
			t.Errorf("response membocorkan nomor WA penuh (%s): %s", leaked, body)
		}
	}

	var (
		dbBusinessID, dbServiceID, dbNama, dbNoWA, dbCatatan string
		dbJamSelesai, dbStatus, dbSumber, dbTanggal          string
	)
	if err := pool.QueryRow(ctx, `
		SELECT business_id::text, service_id::text, nama_pelanggan, no_wa, catatan,
		       to_char(jam_selesai, 'HH24:MI'), status, sumber, to_char(tanggal, 'YYYY-MM-DD')
		FROM bookings WHERE kode_booking = $1`, data.KodeBooking).Scan(
		&dbBusinessID, &dbServiceID, &dbNama, &dbNoWA, &dbCatatan,
		&dbJamSelesai, &dbStatus, &dbSumber, &dbTanggal); err != nil {
		t.Fatalf("baca booking tersimpan: %v", err)
	}
	if dbBusinessID != businessA || dbServiceID != activeServiceA {
		t.Errorf("tenant/service salah: %s/%s", dbBusinessID, dbServiceID)
	}
	if dbNama != "Budi Santoso" || dbNoWA != "6281234567890" || dbCatatan != "Potong samping tipis" {
		t.Errorf("field pelanggan salah: nama=%q wa=%q catatan=%q", dbNama, dbNoWA, dbCatatan)
	}
	if dbJamSelesai != "10:30" || dbStatus != "menunggu" || dbSumber != "online" || dbTanggal != date {
		t.Errorf("field booking salah: selesai=%q status=%q sumber=%q tanggal=%q",
			dbJamSelesai, dbStatus, dbSumber, dbTanggal)
	}

	// Slot 10:00 harus hilang dari daftar slot publik.
	slotPath := fmt.Sprintf("/api/v1/businesses/usaha-a/slots?service_id=%s&date=%s", activeServiceA, date)
	slotRec := doRequest(t, handler, http.MethodGet, slotPath, "", nil, "")
	if slotRec.Code != http.StatusOK {
		t.Fatalf("slots status %d body %s", slotRec.Code, slotRec.Body.String())
	}
	var slots slotListEnvelope
	_ = json.Unmarshal(slotRec.Body.Bytes(), &slots)
	present := map[string]bool{}
	for _, slot := range slots.Data.Slots {
		present[slot.JamMulai] = true
	}
	if present["10:00"] {
		t.Errorf("slot 10:00 masih muncul setelah dibooking")
	}
	if !present["09:30"] || !present["10:30"] {
		t.Errorf("slot bersebelahan 09:30/10:30 harus tetap tersedia")
	}

	// Booking kedua di slot yang sama (WA lain) → 409 SLOT_ALREADY_BOOKED.
	second := publicBookingPayload("usaha-a", activeServiceA, date, "10:00", "Siti Aminah", "081298765432")
	rec2, env2 := postPublicBooking(t, handler, second)
	if rec2.Code != http.StatusConflict || env2.Error.Code != "SLOT_ALREADY_BOOKED" {
		t.Errorf("booking bentrok status %d body %s", rec2.Code, rec2.Body.String())
	}
	var active int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM bookings
		WHERE business_id = $1 AND tanggal = $2::date AND status IN ('menunggu', 'sedang_dilayani')`,
		businessA, date).Scan(&active); err != nil {
		t.Fatalf("hitung booking aktif: %v", err)
	}
	if active != 1 {
		t.Errorf("booking aktif = %d, want 1", active)
	}
}

// TestPublicBookingEndpoint_ValidationRules memeriksa validasi dan semua
// jalur error kontrak; tidak ada baris yang boleh tersimpan saat gagal.
// Urutan format → layanan/waktu mengikuti BookingService bersama (#11/#23).
func TestPublicBookingEndpoint_ValidationRules(t *testing.T) {
	handler, pool, _, activeServiceA, serviceB := setupIntegrationRouter(t)
	ctx := context.Background()

	var businessA, inactiveServiceA string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM businesses WHERE slug = 'usaha-a'`).Scan(&businessA); err != nil {
		t.Fatalf("ambil business A: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT id::text FROM services WHERE business_id = $1 AND NOT is_active`,
		businessA).Scan(&inactiveServiceA); err != nil {
		t.Fatalf("ambil layanan nonaktif A: %v", err)
	}

	date := futureDateNotWeekday(7, time.Monday)
	jakarta, _ := time.LoadLocation("Asia/Jakarta")
	past := time.Now().In(jakarta).AddDate(0, 0, -2).Format("2006-01-02")
	monday := futureWeekday(time.Monday)
	special := futureDateNotWeekday(14, time.Monday)
	if _, err := pool.Exec(ctx, `INSERT INTO business_special_holidays (business_id, holiday_date) VALUES ($1, $2::date)`,
		businessA, special); err != nil {
		t.Fatalf("seed libur khusus: %v", err)
	}

	// Usaha C tanpa hari libur & buka 24 jam untuk uji buffer hari ini.
	var businessC, serviceC string
	if err := pool.QueryRow(ctx, `
		INSERT INTO businesses (slug, nama_usaha, alamat, no_wa, jam_buka, jam_tutup)
		VALUES ('usaha-c', 'Usaha C', 'Jl. C', '6281234567899', '00:00', '23:59')
		RETURNING id::text`).Scan(&businessC); err != nil {
		t.Fatalf("seed usaha C: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO services (business_id, nama_layanan, harga, durasi_menit, is_active)
		VALUES ($1, 'Layanan C', 15000, 30, true) RETURNING id::text`, businessC).Scan(&serviceC); err != nil {
		t.Fatalf("seed layanan C: %v", err)
	}
	nowJakarta := time.Now().In(jakarta)
	todayStart := (nowJakarta.Hour()*60 + nowJakarta.Minute()) / 15 * 15
	if todayStart > 23*60+15 {
		todayStart = 23*60 + 15
	}
	todayJam := fmt.Sprintf("%02d:%02d", todayStart/60, todayStart%60)
	todayDate := nowJakarta.Format("2006-01-02")

	withoutSlug := func(p map[string]any) map[string]any {
		delete(p, "business_slug")
		return p
	}
	withoutService := func(p map[string]any) map[string]any {
		delete(p, "service_id")
		return p
	}

	cases := []struct {
		name       string
		payload    map[string]any
		wantStatus int
		wantCode   string
		wantField  string
	}{
		{
			name: "field tak dikenal jam_selesai ditolak",
			payload: func() map[string]any {
				p := publicBookingPayload("usaha-a", activeServiceA, date, "10:00", "Budi Santoso", "081234567890")
				p["jam_selesai"] = "10:30"
				return p
			}(),
			wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR", wantField: "jam_selesai",
		},
		{
			name: "WA invalid", payload: publicBookingPayload("usaha-a", activeServiceA, date, "10:00", "Budi Santoso", "0812"),
			wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR", wantField: "no_wa",
		},
		{
			name: "WA kosong", payload: publicBookingPayload("usaha-a", activeServiceA, date, "10:00", "Budi Santoso", ""),
			wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR", wantField: "no_wa",
		},
		{
			name: "WA tipe salah",
			payload: func() map[string]any {
				p := publicBookingPayload("usaha-a", activeServiceA, date, "10:00", "Budi Santoso", "")
				p["no_wa"] = 6281234567890
				return p
			}(),
			wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR", wantField: "no_wa",
		},
		{
			name: "nama terlalu pendek", payload: publicBookingPayload("usaha-a", activeServiceA, date, "10:00", " A ", "081234567890"),
			wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR", wantField: "nama_pelanggan",
		},
		{
			name: "catatan terlalu panjang",
			payload: func() map[string]any {
				p := publicBookingPayload("usaha-a", activeServiceA, date, "10:00", "Budi Santoso", "081234567890")
				p["catatan"] = strings.Repeat("a", 251)
				return p
			}(),
			wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR", wantField: "catatan",
		},
		{
			name: "tanggal kalender invalid", payload: publicBookingPayload("usaha-a", activeServiceA, "2026-02-30", "10:00", "Budi Santoso", "081234567890"),
			wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR", wantField: "tanggal",
		},
		{
			name: "jam format invalid", payload: publicBookingPayload("usaha-a", activeServiceA, date, "9:00", "Budi Santoso", "081234567890"),
			wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR", wantField: "jam_mulai",
		},
		{
			name: "jam 24:00 ditolak", payload: publicBookingPayload("usaha-a", activeServiceA, date, "24:00", "Budi Santoso", "081234567890"),
			wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR", wantField: "jam_mulai",
		},
		{
			name: "service_id hilang", payload: withoutService(publicBookingPayload("usaha-a", activeServiceA, date, "10:00", "Budi Santoso", "081234567890")),
			wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR", wantField: "service_id",
		},
		{
			name: "business_slug hilang", payload: withoutSlug(publicBookingPayload("usaha-a", activeServiceA, date, "10:00", "Budi Santoso", "081234567890")),
			wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR", wantField: "business_slug",
		},
		{
			name: "layanan nonaktif", payload: publicBookingPayload("usaha-a", inactiveServiceA, date, "10:00", "Budi Santoso", "081234567890"),
			wantStatus: http.StatusBadRequest, wantCode: "SERVICE_INACTIVE",
		},
		{
			name: "layanan tenant lain 404", payload: publicBookingPayload("usaha-a", serviceB, date, "10:00", "Budi Santoso", "081234567890"),
			wantStatus: http.StatusNotFound, wantCode: "NOT_FOUND",
		},
		{
			name: "service_id bukan UUID 404", payload: publicBookingPayload("usaha-a", "bukan-uuid", date, "10:00", "Budi Santoso", "081234567890"),
			wantStatus: http.StatusNotFound, wantCode: "NOT_FOUND",
		},
		{
			name: "slug asing 404", payload: publicBookingPayload("tidak-ada", activeServiceA, date, "10:00", "Budi Santoso", "081234567890"),
			wantStatus: http.StatusNotFound, wantCode: "NOT_FOUND",
		},
		{
			name: "tanggal lampau", payload: publicBookingPayload("usaha-a", activeServiceA, past, "10:00", "Budi Santoso", "081234567890"),
			wantStatus: http.StatusBadRequest, wantCode: "OUTSIDE_OPERATIONAL_HOURS",
		},
		{
			name: "hari libur rutin", payload: publicBookingPayload("usaha-a", activeServiceA, monday, "10:00", "Budi Santoso", "081234567890"),
			wantStatus: http.StatusBadRequest, wantCode: "OUTSIDE_OPERATIONAL_HOURS",
		},
		{
			name: "hari libur khusus", payload: publicBookingPayload("usaha-a", activeServiceA, special, "10:00", "Budi Santoso", "081234567890"),
			wantStatus: http.StatusBadRequest, wantCode: "OUTSIDE_OPERATIONAL_HOURS",
		},
		{
			name: "memotong jam istirahat", payload: publicBookingPayload("usaha-a", activeServiceA, date, "11:45", "Budi Santoso", "081234567890"),
			wantStatus: http.StatusBadRequest, wantCode: "OUTSIDE_OPERATIONAL_HOURS",
		},
		{
			name: "selesai melewati jam tutup", payload: publicBookingPayload("usaha-a", activeServiceA, date, "19:45", "Budi Santoso", "081234567890"),
			wantStatus: http.StatusBadRequest, wantCode: "OUTSIDE_OPERATIONAL_HOURS",
		},
		{
			name: "di luar jam buka", payload: publicBookingPayload("usaha-a", activeServiceA, date, "08:45", "Budi Santoso", "081234567890"),
			wantStatus: http.StatusBadRequest, wantCode: "OUTSIDE_OPERATIONAL_HOURS",
		},
		{
			name: "tidak sejajar granularitas", payload: publicBookingPayload("usaha-a", activeServiceA, date, "10:10", "Budi Santoso", "081234567890"),
			wantStatus: http.StatusBadRequest, wantCode: "OUTSIDE_OPERATIONAL_HOURS",
		},
		{
			name: "buffer hari ini", payload: publicBookingPayload("usaha-c", serviceC, todayDate, todayJam, "Budi Santoso", "081234567890"),
			wantStatus: http.StatusBadRequest, wantCode: "OUTSIDE_OPERATIONAL_HOURS",
		},
		{
			// BookingService bersama (#23) memvalidasi format sebelum memuat
			// layanan, sehingga format invalid dilaporkan lebih dulu.
			name: "format invalid didahulukan dari cek layanan", payload: publicBookingPayload("usaha-a", inactiveServiceA, date, "10:00", "Budi Santoso", "0812"),
			wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR", wantField: "no_wa",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec, envelope := postPublicBooking(t, handler, tc.payload)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d; body %s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if envelope.Error.Code != tc.wantCode {
				t.Fatalf("error code %q, want %q; body %s", envelope.Error.Code, tc.wantCode, rec.Body.String())
			}
			if tc.wantField != "" {
				if _, ok := envelope.Error.Details[tc.wantField]; !ok {
					t.Errorf("details tidak memuat field %q: %s", tc.wantField, rec.Body.String())
				}
			}
		})
	}

	// Body > 1 MB ditolak 413 PAYLOAD_TOO_LARGE.
	huge := `{"business_slug":"usaha-a","service_id":"` + activeServiceA + `","tanggal":"` + date +
		`","jam_mulai":"10:00","nama_pelanggan":"Budi Santoso","no_wa":"081234567890","catatan":"` +
		strings.Repeat("a", 1<<20) + `"}`
	rec := doRequest(t, handler, http.MethodPost, "/api/v1/bookings", huge, nil, "")
	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "PAYLOAD_TOO_LARGE") {
		t.Errorf("body besar status %d body %s", rec.Code, rec.Body.String())
	}

	// Tidak ada satu pun booking yang tersimpan dari seluruh kasus gagal.
	var total int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM bookings WHERE business_id = $1`, businessA).Scan(&total); err != nil {
		t.Fatalf("hitung booking: %v", err)
	}
	if total != 0 {
		t.Errorf("booking tersimpan = %d, want 0", total)
	}
}

// TestPublicBookingEndpoint_WALimit membuktikan anti-hoarding: 3 booking aktif
// per WA per tanggal sukses, ke-4 429 RATE_LIMITED + Retry-After, booking
// batal tidak dihitung, dan WA lain tetap boleh.
func TestPublicBookingEndpoint_WALimit(t *testing.T) {
	handler, pool, _, activeServiceA, _ := setupIntegrationRouter(t)
	ctx := context.Background()

	var businessA string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM businesses WHERE slug = 'usaha-a'`).Scan(&businessA); err != nil {
		t.Fatalf("ambil business A: %v", err)
	}
	date := futureDateNotWeekday(21, time.Monday)
	const wa = "081234567890"

	for i, jam := range []string{"09:00", "09:30", "10:00"} {
		rec, env := postPublicBooking(t, handler, publicBookingPayload("usaha-a", activeServiceA, date, jam, "Budi Santoso", wa))
		if rec.Code != http.StatusCreated || !env.Success {
			t.Fatalf("booking ke-%d status %d body %s", i+1, rec.Code, rec.Body.String())
		}
	}
	rec, env := postPublicBooking(t, handler, publicBookingPayload("usaha-a", activeServiceA, date, "10:30", "Budi Santoso", wa))
	if rec.Code != http.StatusTooManyRequests || env.Error.Code != "RATE_LIMITED" {
		t.Fatalf("booking ke-4 status %d body %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("429 batas WA wajib menyertakan header Retry-After (kontrak §1)")
	}

	// WA lain di tanggal sama tetap boleh.
	rec, _ = postPublicBooking(t, handler, publicBookingPayload("usaha-a", activeServiceA, date, "11:00", "Siti Aminah", "081298765432"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("WA lain status %d body %s", rec.Code, rec.Body.String())
	}

	// Batalkan satu booking milik WA tadi: kuota aktifnya kembali.
	if _, err := pool.Exec(ctx, `
		UPDATE bookings SET status = 'batal'
		WHERE business_id = $1 AND tanggal = $2::date AND no_wa = $3 AND jam_mulai = '09:00'::time`,
		businessA, date, "6281234567890"); err != nil {
		t.Fatalf("batalkan booking: %v", err)
	}
	rec, env = postPublicBooking(t, handler, publicBookingPayload("usaha-a", activeServiceA, date, "10:30", "Budi Santoso", wa))
	if rec.Code != http.StatusCreated || !env.Success {
		t.Fatalf("setelah batal status %d body %s", rec.Code, rec.Body.String())
	}

	var active int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM bookings
		WHERE business_id = $1 AND tanggal = $2::date AND no_wa = $3
		  AND status IN ('menunggu', 'sedang_dilayani')`, businessA, date, "6281234567890").Scan(&active); err != nil {
		t.Fatalf("hitung booking aktif: %v", err)
	}
	if active != 3 {
		t.Errorf("booking aktif WA = %d, want 3", active)
	}
}

// TestPublicBookingEndpoint_ConcurrencySameSlot: 10 goroutine berebut slot
// yang sama → tepat 1 sukses (201), 9 konflik (409), baris aktif DB = 1.
// Diulang 5 kali berturut-turut untuk membuktikan tidak flaky.
func TestPublicBookingEndpoint_ConcurrencySameSlot(t *testing.T) {
	handler, pool, _, activeServiceA, _ := setupIntegrationRouter(t)
	ctx := context.Background()

	var businessA string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM businesses WHERE slug = 'usaha-a'`).Scan(&businessA); err != nil {
		t.Fatalf("ambil business A: %v", err)
	}

	const goroutines = 10
	for iteration := 0; iteration < 5; iteration++ {
		date := futureDateNotWeekday(7+iteration*2, time.Monday)
		bodies := make([]string, goroutines)
		for i := 0; i < goroutines; i++ {
			payload := publicBookingPayload("usaha-a", activeServiceA, date, "10:00", "Pelanggan Rebutan",
				fmt.Sprintf("62812%08d", iteration*100+i))
			body, err := json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			bodies[i] = string(body)
		}

		start := make(chan struct{})
		statuses := make([]int, goroutines)
		responseBodies := make([]string, goroutines)
		var wg sync.WaitGroup
		for i := 0; i < goroutines; i++ {
			wg.Add(1)
			go func(index int) {
				defer wg.Done()
				req := httptest.NewRequest(http.MethodPost, "/api/v1/bookings", strings.NewReader(bodies[index]))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				<-start
				handler.ServeHTTP(rec, req)
				statuses[index] = rec.Code
				responseBodies[index] = rec.Body.String()
			}(i)
		}
		close(start)
		wg.Wait()

		created, conflicts := 0, 0
		for i, status := range statuses {
			switch status {
			case http.StatusCreated:
				created++
				var envelope publicBookingEnvelope
				if err := json.Unmarshal([]byte(responseBodies[i]), &envelope); err != nil {
					t.Fatalf("iterasi %d: response pemenang tidak valid: %v", iteration, err)
				}
				if !publicKodeBookingPattern.MatchString(envelope.Data.KodeBooking) {
					t.Errorf("iterasi %d: kode pemenang %q invalid", iteration, envelope.Data.KodeBooking)
				}
			case http.StatusConflict:
				if !strings.Contains(responseBodies[i], "SLOT_ALREADY_BOOKED") {
					t.Errorf("iterasi %d: konflik tanpa kode SLOT_ALREADY_BOOKED: %s", iteration, responseBodies[i])
				}
				conflicts++
			default:
				t.Errorf("iterasi %d: status tak terduga %d body %s", iteration, status, responseBodies[i])
			}
		}
		if created != 1 || conflicts != goroutines-1 {
			t.Errorf("iterasi %d: created=%d conflicts=%d, want 1/%d (statuses=%v)",
				iteration, created, conflicts, goroutines-1, statuses)
		}

		var active int
		if err := pool.QueryRow(ctx, `
			SELECT count(*) FROM bookings
			WHERE business_id = $1 AND tanggal = $2::date AND status IN ('menunggu', 'sedang_dilayani')`,
			businessA, date).Scan(&active); err != nil {
			t.Fatalf("iterasi %d: hitung booking aktif: %v", iteration, err)
		}
		if active != 1 {
			t.Errorf("iterasi %d: baris aktif DB = %d, want 1", iteration, active)
		}
	}
}

// TestPublicBookingEndpoint_ConcurrencyWALimit: 4 request WA sama di tanggal
// sama dengan slot berbeda dikirim bersamaan → maksimal 3 tersimpan, satu 429.
func TestPublicBookingEndpoint_ConcurrencyWALimit(t *testing.T) {
	handler, pool, _, activeServiceA, _ := setupIntegrationRouter(t)
	ctx := context.Background()

	var businessA string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM businesses WHERE slug = 'usaha-a'`).Scan(&businessA); err != nil {
		t.Fatalf("ambil business A: %v", err)
	}
	date := futureDateNotWeekday(25, time.Monday)
	const wa = "081234567890"
	slots := []string{"09:00", "09:30", "10:00", "10:30"}

	bodies := make([]string, len(slots))
	for i, jam := range slots {
		body, err := json.Marshal(publicBookingPayload("usaha-a", activeServiceA, date, jam, "Pelanggan Hoarding", wa))
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		bodies[i] = string(body)
	}

	start := make(chan struct{})
	statuses := make([]int, len(slots))
	responseBodies := make([]string, len(slots))
	retryAfter := make([]string, len(slots))
	var wg sync.WaitGroup
	for i := range slots {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/bookings", strings.NewReader(bodies[index]))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			<-start
			handler.ServeHTTP(rec, req)
			statuses[index] = rec.Code
			responseBodies[index] = rec.Body.String()
			retryAfter[index] = rec.Header().Get("Retry-After")
		}(i)
	}
	close(start)
	wg.Wait()

	created, limited := 0, 0
	for i, status := range statuses {
		switch status {
		case http.StatusCreated:
			created++
		case http.StatusTooManyRequests:
			if !strings.Contains(responseBodies[i], "RATE_LIMITED") {
				t.Errorf("429 tanpa RATE_LIMITED: %s", responseBodies[i])
			}
			if retryAfter[i] == "" {
				t.Errorf("429 batas WA tanpa Retry-After: %s", responseBodies[i])
			}
			limited++
		default:
			t.Errorf("status tak terduga %d body %s", status, responseBodies[i])
		}
	}
	if created != 3 || limited != 1 {
		t.Errorf("created=%d limited=%d, want 3/1 (statuses=%v)", created, limited, statuses)
	}
	var active int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM bookings
		WHERE business_id = $1 AND tanggal = $2::date AND no_wa = $3
		  AND status IN ('menunggu', 'sedang_dilayani')`, businessA, date, "6281234567890").Scan(&active); err != nil {
		t.Fatalf("hitung booking aktif: %v", err)
	}
	if active != 3 {
		t.Errorf("baris aktif DB = %d, want 3", active)
	}
}
