package timeutil

import (
	"testing"
	"time"
)

func TestLoadLocation(t *testing.T) {
	location, err := LoadLocation("Asia/Jakarta")
	if err != nil || location.String() != "Asia/Jakarta" {
		t.Fatalf("location=%v err=%v", location, err)
	}
	if _, err := LoadLocation("Mars/Olympus"); err == nil {
		t.Fatal("expected invalid IANA timezone error")
	}
}

func TestParseDateStrict(t *testing.T) {
	valid, err := ParseDate("2026-12-23")
	if err != nil || valid.Format("2006-01-02") != "2026-12-23" {
		t.Fatalf("got %v, %v", valid, err)
	}
	for _, value := range []string{"2026-02-30", "2026-2-03", "2026/02/03", "2026-01-01x", ""} {
		if _, err := ParseDate(value); err == nil {
			t.Errorf("ParseDate(%q) succeeded", value)
		}
	}
}

func TestParseTimeStrictAndRoundTrip(t *testing.T) {
	for _, value := range []string{"00:00", "09:07", "23:59"} {
		parsed, err := ParseTime(value)
		if err != nil {
			t.Fatalf("ParseTime(%q): %v", value, err)
		}
		minutes := MinutesSinceMidnight(parsed)
		back, err := TimeFromMinutes(minutes, time.UTC)
		if err != nil || back.Format("15:04") != value {
			t.Errorf("roundtrip %q: %v, %v", value, back, err)
		}
	}
	for _, value := range []string{"24:00", "9:00", "12:60", "12:00:00", "+1:00", ""} {
		if _, err := ParseTime(value); err == nil {
			t.Errorf("ParseTime(%q) succeeded", value)
		}
	}
	for _, value := range []int{-1, 1440} {
		if _, err := TimeFromMinutes(value, time.UTC); err == nil {
			t.Errorf("TimeFromMinutes(%d) succeeded", value)
		}
	}
}

func TestClockInjection(t *testing.T) {
	want := time.Date(2026, 12, 23, 1, 2, 3, 0, time.UTC)
	clock := ClockFunc(func() time.Time { return want })
	if got := clock.Now(); !got.Equal(want) {
		t.Fatalf("got %v want %v", got, want)
	}
}
