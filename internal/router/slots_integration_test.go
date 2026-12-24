package router_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

type slotListEnvelope struct {
	Success bool `json:"success"`
	Data    struct {
		Date          string  `json:"date"`
		IsHoliday     bool    `json:"is_holiday"`
		HolidayReason *string `json:"holiday_reason"`
		ServiceID     string  `json:"service_id"`
		DurasiMenit   int     `json:"durasi_menit"`
		Slots         []struct {
			JamMulai   string `json:"jam_mulai"`
			JamSelesai string `json:"jam_selesai"`
		} `json:"slots"`
	} `json:"data"`
}

// futureDateNotWeekday mencari tanggal mendatang (mulai offset hari dari
// hari ini Asia/Jakarta) yang weekday-nya bukan excluded.
func futureDateNotWeekday(offset int, excluded time.Weekday) string {
	jakarta, _ := time.LoadLocation("Asia/Jakarta")
	day := time.Now().In(jakarta).AddDate(0, 0, offset)
	for day.Weekday() == excluded {
		day = day.AddDate(0, 0, 1)
	}
	return day.Format("2006-01-02")
}

func futureWeekday(weekday time.Weekday) string {
	jakarta, _ := time.LoadLocation("Asia/Jakarta")
	day := time.Now().In(jakarta).AddDate(0, 0, 1)
	for day.Weekday() != weekday {
		day = day.AddDate(0, 0, 1)
	}
	return day.Format("2006-01-02")
}

