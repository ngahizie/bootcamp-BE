package service

import (
	"fmt"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/timeutil"
)

// Alasan libur pada response slot (api-contract.md §2.3).
const (
	HolidayReasonWeekly  = "weekly"
	HolidayReasonSpecial = "special"
)

// Default slot sesuai prd.md §4.1; nilai produksi datang dari konfigurasi
// SLOT_GRANULARITY_MINUTES dan BOOKING_BUFFER_MINUTES.
const (
	DefaultSlotGranularityMinutes = 15
	DefaultBookingBufferMinutes   = 15
)

// SlotEngineInput adalah seluruh masukan perhitungan slot kosong.
// Engine murni: tanpa DB, tanpa HTTP, tanpa membaca jam dinding — Now
// selalu di-inject pemanggil agar deterministik dan mudah diuji.
type SlotEngineInput struct {
	Business               domain.Business
	ServiceDurationMinutes int
	// Date adalah tanggal kalender "YYYY-MM-DD" menurut zona waktu usaha.
	Date string
	// Bookings adalah booking tersimpan pada usaha & tanggal tersebut;
	// engine menyaring sendiri status yang mengunci slot.
	Bookings []domain.BookedInterval
	Now      time.Time
	// GranularityMinutes adalah langkah kandidat; mulai slot sejajar
	// kelipatan nilai ini sejak tengah malam (issue #34).
	GranularityMinutes int
	// BufferMinutes adalah jarak minimal jam_mulai dari Now untuk hari ini.
	BufferMinutes int
	// BookingMode table_capacity memakai semantik kedatangan yang sama
	// dengan guard booking: kandidat mulai sebelum jam tutup dan di luar
	// istirahat, jam_selesai = mulai + durasi boleh melewati jam tutup.
	BookingMode domain.BookingMode
}

// SlotEngineResult adalah hasil perhitungan slot satu tanggal.
// Slots tidak pernah nil agar JSON menjadi [].
type SlotEngineResult struct {
	IsHoliday     bool
	HolidayReason *string
	Slots         []domain.Slot
}

// ComputeSlots menghitung slot kosong satu layanan pada satu tanggal
// mengikuti prd.md §4.1 dan issue #34: kandidat mulai sejajar kelipatan
// granularitas sejak tengah malam (default 15 menit: 09:00, 09:15, ...)
// yang seluruh
// rentang half-open-nya berada di dalam jam operasional, tidak memotong
// jam istirahat, tidak beririsan booking aktif, dan untuk hari ini
// memenuhi buffer dari Now. Hari libur menghasilkan IsHoliday=true dan
// Slots kosong; tanggal lampau menghasilkan Slots kosong.
func ComputeSlots(input SlotEngineInput) (SlotEngineResult, error) {
	window, err := parseOperationalWindow(input.Business, input.Date)
	if err != nil {
		return SlotEngineResult{}, err
	}
	if input.ServiceDurationMinutes <= 0 {
		return SlotEngineResult{}, fmt.Errorf("durasi layanan harus positif: %d", input.ServiceDurationMinutes)
	}
	if input.GranularityMinutes <= 0 {
		return SlotEngineResult{}, fmt.Errorf("granularitas slot harus positif: %d", input.GranularityMinutes)
	}
	if input.BufferMinutes < 0 {
		return SlotEngineResult{}, fmt.Errorf("buffer booking tidak boleh negatif: %d", input.BufferMinutes)
	}

	result := SlotEngineResult{Slots: []domain.Slot{}}
	if reason := window.holidayReason(input.Business); reason != nil {
		result.IsHoliday = true
		result.HolidayReason = reason
		return result, nil
	}
	// Toko tutup (closed / closing_after_queue hari ini) tidak menawarkan
	// slot baru (issue #35); ini bukan hari libur, hanya tanpa slot.
	if input.Business.RejectsNewBooking(input.Date, input.Now.In(window.location).Format("2006-01-02")) {
		return result, nil
	}
	if window.isPast(input.Now) {
		return result, nil
	}

	// Kandidat pertama adalah kelipatan granularitas pertama >= jam_buka,
	// sehingga booking yang selesai di tengah kelipatan (mis. 09:15+13
	// menit selesai 09:28) membuat slot berikutnya mulai 09:30 (issue #34).
	// Batas loop memakai jam mulai < jam tutup: mode meja (#43) memeriksa
	// jam kedatangan saja, sedangkan mode antrean memutus loop di bawah
	// bila jam selesai melewati jam tutup.
	firstStart := window.openMinutes
	if rem := firstStart % input.GranularityMinutes; rem != 0 {
		firstStart += input.GranularityMinutes - rem
	}
	for start := firstStart; start < window.closeMinutes; start += input.GranularityMinutes {
		end := start + input.ServiceDurationMinutes
		if input.BookingMode == domain.BookingModeTableCapacity {
			// Samakan dengan ValidateBookingWindow mode meja: yang
			// diperiksa jam kedatangan, bukan durasi kaku jam_selesai.
			if window.overlapsBreak(start, start+1) {
				continue
			}
		} else {
			if end > window.closeMinutes {
				break
			}
			if window.overlapsBreak(start, end) {
				continue
			}
		}
		if overlapsActiveBooking(start, end, input.Bookings) {
			continue
		}
		if !window.meetsBuffer(start, input.Now, input.BufferMinutes) {
			continue
		}
		result.Slots = append(result.Slots, domain.Slot{
			JamMulai:   domain.FormatMinutes(start),
			JamSelesai: domain.FormatMinutes(end),
		})
	}
	return result, nil
}

