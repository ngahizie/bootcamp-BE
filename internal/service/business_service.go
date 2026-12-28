package service

import (
	"context"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/timeutil"
)

const (
	maxBusinessNameLength    = 150
	maxBusinessAddressLength = 500
	maxBusinessDescLength    = 2000
	maxSpecialHolidays       = 1000
	maxExtraBreaks           = 20
	maxPhotoURLLength        = 500
	maxGalleryPhotos         = 6
	minutesPerDay            = 24 * 60
)

// BusinessStore adalah kontrak penyimpanan usaha yang dibutuhkan BusinessService.
type BusinessStore interface {
	GetBySlug(ctx context.Context, slug string) (domain.Business, error)
	GetByID(ctx context.Context, businessID string) (domain.Business, error)
	UpdateSettings(ctx context.Context, business domain.Business) (domain.Business, error)
	UpdateSettingsLocked(ctx context.Context, businessID string, prepare func(current domain.Business) (domain.Business, error)) (domain.Business, error)
	UpdateBusinessStatus(ctx context.Context, change domain.BusinessStatusChange) (domain.Business, int, error)
}

// ActiveServiceLister adalah kontrak baca layanan aktif untuk profil publik.
type ActiveServiceLister interface {
	ListByBusiness(ctx context.Context, businessID string, activeOnly bool) ([]domain.Service, error)
}

// UpdateBusinessInput adalah body penuh PUT /admin/business (api-contract §4.5).
// Pointer membedakan field absen/null dari nilai kosong: field wajib yang nil
// ditolak, sedangkan LinkGmaps dan jam istirahat nil berarti null.
// FotoUtama/GaleriFoto/StatusToko/TutupSampaiTanggal opsional: nil berarti
// tidak diubah (nilai lama dipertahankan); string kosong pada FotoUtama atau
// TutupSampaiTanggal berarti dikosongkan (null); array kosong pada GaleriFoto
// berarti galeri dikosongkan. StatusToko=open selalu mengosongkan
// TutupSampaiTanggal (constraint chk_business_status_tutup). Slug dan timezone
// sengaja tidak ada di sini karena tidak dapat diubah.
type UpdateBusinessInput struct {
	NamaUsaha            *string
	Deskripsi            *string
	Alamat               *string
	LinkGmaps            *string
	NoWA                 *string
	JamBuka              *string
	JamTutup             *string
	JamIstirahatMulai    *string
	JamIstirahatSelesai  *string
	HariLiburRutin       *[]int
	TanggalLiburKhusus   *[]string
	EnableStaffSelection *bool
	// JamSlotTerblokir opsional (issue #34): nil/absen mempertahankan jeda
	// lama, array kosong mengosongkan, array terisi mengganti seluruh set.
	JamSlotTerblokir   *[]string
	FotoUtama          *string
	GaleriFoto         *[]string
	StatusToko         *string
	TutupSampaiTanggal *string
}

// BusinessStatusInput adalah body PATCH /api/v1/admin/business/status:
// action wajib salah satu aksi status toko, date opsional "YYYY-MM-DD"
// (dipakai close_cancel_all sebagai tanggal pembatalan; default hari ini
// menurut zona waktu usaha).
type BusinessStatusInput struct {
	Action string
	Date   string
}

// BusinessStatusResult adalah response PATCH status toko: business terbaru
// dan jumlah booking aktif yang dibatalkan (hanya > 0 untuk close_cancel_all).
type BusinessStatusResult struct {
	Business       domain.Business
	CancelledCount int
}

// BusinessService menangani profil usaha publik dan pengaturan usaha admin.
type BusinessService struct {
	businesses BusinessStore
	services   ActiveServiceLister
	clock      timeutil.Clock
}

