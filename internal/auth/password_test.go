package auth

import (
	"errors"
	"strings"
	"testing"
)

func TestHashPasswordRejectsOver72Bytes(t *testing.T) {
	if _, err := HashPassword(strings.Repeat("a", 73)); !errors.Is(err, ErrPasswordTooLong) {
		t.Fatalf("73-byte password err = %v, want ErrPasswordTooLong", err)
	}
	// Multi-byte characters count in bytes: 37 x 2-byte runes = 74 bytes.
	if _, err := HashPassword(strings.Repeat("é", 37)); !errors.Is(err, ErrPasswordTooLong) {
		t.Fatalf("74-byte multibyte password err = %v, want ErrPasswordTooLong", err)
	}

	exact := strings.Repeat("a", MaxPasswordBytes)
	hash, err := HashPassword(exact)
	if err != nil {
		t.Fatalf("72-byte password should be accepted: %v", err)
	}
	if !CheckPassword(exact, hash) {
		t.Fatal("72-byte password should verify")
	}
}