// operationalWindow adalah jam operasional satu usaha pada satu tanggal,
// sudah ter-parse ke menit sejak 00:00 jam dinding zona waktu usaha.
type operationalWindow struct {
	date         time.Time // tengah malam tanggal tujuan di zona usaha
	location     *time.Location
	openMinutes  int
	closeMinutes int
	breakStart   *int
	breakEnd     *int
	extraBreaks  [][2]int // jeda tambahan issue #34, menit sejak 00:00
}

// parseOperationalWindow mem-parse tanggal, zona waktu, dan jam operasional
// usaha secara ketat. Data usaha yang tidak konsisten (mis. jam tutup
// sebelum jam buka) adalah kesalahan data server, bukan input client.
func parseOperationalWindow(business domain.Business, date string) (operationalWindow, error) {
	parsedDate, err := timeutil.ParseDate(date)
	if err != nil {
		return operationalWindow{}, &domain.ValidationError{Details: map[string]string{
			"date": "format tanggal harus YYYY-MM-DD yang valid",
		}}
	}
	location, err := businessLocation(business.Timezone)
	if err != nil {
		return operationalWindow{}, err
	}
	openMinutes, err := parseClockMinutes(business.JamBuka)
	if err != nil {
		return operationalWindow{}, fmt.Errorf("jam_buka usaha tidak valid: %w", err)
	}
	closeMinutes, err := parseClockMinutes(business.JamTutup)
	if err != nil {
		return operationalWindow{}, fmt.Errorf("jam_tutup usaha tidak valid: %w", err)
	}
	if openMinutes >= closeMinutes {
		return operationalWindow{}, fmt.Errorf("jam_buka %s harus sebelum jam_tutup %s", business.JamBuka, business.JamTutup)
	}

	window := operationalWindow{
		date:         time.Date(parsedDate.Year(), parsedDate.Month(), parsedDate.Day(), 0, 0, 0, 0, location),
		location:     location,
		openMinutes:  openMinutes,
		closeMinutes: closeMinutes,
	}
	if (business.JamIstirahatMulai == nil) != (business.JamIstirahatSelesai == nil) {
		return operationalWindow{}, fmt.Errorf("jam istirahat usaha harus keduanya terisi atau keduanya kosong")
	}
	if business.JamIstirahatMulai != nil {
		breakStart, err := parseClockMinutes(*business.JamIstirahatMulai)
		if err != nil {
			return operationalWindow{}, fmt.Errorf("jam_istirahat_mulai usaha tidak valid: %w", err)
		}
		breakEnd, err := parseClockMinutes(*business.JamIstirahatSelesai)
		if err != nil {
			return operationalWindow{}, fmt.Errorf("jam_istirahat_selesai usaha tidak valid: %w", err)
		}
		if breakStart >= breakEnd {
			return operationalWindow{}, fmt.Errorf("jam istirahat usaha tidak valid: %s-%s",
				*business.JamIstirahatMulai, *business.JamIstirahatSelesai)
		}
		window.breakStart = &breakStart
		window.breakEnd = &breakEnd
	}
	for _, raw := range business.JamSlotTerblokir {
		start, end, ok := parseBreakRange(raw)
		if !ok {
			return operationalWindow{}, fmt.Errorf("jam_slot_terblokir usaha tidak valid: %q", raw)
		}
		window.extraBreaks = append(window.extraBreaks, [2]int{start, end})
	}
	return window, nil
}