// NewBusinessService membuat BusinessService dari store usaha dan layanan.
// Clock nil memakai jam sistem (dipakai perhitungan tanggal status toko).
func NewBusinessService(businesses BusinessStore, services ActiveServiceLister, clock timeutil.Clock) *BusinessService {
	if clock == nil {
		clock = timeutil.SystemClock{}
	}
	return &BusinessService{businesses: businesses, services: services, clock: clock}
}

// GetPublicProfile mengambil profil usaha publik beserta hanya layanan aktifnya.
// Slug kosong/tidak dikenal menghasilkan domain.ErrNotFound.
func (s *BusinessService) GetPublicProfile(ctx context.Context, slug string) (domain.Business, []domain.Service, error) {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return domain.Business{}, nil, domain.ErrNotFound
	}
	business, err := s.businesses.GetBySlug(ctx, slug)
	if err != nil {
		return domain.Business{}, nil, err
	}
	services, err := s.services.ListByBusiness(ctx, business.ID, true)
	if err != nil {
		return domain.Business{}, nil, err
	}
	if business.BookingMode == domain.BookingModeTableCapacity {
		if counter, ok := s.services.(tableBookingCounter); ok {
			// Lazy sweep sekali untuk seluruh layanan, bukan per layanan.
			if sweeper, ok := s.services.(interface {
				ExpireOverdueBookingsForBusiness(ctx context.Context, businessID string) error
			}); ok {
				if sweepErr := sweeper.ExpireOverdueBookingsForBusiness(ctx, business.ID); sweepErr != nil {
					return domain.Business{}, nil, sweepErr
				}
			}
			location, locErr := businessLocation(business.Timezone)
			if locErr != nil {
				return domain.Business{}, nil, locErr
			}
			now := time.Now().In(location)
			today := now.Format("2006-01-02")
			nowMinutes := now.Hour()*60 + now.Minute()
			for i := range services {
				// available_tables profil = sisa meja hari ini pada
				// jendela waktu sekarang menurut zona usaha.
				active, countErr := counter.CountActiveTableBookings(
					ctx, business.ID, services[i].ID, today, nowMinutes, nowMinutes+1)
				if countErr != nil {
					return domain.Business{}, nil, countErr
				}
				available := services[i].TotalTables - active
				if available < 0 {
					available = 0
				}
				services[i].AvailableTables = &available
			}
		}
	}
	return business, services, nil
}

// GetPublicBusinessBySlug mengambil usaha publik berdasarkan slug tanpa
// memuat daftar layanan. Dipakai booking online untuk me-resolve slug ke
// business_id sebelum memanggil BookingService bersama; slug kosong atau
// tidak dikenal menghasilkan domain.ErrNotFound.
func (s *BusinessService) GetPublicBusinessBySlug(ctx context.Context, slug string) (domain.Business, error) {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return domain.Business{}, domain.ErrNotFound
	}
	return s.businesses.GetBySlug(ctx, slug)
}

// GetAdminBusiness mengambil pengaturan lengkap usaha milik businessID dari JWT.
func (s *BusinessService) GetAdminBusiness(ctx context.Context, businessID string) (domain.Business, error) {
	return s.businesses.GetByID(ctx, businessID)
}

