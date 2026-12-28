package config

import (
	"strings"
	"testing"
)

var testSecret = strings.Repeat("ab", 16) // 32 byte, bukan placeholder

func baseEnv() map[string]string {
	return map[string]string{
		"APP_ENV":      "development",
		"DATABASE_URL": "postgres://user:pass@localhost:5432/reservasi_umkm?sslmode=disable",
		"JWT_SECRET":   testSecret,
	}
}

func testLookup(env map[string]string) func(string) string {
	return func(key string) string { return env[key] }
}

func TestFromLookup_DevDefaults(t *testing.T) {
	cfg, err := FromLookup(testLookup(baseEnv()))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.AppPort != 8080 {
		t.Errorf("AppPort = %d, want 8080", cfg.AppPort)
	}
	if cfg.AppTimezone != "Asia/Jakarta" || cfg.Location == nil {
		t.Errorf("timezone tidak sesuai: %q / %v", cfg.AppTimezone, cfg.Location)
	}
	if cfg.CookieSecure {
		t.Error("CookieSecure dev seharusnya false")
	}
	if cfg.CookieSameSite != "Lax" {
		t.Errorf("CookieSameSite = %q, want Lax", cfg.CookieSameSite)
	}
	if len(cfg.CORSAllowedOrigins) != 1 || cfg.CORSAllowedOrigins[0] != "http://localhost:5173" {
		t.Errorf("CORSAllowedOrigins = %v", cfg.CORSAllowedOrigins)
	}
	if cfg.BookingBufferMinutes != 15 || cfg.SlotGranularityMinutes != 15 {
		t.Errorf("default buffer/granularity salah: %d/%d", cfg.BookingBufferMinutes, cfg.SlotGranularityMinutes)
	}
	if cfg.LogLevel != "info" || cfg.DBMaxConns != 10 {
		t.Errorf("default log/db conns salah: %s/%d", cfg.LogLevel, cfg.DBMaxConns)
	}
	if cfg.RateLimitDirectoryPerMin != 60 {
		t.Errorf("RateLimitDirectoryPerMin default = %d, want 60", cfg.RateLimitDirectoryPerMin)
	}
	if cfg.Addr() != ":8080" {
		t.Errorf("Addr = %q", cfg.Addr())
	}
}

func TestFromLookup_DirectoryRateLimitOverride(t *testing.T) {
	env := baseEnv()
	env["RATE_LIMIT_DIRECTORY_PER_MIN"] = "120"
	cfg, err := FromLookup(testLookup(env))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.RateLimitDirectoryPerMin != 120 {
		t.Errorf("RateLimitDirectoryPerMin = %d, want 120", cfg.RateLimitDirectoryPerMin)
	}
}

