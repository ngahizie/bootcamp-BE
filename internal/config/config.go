package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/joho/godotenv"
)

const (
	EnvDevelopment = "development"
	EnvTest        = "test"
	EnvProduction  = "production"

	MinJWTSecretBytes = 32

	defaultAppPort               = 8080
	defaultAppTimezone           = "Asia/Jakarta"
	defaultJWTExpiresHours       = 24
	defaultBookingBufferMinutes  = 15
	defaultSlotGranularityMin    = 15
	defaultRateLimitBooking      = 10
	defaultRateLimitLogin        = 5
	defaultRateLimitSlots        = 60
	defaultRateLimitTicket       = 30
	defaultRateLimitDirectory    = 60
	defaultLogLevel              = "info"
	defaultDBMaxConns            = 10
	defaultDevCORSAllowedOrigins = "http://localhost:5173"
)

// Config menyimpan seluruh konfigurasi aplikasi yang sudah divalidasi.
// Nilai secret (JWTSecret, DatabaseURL) tidak boleh dicetak ke log atau response.
type Config struct {
feat/38-pagination-rate-limit
	AppEnv                   string
	AppPort                  int
	AppTimezone              string
	Location                 *time.Location
	DatabaseURL              string
	JWTSecret                string
	JWTExpiresHours          int
	CookieSecure             bool
	CookieSameSite           string
	CORSAllowedOrigins       []string
	BookingBufferMinutes     int
	SlotGranularityMinutes   int
	RateLimitBookingPerMin   int
	RateLimitLoginPerMin     int
	RateLimitSlotsPerMin     int
	RateLimitTicketPerMin    int
	RateLimitDirectoryPerMin int
	TrustedProxies           []netip.Prefix
	LogLevel                 string
	DBMaxConns               int32
	GoogleClientID           string
	GoogleClientSecret       string
=======
	AppEnv                 string
	AppPort                int
	AppTimezone            string
	Location               *time.Location
	DatabaseURL            string
	JWTSecret              string
	JWTExpiresHours        int
	CookieSecure           bool
	CookieSameSite         string
	CORSAllowedOrigins     []string
	BookingBufferMinutes   int
	SlotGranularityMinutes int
	RateLimitBookingPerMin int
	RateLimitLoginPerMin   int
	RateLimitSlotsPerMin   int
	RateLimitTicketPerMin  int
	TrustedProxies         []netip.Prefix
	// TrustedProxyVercel: TRUSTED_PROXIES memuat token "vercel" (opt-in
	// hanya untuk deployment Vercel, lihat middleware.ProxyTrust).
	TrustedProxyVercel bool
	LogLevel           string
	DBMaxConns         int32
	GoogleClientID     string
	GoogleClientSecret string
main
}

// Load membaca environment variable (plus .env untuk non-produksi) lalu memvalidasinya.
// Mengembalikan error jika konfigurasi wajib tidak ada atau nilai di luar batas;
// error tidak pernah memuat nilai secret.
func Load() (Config, error) {
	appEnv := strings.ToLower(strings.TrimSpace(lookupEnv("APP_ENV")))
	if appEnv == "" {
		appEnv = EnvDevelopment
	}

	if appEnv != EnvProduction {
		if err := godotenv.Load(); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Config{}, fmt.Errorf("load .env: %w", err)
		}
	}

	return FromLookup(func(key string) string {
		if key == "APP_ENV" && strings.TrimSpace(lookupEnv(key)) == "" {
			return appEnv
		}
		return lookupEnv(key)
	})
}

func lookupEnv(key string) string {
	// os.Getenv dipisah agar Load mudah diganti lookup pada tes.
	return getenv(key)
}