// businessLocation memuat zona waktu usaha; kosong berarti Asia/Jakarta
// (default prd.md §4.1). Sengaja tidak membaca environment agar engine murni.
func businessLocation(timezone string) (*time.Location, error) {
	if timezone == "" {
		timezone = "Asia/Jakarta"
	}
	location, err := time.LoadLocation(timezone)
	if err != nil {
		return nil, fmt.Errorf("timezone usaha tidak valid %q: %w", timezone, err)
	}
	return location, nil
}

// parseClockMinutes mem-parse "HH:MM" ketat menjadi menit sejak 00:00.
func parseClockMinutes(value string) (int, error) {
	parsed, err := timeutil.ParseTime(value)
	if err != nil {
		return 0, err
	}
	return timeutil.MinutesSinceMidnight(parsed), nil
}

// holidayReason mengembalikan alasan libur tanggal ini, atau nil bila buka.
// Libur khusus didahulukan dari libur rutin karena lebih spesifik untuk
// tanggal tersebut.
func (w operationalWindow) holidayReason(business domain.Business) *string {
	dateText := w.date.Format("2006-01-02")
	for _, special := range business.TanggalLiburKhusus {
		if special == dateText {
			reason := HolidayReasonSpecial
			return &reason
		}
	}
	weekday := int(w.date.Weekday())
	for _, weekly := range business.HariLiburRutin {
		if weekly == weekday {
			reason := HolidayReasonWeekly
			return &reason
		}
	}
	return nil
}

// isPast melaporkan apakah tanggal tujuan sudah lewat menurut zona usaha.
func (w operationalWindow) isPast(now time.Time) bool {
	today := startOfDay(now.In(w.location))
	return w.date.Before(today)
}

// meetsBuffer memeriksa aturan buffer hari ini: jam_mulai slot hari ini
// harus >= now + buffer. Tanggal mendatang selalu lolos. Perbandingan
// memakai waktu penuh (termasuk detik) agar batasnya tepat.
func (w operationalWindow) meetsBuffer(startMinutes int, now time.Time, bufferMinutes int) bool {
	today := startOfDay(now.In(w.location))
	if !w.date.Equal(today) {
		return true
	}
	slotStart := w.date.Add(time.Duration(startMinutes) * time.Minute)
	threshold := now.Add(time.Duration(bufferMinutes) * time.Minute)
	return !slotStart.Before(threshold)
}

// overlapsBreak melaporkan irisan half-open [start,end) dengan jam
// istirahat utama atau jeda tambahan (issue #34). Slot yang selesai tepat
// saat jeda mulai, atau mulai tepat saat jeda selesai, tidak beririsan.
func (w operationalWindow) overlapsBreak(start, end int) bool {
	if w.breakStart != nil && w.breakEnd != nil &&
		overlaps(start, end, *w.breakStart, *w.breakEnd) {
		return true
	}
	for _, extra := range w.extraBreaks {
		if overlaps(start, end, extra[0], extra[1]) {
			return true
		}
	}
	return false
}

// overlapsActiveBooking melaporkan irisan half-open dengan booking berstatus
// pengunci. Booking batal/selesai tidak menghilangkan slot.
func overlapsActiveBooking(start, end int, bookings []domain.BookedInterval) bool {
	for _, booking := range bookings {
		if !booking.Status.LocksSlot() {
			continue
		}
		if overlaps(start, end, booking.StartMinutes, booking.EndMinutes) {
			return true
		}
	}
	return false
}

// overlaps adalah rumus bentrok half-open prd.md §4.1:
// mulai_A < selesai_B && selesai_A > mulai_B.
func overlaps(startA, endA, startB, endB int) bool {
	return startA < endB && endA > startB
}

// startOfDay mengembalikan tengah malam tanggal dari t pada lokasinya.
func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}
