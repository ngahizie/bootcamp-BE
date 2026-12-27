package router_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Issue #34 end-to-end: durasi fleksibel 13 menit, jam_slot_terblokir
// round-trip lewat business_break_windows, slot/booking terblokir jeda,
// dan slot berikutnya sesudah booking 09:15-09:28 mulai 09:30.
func TestFlexibleDurationAndExtraBreaks_EndToEnd(t *testing.T) {
	handler, pool, session, _, _ := setupIntegrationRouter(t)
	date := futureDateNotWeekday(7, time.Monday)

	payload := validBusinessPayload()
	payload["jam_buka"] = "09:00"
	payload["jam_tutup"] = "20:00"
	payload["jam_istirahat_mulai"] = "12:00"
	payload["jam_istirahat_selesai"] = "13:00"
	payload["hari_libur_rutin"] = []int{1}
	payload["jam_slot_terblokir"] = []string{"15:00-15:30", "10:00-10:30"}

	rec := doRequest(t, handler, http.MethodPut, "/api/v1/admin/business",
		marshalPayload(t, payload), session, testOrigin)
	if rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"jam_slot_terblokir":["10:00-10:30","15:00-15:30"]`) {
		t.Fatalf("PUT jeda status %d body %s", rec.Code, rec.Body.String())
	}

	// Overlap antarjeda ditolak 400 rapi, bukan 500 exclusion constraint.
	payload["jam_slot_terblokir"] = []string{"10:00-10:30", "10:15-10:45"}
	rec = doRequest(t, handler, http.MethodPut, "/api/v1/admin/business",
		marshalPayload(t, payload), session, testOrigin)
	if rec.Code != http.StatusBadRequest ||
		!strings.Contains(rec.Body.String(), "jam_slot_terblokir") {
		t.Fatalf("PUT jeda overlap status %d body %s", rec.Code, rec.Body.String())
	}

	// Absen mempertahankan jeda lama; profil publik memuatnya.
	delete(payload, "jam_slot_terblokir")
	rec = doRequest(t, handler, http.MethodPut, "/api/v1/admin/business",
		marshalPayload(t, payload), session, testOrigin)
	if rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"jam_slot_terblokir":["10:00-10:30","15:00-15:30"]`) {
		t.Fatalf("PUT absen harus mempertahankan jeda: status %d body %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, handler, http.MethodGet, "/api/v1/businesses/usaha-a", "", nil, "")
	if rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"jam_slot_terblokir":["10:00-10:30","15:00-15:30"]`) {
		t.Fatalf("profil publik jeda status %d body %s", rec.Code, rec.Body.String())
	}
	var breakCount int
	if err := pool.QueryRow(t.Context(),
		`SELECT count(*) FROM business_break_windows`).Scan(&breakCount); err != nil || breakCount != 2 {
		t.Fatalf("baris business_break_windows = %d err %v, want 2", breakCount, err)
	}

	// Layanan durasi fleksibel 13 menit diterima.
	rec = doRequest(t, handler, http.MethodPost, "/api/v1/admin/services",
		`{"nama_layanan":"Cukur Cepat","harga":20000,"durasi_menit":13}`, session, testOrigin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST layanan 13 menit status %d body %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Data struct {
			Service struct {
				ID string `json:"id"`
			} `json:"service"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.Data.Service.ID == "" {
		t.Fatalf("parse layanan baru: %v body %s", err, rec.Body.String())
	}
	serviceID := created.Data.Service.ID

	slots := func() map[string]string {
		t.Helper()
		rec := doRequest(t, handler, http.MethodGet,
			"/api/v1/businesses/usaha-a/slots?service_id="+serviceID+"&date="+date, "", nil, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("slots status %d body %s", rec.Code, rec.Body.String())
		}
		var envelope struct {
			Data struct {
				Slots []struct {
					JamMulai   string `json:"jam_mulai"`
					JamSelesai string `json:"jam_selesai"`
				} `json:"slots"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("parse slots: %v", err)
		}
		starts := map[string]string{}
		for _, slot := range envelope.Data.Slots {
			starts[slot.JamMulai] = slot.JamSelesai
		}
		return starts
	}
	starts := slots()
	if _, ok := starts["09:45"]; !ok {
		t.Errorf("slot 09:45-09:58 harus ada: %v", starts)
	}
	for _, blocked := range []string{"10:00", "10:15", "12:00", "15:00", "15:15"} {
		if _, ok := starts[blocked]; ok {
			t.Errorf("slot %s harus terblokir jeda/istirahat", blocked)
		}
	}
	if _, ok := starts["10:30"]; !ok {
		t.Errorf("slot 10:30 tepat sesudah jeda harus ada")
	}

	// Booking online dan walk-in di dalam jeda sama-sama ditolak.
	rec, envelope := postPublicBooking(t, handler,
		publicBookingPayload("usaha-a", serviceID, date, "10:00", "Budi Santoso", "081234567890"))
	if rec.Code != http.StatusBadRequest || envelope.Error.Code != "OUTSIDE_OPERATIONAL_HOURS" {
		t.Fatalf("booking online di jeda status %d body %s", rec.Code, rec.Body.String())
	}
	walkIn := map[string]any{
		"service_id": serviceID, "tanggal": date, "jam_mulai": "15:00",
		"nama_pelanggan": "Walk In",
	}
	rec = doRequest(t, handler, http.MethodPost, "/api/v1/admin/bookings/walk-in",
		marshalPayload(t, walkIn), session, testOrigin)
	if rec.Code != http.StatusBadRequest ||
		!strings.Contains(rec.Body.String(), "OUTSIDE_OPERATIONAL_HOURS") {
		t.Fatalf("walk-in di jeda status %d body %s", rec.Code, rec.Body.String())
	}

	// Contoh issue: 09:15 + 13 menit selesai 09:28; slot berikutnya 09:30.
	rec, envelope = postPublicBooking(t, handler,
		publicBookingPayload("usaha-a", serviceID, date, "09:15", "Budi Santoso", "081234567890"))
	if rec.Code != http.StatusCreated || envelope.Data.JamSelesai != "09:28" {
		t.Fatalf("booking 09:15 status %d body %s", rec.Code, rec.Body.String())
	}
	starts = slots()
	if _, ok := starts["09:15"]; ok {
		t.Error("slot 09:15 harus terkunci booking")
	}
	if end, ok := starts["09:30"]; !ok || end != "09:43" {
		t.Errorf("slot berikutnya harus 09:30-09:43, got %q ada=%v", end, ok)
	}

	// Array kosong eksplisit mengosongkan jeda.
	payload["jam_slot_terblokir"] = []string{}
	rec = doRequest(t, handler, http.MethodPut, "/api/v1/admin/business",
		marshalPayload(t, payload), session, testOrigin)
	if rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"jam_slot_terblokir":[]`) {
		t.Fatalf("PUT jeda kosong status %d body %s", rec.Code, rec.Body.String())
	}
	if err := pool.QueryRow(t.Context(),
		`SELECT count(*) FROM business_break_windows`).Scan(&breakCount); err != nil || breakCount != 0 {
		t.Fatalf("baris jeda sesudah kosong = %d err %v, want 0", breakCount, err)
	}
}
