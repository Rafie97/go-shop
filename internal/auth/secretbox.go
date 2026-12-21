package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"

	"github.com/rafa/go-shop/internal/keys"
)

var (
	ErrSecretDecrypt = errors.New("cannot decrypt stored secret")
	errMissingAppKey = errors.New("app signing key is not set")
)

func secretKey(appKey []byte) []byte {
	return keys.DeriveKey(appKey, keys.PurposeAuthenticatorSecret)
}

// EncryptSecret protects an authenticator secret with AES-256-GCM using a key
// derived through internal/keys from the app secret.
func EncryptSecret(appKey []byte, plaintext string) (string, error) {
	if len(appKey) == 0 {
		return "", errMissingAppKey
	}
	block, err := aes.NewCipher(secretKey(appKey))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(out), nil
}

// DecryptSecret reverses EncryptSecret. A wrong key or changed ciphertext
// fails with ErrSecretDecrypt.
func DecryptSecret(appKey []byte, encoded string) (string, error) {
	if len(appKey) == 0 {
		return "", ErrSecretDecrypt
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", ErrSecretDecrypt
	}
	block, err := aes.NewCipher(secretKey(appKey))
	if err != nil {
		return "", ErrSecretDecrypt
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", ErrSecretDecrypt
	}
	if len(raw) < gcm.NonceSize() {
		return "", ErrSecretDecrypt
	}
	nonce, sealed := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, sealed, nil)
	if err != nil {
		return "", ErrSecretDecrypt
	}
	return string(plain), nil
}
