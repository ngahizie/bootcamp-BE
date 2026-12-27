package repository_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ngahizie/bootcamp-be/internal/domain"
	"github.com/ngahizie/bootcamp-be/internal/repository"
)

func TestBusinessRepository_UpdateSettingsMediaAndStatus(t *testing.T) {
	pool := setupBusinessServiceSchema(t)
	ctx := context.Background()
	businessID := insertBusiness(t, pool, "usaha-media", "Usaha Media")
	repo := repository.NewBusinessRepository(pool)

	loaded, err := repo.GetByID(ctx, businessID)
	if err != nil {
		t.Fatalf("GetByID awal: %v", err)
	}
	if loaded.StatusToko != domain.StatusTokoOpen {
		t.Errorf("status default = %q, want open", loaded.StatusToko)
	}
	if loaded.GaleriFoto == nil || len(loaded.GaleriFoto) != 0 {
		t.Errorf("galeri default harus [] non-nil: %#v", loaded.GaleriFoto)
	}
	if loaded.FotoUtama != nil || loaded.TutupSampaiTanggal != nil {
		t.Errorf("foto/tutup default harus nil: %v %v", loaded.FotoUtama, loaded.TutupSampaiTanggal)
	}

	foto := "https://cdn.example.com/utama.jpg"
	tutup := "2026-12-30"
	loaded.NamaUsaha = "Usaha Media Baru"
	loaded.FotoUtama = &foto
	loaded.GaleriFoto = []string{"https://cdn.example.com/1.jpg", "https://cdn.example.com/2.jpg"}
	loaded.StatusToko = domain.StatusTokoClosed
	loaded.TutupSampaiTanggal = &tutup
	updated, err := repo.UpdateSettings(ctx, loaded)
	if err != nil {
		t.Fatalf("UpdateSettings media: %v", err)
	}
	if updated.FotoUtama == nil || *updated.FotoUtama != foto {
		t.Errorf("foto_utama hasil update = %v", updated.FotoUtama)
	}
	if len(updated.GaleriFoto) != 2 || updated.GaleriFoto[1] != "https://cdn.example.com/2.jpg" {
		t.Errorf("galeri_foto hasil update = %v", updated.GaleriFoto)
	}
	if updated.StatusToko != domain.StatusTokoClosed {
		t.Errorf("status_toko hasil update = %q", updated.StatusToko)
	}
	if updated.TutupSampaiTanggal == nil || *updated.TutupSampaiTanggal != tutup {
		t.Errorf("tutup_sampai_tanggal hasil update = %v", updated.TutupSampaiTanggal)
	}

	reloaded, err := repo.GetBySlug(ctx, "usaha-media")
	if err != nil {
		t.Fatalf("GetBySlug setelah update: %v", err)
	}
	if reloaded.NamaUsaha != "Usaha Media Baru" || reloaded.FotoUtama == nil ||
		*reloaded.FotoUtama != foto || len(reloaded.GaleriFoto) != 2 ||
		reloaded.StatusToko != domain.StatusTokoClosed ||
		reloaded.TutupSampaiTanggal == nil || *reloaded.TutupSampaiTanggal != tutup {
		t.Errorf("round-trip GetBySlug tidak sesuai: %+v", reloaded)
	}
	// Galeri tersimpan ternormalisasi di business_photos dengan sort_order 1..n.
	rows, err := pool.Query(ctx, `
		SELECT url, sort_order FROM business_photos
		WHERE business_id = $1 ORDER BY sort_order ASC`, businessID)
	if err != nil {
		t.Fatalf("query business_photos: %v", err)
	}
	var urls []string
	var orders []int
	for rows.Next() {
		var url string
		var order int
		if err := rows.Scan(&url, &order); err != nil {
			t.Fatalf("scan business_photos: %v", err)
		}
		urls = append(urls, url)
		orders = append(orders, order)
	}
	rows.Close()
	if len(urls) != 2 || urls[0] != "https://cdn.example.com/1.jpg" || urls[1] != "https://cdn.example.com/2.jpg" {
		t.Errorf("baris business_photos = %v, want urls galeri berurutan", urls)
	}
	if len(orders) != 2 || orders[0] != 1 || orders[1] != 2 {
		t.Errorf("sort_order business_photos = %v, want [1 2]", orders)
	}

	// Kosongkan media & buka toko kembali.
	reloaded.FotoUtama = nil
	reloaded.GaleriFoto = []string{}
	reloaded.StatusToko = domain.StatusTokoOpen
	reloaded.TutupSampaiTanggal = nil
	cleared, err := repo.UpdateSettings(ctx, reloaded)
	if err != nil {
		t.Fatalf("UpdateSettings clear: %v", err)
	}
	if cleared.FotoUtama != nil || cleared.GaleriFoto == nil || len(cleared.GaleriFoto) != 0 ||
		cleared.StatusToko != domain.StatusTokoOpen || cleared.TutupSampaiTanggal != nil {
		t.Errorf("hasil clear media tidak sesuai: %+v", cleared)
	}
	var photoCount int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM business_photos WHERE business_id = $1`, businessID).Scan(&photoCount); err != nil {
		t.Fatalf("hitung business_photos: %v", err)
	}
	if photoCount != 0 {
		t.Errorf("galeri kosong harus menghapus semua business_photos, sisa %d", photoCount)
	}

	// Nil GaleriFoto berarti galeri kosong (tidak ada baris business_photos).
	reloaded.GaleriFoto = nil
	saved, err := repo.UpdateSettings(ctx, reloaded)
	if err != nil {
		t.Fatalf("UpdateSettings nil galeri: %v", err)
	}
	if saved.GaleriFoto == nil || len(saved.GaleriFoto) != 0 {
		t.Errorf("galeri nil harus tersimpan sebagai []: %#v", saved.GaleriFoto)
	}
}

func TestBusinessRepository_UpdateBusinessStatus(t *testing.T) {
	pool := setupBusinessServiceSchema(t)
	ctx := context.Background()
	businessID := insertBusiness(t, pool, "usaha-status", "Usaha Status")
	serviceID := insertService(t, pool, businessID, "Potong", true)
	otherBusiness := insertBusiness(t, pool, "usaha-lain", "Usaha Lain")
	otherService := insertService(t, pool, otherBusiness, "Lain", true)
	repo := repository.NewBusinessRepository(pool)

	insertBooking := func(t *testing.T, bID, sID, kode, tanggal, mulai, selesai, status string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
			INSERT INTO bookings (business_id, service_id, kode_booking, nama_pelanggan,
				no_wa, tanggal, jam_mulai, jam_selesai, status, sumber)
			VALUES ($1, $2, $3, 'Pelanggan Tes', '6281234567890', $4::date, $5::time, $6::time, $7, 'online')`,
			bID, sID, kode, tanggal, mulai, selesai, status); err != nil {
			t.Fatalf("insert booking %s: %v", kode, err)
		}
	}
	date := "2026-12-28"
	insertBooking(t, businessID, serviceID, "INV-AAAAAA", date, "09:00", "09:30", "menunggu")
	insertBooking(t, businessID, serviceID, "INV-BBBBBB", date, "10:00", "10:30", "sedang_dilayani")
	insertBooking(t, businessID, serviceID, "INV-CCCCCC", date, "11:00", "11:30", "selesai")
	insertBooking(t, businessID, serviceID, "INV-DDDDDD", date, "12:00", "12:30", "batal")
	insertBooking(t, businessID, serviceID, "INV-EEEEEE", "2026-12-29", "09:00", "09:30", "menunggu")
	insertBooking(t, otherBusiness, otherService, "INV-FFFFFF", date, "09:00", "09:30", "menunggu")
	for _, holiday := range []string{"2026-12-27", "2026-12-30"} {
		if _, err := pool.Exec(ctx,
			`INSERT INTO business_special_holidays (business_id, holiday_date) VALUES ($1, $2::date)`,
			businessID, holiday); err != nil {
			t.Fatalf("seed holiday %s: %v", holiday, err)
		}
	}

	tutup := "2026-12-29"
	updated, cancelled, err := repo.UpdateBusinessStatus(ctx, domain.BusinessStatusChange{
		BusinessID:               businessID,
		Status:                   domain.StatusTokoClosed,
		TutupSampaiTanggal:       &tutup,
		CancelBookingsDate:       date,
		DeleteSpecialHolidayDate: "2026-12-27",
	})
	if err != nil {
		t.Fatalf("UpdateBusinessStatus: %v", err)
	}
	if cancelled != 2 {
		t.Errorf("cancelled = %d, want 2 (menunggu + sedang_dilayani)", cancelled)
	}
	if updated.StatusToko != domain.StatusTokoClosed {
		t.Errorf("status = %q, want closed", updated.StatusToko)
	}
	if updated.TutupSampaiTanggal == nil || *updated.TutupSampaiTanggal != tutup {
		t.Errorf("tutup_sampai_tanggal = %v, want %s", updated.TutupSampaiTanggal, tutup)
	}
	if len(updated.TanggalLiburKhusus) != 1 || updated.TanggalLiburKhusus[0] != "2026-12-30" {
		t.Errorf("libur khusus setelah hapus hari ini = %v, want [2026-12-30]", updated.TanggalLiburKhusus)
	}

	wantStatus := map[string]string{
		"INV-AAAAAA": "batal", "INV-BBBBBB": "batal",
		"INV-CCCCCC": "selesai", "INV-DDDDDD": "batal",
		"INV-EEEEEE": "menunggu", "INV-FFFFFF": "menunggu",
	}
	for kode, want := range wantStatus {
		var got string
		if err := pool.QueryRow(ctx, `SELECT status FROM bookings WHERE kode_booking = $1`, kode).Scan(&got); err != nil {
			t.Fatalf("cek booking %s: %v", kode, err)
		}
		if got != want {
			t.Errorf("booking %s status = %q, want %q", kode, got, want)
		}
	}

	// Tanpa tanggal tutup & tanpa cancel: status open, tutup jadi NULL.
	reopened, cancelled, err := repo.UpdateBusinessStatus(ctx, domain.BusinessStatusChange{
		BusinessID: businessID,
		Status:     domain.StatusTokoOpen,
	})
	if err != nil {
		t.Fatalf("UpdateBusinessStatus reopen: %v", err)
	}
	if cancelled != 0 {
		t.Errorf("cancelled tanpa tanggal cancel = %d, want 0", cancelled)
	}
	if reopened.StatusToko != domain.StatusTokoOpen || reopened.TutupSampaiTanggal != nil {
		t.Errorf("reopen hasil = status %q tutup %v", reopened.StatusToko, reopened.TutupSampaiTanggal)
	}
	var rawTutup *string
	if err := pool.QueryRow(ctx,
		`SELECT tutup_sampai_tanggal::text FROM businesses WHERE id = $1`, businessID).Scan(&rawTutup); err != nil {
		t.Fatalf("cek kolom tutup: %v", err)
	}
	if rawTutup != nil {
		t.Errorf("kolom tutup_sampai_tanggal harus NULL, dapat %q", *rawTutup)
	}

	// Usaha tidak ada -> ErrNotFound tanpa perubahan.
	if _, _, err := repo.UpdateBusinessStatus(ctx, domain.BusinessStatusChange{
		BusinessID: "99999999-9999-4999-8999-999999999999",
		Status:     domain.StatusTokoClosed,
	}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("business tidak ada err = %v, want ErrNotFound", err)
	}
}

