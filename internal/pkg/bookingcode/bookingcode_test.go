package bookingcode

import (
	"errors"
	"regexp"
	"testing"
)

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("failed") }

type sequenceReader struct {
	values []byte
	index  int
}

func (r *sequenceReader) Read(target []byte) (int, error) {
	if r.index >= len(r.values) {
		return 0, errors.New("sequence exhausted")
	}
	target[0] = r.values[r.index]
	r.index++
	return 1, nil
}

func TestGenerateRejectsOutOfRangeRandomByte(t *testing.T) {
	// 248 is outside the largest multiple of 31 below 256; it must be rejected.
	reader := &sequenceReader{values: []byte{248, 0, 1, 2, 3, 4, 5}}
	generator := &CryptoGenerator{random: reader}
	code, err := generator.Generate()
	if err != nil || code != "INV-234567" {
		t.Fatalf("code=%q err=%v", code, err)
	}
	if reader.index != 7 {
		t.Fatalf("consumed %d bytes; expected rejection then six accepted bytes", reader.index)
	}
}

func TestGenerateFormatAndUniqueness(t *testing.T) {
	generator := NewGenerator()
	pattern := regexp.MustCompile(`^INV-[2-9A-HJKMNP-Z]{6}$`)
	seen := make(map[string]struct{}, 1000)
	for i := 0; i < 1000; i++ {
		code, err := generator.Generate()
		if err != nil {
			t.Fatal(err)
		}
		if len(code) != 10 || !pattern.MatchString(code) {
			t.Fatalf("invalid code %q", code)
		}
		if _, exists := seen[code]; exists {
			t.Fatalf("duplicate code %q", code)
		}
		seen[code] = struct{}{}
	}
}

func TestGenerateReturnsSafeErrorWhenRandomSourceFails(t *testing.T) {
	generator := &CryptoGenerator{random: failingReader{}}
	code, err := generator.Generate()
	if err == nil || code != "" {
		t.Fatalf("code=%q err=%v", code, err)
	}
}

func TestGeneratorInterface(t *testing.T) {
	var generator Generator = NewGenerator()
	if _, err := generator.Generate(); err != nil {
		t.Fatal(err)
	}
}

func TestIsValid(t *testing.T) {
	for _, code := range []string{"INV-7K4M92", "INV-2AAAAB", "INV-2AAAAP", "INV-2AAAAU", "INV-9ZZZZZ"} {
		if !IsValid(code) {
			t.Errorf("IsValid(%q) = false, want true", code)
		}
	}
	for _, code := range []string{
		"", "INV-7K4M9", "INV-7K4M920", "inv-7k4m92", "7K4M92", "INV-7K4M90",
		"INV-7K4M91", "INV-7K4M9I", "INV-7K4M9L", "INV-7K4M9O", "INV-7K4M9-", " INV-7K4M92",
	} {
		if IsValid(code) {
			t.Errorf("IsValid(%q) = true, want false", code)
		}
	}
}