// FromLookup membangun Config dari fungsi lookup env (dipakai Load dan unit test).
// Semua validasi dijalankan tanpa efek samping ke environment proses.
func FromLookup(lookup func(string) string) (Config, error) {
	get := func(key string) string { return strings.TrimSpace(lookup(key)) }

	appEnv := strings.ToLower(get("APP_ENV"))
	if appEnv == "" {
		appEnv = EnvDevelopment
	}
	if appEnv != EnvDevelopment && appEnv != EnvTest && appEnv != EnvProduction {
		return Config{}, fmt.Errorf("APP_ENV must be one of development, test, production")
	}

	cfg := Config{AppEnv: appEnv}

	var err error
	// Platform hosting (Vercel/Railway) meng-inject PORT; nilai itu menang atas APP_PORT.
	portKey := "APP_PORT"
	if get("PORT") != "" {
		portKey = "PORT"
	}
	if cfg.AppPort, err = intVar(get, portKey, defaultAppPort, 1, 65535); err != nil {
		return Config{}, err
	}

	cfg.AppTimezone = get("APP_TIMEZONE")
	if cfg.AppTimezone == "" {
		cfg.AppTimezone = defaultAppTimezone
	}
	cfg.Location, err = time.LoadLocation(cfg.AppTimezone)
	if err != nil {
		return Config{}, fmt.Errorf("APP_TIMEZONE must be a valid IANA timezone: %q", cfg.AppTimezone)
	}

	cfg.DatabaseURL = get("DATABASE_URL")
	if cfg.DatabaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}
	if err := validateDatabaseURL(cfg.DatabaseURL); err != nil {
		return Config{}, err
	}

	cfg.JWTSecret = lookup("JWT_SECRET")
	if len(cfg.JWTSecret) < MinJWTSecretBytes {
		return Config{}, fmt.Errorf("JWT_SECRET must be at least %d bytes", MinJWTSecretBytes)
	}
	if isPlaceholderSecret(cfg.JWTSecret) {
		return Config{}, errors.New("JWT_SECRET must be replaced with a random value")
	}

	if cfg.JWTExpiresHours, err = intVar(get, "JWT_EXPIRES_HOURS", defaultJWTExpiresHours, 1, 168); err != nil {
		return Config{}, err
	}

	defaultCookieSecure := appEnv == EnvProduction
	if cfg.CookieSecure, err = boolVar(get, "COOKIE_SECURE", defaultCookieSecure); err != nil {
		return Config{}, err
	}

	cfg.CookieSameSite = get("COOKIE_SAME_SITE")
	if cfg.CookieSameSite == "" {
		cfg.CookieSameSite = "Lax"
	}
	switch cfg.CookieSameSite {
	case "Lax", "Strict", "None":
	default:
		return Config{}, errors.New("COOKIE_SAME_SITE must be one of Lax, Strict, None")
	}
	if cfg.CookieSameSite == "None" && !cfg.CookieSecure {
		return Config{}, errors.New("COOKIE_SAME_SITE=None requires COOKIE_SECURE=true")
	}

	rawOrigins := get("CORS_ALLOWED_ORIGINS")
	if rawOrigins == "" {
		if appEnv == EnvProduction {
			return Config{}, errors.New("CORS_ALLOWED_ORIGINS is required in production")
		}
		rawOrigins = defaultDevCORSAllowedOrigins
	}
	cfg.CORSAllowedOrigins, err = parseAllowedOrigins(rawOrigins, appEnv == EnvProduction)
	if err != nil {
		return Config{}, err
	}

	if cfg.BookingBufferMinutes, err = intVar(get, "BOOKING_BUFFER_MINUTES", defaultBookingBufferMinutes, 0, 240); err != nil {
		return Config{}, err
	}
	if cfg.SlotGranularityMinutes, err = intVar(get, "SLOT_GRANULARITY_MINUTES", defaultSlotGranularityMin, 5, 60); err != nil {
		return Config{}, err
	}
	if cfg.SlotGranularityMinutes%5 != 0 {
		return Config{}, errors.New("SLOT_GRANULARITY_MINUTES must be a multiple of 5")
	}

	if cfg.RateLimitBookingPerMin, err = intVar(get, "RATE_LIMIT_BOOKING_PER_MIN", defaultRateLimitBooking, 1, 10000); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitLoginPerMin, err = intVar(get, "RATE_LIMIT_LOGIN_PER_MIN", defaultRateLimitLogin, 1, 10000); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitSlotsPerMin, err = intVar(get, "RATE_LIMIT_SLOTS_PER_MIN", defaultRateLimitSlots, 1, 10000); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitTicketPerMin, err = intVar(get, "RATE_LIMIT_TICKET_PER_MIN", defaultRateLimitTicket, 1, 10000); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitDirectoryPerMin, err = intVar(get, "RATE_LIMIT_DIRECTORY_PER_MIN", defaultRateLimitDirectory, 1, 10000); err != nil {
		return Config{}, err
	}

	cfg.TrustedProxies, cfg.TrustedProxyVercel, err = parseTrustedProxies(get("TRUSTED_PROXIES"))
	if err != nil {
		return Config{}, err
	}

	cfg.LogLevel = strings.ToLower(get("LOG_LEVEL"))
	if cfg.LogLevel == "" {
		cfg.LogLevel = defaultLogLevel
	}
	switch cfg.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return Config{}, errors.New("LOG_LEVEL must be one of debug, info, warn, error")
	}

	// Google OAuth opsional: kosong/placeholder = endpoint google balas 503,
	// aplikasi tetap jalan. Keduanya harus terisi bersamaan.
	cfg.GoogleClientID = get("GOOGLE_CLIENT_ID")
	cfg.GoogleClientSecret = lookup("GOOGLE_CLIENT_SECRET")
	if isPlaceholderSecret(cfg.GoogleClientID) {
		cfg.GoogleClientID = ""
	}
	if isPlaceholderSecret(cfg.GoogleClientSecret) {
		cfg.GoogleClientSecret = ""
	}
	if (cfg.GoogleClientID == "") != (cfg.GoogleClientSecret == "") {
		return Config{}, errors.New("GOOGLE_CLIENT_ID and GOOGLE_CLIENT_SECRET must be set together")
	}

	conns, err := intVar(get, "DB_MAX_CONNS", defaultDBMaxConns, 1, 100)
	if err != nil {
		return Config{}, err
	}
	cfg.DBMaxConns = int32(conns)

	return cfg, nil
}

