package service

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/pkg/bookingcode"
	"github.com/ngahizie/bootcamp-be/internal/pkg/phone"
	"github.com/ngahizie/bootcamp-be/internal/pkg/timeutil"
	"github.com/ngahizie/bootcamp-be/internal/repository"
)

const (
	minCustomerNameLength = 2
	maxCustomerNameLength = 120
	maxBookingNoteLength  = 250
	// MaxOnlineBookingHorizonDays membatasi booking online maksimal
	// sejauh ini dari hari ini menurut zona usaha (pentest #15, issue
	// #59). Tanpa batas, tanggal tahun 9999 diterima dan hoarding lintas
	// tanggal jauh tidak terbatas. Walk-in admin tidak dibatasi horizon
	// ini karena dibuat operator tepercaya di lokasi.
	MaxOnlineBookingHorizonDays = 90
)

// BookingStore adalah kontrak penyimpanan booking yang dibutuhkan
// BookingService, termasuk transaksi protokol docs/database.md §6.
type BookingStore interface {
	CreateBooking(ctx context.Context, params repository.CreateBookingParams) (domain.Booking, error)
	ListByBusinessDate(ctx context.Context, businessID, date string, status domain.BookingStatus) ([]domain.Booking, error)
	SummaryByBusinessDate(ctx context.Context, businessID, date string) (domain.BookingSummary, error)
	UpdateStatus(ctx context.Context, businessID, bookingID string, newStatus domain.BookingStatus, validate func(current domain.Booking) error) (domain.Booking, error)
}

// BookingBusinessStore adalah kontrak baca usaha untuk dashboard antrean
// (zona waktu menentukan tanggal default).
type BookingBusinessStore interface {
	GetByID(ctx context.Context, businessID string) (domain.Business, error)
}

// CreateBookingInput adalah masukan pembuatan booking bersama online dan
// walk-in. Pointer membedakan field absen dari nilai kosong: NoWA dan
// Catatan kosong/absen berarti tidak diisi. jam_selesai tidak pernah dari
// client; server menghitungnya dari durasi layanan.
type CreateBookingInput struct {
	ServiceID     *string
	Tanggal       *string
	JamMulai      *string
	NamaPelanggan *string
	NoWA          *string
	Catatan       *string
	// JumlahTamu opsional (1-50), terutama untuk table_capacity.
	JumlahTamu *int
}

// QueueResult adalah data response GET /admin/bookings (api-contract §4.1).
type QueueResult struct {
	Date     string
	Summary  domain.BookingSummary
	Bookings []domain.Booking
}

// BookingService adalah service booking bersama: satu jalur guard dan
// transaksi untuk booking online (#9, handler publik menyusul) dan
// walk-in admin (#11), plus dashboard antrean dan perubahan status.
// business_id selalu datang dari pemanggil terverifikasi (JWT admin atau
// slug publik yang sudah ter-resolve), tidak pernah dari body request.
type BookingService struct {
	bookings    BookingStore
	businesses  BookingBusinessStore
	clock       timeutil.Clock
	granularity int
	buffer      int
	codeGen     bookingcode.Generator
}

// NewBookingService membuat BookingService. Clock/generator nil memakai
// jam sistem dan generator kriptografis; granularitas/buffer tidak valid
// jatuh ke default prd.md §4.1 (konfigurasi produksi sudah divalidasi).
func NewBookingService(
	bookings BookingStore,
	businesses BookingBusinessStore,
	clock timeutil.Clock,
	granularityMinutes, bufferMinutes int,
	codeGen bookingcode.Generator,
) *BookingService {
	if clock == nil {
		clock = timeutil.SystemClock{}
	}
	if granularityMinutes <= 0 {
		granularityMinutes = DefaultSlotGranularityMinutes
	}
	if bufferMinutes < 0 {
		bufferMinutes = DefaultBookingBufferMinutes
	}
	if codeGen == nil {
		codeGen = bookingcode.NewGenerator()
	}
	return &BookingService{
		bookings: bookings, businesses: businesses, clock: clock,
		granularity: granularityMinutes, buffer: bufferMinutes, codeGen: codeGen,
	}
}

// CreateWalkInBooking membuat booking walk-in admin: no_wa opsional
// (kosong menjadi NULL, anti-hoarding hanya bila diisi), sumber walk_in.
func (s *BookingService) CreateWalkInBooking(
	ctx context.Context, businessID string, input CreateBookingInput,
) (domain.Booking, error) {
	return s.createBooking(ctx, businessID, nil, input, domain.BookingSourceWalkIn)
}