// UpdateAdminBusiness memvalidasi lalu menyimpan pengaturan usaha businessID
// dari JWT secara atomik (termasuk penggantian set hari libur).
// Input tidak valid menghasilkan *domain.ValidationError dengan detail per
// field; perubahan jam/libur tidak membatalkan booking lama (tanpa auto-cancel).
func (s *BusinessService) UpdateAdminBusiness(ctx context.Context, businessID string, input UpdateBusinessInput) (domain.Business, error) {
	// Baca nilai terbaru, gabung, dan tulis dalam satu transaksi terkunci
	// (UpdateSettingsLocked) agar perubahan status dari PATCH
	// /admin/business/status tidak tertimpa nilai lama PUT, dan jeda lama
	// yang dipertahankan divalidasi terhadap jam operasional baru dari
	// baris yang sama terkunci (issue #34 x #35).
	return s.businesses.UpdateSettingsLocked(ctx, businessID,
		func(current domain.Business) (domain.Business, error) {
			business, details := validateBusinessInput(businessID, input)
			mergeBusinessMediaAndStatus(&business, current, input, details)
			if input.JamSlotTerblokir == nil && len(details) == 0 {
				// Jeda lama dipertahankan (business.JamSlotTerblokir tetap
				// nil untuk repository), tetapi tetap harus sah terhadap
				// jam operasional/istirahat baru; bila tidak, admin wajib
				// mengirim jam_slot_terblokir eksplisit agar tidak ada
				// jeda yatim.
				if msg := validateExtraBreaks(current.JamSlotTerblokir, business); msg != "" {
					details["jam_slot_terblokir"] = msg + "; kirim jam_slot_terblokir eksplisit untuk menyesuaikan"
				}
			}
			if len(details) > 0 {
				return domain.Business{}, &domain.ValidationError{Details: details}
			}
			return business, nil
		})
}

// mergeBusinessMediaAndStatus menggabungkan field opsional foto/status pada
// PUT /admin/business: field yang tidak dikirim (nil) mempertahankan nilai
// lama dari current, sedangkan yang dikirim divalidasi ketat. Galeri disimpan
// ternormalisasi di tabel business_photos (urutan array = sort_order 1..n).
func mergeBusinessMediaAndStatus(
	business *domain.Business, current domain.Business, input UpdateBusinessInput, details map[string]string,
) {
	if input.FotoUtama == nil {
		business.FotoUtama = current.FotoUtama
	} else {
		business.FotoUtama = validatePhotoURL(*input.FotoUtama, "foto_utama", details)
	}
	if input.GaleriFoto == nil {
		business.GaleriFoto = append([]string{}, current.GaleriFoto...)
	} else {
		business.GaleriFoto = validateGallery(*input.GaleriFoto, details)
	}
	if business.GaleriFoto == nil {
		business.GaleriFoto = []string{}
	}

	if input.StatusToko == nil {
		business.StatusToko = current.StatusToko
	} else {
		status := domain.StatusToko(strings.TrimSpace(*input.StatusToko))
		switch status {
		case domain.StatusTokoOpen, domain.StatusTokoClosingAfterQueue, domain.StatusTokoClosed:
			business.StatusToko = status
		default:
			details["status_toko"] = "status_toko harus open, closing_after_queue, atau closed"
		}
	}
	if business.StatusToko == "" {
		business.StatusToko = domain.StatusTokoOpen
	}

	if input.TutupSampaiTanggal == nil {
		business.TutupSampaiTanggal = current.TutupSampaiTanggal
	} else {
		business.TutupSampaiTanggal = validateTutupSampaiTanggal(*input.TutupSampaiTanggal, details)
	}
	// Constraint chk_business_status_tutup (#42): status open wajib
	// tutup_sampai_tanggal NULL, jadi normalisasi PUT status_toko=open agar
	// tanggal tutup ikut dikosongkan (bukan 23514 / 500).
	if business.StatusToko == domain.StatusTokoOpen {
		business.TutupSampaiTanggal = nil
	}
}

// validatePhotoURL memvalidasi URL foto: string kosong berarti null (hapus),
// selain itu wajib URL https valid tanpa spasi dengan panjang maks 500.
func validatePhotoURL(value, field string, details map[string]string) *string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}
	if !isValidPhotoURL(trimmed) {
		details[field] = "wajib URL https yang valid (maks 500 karakter)"
		return nil
	}
	return &trimmed
}

