package router_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"
)

// TestTableCapacityAndAutoCancel membuktikan issue #43 lewat HTTP penuh:
// usaha restaurant-cafe menerima booking paralel sampai total_tables,
// booking berikutnya 409 TABLES_FULL, dan booking menunggu yang
// expires_at-nya lewat menjadi batal/auto_expired_15m saat tiket dibaca
// (lazy sweep) sehingga mejanya bebas lagi. Auto-cancel juga berlaku
// untuk usaha time_slot.
func TestTableCapacityAndAutoCancel(t *testing.T) {
	handler, pool, _, activeServiceA, _ := setupIntegrationRouter(t)
	ctx := context.Background()

	var restoID, restoServiceID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO businesses (slug, nama_usaha, alamat, no_wa, jam_buka, jam_tutup, category)
		VALUES ('resto-a', 'Resto A', 'Jl. Resto', '6281234567892', '09:00', '21:00', 'restaurant-cafe')
		RETURNING id::text`).Scan(&restoID); err != nil {
		t.Fatalf("seed resto: %v", err)
	}
	var bookingMode string
	if err := pool.QueryRow(ctx,
		`SELECT booking_mode FROM businesses WHERE id = $1`, restoID).Scan(&bookingMode); err != nil {
		t.Fatalf("baca booking_mode resto: %v", err)
	}
	if bookingMode != "table_capacity" {
		t.Fatalf("booking_mode resto = %q, want table_capacity", bookingMode)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO services (business_id, nama_layanan, harga, durasi_menit, is_active, total_tables, max_guests)
		VALUES ($1, 'Meja Reguler', 0, 60, true, 2, 4) RETURNING id::text`,
		restoID).Scan(&restoServiceID); err != nil {
		t.Fatalf("seed layanan resto: %v", err)
	}

	date := futureDateNotWeekday(7, time.Monday)
	bookAt := func(jam, nama, wa string, jumlahTamu int) (*struct {
		Code int
		Body string
	}, map[string]any) {
		payload := publicBookingPayload("resto-a", restoServiceID, date, jam, nama, wa)
		payload["jumlah_tamu"] = jumlahTamu
		rec, _ := postPublicBooking(t, handler, payload)
		var envelope map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &envelope)
		return &struct {
			Code int
			Body string
		}{rec.Code, rec.Body.String()}, envelope
	}

	// jumlah_tamu melebihi max_guests=4 ditolak 400.
	if over, _ := bookAt("19:00", "Tamu Rombongan", "081234567800", 50); over.Code != http.StatusBadRequest {
		t.Fatalf("jumlah_tamu 50 > max_guests 4: status %d body %s, want 400", over.Code, over.Body)
	}

	first, firstBody := bookAt("19:00", "Tamu Satu", "081234567801", 3)
	if first.Code != http.StatusCreated {
		t.Fatalf("booking meja 1: status %d body %s", first.Code, first.Body)
	}
	data, _ := firstBody["data"].(map[string]any)
	if data["booking_mode"] != "table_capacity" || data["expires_at"] == nil {
		t.Errorf("response booking meja tidak memuat booking_mode/expires_at: %s", first.Body)
	}
	firstKode, _ := data["kode_booking"].(string)

	second, _ := bookAt("19:00", "Tamu Dua", "081234567802", 3)
	if second.Code != http.StatusCreated {
		t.Fatalf("booking meja 2 (paralel jam sama): status %d body %s", second.Code, second.Body)
	}

	third, thirdBody := bookAt("19:00", "Tamu Tiga", "081234567803", 3)
	if third.Code != http.StatusConflict {
		t.Fatalf("booking meja 3: status %d body %s, want 409", third.Code, third.Body)
	}
	if errObj, _ := thirdBody["error"].(map[string]any); errObj["code"] != "TABLES_FULL" {
		t.Errorf("error code booking meja 3 = %v, want TABLES_FULL (%s)", errObj["code"], third.Body)
	}

	// Kapasitas per jendela waktu: 19:00 penuh, tetapi 12:00 meja bebas.
	noon, noonBody := bookAt("12:00", "Tamu Siang", "081234567806", 2)
	if noon.Code != http.StatusCreated {
		t.Fatalf("booking 12:00 saat 19:00 penuh: status %d body %s", noon.Code, noon.Body)
	}
	noonData, _ := noonBody["data"].(map[string]any)
	noonKode, _ := noonData["kode_booking"].(string)
	if _, err := pool.Exec(ctx,
		`UPDATE bookings SET status = 'batal', cancel_reason = 'owner_cancel' WHERE kode_booking = $1`,
		noonKode); err != nil {
		t.Fatalf("batalkan booking siang: %v", err)
	}

	// Slots: sisa meja per slot; 19:00 penuh (0), slot lain masih ada,
	// field tingkat atas adalah minimum antar-slot (0).
	rec := doRequest(t, handler, http.MethodGet,
		"/api/v1/businesses/resto-a/slots?service_id="+restoServiceID+"&date="+date, "", nil, "")
	var slotEnvelope struct {
		Data struct {
			BookingMode     string `json:"booking_mode"`
			TotalTables     int    `json:"total_tables"`
			AvailableTables *int   `json:"available_tables"`
			Slots           []struct {
				JamMulai        string `json:"jam_mulai"`
				JamSelesai      string `json:"jam_selesai"`
				AvailableTables *int   `json:"available_tables"`
			} `json:"slots"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &slotEnvelope)
	if rec.Code != http.StatusOK || slotEnvelope.Data.BookingMode != "table_capacity" ||
		slotEnvelope.Data.TotalTables != 2 ||
		slotEnvelope.Data.AvailableTables == nil || *slotEnvelope.Data.AvailableTables != 0 ||
		len(slotEnvelope.Data.Slots) == 0 {
		t.Errorf("slots resto tidak sesuai: status %d body %s", rec.Code, rec.Body.String())
	}
	slotAvailable := map[string]*int{}
	for _, slot := range slotEnvelope.Data.Slots {
		slotAvailable[slot.JamMulai] = slot.AvailableTables
	}
	if got := slotAvailable["19:00"]; got == nil || *got != 0 {
		t.Errorf("available_tables slot 19:00 = %v, want 0", got)
	}
	if got := slotAvailable["12:00"]; got == nil || *got != 2 {
		t.Errorf("available_tables slot 12:00 = %v, want 2", got)
	}
	// Semantik kedatangan sama dengan guard: slot terakhir mulai sebelum
	// tutup 21:00 walau jam_selesai melewati tutup.
	last := slotEnvelope.Data.Slots[len(slotEnvelope.Data.Slots)-1]
	if last.JamMulai != "20:45" || last.JamSelesai != "21:45" {
		t.Errorf("slot terakhir = %s-%s, want 20:45-21:45", last.JamMulai, last.JamSelesai)
	}

	// Kedaluwarsakan booking pertama; membaca tiketnya harus membatalkan
	// otomatis (lazy sweep) dengan cancel_reason auto_expired_15m.
	if _, err := pool.Exec(ctx,
		`UPDATE bookings SET expires_at = NOW() - INTERVAL '1 minute' WHERE kode_booking = $1`,
		firstKode); err != nil {
		t.Fatalf("kedaluwarsakan booking: %v", err)
	}
	rec = doRequest(t, handler, http.MethodGet, "/api/v1/bookings/"+firstKode, "", nil, "")
	var ticketEnvelope struct {
		Data struct {
			Status       string  `json:"status"`
			CancelReason *string `json:"cancel_reason"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &ticketEnvelope)
	if ticketEnvelope.Data.Status != "batal" ||
		ticketEnvelope.Data.CancelReason == nil ||
		*ticketEnvelope.Data.CancelReason != "auto_expired_15m" {
		t.Errorf("tiket kedaluwarsa tidak auto-cancel: %s", rec.Body.String())
	}

	// Meja bebas lagi: booking baru di jam yang sama diterima.
	fourth, _ := bookAt("19:00", "Tamu Empat", "081234567804", 3)
	if fourth.Code != http.StatusCreated {
		t.Fatalf("booking setelah auto-cancel: status %d body %s", fourth.Code, fourth.Body)
	}

	// Auto-cancel berlaku juga untuk time_slot (usaha-a).
	rec, envelope := postPublicBooking(t, handler,
		publicBookingPayload("usaha-a", activeServiceA, date, "10:00", "Budi Slot", "081234567805"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("booking time_slot: status %d body %s", rec.Code, rec.Body.String())
	}
	if _, err := pool.Exec(ctx,
		`UPDATE bookings SET expires_at = NOW() - INTERVAL '1 minute' WHERE kode_booking = $1`,
		envelope.Data.KodeBooking); err != nil {
		t.Fatalf("kedaluwarsakan booking time_slot: %v", err)
	}
	rec = doRequest(t, handler, http.MethodGet, "/api/v1/bookings/"+envelope.Data.KodeBooking, "", nil, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &ticketEnvelope)
	if ticketEnvelope.Data.Status != "batal" ||
		ticketEnvelope.Data.CancelReason == nil ||
		*ticketEnvelope.Data.CancelReason != "auto_expired_15m" {
		t.Errorf("tiket time_slot kedaluwarsa tidak auto-cancel: %s", rec.Body.String())
	}
}

// TestTableCapacityConcurrency membuktikan kapasitas meja atomik: 10
// request paralel pada total_tables=2 menghasilkan tepat 2 diterima dan
// 8 ditolak 409 TABLES_FULL.
func TestTableCapacityConcurrency(t *testing.T) {
	handler, pool, _, _, _ := setupIntegrationRouter(t)
	ctx := context.Background()

	var restoID, serviceID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO businesses (slug, nama_usaha, alamat, no_wa, jam_buka, jam_tutup, category)
		VALUES ('resto-paralel', 'Resto Paralel', 'Jl. Paralel', '6281234567893', '09:00', '21:00', 'restaurant-cafe')
		RETURNING id::text`).Scan(&restoID); err != nil {
		t.Fatalf("seed resto: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO services (business_id, nama_layanan, harga, durasi_menit, is_active, total_tables, max_guests)
		VALUES ($1, 'Meja Paralel', 0, 60, true, 2, 4) RETURNING id::text`,
		restoID).Scan(&serviceID); err != nil {
		t.Fatalf("seed layanan: %v", err)
	}

	date := futureDateNotWeekday(7, time.Monday)
	const attempts = 10
	codes := make([]int, attempts)
	var wg sync.WaitGroup
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			payload := publicBookingPayload("resto-paralel", serviceID, date, "19:00",
				fmt.Sprintf("Tamu Paralel %d", i), fmt.Sprintf("0812345678%02d", i))
			rec, _ := postPublicBooking(t, handler, payload)
			codes[i] = rec.Code
		}(i)
	}
	wg.Wait()

	created, full := 0, 0
	for _, code := range codes {
		switch code {
		case http.StatusCreated:
			created++
		case http.StatusConflict:
			full++
		default:
			t.Errorf("status tak terduga %d", code)
		}
	}
	if created != 2 || full != attempts-2 {
		t.Errorf("paralel total_tables=2: created=%d full=%d, want 2/%d", created, full, attempts-2)
	}
}