// CreateOnlineBooking membuat booking online pelanggan: no_wa wajib.
// customerID opsional (issue #49): terisi dari sesi pelanggan terverifikasi
// agar booking muncul di riwayatnya; nil berarti booking tamu. Nilai bukan
// UUID kanonis diperlakukan sebagai tamu, bukan error, karena identitas ini
// tidak pernah berasal dari body request client.
func (s *BookingService) CreateOnlineBooking(
	ctx context.Context, businessID string, customerID *string, input CreateBookingInput,
) (domain.Booking, error) {
	if customerID != nil && !isCanonicalUUID(*customerID) {
		customerID = nil
	}
	return s.createBooking(ctx, businessID, customerID, input, domain.BookingSourceOnline)
}

func (s *BookingService) createBooking(
	ctx context.Context, businessID string, customerID *string,
	input CreateBookingInput, source domain.BookingSource,
) (domain.Booking, error) {
	details := map[string]string{}

	serviceID := requiredString(input.ServiceID, "service_id", details)
	date := requiredString(input.Tanggal, "tanggal", details)
	if date != "" {
		if _, err := timeutil.ParseDate(date); err != nil {
			details["tanggal"] = "format tanggal harus YYYY-MM-DD yang valid"
		}
	}
	startMinutes := 0
	jamMulai := requiredString(input.JamMulai, "jam_mulai", details)
	if jamMulai != "" {
		parsed, err := parseClockMinutes(jamMulai)
		if err != nil {
			details["jam_mulai"] = "format jam harus HH:MM 24-jam yang valid"
		} else {
			startMinutes = parsed
		}
	}
	name := ""
	if input.NamaPelanggan == nil {
		details["nama_pelanggan"] = "nama_pelanggan wajib diisi"
	} else {
		name = strings.TrimSpace(*input.NamaPelanggan)
		if length := utf8.RuneCountInString(name); length < minCustomerNameLength || length > maxCustomerNameLength {
			details["nama_pelanggan"] = "nama_pelanggan harus 2-120 karakter"
		}
	}
	var note *string
	if input.Catatan != nil {
		trimmed := strings.TrimSpace(*input.Catatan)
		if utf8.RuneCountInString(trimmed) > maxBookingNoteLength {
			details["catatan"] = "catatan maksimal 250 karakter"
		} else if trimmed != "" {
			note = &trimmed
		}
	}
	var whatsapp *string
	rawWA := ""
	if input.NoWA != nil {
		rawWA = strings.TrimSpace(*input.NoWA)
	}
	switch {
	case rawWA == "" && source == domain.BookingSourceOnline:
		details["no_wa"] = "no_wa wajib diisi"
	case rawWA != "":
		normalized, err := phone.NormalizeWhatsApp(rawWA)
		if err != nil {
			details["no_wa"] = "nomor WhatsApp tidak valid; gunakan nomor Indonesia 08xx atau 628xx"
		} else {
			whatsapp = &normalized
		}
	}
	if input.JumlahTamu != nil && (*input.JumlahTamu < 1 || *input.JumlahTamu > 50) {
		details["jumlah_tamu"] = "jumlah_tamu harus 1 sampai 50"
	}
	if len(details) > 0 {
		return domain.Booking{}, &domain.ValidationError{Details: details}
	}
	if !isCanonicalUUID(serviceID) {
		return domain.Booking{}, domain.ErrNotFound
	}

	now := s.clock.Now()
	return s.bookings.CreateBooking(ctx, repository.CreateBookingParams{
		BusinessID:    businessID,
		CustomerID:    customerID,
		ServiceID:     serviceID,
		Tanggal:       date,
		StartMinutes:  startMinutes,
		NamaPelanggan: name,
		NoWA:          whatsapp,
		Catatan:       note,
		Sumber:        source,
		JumlahTamu:    input.JumlahTamu,
		Now:           now,
		Validate: func(business domain.Business, service domain.Service) error {
			if !service.IsActive {
				return domain.ErrServiceInactive
			}
			if input.JumlahTamu != nil && service.MaxGuests != nil &&
				*input.JumlahTamu > *service.MaxGuests {
				return &domain.ValidationError{Details: map[string]string{
					"jumlah_tamu": "jumlah_tamu melebihi kapasitas per meja layanan ini",
				}}
			}
			location, err := businessLocation(business.Timezone)
			if err != nil {
				return err
			}
			if business.RejectsNewBooking(date, now.In(location).Format("2006-01-02")) {
				return domain.ErrStoreClosed
			}
			if source == domain.BookingSourceOnline {
				parsedDate, err := timeutil.ParseDate(date)
				if err != nil {
					return &domain.ValidationError{Details: map[string]string{
						"tanggal": "format tanggal harus YYYY-MM-DD yang valid",
					}}
				}
				today := now.In(location)
				horizon := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, location).
					AddDate(0, 0, MaxOnlineBookingHorizonDays)
				// parsedDate tengah malam UTC; bandingkan tanggal kalendernya
				// terhadap horizon tanggal kalender zona usaha.
				if parsedDate.Format("2006-01-02") > horizon.Format("2006-01-02") {
					return &domain.ValidationError{Details: map[string]string{
						"tanggal": "booking online maksimal 90 hari dari hari ini",
					}}
				}
			}
			return ValidateBookingWindow(BookingWindowInput{
				Business:               business,
				ServiceDurationMinutes: service.DurasiMenit,
				Date:                   date,
				StartMinutes:           startMinutes,
				Now:                    now,
				GranularityMinutes:     s.granularity,
				BufferMinutes:          s.buffer,
				BookingMode:            business.BookingMode,
			})
		},
		GenerateCode: s.codeGen.Generate,
	})
}