// validateGallery memvalidasi galeri foto: maksimal 6 URL https valid.
// Array kosong berarti galeri dikosongkan.
func validateGallery(values []string, details map[string]string) []string {
	if len(values) > maxGalleryPhotos {
		details["galeri_foto"] = "galeri_foto maksimal 6 URL"
		return []string{}
	}
	result := make([]string, 0, len(values))
	for _, raw := range values {
		trimmed := strings.TrimSpace(raw)
		if !isValidPhotoURL(trimmed) {
			details["galeri_foto"] = "setiap foto galeri wajib URL https yang valid (maks 500 karakter)"
			return []string{}
		}
		result = append(result, trimmed)
	}
	return result
}

func isValidPhotoURL(raw string) bool {
	if raw == "" || len(raw) > maxPhotoURLLength {
		return false
	}
	for _, r := range raw {
		if r <= ' ' {
			return false
		}
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return false
	}
	// Host lokal/privat ditolak: URL foto dimuat browser pengunjung
	// profil publik, jadi host internal membuka tracking/SSRF sisi
	// klien (pentest #15, issue #65). Hostname publik yang me-resolve ke
	// IP privat di DNS pengunjung berada di luar jangkauan validasi ini.
	host := strings.ToLower(parsed.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return false
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		cgnat := netip.MustParsePrefix("100.64.0.0/10")
		if !addr.IsGlobalUnicast() || addr.IsPrivate() || cgnat.Contains(addr) {
			return false
		}
	}
	return true
}

// validateTutupSampaiTanggal memvalidasi tanggal tutup sementara: string
// kosong berarti null (hapus), selain itu wajib tanggal kalender valid.
func validateTutupSampaiTanggal(value string, details map[string]string) *string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}
	if _, err := timeutil.ParseDate(trimmed); err != nil {
		details["tutup_sampai_tanggal"] = "format tanggal harus YYYY-MM-DD yang valid"
		return nil
	}
	return &trimmed
}

// UpdateBusinessStatus menjalankan aksi status toko (issue #35):
//   - close_finish_queue: status closing_after_queue dengan
//     tutup_sampai_tanggal = besok (booking baru ditolak sampai besok, antrean
//     aktif tetap bisa diselesaikan, lalu toko otomatis menerima booking lagi);
//   - close_cancel_all: status closed dan seluruh booking aktif pada tanggal
//     terkait (date atau hari ini) dibatalkan atomik, mengembalikan jumlahnya;
//   - reopen_now: status open, hapus tutup_sampai_tanggal dan libur khusus hari ini;
//   - reopen_tomorrow / reopen_day_after_tomorrow: status closed dengan
//     tutup_sampai_tanggal besok / lusa (toko efektif buka kembali tanggal itu).
//
// Hari ini dihitung dari jam + zona waktu usaha. Action tidak dikenal atau
// format date invalid menghasilkan *domain.ValidationError (400).
func (s *BusinessService) UpdateBusinessStatus(
	ctx context.Context, businessID string, input BusinessStatusInput,
) (BusinessStatusResult, error) {
	action := strings.TrimSpace(input.Action)
	date := strings.TrimSpace(input.Date)
	details := map[string]string{}
	switch action {
	case "close_finish_queue", "close_cancel_all", "reopen_now",
		"reopen_tomorrow", "reopen_day_after_tomorrow":
	default:
		details["action"] = "action harus close_finish_queue, close_cancel_all, reopen_now, reopen_tomorrow, atau reopen_day_after_tomorrow"
	}
	if date != "" {
		if _, err := timeutil.ParseDate(date); err != nil {
			details["date"] = "format tanggal harus YYYY-MM-DD yang valid"
		}
	}
	if len(details) > 0 {
		return BusinessStatusResult{}, &domain.ValidationError{Details: details}
	}

	business, err := s.businesses.GetByID(ctx, businessID)
	if err != nil {
		return BusinessStatusResult{}, err
	}
	location, err := businessLocation(business.Timezone)
	if err != nil {
		return BusinessStatusResult{}, err
	}
	today := s.clock.Now().In(location).Format("2006-01-02")

	change := domain.BusinessStatusChange{BusinessID: businessID}
	switch action {
	case "close_finish_queue":
		// closing_after_queue menolak booking baru hari ini dan kedaluwarsa
		// otomatis besok: tutup_sampai_tanggal diisi besok, sama seperti
		// reopen_tomorrow, sehingga toko kembali menerima booking tanpa aksi
		// admin (issue #35 review).
		change.Status = domain.StatusTokoClosingAfterQueue
		change.TutupSampaiTanggal = addDays(today, 1)
	case "close_cancel_all":
		change.Status = domain.StatusTokoClosed
		change.CancelBookingsDate = date
		if change.CancelBookingsDate == "" {
			change.CancelBookingsDate = today
		}
	case "reopen_now":
		change.Status = domain.StatusTokoOpen
		change.DeleteSpecialHolidayDate = today
	case "reopen_tomorrow":
		change.Status = domain.StatusTokoClosed
		change.TutupSampaiTanggal = addDays(today, 1)
	case "reopen_day_after_tomorrow":
		change.Status = domain.StatusTokoClosed
		change.TutupSampaiTanggal = addDays(today, 2)
	}
	updated, cancelled, err := s.businesses.UpdateBusinessStatus(ctx, change)
	if err != nil {
		return BusinessStatusResult{}, err
	}
	return BusinessStatusResult{Business: updated, CancelledCount: cancelled}, nil
}

