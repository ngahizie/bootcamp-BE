package handler

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/service"
)

type fakePublicSlotService struct {
	result    service.SlotListResult
	err       error
	gotSlug   string
	gotID     string
	gotDate   string
	callCount int
}

func (f *fakePublicSlotService) ListSlots(
	_ context.Context, slug, serviceID, date string,
) (service.SlotListResult, error) {
	f.callCount++
	f.gotSlug, f.gotID, f.gotDate = slug, serviceID, date
	return f.result, f.err
}

func slotRequest(path string) *http.Request {
	return withChiParam(httptest.NewRequest(http.MethodGet, path, nil), "slug", "usaha-a")
}

func TestSlotHandler_ListSlotsEnvelope(t *testing.T) {
	svc := &fakePublicSlotService{result: service.SlotListResult{
		Date:            "2026-12-23",
		IsHoliday:       false,
		HolidayReason:   nil,
		ServiceID:       "22222222-2222-2222-2222-222222222222",
		DurationMinutes: 30,
		Slots: []domain.Slot{
			{JamMulai: "09:00", JamSelesai: "09:30"},
			{JamMulai: "09:15", JamSelesai: "09:45"},
		},
	}}
	handler := NewSlotHandler(svc, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	rec := httptest.NewRecorder()
	handler.ListSlots(rec, slotRequest(
		"/api/v1/businesses/usaha-a/slots?service_id=22222222-2222-2222-2222-222222222222&date=2026-12-23"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`"success":true`, `"date":"2026-12-23"`, `"is_holiday":false`,
		`"holiday_reason":null`, `"durasi_menit":30`,
		`"jam_mulai":"09:00"`, `"jam_selesai":"09:30"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body tidak memuat %s: %s", want, body)
		}
	}
	if svc.gotSlug != "usaha-a" || svc.gotDate != "2026-12-23" {
		t.Errorf("parameter diteruskan slug=%q date=%q", svc.gotSlug, svc.gotDate)
	}
}

func TestSlotHandler_HolidayEmptySlots(t *testing.T) {
	reason := "weekly"
	svc := &fakePublicSlotService{result: service.SlotListResult{
		Date: "2026-12-28", IsHoliday: true, HolidayReason: &reason,
		ServiceID: "22222222-2222-2222-2222-222222222222", DurationMinutes: 30,
		Slots: []domain.Slot{},
	}}
	handler := NewSlotHandler(svc, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	rec := httptest.NewRecorder()
	handler.ListSlots(rec, slotRequest(
		"/api/v1/businesses/usaha-a/slots?service_id=22222222-2222-2222-2222-222222222222&date=2026-12-28"))
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `"is_holiday":true`) ||
		!strings.Contains(body, `"holiday_reason":"weekly"`) || !strings.Contains(body, `"slots":[]`) {
		t.Errorf("status %d body %s", rec.Code, body)
	}
}

func TestSlotHandler_QueryValidation(t *testing.T) {
	cases := map[string]string{
		"tanpa query":      "/api/v1/businesses/usaha-a/slots",
		"tanpa date":       "/api/v1/businesses/usaha-a/slots?service_id=22222222-2222-2222-2222-222222222222",
		"tanpa service_id": "/api/v1/businesses/usaha-a/slots?date=2026-12-23",
		"date kosong":      "/api/v1/businesses/usaha-a/slots?service_id=x&date=",
		"date ganda":       "/api/v1/businesses/usaha-a/slots?service_id=x&date=2026-12-23&date=2026-12-24",
		"service_id ganda": "/api/v1/businesses/usaha-a/slots?service_id=x&service_id=y&date=2026-12-23",
	}
	for name, path := range cases {
		t.Run(name, func(t *testing.T) {
			svc := &fakePublicSlotService{}
			handler := NewSlotHandler(svc, slog.New(slog.NewJSONHandler(io.Discard, nil)))
			rec := httptest.NewRecorder()
			handler.ListSlots(rec, slotRequest(path))
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "VALIDATION_ERROR") {
				t.Errorf("status %d body %s, want 400 VALIDATION_ERROR", rec.Code, rec.Body.String())
			}
			if svc.callCount != 0 {
				t.Error("service tidak boleh dipanggil saat query invalid")
			}
		})
	}
}

func TestSlotHandler_ErrorMapping(t *testing.T) {
	cases := map[string]struct {
		err    error
		status int
		code   string
	}{
		"not found":        {domain.ErrNotFound, http.StatusNotFound, "NOT_FOUND"},
		"service inactive": {domain.ErrServiceInactive, http.StatusBadRequest, "SERVICE_INACTIVE"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			svc := &fakePublicSlotService{err: tc.err}
			handler := NewSlotHandler(svc, slog.New(slog.NewJSONHandler(io.Discard, nil)))
			rec := httptest.NewRecorder()
			handler.ListSlots(rec, slotRequest(
				"/api/v1/businesses/usaha-a/slots?service_id=22222222-2222-2222-2222-222222222222&date=2026-12-23"))
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.code) {
				t.Errorf("status %d body %s, want %d %s", rec.Code, rec.Body.String(), tc.status, tc.code)
			}
		})
	}
}