func TestBusinessRepository_UpdateSettingsLocked(t *testing.T) {
	pool := setupBusinessServiceSchema(t)
	ctx := context.Background()
	businessID := insertBusiness(t, pool, "usaha-locked", "Usaha Locked")
	repo := repository.NewBusinessRepository(pool)

	// prepare menerima nilai terbaru (termasuk libur) dan hasilnya tersimpan.
	updated, err := repo.UpdateSettingsLocked(ctx, businessID, func(current domain.Business) (domain.Business, error) {
		if current.StatusToko != domain.StatusTokoOpen || current.NamaUsaha != "Usaha Locked" {
			t.Errorf("current tidak sesuai: %+v", current)
		}
		foto := "https://cdn.example.com/locked.jpg"
		tutup := "2026-12-31"
		current.FotoUtama = &foto
		current.GaleriFoto = []string{"https://cdn.example.com/locked-1.jpg"}
		current.StatusToko = domain.StatusTokoClosed
		current.TutupSampaiTanggal = &tutup
		return current, nil
	})
	if err != nil {
		t.Fatalf("UpdateSettingsLocked: %v", err)
	}
	if updated.StatusToko != domain.StatusTokoClosed || updated.FotoUtama == nil ||
		*updated.FotoUtama != "https://cdn.example.com/locked.jpg" || len(updated.GaleriFoto) != 1 ||
		updated.TutupSampaiTanggal == nil || *updated.TutupSampaiTanggal != "2026-12-31" {
		t.Errorf("hasil UpdateSettingsLocked tidak sesuai: %+v", updated)
	}
	var lockedURL string
	if err := pool.QueryRow(ctx, `
		SELECT url FROM business_photos WHERE business_id = $1 AND sort_order = 1`,
		businessID).Scan(&lockedURL); err != nil {
		t.Fatalf("cek business_photos: %v", err)
	}
	if lockedURL != "https://cdn.example.com/locked-1.jpg" {
		t.Errorf("business_photos url = %q", lockedURL)
	}

	// Error dari prepare membatalkan transaksi: tidak ada perubahan tersimpan.
	_, err = repo.UpdateSettingsLocked(ctx, businessID, func(current domain.Business) (domain.Business, error) {
		current.NamaUsaha = "Tidak Boleh Tersimpan"
		return domain.Business{}, &domain.ValidationError{Details: map[string]string{"nama_usaha": "invalid"}}
	})
	var validationErr *domain.ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("err = %v, want ValidationError", err)
	}
	reloaded, err := repo.GetByID(ctx, businessID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if reloaded.NamaUsaha != "Usaha Locked" {
		t.Errorf("perubahan harus dibatalkan saat prepare error, nama = %q", reloaded.NamaUsaha)
	}

	// Usaha tidak ada -> ErrNotFound tanpa memanggil prepare.
	if _, err := repo.UpdateSettingsLocked(ctx, "99999999-9999-4999-8999-999999999999",
		func(current domain.Business) (domain.Business, error) {
			t.Error("prepare tidak boleh dipanggil untuk usaha yang tidak ada")
			return current, nil
		}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("business tidak ada err = %v, want ErrNotFound", err)
	}
}