// addDays menambahkan sejumlah hari pada tanggal "YYYY-MM-DD".
func addDays(date string, days int) *string {
	parsed, err := time.Parse("2006-01-02", date)
	if err != nil {
		return nil
	}
	next := parsed.AddDate(0, 0, days).Format("2006-01-02")
	return &next
}

// validateBusinessInput memeriksa seluruh field kontrak §4.5 dan mengembalikan
// domain.Business ternormalisasi (trim, no_wa 628xxx, libur terurut) atau
// detail kesalahan per field. Semua kesalahan dikumpulkan sekaligus.
func validateBusinessInput(businessID string, input UpdateBusinessInput) (domain.Business, map[string]string) {
	details := map[string]string{}
	business := domain.Business{
		ID:                 businessID,
		HariLiburRutin:     []int{},
		TanggalLiburKhusus: []string{},
	}
	business.NamaUsaha = requiredTrimmed(input.NamaUsaha, "nama_usaha", maxBusinessNameLength, details)
	business.Deskripsi = optionalTrimmed(input.Deskripsi, "deskripsi", maxBusinessDescLength, details)
	business.Alamat = requiredTrimmed(input.Alamat, "alamat", maxBusinessAddressLength, details)
	business.LinkGmaps = validateMapsLink(input.LinkGmaps, details)
	business.NoWA = validateBusinessWhatsApp(input.NoWA, details)
	validateBusinessHours(input, &business, details)
	business.HariLiburRutin = validateWeeklyHolidays(input.HariLiburRutin, details)
	business.TanggalLiburKhusus = validateSpecialHolidays(input.TanggalLiburKhusus, details)
	if input.JamSlotTerblokir != nil {
		if msg := validateExtraBreaks(*input.JamSlotTerblokir, business); msg != "" {
			details["jam_slot_terblokir"] = msg
		} else {
			business.JamSlotTerblokir = sortedExtraBreaks(*input.JamSlotTerblokir)
		}
	}
	if input.EnableStaffSelection == nil {
		details["enable_staff_selection"] = "wajib diisi"
	} else if *input.EnableStaffSelection {
		details["enable_staff_selection"] = "fitur pilihan staf belum tersedia"
	}
	return business, details
}

// requiredTrimmed memvalidasi string wajib 1..maxLength karakter setelah trim.
func requiredTrimmed(value *string, field string, maxLength int, details map[string]string) string {
	if value == nil {
		details[field] = "wajib diisi"
		return ""
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" || utf8.RuneCountInString(trimmed) > maxLength {
		details[field] = "wajib 1 sampai batas maksimum karakter setelah trim"
	}
	return trimmed
}

