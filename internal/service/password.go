package service

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Parameter Argon2id sesuai rekomendasi OWASP Password Storage Cheat Sheet.
const (
	argonMemoryKiB   = 19456
	argonIterations  = 2
	argonThreads     = 1
	argonSaltBytes   = 16
	argonKeyBytes    = 32
	maxPasswordBytes = 128
)

// ErrPasswordTooLong dikembalikan bila password melebihi batas sebelum hashing/verifikasi.
var ErrPasswordTooLong = errors.New("password too long")

// HashPassword membuat PHC string Argon2id dengan salt acak untuk password yang diberikan.
// Password di atas 128 byte ditolak agar tidak menjadi vektor DoS hashing.
func HashPassword(password string) (string, error) {
	if len(password) > maxPasswordBytes {
		return "", ErrPasswordTooLong
	}
	salt := make([]byte, argonSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, argonIterations, argonMemoryKiB, argonThreads, argonKeyBytes)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		argonMemoryKiB, argonIterations, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

// VerifyPassword memeriksa password terhadap PHC string Argon2id secara constant-time.
// Mengembalikan false tanpa error untuk password salah, dan error untuk hash malformed.
func VerifyPassword(password, encodedHash string) (bool, error) {
	if len(password) > maxPasswordBytes {
		return false, ErrPasswordTooLong
	}
	params, salt, expected, err := parsePHC(encodedHash)
	if err != nil {
		return false, err
	}
	key := argon2.IDKey([]byte(password), salt, params.iterations, params.memoryKiB, params.threads, uint32(len(expected)))
	return subtle.ConstantTimeCompare(key, expected) == 1, nil
}

type argonParams struct {
	memoryKiB  uint32
	iterations uint32
	threads    uint8
}

func parsePHC(encoded string) (argonParams, []byte, []byte, error) {
	parts := strings.Split(encoded, "$")
	// Format: "", "argon2id", "v=19", "m=...,t=...,p=...", salt, hash.
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" {
		return argonParams{}, nil, nil, errors.New("malformed argon2id hash")
	}
	var params argonParams
	for _, field := range strings.Split(parts[3], ",") {
		kv := strings.SplitN(field, "=", 2)
		if len(kv) != 2 {
			return argonParams{}, nil, nil, errors.New("malformed argon2id params")
		}
		value, err := strconv.ParseUint(kv[1], 10, 32)
		if err != nil || value == 0 {
			return argonParams{}, nil, nil, errors.New("malformed argon2id params")
		}
		switch kv[0] {
		case "m":
			params.memoryKiB = uint32(value)
		case "t":
			params.iterations = uint32(value)
		case "p":
			if value > 255 {
				return argonParams{}, nil, nil, errors.New("malformed argon2id params")
			}
			params.threads = uint8(value)
		default:
			return argonParams{}, nil, nil, errors.New("malformed argon2id params")
		}
	}
	if params.memoryKiB == 0 || params.iterations == 0 || params.threads == 0 {
		return argonParams{}, nil, nil, errors.New("malformed argon2id params")
	}
	// Batas wajar agar hash jahat di database tidak memicu alokasi raksasa saat verify.
	if params.memoryKiB > 262144 || params.iterations > 10 || params.threads > 16 {
		return argonParams{}, nil, nil, errors.New("argon2id params out of range")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) == 0 || len(salt) > 64 {
		return argonParams{}, nil, nil, errors.New("malformed argon2id salt")
	}
	hash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(hash) == 0 || len(hash) > 64 {
		return argonParams{}, nil, nil, errors.New("malformed argon2id hash value")
	}
	return params, salt, hash, nil
}
