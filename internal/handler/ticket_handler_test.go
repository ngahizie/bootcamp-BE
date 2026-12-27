package handler

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

type fakePublicTicketService struct {
	ticket  domain.BookingTicket
	err     error
	gotKode string
}

func (f *fakePublicTicketService) GetTicket(_ context.Context, kode string) (domain.BookingTicket, error) {
	f.gotKode = kode
	return f.ticket, f.err
}

func ticketRequest(kode string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/bookings/"+kode, nil)
	return withChiParam(req, "kode_booking", kode)
}

func testTicket() domain.BookingTicket {
	wa := "6281234567890"
	catatan := "Potong samping tipis 1 cm"
	link := "https://maps.google.com/?q=Pangkas+Rapi+Studio"
	estimasi := 3
	return domain.BookingTicket{
		Booking: domain.Booking{
			ID: "33333333-3333-3333-3333-333333333333", BusinessID: "22222222-2222-2222-2222-222222222222",
			ServiceID: "44444444-4444-4444-4444-444444444444", KodeBooking: "INV-7K4M92",
			Tanggal: "2026-12-23", JamMulai: "10:30", JamSelesai: "11:00",
			NamaPelanggan: "Budi Santoso", NoWA: &wa, Catatan: &catatan,
			Status: domain.BookingStatusPending, Sumber: domain.BookingSourceOnline,
			Service: domain.Service{
				ID: "44444444-4444-4444-4444-444444444444", NamaLayanan: "Potong Rambut Reguler",
				Harga: 35000, DurasiMenit: 30, IsActive: true,
			},
		},
		Business: domain.PublicBusinessInfo{
			Slug: "pangkas-rapi-studio", NamaUsaha: "Pangkas Rapi Studio",
			Alamat: "Jl. Buah Batu No. 128, Bandung", LinkGmaps: &link,
		},
		EstimasiAntreanKe: &estimasi,
	}
}

func TestTicketHandler_GetTicket(t *testing.T) {
	svc := &fakePublicTicketService{ticket: testTicket()}
	handler := NewTicketHandler(svc, slog.New(slog.NewJSONHandler(io.Discard, nil)))

	rec := httptest.NewRecorder()
	handler.GetTicket(rec, ticketRequest("INV-7K4M92"))
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, body)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store (security.md §6.2)", got)
	}
	for _, want := range []string{
		`"kode_booking":"INV-7K4M92"`, `"status":"menunggu"`, `"sumber":"online"`,
		`"tanggal":"2026-12-23"`, `"jam_mulai":"10:30"`, `"jam_selesai":"11:00"`,
		`"estimasi_antrean_ke":3`, `"nama_pelanggan":"Budi Santoso"`,
		`"no_wa_masked":"0812-****-7890"`, `"catatan":"Potong samping tipis 1 cm"`,
		`"nama_layanan":"Potong Rambut Reguler"`, `"harga":35000`, `"durasi_menit":30`,
		`"slug":"pangkas-rapi-studio"`, `"nama_usaha":"Pangkas Rapi Studio"`,
		`"alamat":"Jl. Buah Batu No. 128, Bandung"`,
		`"link_gmaps":"https://maps.google.com/?q=Pangkas+Rapi+Studio"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body tidak memuat %s: %s", want, body)
		}
	}
	if strings.Contains(body, "6281234567890") || strings.Contains(body, "081234567890") ||
		strings.Contains(body, `"no_wa":`) {
		t.Errorf("response tiket membocorkan nomor WA penuh: %s", body)
	}
	// Data internal usaha tidak boleh ikut response publik.
	for _, forbidden := range []string{
		"enable_staff_selection", "jam_buka", "jam_tutup", "jam_istirahat", "hari_libur_rutin",
		"tanggal_libur_khusus", "timezone", "created_at", "updated_at",
	} {
		if strings.Contains(body, forbidden) {
			t.Errorf("response tiket memuat field internal %q: %s", forbidden, body)
		}
	}
	if svc.gotKode != "INV-7K4M92" {
		t.Errorf("kode diteruskan %q", svc.gotKode)
	}
}

func TestTicketHandler_TerminalAndWalkInWithoutWA(t *testing.T) {
	svc := &fakePublicTicketService{ticket: testTicket()}
	handler := NewTicketHandler(svc, slog.New(slog.NewJSONHandler(io.Discard, nil)))

	// Status terminal: estimasi null.
	svc.ticket.EstimasiAntreanKe = nil
	svc.ticket.Booking.Status = domain.BookingStatusCancelled
	rec := httptest.NewRecorder()
	handler.GetTicket(rec, ticketRequest("INV-7K4M92"))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"estimasi_antrean_ke":null`) {
		t.Errorf("terminal status %d body %s", rec.Code, rec.Body.String())
	}

	// Walk-in tanpa nomor WA: no_wa_masked null, bukan nomor karangan.
	svc.ticket = testTicket()
	svc.ticket.Booking.NoWA = nil
	svc.ticket.Booking.Sumber = domain.BookingSourceWalkIn
	rec = httptest.NewRecorder()
	handler.GetTicket(rec, ticketRequest("INV-7K4M92"))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"no_wa_masked":null`) {
		t.Errorf("walk-in tanpa WA status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestTicketHandler_ErrorMapping(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	svc := &fakePublicTicketService{err: domain.ErrNotFound}
	handler := NewTicketHandler(svc, logger)
	rec := httptest.NewRecorder()
	handler.GetTicket(rec, ticketRequest("INV-7K4M92"))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "NOT_FOUND") {
		t.Errorf("kode tak ada status %d body %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("404 tiket Cache-Control = %q, want no-store", got)
	}

	svc.err = &domain.ValidationError{Details: map[string]string{"kode_booking": "format kode booking tidak valid"}}
	rec = httptest.NewRecorder()
	handler.GetTicket(rec, ticketRequest("bukan-kode"))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "VALIDATION_ERROR") ||
		!strings.Contains(rec.Body.String(), "kode_booking") {
		t.Errorf("kode invalid status %d body %s", rec.Code, rec.Body.String())
	}

	// Nomor WA tersimpan tidak valid (melanggar invariant DB) → 500, bukan bocor.
	svc.err = nil
	bad := "12345"
	svc.ticket = testTicket()
	svc.ticket.Booking.NoWA = &bad
	rec = httptest.NewRecorder()
	handler.GetTicket(rec, ticketRequest("INV-7K4M92"))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "12345") {
		t.Errorf("no_wa tersimpan invalid status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestTicketHandler_InternalErrorRedactsBookingCodeInLog(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	svc := &fakePublicTicketService{err: errors.New("db down")}
	handler := NewTicketHandler(svc, logger)

	rec := httptest.NewRecorder()
	handler.GetTicket(rec, ticketRequest("INV-7K4M92"))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	logs := logBuf.String()
	if strings.Contains(logs, "INV-7K4M92") {
		t.Errorf("log 500 membocorkan kode booking: %s", logs)
	}
	if !strings.Contains(logs, "/api/v1/bookings/[REDACTED]") {
		t.Errorf("path di log 500 harus teredaksi: %s", logs)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("500 tiket Cache-Control = %q, want no-store", got)
	}
}