// optionalTrimmed memvalidasi string yang wajib hadir tetapi boleh kosong.
func optionalTrimmed(value *string, field string, maxLength int, details map[string]string) string {
	if value == nil {
		details[field] = "wajib diisi"
		return ""
	}
	trimmed := strings.TrimSpace(*value)
	if utf8.RuneCountInString(trimmed) > maxLength {
		details[field] = "melebihi batas maksimum karakter"
	}
	return trimmed
}

// validateBusinessWhatsApp menormalisasi nomor WA usaha ke format 628xxx.
func validateBusinessWhatsApp(value *string, details map[string]string) string {
	if value == nil {
		details["no_wa"] = "wajib diisi"
		return ""
	}
	normalized, ok := normalizeWhatsAppNumber(*value)
	if !ok {
		details["no_wa"] = "nomor WhatsApp tidak valid"
		return ""
	}
	return normalized
}

var whatsAppPattern = regexp.MustCompile(`^628[0-9]{8,12}$`)

// normalizeWhatsAppNumber membersihkan pemisah umum lalu mengubah awalan
// 08/+628/628 menjadi 628xxx sesuai PRD §4.4. Mengembalikan ok=false bila
// hasil akhir tidak cocok pola ^628[0-9]{8,12}$.
// Catatan: utilitas WA bersama direncanakan di internal/pkg/phone (issue #7);
// fungsi ini lokal di service agar issue #5 tidak menunggu/menabrak pekerjaan itu.
func normalizeWhatsAppNumber(raw string) (string, bool) {
	cleaned := strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", ".", "").Replace(strings.TrimSpace(raw))
	cleaned = strings.TrimPrefix(cleaned, "+")
	switch {
	case strings.HasPrefix(cleaned, "08"):
		cleaned = "62" + cleaned[1:]
	case strings.HasPrefix(cleaned, "628"):
		// Sudah format internasional.
	default:
		return "", false
	}
	if !whatsAppPattern.MatchString(cleaned) {
		return "", false
	}
	return cleaned, true
}

// mapsLinkHosts adalah allowlist host link_gmaps sesuai api-contract §4.5.
var mapsLinkHosts = map[string]bool{
	"maps.google.com": true,
	"www.google.com":  true,
	"google.com":      true,
	"maps.app.goo.gl": true,
	"goo.gl":          true,
}

// validateMapsLink memvalidasi link_gmaps: null diperbolehkan, selain itu
// wajib https dengan host allowlist, tanpa userinfo dan tanpa port asing.
// Skema javascript:/data:/file: dan host lain ditolak di server.
func validateMapsLink(value *string, details map[string]string) *string {
	if value == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*value)
	parsed, err := url.Parse(trimmed)
	valid := err == nil && trimmed != "" &&
		parsed.Scheme == "https" &&
		parsed.User == nil &&
		mapsLinkHosts[strings.ToLower(parsed.Hostname())] &&
		(parsed.Port() == "" || parsed.Port() == "443") &&
		!strings.ContainsAny(trimmed, " \t\r\n")
	if !valid {
		details["link_gmaps"] = "wajib null atau URL https Google Maps yang diizinkan"
		return nil
	}
	return &trimmed
}

// validateBusinessHours memeriksa jam buka/tutup dan jam istirahat:
// jam_buka < jam_tutup, istirahat keduanya null atau
// jam_buka <= mulai < selesai <= jam_tutup.
func validateBusinessHours(input UpdateBusinessInput, business *domain.Business, details map[string]string) {
	openMinutes, openOK := requiredClock(input.JamBuka, "jam_buka", details)
	closeMinutes, closeOK := requiredClock(input.JamTutup, "jam_tutup", details)
	if openOK {
		business.JamBuka = *input.JamBuka
	}
	if closeOK {
		business.JamTutup = *input.JamTutup
	}
	if openOK && closeOK && openMinutes >= closeMinutes {
		details["jam_tutup"] = "jam tutup harus setelah jam buka"
	}
	validateBreakHours(input, business, openMinutes, closeMinutes, openOK && closeOK, details)
}

