package router_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type businessStatusEnvelope struct {
	Success bool `json:"success"`
	Data    struct {
		Business struct {
			FotoUtama          *string  `json:"foto_utama"`
			GaleriFoto         []string `json:"galeri_foto"`
			StatusToko         string   `json:"status_toko"`
			TutupSampaiTanggal *string  `json:"tutup_sampai_tanggal"`
			TanggalLiburKhusus []string `json:"tanggal_libur_khusus"`
		} `json:"business"`
		CancelledCount int `json:"cancelled_count"`
	} `json:"data"`
	Error struct {
		Code    string         `json:"code"`
		Details map[string]any `json:"details"`
	} `json:"error"`
}

func patchBusinessStatus(
	t *testing.T, handler http.Handler, session *http.Cookie, body string, origin string,
) (*http.Response, businessStatusEnvelope) {
	t.Helper()
	rec := doRequest(t, handler, http.MethodPatch, "/api/v1/admin/business/status", body, session, origin)
	var envelope businessStatusEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &envelope)
	return rec.Result(), envelope
}

func statusPayload(mutate func(map[string]any)) map[string]any {
	payload := validBusinessPayload()
	payload["hari_libur_rutin"] = []int{1}
	payload["tanggal_libur_khusus"] = []string{"2027-01-01"}
	if mutate != nil {
		mutate(payload)
	}
	return payload
}

func dayOffset(offset int) string {
	jakarta, _ := time.LoadLocation("Asia/Jakarta")
	return time.Now().In(jakarta).AddDate(0, 0, offset).Format("2006-01-02")
}

func nextNonMonday(offset int) string {
	jakarta, _ := time.LoadLocation("Asia/Jakarta")
	day := time.Now().In(jakarta).AddDate(0, 0, offset)
	for day.Weekday() == time.Monday {
		day = day.AddDate(0, 0, 1)
	}
	return day.Format("2006-01-02")
}

