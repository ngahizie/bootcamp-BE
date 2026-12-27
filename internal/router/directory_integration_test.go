package router_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type directoryEnvelope struct {
	Success bool `json:"success"`
	Data    struct {
		Businesses []struct {
			ID            string   `json:"id"`
			Slug          string   `json:"slug"`
			NamaUsaha     string   `json:"nama_usaha"`
			Deskripsi     string   `json:"deskripsi"`
			Alamat        string   `json:"alamat"`
			Area          *string  `json:"area"`
			Category      *string  `json:"category"`
			Rating        float64  `json:"rating"`
			StartingPrice *int64   `json:"starting_price"`
			ImageURL      *string  `json:"image_url"`
			Lat           *float64 `json:"lat"`
			Lng           *float64 `json:"lng"`
			DistanceKM    *float64 `json:"distance_km"`
		} `json:"businesses"`
		Total int `json:"total"`
	} `json:"data"`
	Error struct {
		Code    string         `json:"code"`
		Details map[string]any `json:"details"`
	} `json:"error"`
}

func getDirectory(t *testing.T, handler http.Handler, params url.Values) (*directoryEnvelope, int, string) {
	t.Helper()
	path := "/api/v1/public/businesses"
	if len(params) > 0 {
		path += "?" + params.Encode()
	}
	rec := doRequest(t, handler, http.MethodGet, path, "", nil, "")
	var envelope directoryEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &envelope)
	return &envelope, rec.Code, rec.Body.String()
}

func directorySlugs(envelope *directoryEnvelope) []string {
	slugs := make([]string, 0, len(envelope.Data.Businesses))
	for _, business := range envelope.Data.Businesses {
		slugs = append(slugs, business.Slug)
	}
	return slugs
}

