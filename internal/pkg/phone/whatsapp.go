// Package phone menangani validasi dan masking nomor WhatsApp.
package phone

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	separators = regexp.MustCompile(`[\s\-()]`)
	validWA    = regexp.MustCompile(`^628[0-9]{8,12}$`)
)

// NormalizeWhatsApp menerima nomor Indonesia berawalan 08, 628, atau +628,
// dengan spasi, tanda hubung, dan tanda kurung opsional.
func NormalizeWhatsApp(input string) (string, error) {
	value := separators.ReplaceAllString(strings.TrimSpace(input), "")
	if strings.HasPrefix(value, "+62") {
		value = strings.TrimPrefix(value, "+")
	}
	if strings.HasPrefix(value, "08") {
		value = "628" + value[2:]
	}
	if !validWA.MatchString(value) {
		return "", errors.New("nomor WhatsApp tidak valid; gunakan nomor Indonesia 08xx atau 628xx")
	}
	return value, nil
}

// MaskWhatsApp mengembalikan nomor dalam bentuk lokal dengan digit tengah ditutup.
func MaskWhatsApp(input string) (string, error) {
	if !validWA.MatchString(input) {
		return "", errors.New("nomor WhatsApp tidak valid; gunakan format 628 diikuti 8–12 digit")
	}
	local := "0" + input[2:]
	return fmt.Sprintf("%s-****-%s", local[:4], local[len(local)-4:]), nil
}
