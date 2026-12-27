package domain

// DirectoryBusiness adalah satu UMKM pada direktori publik: profil ringkas
// beserta atribut direktori (kategori, area, koordinat, rating, gambar,
// harga mulai). Kolom nullable direpresentasikan pointer agar response JSON
// menjadi null, bukan nilai nol yang menyesatkan.
type DirectoryBusiness struct {
	ID            string
	Slug          string
	NamaUsaha     string
	Deskripsi     string
	Alamat        string
	Area          *string
	Category      *string
	Rating        float64
	StartingPrice *int64
	ImageURL      *string
	Lat           *float64
	Lng           *float64
}

// DirectoryFilter adalah filter query direktori yang sudah tervalidasi
// service: Query kosong berarti tanpa pencarian teks, Category kosong berarti
// semua kategori.
type DirectoryFilter struct {
	Query    string
	Category string
}