func TestFromLookup_InvalidConfigs(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(map[string]string)
		substr string
	}{
		{"missing database url", func(e map[string]string) { delete(e, "DATABASE_URL") }, "DATABASE_URL is required"},
		{"invalid database scheme", func(e map[string]string) { e["DATABASE_URL"] = "mysql://x/y" }, "postgres://"},
		{"database without name", func(e map[string]string) { e["DATABASE_URL"] = "postgres://localhost:5432/" }, "database name"},
		{"short jwt secret", func(e map[string]string) { e["JWT_SECRET"] = "too-short" }, "at least 32 bytes"},
		{"placeholder jwt secret", func(e map[string]string) { e["JWT_SECRET"] = "change-me-change-me-change-me-change-me" }, "random value"},
		{"placeholder ganti-dengan", func(e map[string]string) { e["JWT_SECRET"] = "ganti-dengan-secret-acak-minimal-32-karakter" }, "random value"},
		{"invalid app env", func(e map[string]string) { e["APP_ENV"] = "staging" }, "APP_ENV"},
		{"invalid port", func(e map[string]string) { e["APP_PORT"] = "70000" }, "APP_PORT"},
		{"port not integer", func(e map[string]string) { e["APP_PORT"] = "abc" }, "APP_PORT"},
		{"invalid timezone", func(e map[string]string) { e["APP_TIMEZONE"] = "Mars/Olympus" }, "APP_TIMEZONE"},
		{"jwt expiry too large", func(e map[string]string) { e["JWT_EXPIRES_HOURS"] = "999" }, "JWT_EXPIRES_HOURS"},
		{"invalid cookie secure", func(e map[string]string) { e["COOKIE_SECURE"] = "maybe" }, "COOKIE_SECURE"},
		{"invalid same site", func(e map[string]string) { e["COOKIE_SAME_SITE"] = "Never" }, "COOKIE_SAME_SITE"},
		{"same site none without secure", func(e map[string]string) {
			e["COOKIE_SAME_SITE"] = "None"
			e["COOKIE_SECURE"] = "false"
		}, "COOKIE_SECURE=true"},
		{"cors wildcard", func(e map[string]string) { e["CORS_ALLOWED_ORIGINS"] = "*" }, "wildcards"},
		{"cors invalid origin", func(e map[string]string) { e["CORS_ALLOWED_ORIGINS"] = "not-an-origin" }, "invalid origin"},
		{"cors with path", func(e map[string]string) { e["CORS_ALLOWED_ORIGINS"] = "http://localhost:5173/app" }, "scheme://host"},
		{"cors with userinfo", func(e map[string]string) { e["CORS_ALLOWED_ORIGINS"] = "http://user@localhost:5173" }, "scheme://host"},
		{"buffer negative", func(e map[string]string) { e["BOOKING_BUFFER_MINUTES"] = "-5" }, "BOOKING_BUFFER_MINUTES"},
		{"granularity not multiple of 5", func(e map[string]string) { e["SLOT_GRANULARITY_MINUTES"] = "12" }, "multiple of 5"},
		{"granularity too large", func(e map[string]string) { e["SLOT_GRANULARITY_MINUTES"] = "90" }, "SLOT_GRANULARITY_MINUTES"},
		{"rate limit zero", func(e map[string]string) { e["RATE_LIMIT_BOOKING_PER_MIN"] = "0" }, "RATE_LIMIT_BOOKING_PER_MIN"},
		{"rate limit directory zero", func(e map[string]string) { e["RATE_LIMIT_DIRECTORY_PER_MIN"] = "0" }, "RATE_LIMIT_DIRECTORY_PER_MIN"},
		{"rate limit directory too large", func(e map[string]string) { e["RATE_LIMIT_DIRECTORY_PER_MIN"] = "10001" }, "RATE_LIMIT_DIRECTORY_PER_MIN"},
		{"invalid log level", func(e map[string]string) { e["LOG_LEVEL"] = "trace" }, "LOG_LEVEL"},
		{"trusted proxy invalid", func(e map[string]string) { e["TRUSTED_PROXIES"] = "10.0.0.1" }, "TRUSTED_PROXIES"},
		{"trusted proxy trust all v4", func(e map[string]string) { e["TRUSTED_PROXIES"] = "0.0.0.0/0" }, "must not trust all"},
		{"trusted proxy trust all v6", func(e map[string]string) { e["TRUSTED_PROXIES"] = "::/0" }, "must not trust all"},
		{"db max conns too large", func(e map[string]string) { e["DB_MAX_CONNS"] = "101" }, "DB_MAX_CONNS"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := baseEnv()
			tc.mutate(env)
			_, err := FromLookup(testLookup(env))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.substr)
			}
			if !strings.Contains(err.Error(), tc.substr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.substr)
			}
		})
	}
}

func TestFromLookup_ProductionRules(t *testing.T) {
	t.Run("requires explicit cors and secure cookie default true", func(t *testing.T) {
		env := baseEnv()
		env["APP_ENV"] = "production"
		_, err := FromLookup(testLookup(env))
		if err == nil || !strings.Contains(err.Error(), "CORS_ALLOWED_ORIGINS is required") {
			t.Fatalf("err = %v, want CORS_ALLOWED_ORIGINS required", err)
		}

		env["CORS_ALLOWED_ORIGINS"] = "https://app.example.id"
		cfg, err := FromLookup(testLookup(env))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !cfg.CookieSecure {
			t.Error("CookieSecure production harus default true")
		}
		if !cfg.IsProduction() {
			t.Error("IsProduction harus true")
		}
	})

	// Pentest #15 (issue #61): production menolak COOKIE_SECURE=false.
	t.Run("rejects insecure cookie in production", func(t *testing.T) {
		env := baseEnv()
		env["APP_ENV"] = "production"
		env["CORS_ALLOWED_ORIGINS"] = "https://app.example.id"
		env["COOKIE_SECURE"] = "false"
		_, err := FromLookup(testLookup(env))
		if err == nil || !strings.Contains(err.Error(), "COOKIE_SECURE must be true in production") {
			t.Fatalf("err = %v, want COOKIE_SECURE production error", err)
		}
	})

	t.Run("allows http loopback origin in production", func(t *testing.T) {
		for _, origins := range []string{
			"https://app.example.id,http://localhost:5173",
			"http://127.0.0.1:5173",
			"http://[::1]:5173",
			"http://localhost",
		} {
			env := baseEnv()
			env["APP_ENV"] = "production"
			env["CORS_ALLOWED_ORIGINS"] = origins
			if _, err := FromLookup(testLookup(env)); err != nil {
				t.Errorf("origins %q: unexpected error: %v", origins, err)
			}
		}
	})

	t.Run("rejects http origin in production", func(t *testing.T) {
		env := baseEnv()
		env["APP_ENV"] = "production"
		for _, origins := range []string{"http://app.example.id", "http://evil.example", "http://sub.localhost:5173", "http://192.168.1.10:5173"} {
			env["CORS_ALLOWED_ORIGINS"] = origins
			_, err := FromLookup(testLookup(env))
			if err == nil || !strings.Contains(err.Error(), "https") {
				t.Fatalf("origins %q: err = %v, want https error", origins, err)
			}
		}
	})
}