// validateBreakHours memeriksa pasangan jam istirahat terhadap jam operasional.
func validateBreakHours(input UpdateBusinessInput, business *domain.Business, openMinutes, closeMinutes int, hoursOK bool, details map[string]string) {
	if input.JamIstirahatMulai == nil && input.JamIstirahatSelesai == nil {
		return
	}
	if input.JamIstirahatMulai == nil || input.JamIstirahatSelesai == nil {
		details["jam_istirahat_mulai"] = "jam istirahat harus keduanya null atau keduanya diisi"
		details["jam_istirahat_selesai"] = "jam istirahat harus keduanya null atau keduanya diisi"
		return
	}
	startMinutes, startOK := parseClock(*input.JamIstirahatMulai)
	endMinutes, endOK := parseClock(*input.JamIstirahatSelesai)
	if !startOK {
		details["jam_istirahat_mulai"] = "format jam harus HH:MM"
	}
	if !endOK {
		details["jam_istirahat_selesai"] = "format jam harus HH:MM"
	}
	if startOK && endOK && hoursOK &&
		(startMinutes < openMinutes || startMinutes >= endMinutes || endMinutes > closeMinutes) {
		details["jam_istirahat_mulai"] = "jam istirahat harus di dalam jam operasional"
		details["jam_istirahat_selesai"] = "jam istirahat harus di dalam jam operasional"
	}
	if startOK && endOK {
		business.JamIstirahatMulai = input.JamIstirahatMulai
		business.JamIstirahatSelesai = input.JamIstirahatSelesai
	}
}

// requiredClock memvalidasi field jam wajib berformat HH:MM 24-jam.
func requiredClock(value *string, field string, details map[string]string) (int, bool) {
	if value == nil {
		details[field] = "wajib diisi"
		return 0, false
	}
	minutes, ok := parseClock(*value)
	if !ok {
		details[field] = "format jam harus HH:MM"
	}
	return minutes, ok
}

// parseClock mengubah "HH:MM" ketat (00:00-23:59) menjadi menit sejak 00:00.
func parseClock(value string) (int, bool) {
	if len(value) != 5 || value[2] != ':' {
		return 0, false
	}
	hour, hourOK := twoDigits(value[0], value[1])
	minute, minuteOK := twoDigits(value[3], value[4])
	if !hourOK || !minuteOK || hour > 23 || minute > 59 {
		return 0, false
	}
	minutes := hour*60 + minute
	if minutes >= minutesPerDay {
		return 0, false
	}
	return minutes, true
}

func twoDigits(tens, ones byte) (int, bool) {
	if tens < '0' || tens > '9' || ones < '0' || ones > '9' {
		return 0, false
	}
	return int(tens-'0')*10 + int(ones-'0'), true
}

// validateWeeklyHolidays memvalidasi hari libur rutin: array wajib hadir,
// integer unik 0..6; hasil dikembalikan terurut.
func validateWeeklyHolidays(value *[]int, details map[string]string) []int {
	if value == nil {
		details["hari_libur_rutin"] = "wajib diisi sebagai array"
		return []int{}
	}
	seen := map[int]bool{}
	for _, weekday := range *value {
		if weekday < 0 || weekday > 6 || seen[weekday] {
			details["hari_libur_rutin"] = "hari libur rutin harus integer unik 0 sampai 6"
			return []int{}
		}
		seen[weekday] = true
	}
	sorted := append([]int{}, (*value)...)
	sort.Ints(sorted)
	return sorted
}

