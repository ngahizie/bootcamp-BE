package router_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/repository"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

type bookingEnvelope struct {
	Success bool `json:"success"`
	Data    struct {
		ID          string  `json:"id"`
		KodeBooking string  `json:"kode_booking"`
		Tanggal     string  `json:"tanggal"`
		JamMulai    string  `json:"jam_mulai"`
		JamSelesai  string  `json:"jam_selesai"`
		NoWA        *string `json:"no_wa"`
		Status      string  `json:"status"`
		Sumber      string  `json:"sumber"`
	} `json:"data"`
}

type queueEnvelope struct {
	Success bool `json:"success"`
	Data    struct {
		Date    string `json:"date"`
		Summary struct {
			Total          int `json:"total"`
			Menunggu       int `json:"menunggu"`
			SedangDilayani int `json:"sedang_dilayani"`
			Selesai        int `json:"selesai"`
			Batal          int `json:"batal"`
		} `json:"summary"`
		Bookings []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"bookings"`
	} `json:"data"`
}

// TestAdminBookingsEndpoints_EndToEnd membuktikan issue #11 lewat HTTP
// penuh dengan PostgreSQL nyata: antrean+summary+filter, walk-in tanpa WA
// mengunci slot publik, bentrok 409, batas WA 429, IDOR, state machine,
// batal melepas slot, auth/CSRF, dan konkurensi slot sama.
func TestAdminBookingsEndpoints_EndToEnd(t *testing.T) {
	handler, pool, session, activeServiceA, serviceB := setupIntegrationRouter(t)
	ctx := context.Background()
	date := futureDateNotWeekday(7, time.Monday)

	var businessA, businessB, inactiveServiceA string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM businesses WHERE slug='usaha-a'`).Scan(&businessA); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT id::text FROM businesses WHERE slug='usaha-b'`).Scan(&businessB); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT id::text FROM services WHERE business_id=$1 AND NOT is_active`, businessA).Scan(&inactiveServiceA); err != nil {
		t.Fatal(err)
	}

	walkIn := func(serviceID, jamMulai, nama, noWA string) (int, bookingEnvelope, string) {
		t.Helper()
		body := fmt.Sprintf(
			`{"service_id":%q,"tanggal":%q,"jam_mulai":%q,"nama_pelanggan":%q,"no_wa":%q}`,
			serviceID, date, jamMulai, nama, noWA)
		rec := doRequest(t, handler, http.MethodPost, "/api/v1/admin/bookings/walk-in",
			body, session, testOrigin)
		var envelope bookingEnvelope
		_ = json.Unmarshal(rec.Body.Bytes(), &envelope)
		return rec.Code, envelope, rec.Body.String()
	}
	slotPresent := func(jamMulai string) bool {
		t.Helper()
		path := fmt.Sprintf("/api/v1/businesses/usaha-a/slots?service_id=%s&date=%s", activeServiceA, date)
		rec := doRequest(t, handler, http.MethodGet, path, "", nil, "")
		var envelope slotListEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("decode slots: %v body %s", err, rec.Body.String())
		}
		for _, slot := range envelope.Data.Slots {
			if slot.JamMulai == jamMulai {
				return true
			}
		}
		return false
	}

	// Auth/CSRF: tanpa cookie 401, Origin asing 403.
	rec := doRequest(t, handler, http.MethodGet, "/api/v1/admin/bookings", "", nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("antrean tanpa cookie status %d, want 401", rec.Code)
	}
	rec = doRequest(t, handler, http.MethodPost, "/api/v1/admin/bookings/walk-in",
		`{"service_id":"x"}`, session, "https://evil.example.com")
	if rec.Code != http.StatusForbidden {
		t.Errorf("walk-in origin asing status %d, want 403", rec.Code)
	}

	// Walk-in tanpa WA sukses, sumber walk_in, no_wa null, mengunci slot.
	code, first, body := walkIn(activeServiceA, "10:00", "Tamu Walkin", "")
	if code != http.StatusCreated || first.Data.Sumber != "walk_in" ||
		first.Data.Status != "menunggu" || first.Data.NoWA != nil ||
		first.Data.JamSelesai != "10:30" || !strings.HasPrefix(first.Data.KodeBooking, "INV-") {
		t.Fatalf("walk-in status %d body %s", code, body)
	}
	if slotPresent("10:00") {
		t.Error("slot 10:00 harus terkunci walk-in")
	}
	if !slotPresent("10:30") {
		t.Error("slot 10:30 harus tetap bebas")
	}

	// Bentrok slot sama 409; WA invalid 400; layanan tenant lain 404;
	// layanan nonaktif 400 SERVICE_INACTIVE.
	if code, _, body := walkIn(activeServiceA, "10:00", "Tamu Kedua", ""); code != http.StatusConflict ||
		!strings.Contains(body, "SLOT_ALREADY_BOOKED") {
		t.Errorf("bentrok status %d body %s", code, body)
	}
	if code, _, _ := walkIn(activeServiceA, "11:00", "Tamu WA", "0812"); code != http.StatusBadRequest {
		t.Errorf("WA invalid status %d, want 400", code)
	}
	if code, _, _ := walkIn(serviceB, "11:00", "Tamu Tenant", ""); code != http.StatusNotFound {
		t.Errorf("layanan tenant lain status %d, want 404", code)
	}
	if code, _, body := walkIn(inactiveServiceA, "11:00", "Tamu Nonaktif", ""); code != http.StatusBadRequest ||
		!strings.Contains(body, "SERVICE_INACTIVE") {
		t.Errorf("layanan nonaktif status %d body %s", code, body)
	}

	// Batas anti-hoarding: 3 booking aktif WA sama lolos, ke-4 429.
	for _, jam := range []string{"13:00", "13:30", "14:00"} {
		if code, _, body := walkIn(activeServiceA, jam, "Tamu Hoarding", "0812-3456-7890"); code != http.StatusCreated {
			t.Fatalf("walk-in WA %s status %d body %s", jam, code, body)
		}
	}
	if code, _, body := walkIn(activeServiceA, "14:30", "Tamu Hoarding", "+6281234567890"); code != http.StatusTooManyRequests ||
		!strings.Contains(body, "RATE_LIMITED") {
		t.Errorf("booking WA ke-4 status %d body %s", code, body)
	}

	// Antrean: summary seluruh tanggal, filter status, urutan jam.
	queue := func(status string) queueEnvelope {
		t.Helper()
		path := fmt.Sprintf("/api/v1/admin/bookings?date=%s&status=%s", date, status)
		rec := doRequest(t, handler, http.MethodGet, path, "", session, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("antrean status %d body %s", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Error("antrean admin wajib no-store")
		}
		var envelope queueEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		return envelope
	}
	all := queue("all")
	if all.Data.Summary.Total != 4 || all.Data.Summary.Menunggu != 4 || len(all.Data.Bookings) != 4 {
		t.Errorf("summary/antrean tidak sesuai: %+v", all.Data)
	}
	if filtered := queue("batal"); len(filtered.Data.Bookings) != 0 || filtered.Data.Summary.Total != 4 {
		t.Errorf("filter batal harus kosong tapi summary tetap 4: %+v", filtered.Data)
	}
	rec = doRequest(t, handler, http.MethodGet, "/api/v1/admin/bookings?status=aneh", "", session, "")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status filter invalid %d, want 400", rec.Code)
	}

	// State machine: menunggu -> selesai invalid; -> sedang_dilayani ->
	// selesai valid; terminal tidak bisa diubah lagi.
	patchStatus := func(bookingID, status string) (int, string) {
		t.Helper()
		rec := doRequest(t, handler, http.MethodPatch,
			"/api/v1/admin/bookings/"+bookingID+"/status",
			fmt.Sprintf(`{"status":%q}`, status), session, testOrigin)
		return rec.Code, rec.Body.String()
	}
	if code, body := patchStatus(first.Data.ID, "selesai"); code != http.StatusBadRequest ||
		!strings.Contains(body, "INVALID_STATUS_TRANSITION") {
		t.Errorf("menunggu->selesai status %d body %s", code, body)
	}
	if code, _ := patchStatus(first.Data.ID, "sedang_dilayani"); code != http.StatusOK {
		t.Errorf("menunggu->sedang_dilayani status %d", code)
	}
	if code, _ := patchStatus(first.Data.ID, "selesai"); code != http.StatusOK {
		t.Errorf("sedang_dilayani->selesai status %d", code)
	}
	if code, _ := patchStatus(first.Data.ID, "batal"); code != http.StatusBadRequest {
		t.Errorf("selesai->batal status %d, want 400", code)
	}

	// IDOR: booking tenant B tidak bisa diubah admin A, datanya tidak berubah.
	var bookingB string
	if err := pool.QueryRow(ctx, `
		INSERT INTO bookings (business_id, service_id, kode_booking, nama_pelanggan,
			tanggal, jam_mulai, jam_selesai, status, sumber)
		VALUES ($1, $2, 'INV-TENANTB', 'Tamu B', $3::date, '10:00', '10:30', 'menunggu', 'walk_in')
		RETURNING id::text`, businessB, serviceB, date).Scan(&bookingB); err != nil {
		t.Fatal(err)
	}
	if code, _ := patchStatus(bookingB, "batal"); code != http.StatusNotFound {
		t.Errorf("patch booking tenant lain status %d, want 404", code)
	}
	var statusB string
	if err := pool.QueryRow(ctx, `SELECT status FROM bookings WHERE id=$1`, bookingB).Scan(&statusB); err != nil {
		t.Fatal(err)
	}
	if statusB != "menunggu" {
		t.Errorf("booking tenant B berubah menjadi %s", statusB)
	}

	// Batal melepas slot dan booking baru di slot sama sukses.
	code, second, body := walkIn(activeServiceA, "16:00", "Tamu Batal", "")
	if code != http.StatusCreated {
		t.Fatalf("walk-in 16:00 status %d body %s", code, body)
	}
	if slotPresent("16:00") {
		t.Error("slot 16:00 harus terkunci sebelum batal")
	}
	if code, _ := patchStatus(second.Data.ID, "batal"); code != http.StatusOK {
		t.Fatalf("batal status %d", code)
	}
	if !slotPresent("16:00") {
		t.Error("slot 16:00 harus bebas setelah batal")
	}
	if code, _, body := walkIn(activeServiceA, "16:00", "Tamu Pengganti", ""); code != http.StatusCreated {
		t.Errorf("booking ulang slot batal status %d body %s", code, body)
	}

	// Konkurensi: 10 walk-in bersamaan slot sama, tepat satu lolos.
	bookingService := service.NewBookingService(
		repository.NewBookingRepository(pool),
		repository.NewBusinessRepository(pool),
		nil, 15, 15, nil,
	)
	str := func(v string) *string { return &v }
	const goroutines = 10
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan error, goroutines)
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := bookingService.CreateWalkInBooking(ctx, businessA, service.CreateBookingInput{
				ServiceID:     str(activeServiceA),
				Tanggal:       str(date),
				JamMulai:      str("17:00"),
				NamaPelanggan: str("Tamu Serentak"),
			})
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	success, conflicts := 0, 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, domain.ErrSlotConflict):
			conflicts++
		default:
			t.Errorf("error konkurensi tidak terduga: %v", err)
		}
	}
	if success != 1 || conflicts != goroutines-1 {
		t.Errorf("konkurensi slot sama: sukses=%d konflik=%d, want 1/%d", success, conflicts, goroutines-1)
	}

	// Konkurensi update status: dua transisi menunggu -> sedang_dilayani
	// bersamaan pada booking yang sama; row lock memastikan tepat satu
	// menang dan yang lain ditolak transisi invalid (scope #11).
	raceBooking, err := bookingService.CreateWalkInBooking(ctx, businessA, service.CreateBookingInput{
		ServiceID:     str(activeServiceA),
		Tanggal:       str(date),
		JamMulai:      str("18:00"),
		NamaPelanggan: str("Tamu Balapan Status"),
	})
	if err != nil {
		t.Fatalf("buat booking balapan status: %v", err)
	}
	statusResults := make(chan error, 2)
	startStatus := make(chan struct{})
	var statusWG sync.WaitGroup
	for i := 0; i < 2; i++ {
		statusWG.Add(1)
		go func() {
			defer statusWG.Done()
			<-startStatus
			_, err := bookingService.UpdateBookingStatus(ctx, businessA, raceBooking.ID, "sedang_dilayani")
			statusResults <- err
		}()
	}
	close(startStatus)
	statusWG.Wait()
	close(statusResults)
	statusSuccess, statusRejected := 0, 0
	for err := range statusResults {
		switch {
		case err == nil:
			statusSuccess++
		case errors.Is(err, domain.ErrInvalidStatusTransition):
			statusRejected++
		default:
			t.Errorf("error konkurensi status tidak terduga: %v", err)
		}
	}
	if statusSuccess != 1 || statusRejected != 1 {
		t.Errorf("konkurensi update status: sukses=%d ditolak=%d, want 1/1", statusSuccess, statusRejected)
	}
}