// TestBusinessMediaAndStatusEndpoints_EndToEnd membuktikan issue #35 lewat
// HTTP penuh dengan PostgreSQL nyata: foto utama/galeri/status toko pada
// profil publik dan admin, validasi input, PATCH /admin/business/status
// (close_finish_queue, close_cancel_all, reopen_*), penolakan booking &
// slot saat toko tutup, serta isolasi tenant.
func TestBusinessMediaAndStatusEndpoints_EndToEnd(t *testing.T) {
	handler, pool, session, activeServiceA, _ := setupIntegrationRouter(t)
	ctx := context.Background()

	var businessA, businessB string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM businesses WHERE slug = 'usaha-a'`).Scan(&businessA); err != nil {
		t.Fatalf("ambil business A: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT id::text FROM businesses WHERE slug = 'usaha-b'`).Scan(&businessB); err != nil {
		t.Fatalf("ambil business B: %v", err)
	}
	today := dayOffset(0)
	tomorrow := dayOffset(1)
	dayAfter := dayOffset(2)

	// 1. Default seed: open, galeri [], foto & tutup null pada admin & publik.
	for _, path := range []string{"/api/v1/admin/business", "/api/v1/businesses/usaha-a"} {
		var cookie *http.Cookie
		if strings.HasPrefix(path, "/api/v1/admin") {
			cookie = session
		}
		rec := doRequest(t, handler, http.MethodGet, path, "", cookie, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status %d body %s", path, rec.Code, rec.Body.String())
		}
		for _, want := range []string{
			`"status_toko":"open"`, `"galeri_foto":[]`, `"foto_utama":null`, `"tutup_sampai_tanggal":null`,
		} {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("GET %s tidak memuat %s: %s", path, want, rec.Body.String())
			}
		}
	}

	// 2. PUT dengan foto/galeri/status/tutup: tersimpan, dikembalikan, dan tampil publik.
	foto := "https://cdn.example.com/tempat/utama.jpg"
	galeri := []string{"https://cdn.example.com/1.jpg", "https://cdn.example.com/2.jpg"}
	putBody := marshalPayload(t, statusPayload(func(p map[string]any) {
		p["foto_utama"] = foto
		p["galeri_foto"] = galeri
		p["status_toko"] = "closed"
		p["tutup_sampai_tanggal"] = tomorrow
	}))
	rec := doRequest(t, handler, http.MethodPut, "/api/v1/admin/business", putBody, session, testOrigin)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT media status %d body %s", rec.Code, rec.Body.String())
	}
	var putEnv businessStatusEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &putEnv); err != nil {
		t.Fatalf("decode PUT: %v", err)
	}
	got := putEnv.Data.Business
	if got.FotoUtama == nil || *got.FotoUtama != foto {
		t.Errorf("PUT foto_utama = %v", got.FotoUtama)
	}
	if len(got.GaleriFoto) != 2 || got.GaleriFoto[0] != galeri[0] || got.GaleriFoto[1] != galeri[1] {
		t.Errorf("PUT galeri_foto = %v", got.GaleriFoto)
	}
	if got.StatusToko != "closed" || got.TutupSampaiTanggal == nil || *got.TutupSampaiTanggal != tomorrow {
		t.Errorf("PUT status = %q tutup = %v", got.StatusToko, got.TutupSampaiTanggal)
	}

	rec = doRequest(t, handler, http.MethodGet, "/api/v1/businesses/usaha-a", "", nil, "")
	for _, want := range []string{
		`"foto_utama":"` + foto + `"`, `"galeri_foto":["` + galeri[0] + `","` + galeri[1] + `"]`,
		`"status_toko":"closed"`, `"tutup_sampai_tanggal":"` + tomorrow + `"`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("profil publik setelah PUT tidak memuat %s: %s", want, rec.Body.String())
		}
	}

	var dbFoto *string
	var dbStatus string
	var dbTutup *string
	if err := pool.QueryRow(ctx, `
		SELECT foto_utama, status_toko, tutup_sampai_tanggal::text
		FROM businesses WHERE id = $1`, businessA).Scan(&dbFoto, &dbStatus, &dbTutup); err != nil {
		t.Fatalf("cek kolom DB: %v", err)
	}
	if dbFoto == nil || *dbFoto != foto || dbStatus != "closed" || dbTutup == nil || *dbTutup != tomorrow {
		t.Errorf("kolom DB tidak sesuai: foto=%v status=%s tutup=%v", dbFoto, dbStatus, dbTutup)
	}
	// Galeri tersimpan di tabel ternormalisasi business_photos (sort_order 1..n).
	photoRows, err := pool.Query(ctx, `
		SELECT url FROM business_photos WHERE business_id = $1 ORDER BY sort_order ASC`, businessA)
	if err != nil {
		t.Fatalf("query business_photos: %v", err)
	}
	var dbPhotos []string
	for photoRows.Next() {
		var url string
		if err := photoRows.Scan(&url); err != nil {
			t.Fatalf("scan business_photos: %v", err)
		}
		dbPhotos = append(dbPhotos, url)
	}
	photoRows.Close()
	if len(dbPhotos) != 2 || dbPhotos[0] != galeri[0] || dbPhotos[1] != galeri[1] {
		t.Errorf("business_photos DB = %v, want %v", dbPhotos, galeri)
	}

	// 3. PUT tanpa field media mempertahankan nilai lama.
	rec = doRequest(t, handler, http.MethodPut, "/api/v1/admin/business",
		marshalPayload(t, statusPayload(nil)), session, testOrigin)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT tanpa media status %d body %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{`"foto_utama":"` + foto + `"`, `"status_toko":"closed"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("PUT tanpa media tidak mempertahankan %s: %s", want, rec.Body.String())
		}
	}

	// 4. PUT field media/status invalid -> 400 VALIDATION_ERROR dengan detail field.
	invalidCases := map[string]struct {
		mutate func(map[string]any)
		field  string
	}{
		"foto http":       {func(p map[string]any) { p["foto_utama"] = "http://cdn.example.com/a.jpg" }, "foto_utama"},
		"foto javascript": {func(p map[string]any) { p["foto_utama"] = "javascript:alert(1)" }, "foto_utama"},
		"galeri 7 foto": {func(p map[string]any) {
			p["galeri_foto"] = []string{"https://a.test/1", "https://a.test/2", "https://a.test/3", "https://a.test/4", "https://a.test/5", "https://a.test/6", "https://a.test/7"}
		}, "galeri_foto"},
		"galeri elemen http": {func(p map[string]any) { p["galeri_foto"] = []string{"http://a.test/1"} }, "galeri_foto"},
		"status asing":       {func(p map[string]any) { p["status_toko"] = "tutup" }, "status_toko"},
		"tutup invalid":      {func(p map[string]any) { p["tutup_sampai_tanggal"] = "2026-02-30" }, "tutup_sampai_tanggal"},
	}
	for name, tc := range invalidCases {
		body := marshalPayload(t, statusPayload(tc.mutate))
		rec = doRequest(t, handler, http.MethodPut, "/api/v1/admin/business", body, session, testOrigin)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "VALIDATION_ERROR") ||
			!strings.Contains(rec.Body.String(), tc.field) {
			t.Errorf("PUT invalid %s status %d body %s, want 400 dengan field %s",
				name, rec.Code, rec.Body.String(), tc.field)
		}
	}

	// 5. PUT mengosongkan media & membuka toko; status_toko=open menormalkan
	// tutup_sampai_tanggal menjadi null walau klien mengirim tanggal (constraint
	// chk_business_status_tutup #42).
	rec = doRequest(t, handler, http.MethodPut, "/api/v1/admin/business",
		marshalPayload(t, statusPayload(func(p map[string]any) {
			p["foto_utama"] = ""
			p["galeri_foto"] = []string{}
			p["status_toko"] = "open"
			p["tutup_sampai_tanggal"] = tomorrow
		})), session, testOrigin)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT clear media status %d body %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"foto_utama":null`, `"galeri_foto":[]`, `"status_toko":"open"`, `"tutup_sampai_tanggal":null`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("PUT clear tidak memuat %s: %s", want, rec.Body.String())
		}
	}
	var normalizedTutup *string
	if err := pool.QueryRow(ctx,
		`SELECT tutup_sampai_tanggal::text FROM businesses WHERE id = $1`, businessA).Scan(&normalizedTutup); err != nil {
		t.Fatalf("cek tutup_sampai_tanggal: %v", err)
	}
	if normalizedTutup != nil {
		t.Errorf("status_toko=open harus mengosongkan tutup_sampai_tanggal, dapat %q", *normalizedTutup)
	}
	var photosAfterClear int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM business_photos WHERE business_id = $1`, businessA).Scan(&photosAfterClear); err != nil {
		t.Fatalf("hitung business_photos: %v", err)
	}
	if photosAfterClear != 0 {
		t.Errorf("galeri_foto=[] harus menghapus business_photos, sisa %d", photosAfterClear)
	}

	// 6. PATCH status: auth, CSRF, validasi.
	if res, _ := patchBusinessStatus(t, handler, nil, `{"action":"reopen_now"}`, testOrigin); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("PATCH tanpa cookie status %d, want 401", res.StatusCode)
	}
	if res, _ := patchBusinessStatus(t, handler, session, `{"action":"reopen_now"}`, "https://evil.example.com"); res.StatusCode != http.StatusForbidden {
		t.Errorf("PATCH origin asing status %d, want 403", res.StatusCode)
	}
	for _, invalid := range []struct {
		body  string
		field string
	}{
		{`{"action":"tutup_toko"}`, "action"},
		{`{"action":""}`, "action"},
		{`{"action":"close_cancel_all","date":"2026-02-30"}`, "date"},
		{`{"action":"reopen_now","business_id":"tenant-lain"}`, "business_id"},
	} {
		res, env := patchBusinessStatus(t, handler, session, invalid.body, testOrigin)
		if res.StatusCode != http.StatusBadRequest || env.Error.Code != "VALIDATION_ERROR" {
			t.Errorf("PATCH invalid %s status %d code %q, want 400 VALIDATION_ERROR", invalid.body, res.StatusCode, env.Error.Code)
		}
		if invalid.field != "business_id" {
			if _, ok := env.Error.Details[invalid.field]; !ok {
				t.Errorf("PATCH invalid %s details %v tidak memuat %q", invalid.body, env.Error.Details, invalid.field)
			}
		}
	}

	// 7. close_finish_queue: status closing_after_queue dengan
	// tutup_sampai_tanggal = besok (kedaluwarsa otomatis), booking baru hari
	// ini ditolak (STORE_CLOSED), slot hari ini kosong, booking tanggal
	// mendatang tetap bisa.
	res, env := patchBusinessStatus(t, handler, session, `{"action":"close_finish_queue"}`, testOrigin)
	if res.StatusCode != http.StatusOK || env.Data.Business.StatusToko != "closing_after_queue" ||
		env.Data.Business.TutupSampaiTanggal == nil || *env.Data.Business.TutupSampaiTanggal != tomorrow ||
		env.Data.CancelledCount != 0 {
		t.Fatalf("close_finish_queue status %d env %+v", res.StatusCode, env)
	}
	rec = doRequest(t, handler, http.MethodGet,
		fmt.Sprintf("/api/v1/businesses/usaha-a/slots?service_id=%s&date=%s", activeServiceA, today), "", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("slots hari ini status %d body %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"slots":[]`) {
		t.Errorf("slot hari ini harus kosong saat closing_after_queue: %s", rec.Body.String())
	}
	rec, bookingEnv := postPublicBooking(t, handler,
		publicBookingPayload("usaha-a", activeServiceA, today, "10:00", "Budi Santoso", "081234567890"))
	if rec.Code != http.StatusBadRequest || bookingEnv.Error.Code != "STORE_CLOSED" {
		t.Errorf("booking hari ini saat closing_after_queue status %d code %q, want 400 STORE_CLOSED (body %s)",
			rec.Code, bookingEnv.Error.Code, rec.Body.String())
	}
	futureDate := nextNonMonday(7)
	rec, _ = postPublicBooking(t, handler,
		publicBookingPayload("usaha-a", activeServiceA, futureDate, "10:00", "Budi Santoso", "081234567890"))
	if rec.Code != http.StatusCreated {
		t.Errorf("booking tanggal mendatang saat closing_after_queue status %d body %s, want 201",
			rec.Code, rec.Body.String())
	}

	// 8. close_cancel_all dengan tanggal: batalkan booking aktif tanggal itu secara atomik.
	cancelDate := nextNonMonday(12)
	otherDate := nextNonMonday(21)
	if cancelDate == futureDate {
		cancelDate = nextNonMonday(13)
	}
	insertBooking := func(bID, sID, kode, tanggal, mulai, selesai, status string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
			INSERT INTO bookings (business_id, service_id, kode_booking, nama_pelanggan,
				no_wa, tanggal, jam_mulai, jam_selesai, status, sumber)
			VALUES ($1, $2, $3, 'Pelanggan Tes', '6281234567890', $4::date, $5::time, $6::time, $7, 'online')`,
			bID, sID, kode, tanggal, mulai, selesai, status); err != nil {
			t.Fatalf("insert booking %s: %v", kode, err)
		}
	}
	insertBooking(businessA, activeServiceA, "INV-AAAAAA", cancelDate, "09:00", "09:30", "menunggu")
	insertBooking(businessA, activeServiceA, "INV-BBBBBB", cancelDate, "10:00", "10:30", "sedang_dilayani")
	insertBooking(businessA, activeServiceA, "INV-CCCCCC", cancelDate, "11:00", "11:30", "selesai")
	insertBooking(businessA, activeServiceA, "INV-DDDDDD", cancelDate, "12:00", "12:30", "batal")
	insertBooking(businessA, activeServiceA, "INV-EEEEEE", otherDate, "09:00", "09:30", "menunggu")

	res, env = patchBusinessStatus(t, handler, session,
		`{"action":"close_cancel_all","date":"`+cancelDate+`"}`, testOrigin)
	if res.StatusCode != http.StatusOK || env.Data.Business.StatusToko != "closed" ||
		env.Data.CancelledCount != 2 {
		t.Fatalf("close_cancel_all status %d env %+v", res.StatusCode, env)
	}
	for kode, want := range map[string]string{
		"INV-AAAAAA": "batal", "INV-BBBBBB": "batal", "INV-CCCCCC": "selesai",
		"INV-DDDDDD": "batal", "INV-EEEEEE": "menunggu",
	} {
		var got string
		if err := pool.QueryRow(ctx, `SELECT status FROM bookings WHERE kode_booking = $1`, kode).Scan(&got); err != nil {
			t.Fatalf("cek booking %s: %v", kode, err)
		}
		if got != want {
			t.Errorf("booking %s status = %q, want %q", kode, got, want)
		}
	}
	// Toko closed tanpa tutup_sampai: booking tanggal mendatang pun ditolak.
	rec, bookingEnv = postPublicBooking(t, handler,
		publicBookingPayload("usaha-a", activeServiceA, futureDate, "11:00", "Budi Santoso", "081234567890"))
	if rec.Code != http.StatusBadRequest || bookingEnv.Error.Code != "STORE_CLOSED" {
		t.Errorf("booking saat closed status %d code %q, want 400 STORE_CLOSED", rec.Code, bookingEnv.Error.Code)
	}

	// close_cancel_all tanpa date: tanggal default = hari ini zona waktu usaha.
	insertBooking(businessA, activeServiceA, "INV-GGGGGG", today, "09:00", "09:30", "menunggu")
	res, env = patchBusinessStatus(t, handler, session, `{"action":"close_cancel_all"}`, testOrigin)
	if res.StatusCode != http.StatusOK || env.Data.CancelledCount != 1 {
		t.Fatalf("close_cancel_all default date status %d env %+v", res.StatusCode, env)
	}
	var todayStatus string
	if err := pool.QueryRow(ctx, `SELECT status FROM bookings WHERE kode_booking = 'INV-GGGGGG'`).Scan(&todayStatus); err != nil {
		t.Fatalf("cek booking hari ini: %v", err)
	}
	if todayStatus != "batal" {
		t.Errorf("booking hari ini status = %q, want batal", todayStatus)
	}

	// 9. reopen_now: open, hapus tutup_sampai_tanggal & libur khusus hari ini.
	if _, err := pool.Exec(ctx, `
		INSERT INTO business_special_holidays (business_id, holiday_date) VALUES ($1, $2::date)
		ON CONFLICT DO NOTHING`, businessA, today); err != nil {
		t.Fatalf("seed libur khusus hari ini: %v", err)
	}
	rec = doRequest(t, handler, http.MethodPut, "/api/v1/admin/business",
		marshalPayload(t, statusPayload(func(p map[string]any) {
			p["status_toko"] = "closed"
			p["tutup_sampai_tanggal"] = tomorrow
		})), session, testOrigin)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT tutup besok status %d body %s", rec.Code, rec.Body.String())
	}
	res, env = patchBusinessStatus(t, handler, session, `{"action":"reopen_now"}`, testOrigin)
	if res.StatusCode != http.StatusOK || env.Data.Business.StatusToko != "open" ||
		env.Data.Business.TutupSampaiTanggal != nil {
		t.Fatalf("reopen_now status %d env %+v", res.StatusCode, env)
	}
	for _, holiday := range env.Data.Business.TanggalLiburKhusus {
		if holiday == today {
			t.Errorf("libur khusus hari ini masih ada setelah reopen_now: %v", env.Data.Business.TanggalLiburKhusus)
		}
	}
	if len(env.Data.Business.TanggalLiburKhusus) != 1 || env.Data.Business.TanggalLiburKhusus[0] != "2027-01-01" {
		t.Errorf("libur khusus lain harus tetap ada: %v", env.Data.Business.TanggalLiburKhusus)
	}
	var holidayCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM business_special_holidays WHERE business_id = $1 AND holiday_date = $2::date`,
		businessA, today).Scan(&holidayCount); err != nil {
		t.Fatalf("cek libur khusus DB: %v", err)
	}
	if holidayCount != 0 {
		t.Errorf("libur khusus hari ini masih di DB: %d", holidayCount)
	}

	// 10. reopen_tomorrow & reopen_day_after_tomorrow: closed + tutup_sampai_tanggal.
	res, env = patchBusinessStatus(t, handler, session, `{"action":"reopen_tomorrow"}`, testOrigin)
	if res.StatusCode != http.StatusOK || env.Data.Business.StatusToko != "closed" ||
		env.Data.Business.TutupSampaiTanggal == nil || *env.Data.Business.TutupSampaiTanggal != tomorrow {
		t.Fatalf("reopen_tomorrow status %d env %+v", res.StatusCode, env)
	}
	res, env = patchBusinessStatus(t, handler, session, `{"action":"reopen_day_after_tomorrow"}`, testOrigin)
	if res.StatusCode != http.StatusOK || env.Data.Business.StatusToko != "closed" ||
		env.Data.Business.TutupSampaiTanggal == nil || *env.Data.Business.TutupSampaiTanggal != dayAfter {
		t.Fatalf("reopen_day_after_tomorrow status %d env %+v", res.StatusCode, env)
	}
	// Hari ini masih sebelum tutup_sampai -> booking hari ini ditolak.
	rec, bookingEnv = postPublicBooking(t, handler,
		publicBookingPayload("usaha-a", activeServiceA, today, "10:00", "Budi Santoso", "081234567890"))
	if rec.Code != http.StatusBadRequest || bookingEnv.Error.Code != "STORE_CLOSED" {
		t.Errorf("booking hari ini saat closed sampai besok status %d code %q, want 400 STORE_CLOSED",
			rec.Code, bookingEnv.Error.Code)
	}

	// 11. Isolasi tenant: status/foto usaha B tidak tersentuh aksi admin A.
	var statusB string
	var fotoB *string
	if err := pool.QueryRow(ctx,
		`SELECT status_toko, foto_utama FROM businesses WHERE id = $1`, businessB).Scan(&statusB, &fotoB); err != nil {
		t.Fatalf("cek business B: %v", err)
	}
	if statusB != "open" || fotoB != nil {
		t.Errorf("business B berubah oleh admin A: status=%q foto=%v", statusB, fotoB)
	}
}

