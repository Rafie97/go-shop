// Package keys derives purpose-specific signing keys from the one persisted
// app secret (app_settings.guest_cookie_key), so cookies for different
// purposes can never be confused and no signer ever outputs another's key.
package keys

import (
	"crypto/hmac"
	"crypto/sha256"
)

const (
	// PurposeGuestCookie signs the goshop_guest rate-limit cookie.
	PurposeGuestCookie = "guest-cookie"
	// PurposeStaffDevice signs goshop_staff_device_* cookies.
	PurposeStaffDevice = "staff-device"
	// PurposeAuthenticatorSecret encrypts stored authenticator secrets.
	PurposeAuthenticatorSecret = "authenticator-secret"
	// PurposeRecoveryCode hashes one-time recovery codes.
	PurposeRecoveryCode = "recovery-code"
	// PurposeLoginChallenge signs the short-lived login second-step token.
	PurposeLoginChallenge = "login-challenge"
	// PurposeOwnerReset hashes the one-time reset-owner links.
	PurposeOwnerReset = "owner-reset"
)

// DeriveKey returns HMAC-SHA256(base, "go-shop key v1\x00" + purpose).
func DeriveKey(base []byte, purpose string) []byte {
	mac := hmac.New(sha256.New, base)
	mac.Write([]byte("go-shop key v1\x00"))
	mac.Write([]byte(purpose))
	return mac.Sum(nil)
}
