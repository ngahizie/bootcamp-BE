package phone

import "testing"

func TestNormalizeWhatsApp(t *testing.T) {
	for _, input := range []string{"0812-3456-7890", "+62 812 3456 7890", "6281234567890", "(0812) 3456-7890"} {
		got, err := NormalizeWhatsApp(input)
		if err != nil || got != "6281234567890" {
			t.Errorf("NormalizeWhatsApp(%q) = %q, %v", input, got, err)
		}
	}
	for _, input := range []string{"", "0812", "0812abcd7890", "6281234567890123456", "006281234567890", "+1 812 345 6789"} {
		if got, err := NormalizeWhatsApp(input); err == nil {
			t.Errorf("NormalizeWhatsApp(%q) = %q, expected error", input, got)
		}
	}
}

func TestMaskWhatsApp(t *testing.T) {
	got, err := MaskWhatsApp("6281234567890")
	if err != nil || got != "0812-****-7890" {
		t.Fatalf("got %q, %v", got, err)
	}
	if got == "6281234567890" {
		t.Fatal("mask leaked full number")
	}
	for _, input := range []string{"", "0812-3456-7890", "628123", "6281234567890123456"} {
		if got, err := MaskWhatsApp(input); err == nil {
			t.Errorf("MaskWhatsApp(%q) = %q, expected error", input, got)
		}
	}
}
