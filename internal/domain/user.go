package domain

// User adalah akun admin sebuah usaha. PasswordHash tidak pernah keluar ke response API.
type User struct {
	ID           string
	BusinessID   string
	Email        string
	PasswordHash string
}

// BusinessSummary adalah ringkasan usaha yang aman dikirim ke client terautentikasi.
type BusinessSummary struct {
	ID        string
	Slug      string
	NamaUsaha string
	Alamat    string
	LinkGmaps *string
}
