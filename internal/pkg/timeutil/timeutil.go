// Package timeutil menyediakan parsing dan helper waktu lokal yang deterministik.
package timeutil

import (
	"errors"
	"fmt"
	"strconv"
	"time"
)

const defaultLocation = "Asia/Jakarta"

// LoadLocation memuat zona waktu IANA. Nama kosong memakai APP_TIMEZONE,
// lalu Asia/Jakarta bila environment variable tersebut juga kosong.
func LoadLocation(name string) (*time.Location, error) {
	if name == "" {
		name = lookupEnv("APP_TIMEZONE")
	}
	if name == "" {
		name = defaultLocation
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("load timezone %q: %w", name, err)
	}
	return location, nil
}

// ParseDate menerima tanggal kalender valid dengan format persis YYYY-MM-DD.
func ParseDate(value string) (time.Time, error) {
	if len(value) != len("2006-01-02") {
		return time.Time{}, errors.New("tanggal harus berformat YYYY-MM-DD")
	}
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil || parsed.Format("2006-01-02") != value {
		return time.Time{}, errors.New("tanggal tidak valid; gunakan YYYY-MM-DD")
	}
	return parsed, nil
}

// ParseTime menerima jam persis HH:MM dalam rentang 00:00 sampai 23:59.
func ParseTime(value string) (time.Time, error) {
	if len(value) != 5 || value[2] != ':' {
		return time.Time{}, errors.New("jam harus berformat HH:MM")
	}
	for i := 0; i < len(value); i++ {
		if i == 2 {
			continue
		}
		if value[i] < '0' || value[i] > '9' {
			return time.Time{}, errors.New("jam tidak valid; gunakan HH:MM 24-jam")
		}
	}
	hour, errHour := strconv.Atoi(value[:2])
	minute, errMinute := strconv.Atoi(value[3:])
	if errHour != nil || errMinute != nil || hour > 23 || minute > 59 {
		return time.Time{}, errors.New("jam tidak valid; gunakan HH:MM 24-jam")
	}
	return time.Date(0, time.January, 1, hour, minute, 0, 0, time.UTC), nil
}

// MinutesSinceMidnight mengembalikan menit sejak pukul 00:00.
func MinutesSinceMidnight(value time.Time) int {
	return value.Hour()*60 + value.Minute()
}

// TimeFromMinutes mengubah menit sejak 00:00 menjadi waktu dalam lokasi.
// Nilai di luar satu hari ditolak.
func TimeFromMinutes(minutes int, location *time.Location) (time.Time, error) {
	if minutes < 0 || minutes >= 24*60 {
		return time.Time{}, errors.New("menit harus berada pada rentang 0 sampai 1439")
	}
	if location == nil {
		location = time.UTC
	}
	return time.Date(0, time.January, 1, minutes/60, minutes%60, 0, 0, location), nil
}

// Clock menyediakan waktu saat ini agar perilaku domain mudah diuji.
type Clock interface {
	Now() time.Time
}

// ClockFunc mengadaptasi fungsi menjadi Clock.
type ClockFunc func() time.Time

// Now menjalankan fungsi jam.
func (f ClockFunc) Now() time.Time { return f() }

// SystemClock menggunakan jam sistem.
type SystemClock struct{}

// Now mengembalikan waktu sistem saat ini.
func (SystemClock) Now() time.Time { return time.Now() }