// TestPublicDirectoryEndpoint_EndToEnd membuktikan issue #26 lewat HTTP penuh
// dengan PostgreSQL nyata: atribut direktori (migrasi 000002), search q,
// filter kategori, urut rating, urut jarak (haversine) + lat/lng, kombinasi
// filter, hasil kosong, dan validasi parameter.
func TestPublicDirectoryEndpoint_EndToEnd(t *testing.T) {
	handler, pool, _, _, _ := setupIntegrationRouter(t)
	ctx := context.Background()

	// Empat UMKM dengan atribut direktori lengkap; usaha-a/usaha-b dari
	// setupIntegrationRouter tetap ada dengan atribut direktori NULL & rating 0.
	seed := func(slug, nama, deskripsi, alamat, area, category string, rating float64,
		startingPrice any, imageURL any, lat, lng any) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
			INSERT INTO businesses (slug, nama_usaha, deskripsi, alamat, no_wa, jam_buka, jam_tutup,
				area, category, rating, starting_price, foto_utama, lat, lng)
			VALUES ($1, $2, $3, $4, '6281234567890', '09:00', '20:00',
				$5, $6, $7, $8, $9, $10, $11)`,
			slug, nama, deskripsi, alamat, area, category, rating, startingPrice, imageURL, lat, lng); err != nil {
			t.Fatalf("seed %s: %v", slug, err)
		}
	}
	seed("warung-sate", "Warung Sate Dago", "Sate ayam khas", "Jl. Dago No. 10", "Dago", "restaurant-cafe",
		4.8, int64(15000), "https://img.example/sate.jpg", -6.8850, 107.6130)
	seed("klinik-sehat", "Klinik Sehat", "Klinik umum 24 jam", "Jl. Dago No. 20", "Dago", "health",
		4.2, int64(25000), nil, -6.8900, 107.6200)
	seed("toko-baju", "Toko Baju Braga", "Fashion lokal Bandung", "Jl. Braga No. 5", "Braga", "fashion-style",
		4.8, int64(50000), "https://img.example/baju.jpg", -6.9175, 107.6098)
	seed("kedai-kopi", "Kedai Kopi Tanpa Koordinat", "Kopi manual", "Jl. Braga No. 9", "Braga", "restaurant-cafe",
		3.5, nil, nil, nil, nil)

	// Tanpa parameter: semua usaha, urut rating DESC lalu nama ASC.
	envelope, code, body := getDirectory(t, handler, nil)
	if code != http.StatusOK || !envelope.Success {
		t.Fatalf("direktori status %d body %s", code, body)
	}
	if envelope.Data.Total != 6 || len(envelope.Data.Businesses) != 6 {
		t.Fatalf("total %d len %d, want 6; body %s", envelope.Data.Total, len(envelope.Data.Businesses), body)
	}
	wantRatingOrder := []string{"toko-baju", "warung-sate", "klinik-sehat", "kedai-kopi", "usaha-a", "usaha-b"}
	if got := strings.Join(directorySlugs(envelope), ","); got != strings.Join(wantRatingOrder, ",") {
		t.Errorf("urutan rating = %s, want %s", got, strings.Join(wantRatingOrder, ","))
	}
	for _, business := range envelope.Data.Businesses {
		if business.DistanceKM != nil {
			t.Errorf("tanpa lat/lng, distance_km %s harus null", business.Slug)
		}
	}

	// Detail field satu UMKM + field NULL menjadi null (bukan string kosong).
	warung, _, _ := getDirectory(t, handler, url.Values{"q": {"warung"}})
	if len(warung.Data.Businesses) != 1 {
		t.Fatalf("q=warung dapat %d baris", len(warung.Data.Businesses))
	}
	w := warung.Data.Businesses[0]
	if w.Slug != "warung-sate" || w.NamaUsaha != "Warung Sate Dago" || w.Deskripsi != "Sate ayam khas" ||
		w.Alamat != "Jl. Dago No. 10" || w.Area == nil || *w.Area != "Dago" ||
		w.Category == nil || *w.Category != "restaurant-cafe" || w.Rating != 4.8 ||
		w.StartingPrice == nil || *w.StartingPrice != 15000 ||
		w.ImageURL == nil || *w.ImageURL != "https://img.example/sate.jpg" ||
		w.Lat == nil || *w.Lat != -6.885 || w.Lng == nil || *w.Lng != 107.613 {
		t.Errorf("field warung-sate tidak sesuai: %s", body)
	}
	// Field internal usaha tidak boleh ikut response publik.
	for _, forbidden := range []string{"no_wa", "jam_buka", "jam_tutup", "enable_staff_selection", "timezone", "jam_istirahat"} {
		if strings.Contains(body, forbidden) {
			t.Errorf("response direktori memuat field internal %q", forbidden)
		}
	}
	kedai, _, _ := getDirectory(t, handler, url.Values{"q": {"kedai kopi"}})
	if len(kedai.Data.Businesses) != 1 {
		t.Fatalf("q=kedai kopi dapat %d baris", len(kedai.Data.Businesses))
	}
	kd := kedai.Data.Businesses[0]
	if kd.StartingPrice != nil || kd.ImageURL != nil || kd.Lat != nil || kd.Lng != nil {
		t.Errorf("atribut NULL kedai-kopi harus null: %+v", kd)
	}

	// Search q case-insensitive di nama, deskripsi, alamat, dan area.
	for _, tc := range []struct {
		q    string
		want string
	}{
		{"FASHION", "toko-baju"},             // deskripsi
		{"dago", "warung-sate,klinik-sehat"}, // area/alamat, urut rating desc
		{"24 jam", "klinik-sehat"},           // deskripsi
		{"braga", "toko-baju,kedai-kopi"},    // alamat/area, urut rating desc
	} {
		env, status, raw := getDirectory(t, handler, url.Values{"q": {tc.q}})
		if status != http.StatusOK || strings.Join(directorySlugs(env), ",") != tc.want {
			t.Errorf("q=%q: status %d slugs %v, want %s; body %s", tc.q, status, directorySlugs(env), tc.want, raw)
		}
	}
	// Karakter wildcard LIKE tidak boleh berfungsi; input aneh tidak error.
	for _, q := range []string{"%", "_", "' OR 1=1 --"} {
		env, status, raw := getDirectory(t, handler, url.Values{"q": {q}})
		if status != http.StatusOK || len(env.Data.Businesses) != 0 || env.Data.Total != 0 {
			t.Errorf("q=%q: status %d total %d, want 0; body %s", q, status, env.Data.Total, raw)
		}
		if !strings.Contains(raw, `"businesses":[]`) {
			t.Errorf("q=%q: hasil kosong harus [] bukan null: %s", q, raw)
		}
	}

	// Filter kategori exact & case-insensitive.
	for _, tc := range []struct {
		category string
		want     string
	}{
		{"health", "klinik-sehat"},
		{"RESTAURANT-CAFE", "warung-sate,kedai-kopi"},
		{"fashion-style", "toko-baju"},
		{"kategori-tidak-ada", ""},
	} {
		env, status, raw := getDirectory(t, handler, url.Values{"category": {tc.category}})
		if status != http.StatusOK || strings.Join(directorySlugs(env), ",") != tc.want {
			t.Errorf("category=%q: status %d slugs %v, want %q; body %s",
				tc.category, status, directorySlugs(env), tc.want, raw)
		}
	}

	// sort=nearest dari koordinat Warung Sate Dago: jarak 0, ~0.95 km, ~3.63 km,
	// lalu usaha tanpa koordinat di belakang (urut rating desc).
	nearest, status, raw := getDirectory(t, handler, url.Values{
		"sort": {"nearest"}, "lat": {"-6.8850"}, "lng": {"107.6130"},
	})
	if status != http.StatusOK {
		t.Fatalf("sort=nearest status %d body %s", status, raw)
	}
	wantNearest := []string{"warung-sate", "klinik-sehat", "toko-baju", "kedai-kopi", "usaha-a", "usaha-b"}
	if got := strings.Join(directorySlugs(nearest), ","); got != strings.Join(wantNearest, ",") {
		t.Errorf("urutan nearest = %s, want %s", got, strings.Join(wantNearest, ","))
	}
	distances := map[string]*float64{}
	for _, business := range nearest.Data.Businesses {
		distances[business.Slug] = business.DistanceKM
	}
	if distances["warung-sate"] == nil || *distances["warung-sate"] != 0 {
		t.Errorf("jarak warung-sate = %v, want 0", distances["warung-sate"])
	}
	if d := distances["klinik-sehat"]; d == nil || *d != 0.95 {
		t.Errorf("jarak klinik-sehat = %v, want 0.95 (dibulatkan 2 desimal)", d)
	}
	if d := distances["toko-baju"]; d == nil || *d != 3.63 {
		t.Errorf("jarak toko-baju = %v, want 3.63 (dibulatkan 2 desimal)", d)
	}
	if distances["kedai-kopi"] != nil || distances["usaha-a"] != nil {
		t.Errorf("usaha tanpa koordinat harus distance_km null")
	}

	// sort=rating + lat/lng: urutan tetap rating, distance tetap dihitung.
	ratingWithCoords, status, raw := getDirectory(t, handler, url.Values{
		"sort": {"rating"}, "lat": {"-6.8850"}, "lng": {"107.6130"},
	})
	if status != http.StatusOK || strings.Join(directorySlugs(ratingWithCoords), ",") != strings.Join(wantRatingOrder, ",") {
		t.Errorf("sort=rating+koordinat status %d slugs %v; body %s", status, directorySlugs(ratingWithCoords), raw)
	}
	for _, business := range ratingWithCoords.Data.Businesses {
		hasCoords := business.Lat != nil && business.Lng != nil
		if hasCoords != (business.DistanceKM != nil) {
			t.Errorf("%s: distance_km harus ada hanya bila koordinat usaha ada", business.Slug)
		}
	}

	// Kombinasi q + category + sort=nearest.
	combined, status, raw := getDirectory(t, handler, url.Values{
		"q": {"dago"}, "category": {"restaurant-cafe"}, "sort": {"nearest"},
		"lat": {"-6.8850"}, "lng": {"107.6130"},
	})
	if status != http.StatusOK || strings.Join(directorySlugs(combined), ",") != "warung-sate" {
		t.Errorf("kombinasi filter status %d slugs %v; body %s", status, directorySlugs(combined), raw)
	}

	// Validasi parameter → 400 VALIDATION_ERROR dengan field yang tepat.
	invalidCases := []struct {
		name  string
		query url.Values
		field string
	}{
		{"sort tidak dikenal", url.Values{"sort": {"populer"}}, "sort"},
		{"nearest tanpa lat/lng", url.Values{"sort": {"nearest"}}, "lat"},
		{"lat saja", url.Values{"lat": {"-6.9"}}, "lng"},
		{"lat bukan angka", url.Values{"lat": {"abc"}, "lng": {"107.6"}}, "lat"},
		{"lat di luar rentang", url.Values{"lat": {"91"}, "lng": {"107.6"}}, "lat"},
		{"lng di luar rentang", url.Values{"lat": {"-6.9"}, "lng": {"181"}}, "lng"},
		{"lat ganda", url.Values{"lat": {"-6.9", "-6.8"}, "lng": {"107.6"}}, "lat"},
		{"q terlalu panjang", url.Values{"q": {strings.Repeat("a", 101)}}, "q"},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			env, status, raw := getDirectory(t, handler, tc.query)
			if status != http.StatusBadRequest || env.Error.Code != "VALIDATION_ERROR" {
				t.Fatalf("status %d body %s", status, raw)
			}
			if _, ok := env.Error.Details[tc.field]; !ok {
				t.Errorf("details %v tidak memuat %q", env.Error.Details, tc.field)
			}
		})
	}
}

// TestPublicDirectoryEndpoint_CoordinatesMustBePaired membuktikan CHECK
// chk_business_latlng_pair (migrasi 000002): lat tanpa lng atau sebaliknya
// ditolak database, sedangkan pasangan lengkap diterima.
func TestPublicDirectoryEndpoint_CoordinatesMustBePaired(t *testing.T) {
	_, pool, _, _, _ := setupIntegrationRouter(t)
	ctx := context.Background()

	insert := func(slug string, lat, lng any) error {
		_, err := pool.Exec(ctx, `
			INSERT INTO businesses (slug, nama_usaha, alamat, no_wa, jam_buka, jam_tutup, lat, lng)
			VALUES ($1, 'Koordinat', 'Jl. X', '6281234567890', '09:00', '17:00', $2, $3)`,
			slug, lat, lng)
		return err
	}

	err := insert("lat-saja", -6.9, nil)
	if err == nil || !strings.Contains(err.Error(), "chk_business_latlng_pair") {
		t.Errorf("lat tanpa lng: error %v, want chk_business_latlng_pair", err)
	}
	err = insert("lng-saja", nil, 107.6)
	if err == nil || !strings.Contains(err.Error(), "chk_business_latlng_pair") {
		t.Errorf("lng tanpa lat: error %v, want chk_business_latlng_pair", err)
	}
	if err := insert("koordinat-lengkap", -6.9, 107.6); err != nil {
		t.Errorf("pasangan lat/lng lengkap harus diterima: %v", err)
	}
	if err := insert("tanpa-koordinat", nil, nil); err != nil {
		t.Errorf("keduanya NULL harus diterima: %v", err)
	}
}