// ListQueue mengembalikan antrean satu tanggal untuk dashboard admin.
// date kosong berarti hari ini menurut zona waktu usaha; status kosong
// atau "all" berarti semua status. Summary tidak terfilter status.
func (s *BookingService) ListQueue(
	ctx context.Context, businessID, date, status string,
) (QueueResult, error) {
	details := map[string]string{}
	filter := domain.BookingStatus("")
	switch status {
	case "", "all":
	case string(domain.BookingStatusPending), string(domain.BookingStatusInService),
		string(domain.BookingStatusCompleted), string(domain.BookingStatusCancelled):
		filter = domain.BookingStatus(status)
	default:
		details["status"] = "status harus all, menunggu, sedang_dilayani, selesai, atau batal"
	}
	if date != "" {
		if _, err := timeutil.ParseDate(date); err != nil {
			details["date"] = "format tanggal harus YYYY-MM-DD yang valid"
		}
	}
	if len(details) > 0 {
		return QueueResult{}, &domain.ValidationError{Details: details}
	}

	if date == "" {
		business, err := s.businesses.GetByID(ctx, businessID)
		if err != nil {
			return QueueResult{}, err
		}
		location, err := businessLocation(business.Timezone)
		if err != nil {
			return QueueResult{}, err
		}
		date = s.clock.Now().In(location).Format("2006-01-02")
	}

	summary, err := s.bookings.SummaryByBusinessDate(ctx, businessID, date)
	if err != nil {
		return QueueResult{}, err
	}
	bookings, err := s.bookings.ListByBusinessDate(ctx, businessID, date, filter)
	if err != nil {
		return QueueResult{}, err
	}
	if bookings == nil {
		bookings = []domain.Booking{}
	}
	return QueueResult{Date: date, Summary: summary, Bookings: bookings}, nil
}

// UpdateBookingStatus mengubah status booking tenant businessID mengikuti
// state machine prd.md §4.5. Nilai status tidak dikenal adalah error
// validasi; status dikenal tetapi transisinya tidak diizinkan (termasuk
// target menunggu dan perubahan dari status terminal) adalah
// domain.ErrInvalidStatusTransition. Booking tenant lain/rusak 404.
func (s *BookingService) UpdateBookingStatus(
	ctx context.Context, businessID, bookingID, status string,
) (domain.Booking, error) {
	target := domain.BookingStatus(status)
	switch target {
	case domain.BookingStatusPending, domain.BookingStatusInService,
		domain.BookingStatusCompleted, domain.BookingStatusCancelled:
	default:
		return domain.Booking{}, &domain.ValidationError{Details: map[string]string{
			"status": "status harus sedang_dilayani, selesai, atau batal",
		}}
	}
	if !isCanonicalUUID(bookingID) {
		return domain.Booking{}, domain.ErrNotFound
	}
	return s.bookings.UpdateStatus(ctx, businessID, bookingID, target,
		func(current domain.Booking) error {
			if !domain.ValidBookingTransition(current.Status, target) {
				return domain.ErrInvalidStatusTransition
			}
			return nil
		})
}

// requiredString mengambil field string wajib dari input pointer dan
// mencatat pelanggaran ke details validasi per field.
func requiredString(value *string, field string, details map[string]string) string {
	if value == nil || strings.TrimSpace(*value) == "" {
		details[field] = field + " wajib diisi"
		return ""
	}
	return strings.TrimSpace(*value)
}