// Addr mengembalikan alamat listen HTTP, mis. ":8080".
func (c Config) Addr() string {
	return fmt.Sprintf(":%d", c.AppPort)
}

// IsProduction melaporkan apakah aplikasi berjalan dengan APP_ENV=production.
func (c Config) IsProduction() bool {
	return c.AppEnv == EnvProduction
}

// IsTest melaporkan apakah aplikasi berjalan dengan APP_ENV=test.
func (c Config) IsTest() bool {
	return c.AppEnv == EnvTest
}

func intVar(get func(string) string, key string, def, min, max int) (int, error) {
	raw := get(key)
	if raw == "" {
		return def, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", key)
	}
	if value < min || value > max {
		return 0, fmt.Errorf("%s must be between %d and %d", key, min, max)
	}
	return value, nil
}

func boolVar(get func(string) string, key string, def bool) (bool, error) {
	raw := get(key)
	if raw == "" {
		return def, nil
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("%s must be a boolean (true/false)", key)
	}
	return value, nil
}

func validateDatabaseURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") {
		return errors.New("DATABASE_URL must use postgres:// or postgresql:// scheme")
	}
	dbName := strings.TrimPrefix(parsed.Path, "/")
	if dbName == "" {
		return errors.New("DATABASE_URL must include a database name")
	}
	return nil
}

func isPlaceholderSecret(secret string) bool {
	lower := strings.ToLower(secret)
	placeholders := []string{"change-me", "changeme", "replace-me", "replace-with", "example", "dev-only", "ganti-dengan"}
	for _, marker := range placeholders {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func parseAllowedOrigins(raw string, requireHTTPS bool) ([]string, error) {
	parts := strings.Split(raw, ",")
	origins := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		origin := strings.TrimSpace(part)
		if origin == "" {
			continue
		}
		if strings.Contains(origin, "*") {
			return nil, errors.New("CORS_ALLOWED_ORIGINS must not contain wildcards")
		}
		parsed, err := url.Parse(origin)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, fmt.Errorf("CORS_ALLOWED_ORIGINS contains invalid origin: %q", origin)
		}
		if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
			return nil, fmt.Errorf("CORS_ALLOWED_ORIGINS must contain scheme://host[:port] only: %q", origin)
		}
		// Pengecualian loopback: FE lokal (http://localhost:5173) boleh
		// mengakses BE production untuk pengembangan tim. Browser tidak bisa
		// memalsukan Origin situs publik menjadi loopback, jadi pengecualian
		// ini tidak membuka CSRF dari web publik. http non-loopback tetap
		// ditolak di production. Lihat docs/security.md §6.3.
		if requireHTTPS && parsed.Scheme != "https" && !isLoopbackHost(parsed.Hostname()) {
			return nil, fmt.Errorf("CORS_ALLOWED_ORIGINS must use https in production: %q", origin)
		}
		normalized := parsed.Scheme + "://" + parsed.Host
		if _, exists := seen[normalized]; exists {
			continue
		}
		seen[normalized] = struct{}{}
		origins = append(origins, normalized)
	}
	if len(origins) == 0 {
		return nil, errors.New("CORS_ALLOWED_ORIGINS must contain at least one origin")
	}
	return origins, nil
}

// parseTrustedProxies membaca TRUSTED_PROXIES: daftar CIDR reverse proxy
// milik sendiri, plus token khusus "vercel" untuk deployment Vercel yang
// menimpa header forwarded dengan IP klien (CIDR edge Vercel tidak stabil
// untuk didaftar). CIDR /0 ditolak: percaya semua proxy sama dengan percaya
// X-Forwarded-For mentah dari siapa pun. Kosong = pakai RemoteAddr.
func parseTrustedProxies(raw string) ([]netip.Prefix, bool, error) {
	if raw == "" {
		return nil, false, nil
	}
	parts := strings.Split(raw, ",")
	prefixes := make([]netip.Prefix, 0, len(parts))
	vercel := false
	for _, part := range parts {
		value := strings.TrimSpace(part)
		if value == "" {
			continue
		}
		if strings.EqualFold(value, "vercel") {
			vercel = true
			continue
		}
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			return nil, false, fmt.Errorf("TRUSTED_PROXIES contains invalid CIDR: %q", value)
		}
		if prefix.Bits() == 0 {
			return nil, false, fmt.Errorf("TRUSTED_PROXIES must not trust all proxies: %q", value)
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, vercel, nil
}

// isLoopbackHost melaporkan apakah hostname adalah loopback: localhost,
// 127.0.0.0/8, atau ::1. Hostname lain (termasuk subdomain *.localhost)
// tidak termasuk.
func isLoopbackHost(hostname string) bool {
	if strings.EqualFold(hostname, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(hostname)
	return err == nil && addr.IsLoopback()
}
