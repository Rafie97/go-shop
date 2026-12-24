package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Authenticator codes follow RFC 6238 (TOTP, SHA-1, 30-second steps,
// 6 digits) with one step of clock drift allowed each way.
const (
	TOTPPeriod = 30
	TOTPDigits = 6
	TOTPSkew   = 1
)

var (
	ErrTOTPSecret = errors.New("invalid authenticator secret")
	ErrTOTPCode   = errors.New("invalid authenticator code")
)

var totpEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret returns a random 160-bit secret in base32.
func NewTOTPSecret() (string, error) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return totpEncoding.EncodeToString(b), nil
}

// DecodeTOTPSecret reads a base32 secret, ignoring spaces, dashes and case.
func DecodeTOTPSecret(secret string) ([]byte, error) {
	clean := strings.ToUpper(strings.NewReplacer(" ", "", "-", "", "\t", "").Replace(secret))
	if clean == "" {
		return nil, ErrTOTPSecret
	}
	out, err := totpEncoding.DecodeString(clean)
	if err != nil || len(out) == 0 {
		return nil, ErrTOTPSecret
	}
	return out, nil
}

// TOTPStep returns the time step (counter) for t.
func TOTPStep(t time.Time) int64 { return t.Unix() / TOTPPeriod }

// HOTP computes an RFC 4226 code for counter with the given digit count.
func HOTP(secret []byte, counter uint64, digits int) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, secret)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	code := (uint32(sum[offset]&0x7f) << 24) | (uint32(sum[offset+1]) << 16) |
		(uint32(sum[offset+2]) << 8) | uint32(sum[offset+3])
	mod := uint32(1)
	for i := 0; i < digits; i++ {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", digits, code%mod)
}

// TOTPCodeAt returns the six-digit code for a moment in time.
func TOTPCodeAt(secret []byte, t time.Time) string {
	return HOTP(secret, uint64(TOTPStep(t)), TOTPDigits)
}

// VerifyTOTP checks code against the steps within TOTPSkew of t and rejects
// any step at or before lastStep, so a code works once. It returns the step
// that matched.
func VerifyTOTP(secret []byte, code string, t time.Time, lastStep int64) (int64, bool) {
	code = strings.TrimSpace(code)
	if len(code) != TOTPDigits {
		return 0, false
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	step := TOTPStep(t)
	for _, candidate := range []int64{step, step - 1, step + 1} {
		if candidate <= lastStep {
			continue
		}
		want := HOTP(secret, uint64(candidate), TOTPDigits)
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return candidate, true
		}
	}
	return 0, false
}
