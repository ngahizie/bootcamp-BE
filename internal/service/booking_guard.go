package service

import (
	"fmt"
	"time"

	"github.com/ngahizie/bootcamp-be/internal/domain"
)

// BookingWindowInput adalah masukan validasi jendela waktu satu booking
// yang akan dibuat (online maupun walk-in memakai guard yang sama,
// prd.md §4.2 langkah 3 dan §4.3).
type BookingWindowInput struct {
	Business               domain.Business
	ServiceDurationMinutes int
	// Date adalah tanggal kalender "YYYY-MM-DD" menurut zona waktu usaha.
	Date string
	// StartMinutes adalah jam_mulai pilihan pelanggan dalam menit sejak
	// 00:00. jam_selesai selalu dihitung server dari durasi layanan.
	StartMinutes int
	Now          time.Time
	// GranularityMinutes adalah langkah kandidat slot; jam_mulai wajib
	// sejajar kelipatannya sejak tengah malam (issue #34), pelanggan
	// memilih slot kandidat, bukan jam bebas.
	GranularityMinutes int
	BufferMinutes      int
	// BookingMode table_capacity (resto/kafe, issue #43) tidak memakai
	// durasi kaku jam_selesai untuk menolak tamu: cukup jam_mulai di dalam
	// jam operasional dan di luar jam istirahat.
	BookingMode domain.BookingMode
}

// ValidateBookingWindow memeriksa tanggal/jam booking terhadap aturan yang
// sama dengan slot engine: bukan tanggal lampau, bukan hari libur, sejajar
// granularitas kandidat, seluruh rentang di dalam jam operasional, tidak
// memotong jam istirahat, dan memenuhi buffer hari ini.
//
// Pelanggaran aturan mengembalikan domain.ErrOutsideOperationalHours.
// Bentrok dengan booking aktif sengaja tidak diperiksa di sini: itu wilayah
// transaksi + exclusion constraint database saat insert (issue booking),
// agar tidak ada celah race antara cek dan simpan.
func ValidateBookingWindow(input BookingWindowInput) error {
	window, err := parseOperationalWindow(input.Business, input.Date)
	if err != nil {
		return err
	}
	if input.ServiceDurationMinutes <= 0 {
		return fmt.Errorf("durasi layanan harus positif: %d", input.ServiceDurationMinutes)
	}
	if input.GranularityMinutes <= 0 {
		return fmt.Errorf("granularitas slot harus positif: %d", input.GranularityMinutes)
	}
	if input.BufferMinutes < 0 {
		return fmt.Errorf("buffer booking tidak boleh negatif: %d", input.BufferMinutes)
	}

	end := input.StartMinutes + input.ServiceDurationMinutes
	if input.BookingMode == domain.BookingModeTableCapacity {
		// Meja dilepas saat selesai/batal/auto-cancel, bukan saat
		// jam_selesai tercapai; yang diperiksa hanya jam kedatangan.
		end = input.StartMinutes + 1
	}
	switch {
	case window.holidayReason(input.Business) != nil:
		return domain.ErrOutsideOperationalHours
	case window.isPast(input.Now):
		return domain.ErrOutsideOperationalHours
	case input.StartMinutes < window.openMinutes || end > window.closeMinutes:
		return domain.ErrOutsideOperationalHours
	case input.StartMinutes%input.GranularityMinutes != 0:
		return domain.ErrOutsideOperationalHours
	case window.overlapsBreak(input.StartMinutes, end):
		return domain.ErrOutsideOperationalHours
	case !window.meetsBuffer(input.StartMinutes, input.Now, input.BufferMinutes):
		return domain.ErrOutsideOperationalHours
	}
	return nil
}