func TestFromLookup_ExplicitValues(t *testing.T) {
	env := baseEnv()
	env["APP_ENV"] = "test"
	env["APP_PORT"] = "9090"
	env["COOKIE_SECURE"] = "true"
	env["COOKIE_SAME_SITE"] = "None"
	env["CORS_ALLOWED_ORIGINS"] = "https://a.example.id, https://b.example.id, https://a.example.id/"
	env["TRUSTED_PROXIES"] = "10.0.0.0/8, 192.168.0.0/16"
	env["LOG_LEVEL"] = "DEBUG"
	env["SLOT_GRANULARITY_MINUTES"] = "30"
	env["DB_MAX_CONNS"] = "25"

	cfg, err := FromLookup(testLookup(env))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.AppPort != 9090 || !cfg.CookieSecure || cfg.CookieSameSite != "None" {
		t.Errorf("explicit values tidak terbaca: %+v", cfg)
	}
	if len(cfg.CORSAllowedOrigins) != 2 {
		t.Errorf("CORSAllowedOrigins = %v, want 2 unique origins", cfg.CORSAllowedOrigins)
	}
	if len(cfg.TrustedProxies) != 2 {
		t.Errorf("TrustedProxies = %v, want 2 prefixes", cfg.TrustedProxies)
	}
	if cfg.LogLevel != "debug" || cfg.SlotGranularityMinutes != 30 || cfg.DBMaxConns != 25 {
		t.Errorf("explicit values salah: %+v", cfg)
	}
	if !cfg.IsTest() {
		t.Error("IsTest harus true")
	}
}

func TestFromLookup_PlatformPortOverridesAppPort(t *testing.T) {
	env := baseEnv()
	env["APP_PORT"] = "9090"
	env["PORT"] = "3000"
	cfg, err := FromLookup(testLookup(env))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.AppPort != 3000 {
		t.Errorf("AppPort = %d, want 3000 (PORT platform menang atas APP_PORT)", cfg.AppPort)
	}

	env["PORT"] = "bukan-angka"
	if _, err := FromLookup(testLookup(env)); err == nil || !strings.Contains(err.Error(), "PORT") {
		t.Fatalf("err = %v, want PORT validation error", err)
	}
}

// TestFromLookup_TrustedProxiesVercel: token "vercel" adalah opt-in mode
// platform Vercel (issue #13), bisa digabung CIDR proxy sendiri, dan tidak
// aktif secara default.
func TestFromLookup_TrustedProxiesVercel(t *testing.T) {
	env := baseEnv()
	cfg, err := FromLookup(testLookup(env))
	if err != nil {
		t.Fatalf("default: %v", err)
	}
	if cfg.TrustedProxyVercel || len(cfg.TrustedProxies) != 0 {
		t.Errorf("default tidak boleh percaya proxy: vercel=%v prefixes=%v",
			cfg.TrustedProxyVercel, cfg.TrustedProxies)
	}

	env["TRUSTED_PROXIES"] = "vercel"
	cfg, err = FromLookup(testLookup(env))
	if err != nil {
		t.Fatalf("vercel: %v", err)
	}
	if !cfg.TrustedProxyVercel || len(cfg.TrustedProxies) != 0 {
		t.Errorf("TRUSTED_PROXIES=vercel: vercel=%v prefixes=%v", cfg.TrustedProxyVercel, cfg.TrustedProxies)
	}

	env["TRUSTED_PROXIES"] = "10.0.0.0/8, Vercel"
	cfg, err = FromLookup(testLookup(env))
	if err != nil {
		t.Fatalf("vercel+cidr: %v", err)
	}
	if !cfg.TrustedProxyVercel || len(cfg.TrustedProxies) != 1 {
		t.Errorf("TRUSTED_PROXIES campuran: vercel=%v prefixes=%v", cfg.TrustedProxyVercel, cfg.TrustedProxies)
	}
}