// TestSlotsEndpoint_EndToEnd membuktikan issue #8 lewat HTTP penuh dengan
// PostgreSQL nyata: slot kosong akurat terhadap booking aktif/batal,
// istirahat, libur rutin/khusus, layanan nonaktif, tenant lain, dan
// input invalid. Usaha A seed: buka 09:00-20:00, istirahat 12:00-13:00,
// libur rutin Senin, layanan aktif 30 menit.
func TestSlotsEndpoint_EndToEnd(t *testing.T) {
	handler, pool, _, activeServiceA, serviceB := setupIntegrationRouter(t)
	ctx := context.Background()

	var businessA, inactiveServiceA string
	if err := pool.QueryRow(ctx,
		`SELECT id::text FROM businesses WHERE slug = 'usaha-a'`).Scan(&businessA); err != nil {
		t.Fatalf("ambil business A: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT id::text FROM services WHERE business_id = $1 AND NOT is_active`,
		businessA).Scan(&inactiveServiceA); err != nil {
		t.Fatalf("ambil layanan nonaktif A: %v", err)
	}

	date := futureDateNotWeekday(7, time.Monday)
	insertBooking := func(kode, jamMulai, jamSelesai, status string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
			INSERT INTO bookings (business_id, service_id, kode_booking, nama_pelanggan,
				no_wa, tanggal, jam_mulai, jam_selesai, status, sumber)
			VALUES ($1, $2, $3, 'Pelanggan Tes', '6281234567890', $4::date, $5::time, $6::time, $7, 'online')`,
			businessA, activeServiceA, kode, date, jamMulai, jamSelesai, status); err != nil {
			t.Fatalf("seed booking %s: %v", kode, err)
		}
	}
	insertBooking("INV-TES001", "10:00", "10:30", "menunggu")        // mengunci
	insertBooking("INV-TES002", "11:00", "11:30", "batal")           // tidak mengunci
	insertBooking("INV-TES003", "14:00", "14:30", "sedang_dilayani") // mengunci
	insertBooking("INV-TES004", "15:00", "15:30", "selesai")         // tidak mengunci

	getSlots := func(slug, serviceID, slotDate string) (int, slotListEnvelope, string) {
		t.Helper()
		path := fmt.Sprintf("/api/v1/businesses/%s/slots?service_id=%s&date=%s", slug, serviceID, slotDate)
		rec := doRequest(t, handler, http.MethodGet, path, "", nil, "")
		var envelope slotListEnvelope
		_ = json.Unmarshal(rec.Body.Bytes(), &envelope)
		return rec.Code, envelope, rec.Body.String()
	}
	starts := func(envelope slotListEnvelope) map[string]bool {
		result := map[string]bool{}
		for _, slot := range envelope.Data.Slots {
			result[slot.JamMulai] = true
		}
		return result
	}

	// Happy path: booking aktif menghilangkan slot beririsan saja.
	code, envelope, body := getSlots("usaha-a", activeServiceA, date)
	if code != http.StatusOK || !envelope.Success {
		t.Fatalf("slots status %d body %s", code, body)
	}
	if envelope.Data.Date != date || envelope.Data.ServiceID != activeServiceA ||
		envelope.Data.DurasiMenit != 30 || envelope.Data.IsHoliday || envelope.Data.HolidayReason != nil {
		t.Errorf("field response tidak sesuai kontrak: %s", body)
	}
	got := starts(envelope)
	for start, want := range map[string]bool{
		"09:00": true, "09:30": true, "10:00": false, "10:30": true,
		"11:00": true, // batal tidak mengunci
		"11:30": true, // selesai tepat istirahat
		"11:45": false, "12:00": false, "13:00": true,
		"14:00": false, // sedang_dilayani mengunci
		"15:00": true,  // selesai tidak mengunci
		"19:30": true, "19:45": false,
	} {
		if got[start] != want {
			t.Errorf("slot %s present=%v, want %v", start, got[start], want)
		}
	}

	// Libur rutin Senin.
	monday := futureWeekday(time.Monday)
	code, envelope, body = getSlots("usaha-a", activeServiceA, monday)
	if code != http.StatusOK || !envelope.Data.IsHoliday ||
		envelope.Data.HolidayReason == nil || *envelope.Data.HolidayReason != "weekly" ||
		len(envelope.Data.Slots) != 0 {
		t.Errorf("libur rutin status %d body %s", code, body)
	}

	// Libur khusus.
	special := futureDateNotWeekday(14, time.Monday)
	if _, err := pool.Exec(ctx, `
		INSERT INTO business_special_holidays (business_id, holiday_date) VALUES ($1, $2::date)`,
		businessA, special); err != nil {
		t.Fatalf("seed libur khusus: %v", err)
	}
	code, envelope, body = getSlots("usaha-a", activeServiceA, special)
	if code != http.StatusOK || !envelope.Data.IsHoliday ||
		envelope.Data.HolidayReason == nil || *envelope.Data.HolidayReason != "special" ||
		len(envelope.Data.Slots) != 0 {
		t.Errorf("libur khusus status %d body %s", code, body)
	}

	// Tanggal lampau: 200 slots kosong, bukan libur.
	jakarta, _ := time.LoadLocation("Asia/Jakarta")
	past := time.Now().In(jakarta).AddDate(0, 0, -3)
	for past.Weekday() == time.Monday {
		past = past.AddDate(0, 0, -1)
	}
	code, envelope, body = getSlots("usaha-a", activeServiceA, past.Format("2006-01-02"))
	if code != http.StatusOK || envelope.Data.IsHoliday || len(envelope.Data.Slots) != 0 {
		t.Errorf("tanggal lampau status %d body %s", code, body)
	}

	// Layanan nonaktif milik usaha ini: 400 SERVICE_INACTIVE.
	code, _, body = getSlots("usaha-a", inactiveServiceA, date)
	if code != http.StatusBadRequest || !strings.Contains(body, "SERVICE_INACTIVE") {
		t.Errorf("layanan nonaktif status %d body %s", code, body)
	}

	// Layanan tenant lain dan slug asing: 404 seragam.
	code, _, body = getSlots("usaha-a", serviceB, date)
	if code != http.StatusNotFound || !strings.Contains(body, "NOT_FOUND") {
		t.Errorf("layanan tenant lain status %d body %s", code, body)
	}
	code, _, body = getSlots("tidak-ada", activeServiceA, date)
	if code != http.StatusNotFound || !strings.Contains(body, "NOT_FOUND") {
		t.Errorf("slug asing status %d body %s", code, body)
	}

	// Tanggal invalid dan query hilang: 400 VALIDATION_ERROR.
	code, _, body = getSlots("usaha-a", activeServiceA, "2026-02-30")
	if code != http.StatusBadRequest || !strings.Contains(body, "VALIDATION_ERROR") {
		t.Errorf("tanggal invalid status %d body %s", code, body)
	}
	rec := doRequest(t, handler, http.MethodGet, "/api/v1/businesses/usaha-a/slots", "", nil, "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "VALIDATION_ERROR") {
		t.Errorf("query hilang status %d body %s", rec.Code, rec.Body.String())
	}
}
