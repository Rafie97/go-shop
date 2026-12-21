package auth

import (
	"encoding/base64"
	"errors"
	"testing"
)

func TestSecretBoxRoundTripAndTamper(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	first, err := EncryptSecret(key, "JBSWY3DPEHPK3PXP")
	if err != nil {
		t.Fatal(err)
	}
	second, err := EncryptSecret(key, "JBSWY3DPEHPK3PXP")
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("two encryptions used the same nonce")
	}
	if first == "JBSWY3DPEHPK3PXP" {
		t.Fatal("secret was stored in clear text")
	}
	plain, err := DecryptSecret(key, first)
	if err != nil || plain != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("DecryptSecret = %q, %v", plain, err)
	}

	if _, err := DecryptSecret([]byte("another-key-another-key-another-"), first); !errors.Is(err, ErrSecretDecrypt) {
		t.Fatalf("wrong key err = %v, want ErrSecretDecrypt", err)
	}

	raw, err := base64.StdEncoding.DecodeString(first)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 0xff
	tampered := base64.StdEncoding.EncodeToString(raw)
	if _, err := DecryptSecret(key, tampered); !errors.Is(err, ErrSecretDecrypt) {
		t.Fatalf("tampered secret err = %v, want ErrSecretDecrypt", err)
	}

	for _, bad := range []string{"", "not base64!", base64.StdEncoding.EncodeToString([]byte("short"))} {
		if _, err := DecryptSecret(key, bad); !errors.Is(err, ErrSecretDecrypt) {
			t.Errorf("DecryptSecret(%q) err = %v, want ErrSecretDecrypt", bad, err)
		}
	}
	if _, err := EncryptSecret(nil, "secret"); !errors.Is(err, errMissingAppKey) {
		t.Errorf("EncryptSecret with no key err = %v, want errMissingAppKey", err)
	}
	if _, err := DecryptSecret(nil, first); !errors.Is(err, ErrSecretDecrypt) {
		t.Errorf("DecryptSecret with no key err = %v, want ErrSecretDecrypt", err)
	}
}