// TestBusinessStatusEndpoint_CloseCancelAllVsConcurrentBooking membuktikan
// perbaikan race review PR #39: close_cancel_all berjalan bersamaan dengan
// booking baru untuk tanggal yang sama. Transaksi booking mengunci baris
// businesses (FOR UPDATE) sehingga kedua transaksi terserialisasi; hasilnya
// booking baru selalu ditolak STORE_CLOSED atau sudah ikut dibatalkan, tidak
// pernah tersisa booking aktif di toko tertutup.
func TestBusinessStatusEndpoint_CloseCancelAllVsConcurrentBooking(t *testing.T) {
	handler, pool, session, activeServiceA, _ := setupIntegrationRouter(t)
	ctx := context.Background()

	var businessA string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM businesses WHERE slug = 'usaha-a'`).Scan(&businessA); err != nil {
		t.Fatalf("ambil business A: %v", err)
	}
	date := nextNonMonday(14)
	rounds := 6
	for round := 0; round < rounds; round++ {
		res, env := patchBusinessStatus(t, handler, session, `{"action":"reopen_now"}`, testOrigin)
		if res.StatusCode != http.StatusOK || env.Data.Business.StatusToko != "open" {
			t.Fatalf("round %d reopen_now status %d env %+v", round, res.StatusCode, env)
		}

		// Jam & WA berbeda tiap ronde agar tidak bentrok slot/batas WA.
		jam := fmt.Sprintf("%02d:%02d", 9+round/2, (round%2)*30)
		wa := fmt.Sprintf("0812345678%02d", 10+round)
		bookingBody := marshalPayload(t, publicBookingPayload(
			"usaha-a", activeServiceA, date, jam, "Konkuren", wa))
		closeBody := `{"action":"close_cancel_all","date":"` + date + `"}`

		start := make(chan struct{})
		var wg sync.WaitGroup
		var bookingRec, closeRec *httptest.ResponseRecorder
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			req := httptest.NewRequest(http.MethodPost, "/api/v1/bookings", strings.NewReader(bookingBody))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			bookingRec = rec
		}()
		go func() {
			defer wg.Done()
			<-start
			req := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/business/status", strings.NewReader(closeBody))
			req.Header.Set("Content-Type", "application/json")
			req.AddCookie(session)
			req.Header.Set("Origin", testOrigin)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			closeRec = rec
		}()
		close(start)
		wg.Wait()

		if closeRec.Code != http.StatusOK {
			t.Fatalf("round %d close_cancel_all status %d body %s", round, closeRec.Code, closeRec.Body.String())
		}
		var bookingEnv publicBookingEnvelope
		_ = json.Unmarshal(bookingRec.Body.Bytes(), &bookingEnv)
		switch bookingRec.Code {
		case http.StatusCreated:
			// Booking menang lebih dulu: close_cancel_all wajib membatalkannya.
			var kode, status string
			if err := pool.QueryRow(ctx,
				`SELECT kode_booking, status FROM bookings WHERE kode_booking = $1`,
				bookingEnv.Data.KodeBooking).Scan(&kode, &status); err != nil {
				t.Fatalf("round %d cek booking %s: %v", round, bookingEnv.Data.KodeBooking, err)
			}
			if status != "batal" {
				t.Errorf("round %d booking %s lolos aktif setelah close_cancel_all: status %q",
					round, kode, status)
			}
		case http.StatusBadRequest:
			if bookingEnv.Error.Code != "STORE_CLOSED" {
				t.Errorf("round %d booking ditolak code %q, want STORE_CLOSED (body %s)",
					round, bookingEnv.Error.Code, bookingRec.Body.String())
			}
		default:
			t.Fatalf("round %d booking status %d body %s", round, bookingRec.Code, bookingRec.Body.String())
		}

		var active int
		if err := pool.QueryRow(ctx, `
			SELECT count(*) FROM bookings
			WHERE business_id = $1 AND tanggal = $2::date AND status IN ('menunggu', 'sedang_dilayani')`,
			businessA, date).Scan(&active); err != nil {
			t.Fatalf("round %d hitung booking aktif: %v", round, err)
		}
		if active != 0 {
			t.Errorf("round %d masih ada %d booking aktif di toko tertutup", round, active)
		}
	}
}
