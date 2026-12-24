// Package bookingcode menghasilkan kode booking yang aman dan tidak dapat ditebak.
package bookingcode

import (
	"crypto/rand"
	"errors"
	"io"
)

const alphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"
const prefix = "INV-"
const codeLength = 6

var sampleLimit = int64(256 - (256 % int64(len(alphabet))))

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
