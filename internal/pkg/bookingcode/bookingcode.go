// Package bookingcode menghasilkan kode booking yang aman dan tidak dapat ditebak.
package bookingcode

import (
	"crypto/rand"
	"errors"
	"io"
	"regexp"
)

const alphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"
const prefix = "INV-"
const codeLength = 6

var sampleLimit = int64(256 - (256 % int64(len(alphabet))))

// validCodePattern adalah format final kode booking: prefix INV- diikuti 6
// karakter alfabet (tanpa 0/1/I/L/O). Alfabet sumber memuat U, sehingga
// rentang akhirnya P-Z.
var validCodePattern = regexp.MustCompile(`^INV-[2-9A-HJKMNP-Z]{6}$`)

// IsValid melaporkan apakah sebuah string cocok dengan format kode booking.
// Dipakai validasi parameter URL tiket publik sebelum query database.
func IsValid(code string) bool {
	return validCodePattern.MatchString(code)
}

// Generator menghasilkan kode booking baru.
type Generator interface {
	Generate() (string, error)
}

// CryptoGenerator memakai crypto/rand dengan rejection sampling tanpa modulo bias.
type CryptoGenerator struct {
	random io.Reader
}

// NewGenerator membuat generator kode kriptografis.
func NewGenerator() *CryptoGenerator { return &CryptoGenerator{random: rand.Reader} }

// Generate menghasilkan INV- diikuti enam karakter acak dari alfabet yang ditentukan.
func (g *CryptoGenerator) Generate() (string, error) {
	if g == nil || g.random == nil {
		return "", errors.New("booking code random source is unavailable")
	}
	result := make([]byte, codeLength)
	buffer := make([]byte, 1)
	for i := range result {
		for {
			if _, err := io.ReadFull(g.random, buffer); err != nil {
				return "", errors.New("generate booking code: secure random source failed")
			}
			value := int64(buffer[0])
			if value >= sampleLimit {
				continue
			}
			result[i] = alphabet[value%int64(len(alphabet))]
			break
		}
	}
	return prefix + string(result), nil
}
