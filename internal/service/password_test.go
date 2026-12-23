package service

import (
	"errors"
	"strings"
	"testing"
)

func TestHashPassword_UniqueSaltAndVerify(t *testing.T) {
	hash1, err := HashPassword("demo12345")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	hash2, err := HashPassword("demo12345")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if hash1 == hash2 {
		t.Error("hash password sama harus berbeda karena salt acak")
	}
	if !strings.HasPrefix(hash1, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("format PHC tidak sesuai: %s", hash1)
	}
	ok, err := VerifyPassword("demo12345", hash1)
	if err != nil || !ok {
		t.Errorf("verify benar = %v, %v; want true, nil", ok, err)
	}
	ok, err = VerifyPassword("salah-password", hash1)
	if err != nil || ok {
		t.Errorf("verify salah = %v, %v; want false, nil", ok, err)
	}
}

func TestVerifyPassword_MalformedHash(t *testing.T) {
	for _, encoded := range []string{
		"",
		"bukan-hash",
		"$argon2id$v=19$m=19456,t=2,p=1$!!!$abc",
		"$argon2id$v=19$m=999999999,t=2,p=1$c2FsdA$aGFzaA",
		"$bcrypt$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA",
	} {
		if _, err := VerifyPassword("demo12345", encoded); err == nil {
			t.Errorf("hash malformed %q harus error", encoded)
		}
	}
}

func TestPassword_TooLongRejected(t *testing.T) {
	long := strings.Repeat("a", 129)
	if _, err := HashPassword(long); !errors.Is(err, ErrPasswordTooLong) {
		t.Errorf("hash password panjang err = %v, want ErrPasswordTooLong", err)
	}
	hash, err := HashPassword("demo12345")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if _, err := VerifyPassword(long, hash); !errors.Is(err, ErrPasswordTooLong) {
		t.Errorf("verify password panjang err = %v, want ErrPasswordTooLong", err)
	}
}