// validateSpecialHolidays memvalidasi tanggal libur khusus: array wajib
// hadir, tanggal YYYY-MM-DD valid dan unik; hasil dikembalikan terurut.
func validateSpecialHolidays(value *[]string, details map[string]string) []string {
	if value == nil {
		details["tanggal_libur_khusus"] = "wajib diisi sebagai array"
		return []string{}
	}
	if len(*value) > maxSpecialHolidays {
		details["tanggal_libur_khusus"] = "terlalu banyak tanggal libur khusus"
		return []string{}
	}
	seen := map[string]bool{}
	for _, holidayDate := range *value {
		parsed, err := time.Parse("2006-01-02", holidayDate)
		if err != nil || parsed.Format("2006-01-02") != holidayDate || seen[holidayDate] {
			details["tanggal_libur_khusus"] = "tanggal libur khusus harus YYYY-MM-DD valid dan unik"
			return []string{}
		}
		seen[holidayDate] = true
	}
	sorted := append([]string{}, (*value)...)
	sort.Strings(sorted)
	return sorted
}

// validateExtraBreaks memeriksa jeda tambahan (issue #34): maks 20 rentang
// "HH:MM-HH:MM" ketat, mulai < selesai, seluruhnya di dalam jam
// operasional, tidak tumpang tindih/duplikat antarjeda maupun dengan jam
// istirahat utama. Mengembalikan pesan kesalahan atau "" bila sah. Bila jam
// operasional/istirahat sendiri tidak valid, pemeriksaan rentang dilewati
// karena field itu sudah dilaporkan terpisah.
func validateExtraBreaks(breaks []string, business domain.Business) string {
	if len(breaks) > maxExtraBreaks {
		return "jam_slot_terblokir maksimal 20 rentang"
	}
	type span struct{ start, end int }
	spans := make([]span, 0, len(breaks))
	for _, raw := range breaks {
		start, end, ok := parseBreakRange(raw)
		if !ok {
			return "jam_slot_terblokir harus berformat HH:MM-HH:MM dengan mulai sebelum selesai"
		}
		spans = append(spans, span{start, end})
	}
	openMinutes, openOK := parseClock(business.JamBuka)
	closeMinutes, closeOK := parseClock(business.JamTutup)
	if openOK && closeOK && openMinutes < closeMinutes {
		for _, s := range spans {
			if s.start < openMinutes || s.end > closeMinutes {
				return "jam_slot_terblokir harus di dalam jam operasional"
			}
		}
		if business.JamIstirahatMulai != nil && business.JamIstirahatSelesai != nil {
			mainStart, mainStartOK := parseClock(*business.JamIstirahatMulai)
			mainEnd, mainEndOK := parseClock(*business.JamIstirahatSelesai)
			if mainStartOK && mainEndOK {
				for _, s := range spans {
					if s.start < mainEnd && s.end > mainStart {
						return "jam_slot_terblokir tidak boleh tumpang tindih jam istirahat utama"
					}
				}
			}
		}
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	for i := 1; i < len(spans); i++ {
		if spans[i].start < spans[i-1].end {
			return "jam_slot_terblokir tidak boleh tumpang tindih atau duplikat"
		}
	}
	return ""
}

// parseBreakRange mem-parse "HH:MM-HH:MM" ketat menjadi menit sejak 00:00.
func parseBreakRange(raw string) (int, int, bool) {
	if len(raw) != 11 || raw[5] != '-' {
		return 0, 0, false
	}
	start, startOK := parseClock(raw[:5])
	end, endOK := parseClock(raw[6:])
	if !startOK || !endOK || start >= end {
		return 0, 0, false
	}
	return start, end, true
}

// sortedExtraBreaks mengembalikan salinan jeda terurut jam mulai; format
// HH:MM membuat urutan leksikografis sama dengan urutan waktu.
func sortedExtraBreaks(breaks []string) []string {
	sorted := append([]string{}, breaks...)
	sort.Strings(sorted)
	return sorted
}
