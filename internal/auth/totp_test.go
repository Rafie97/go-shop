package auth

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// RFC 6238 Appendix B, SHA-1, 8 digits, secret "12345678901234567890".
func TestHOTPMatchesRFC6238Examples(t *testing.T) {
	secret := []byte("12345678901234567890")
	examples := []struct {
		unix   int64
		digits string
	}{
		{59, "94287082"},
		{1111111109, "07081804"},
		{1111111111, "14050471"},
		{1234567890, "89005924"},
		{2000000000, "69279037"},
		{20000000000, "65353130"},
	}
	for _, ex := range examples {
		step := TOTPStep(time.Unix(ex.unix, 0))
		if got := HOTP(secret, uint64(step), 8); got != ex.digits {
			t.Errorf("T=%d: HOTP = %s, want %s", ex.unix, got, ex.digits)
		}
		if got := TOTPCodeAt(secret, time.Unix(ex.unix, 0)); got != ex.digits[len(ex.digits)-TOTPDigits:] {
			t.Errorf("T=%d: TOTPCodeAt = %s, want %s", ex.unix, got, ex.digits[len(ex.digits)-TOTPDigits:])
		}
	}
}

func TestTOTPSecretsAndDecoding(t *testing.T) {
	secret, err := NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	if len(secret) != 32 {
		t.Fatalf("secret length = %d, want 32 base32 characters", len(secret))
	}
	decoded, err := DecodeTOTPSecret(secret)
	if err != nil || len(decoded) != 20 {
		t.Fatalf("DecodeTOTPSecret = %d bytes, %v; want 20 bytes", len(decoded), err)
	}
	again, err := NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	if again == secret {
		t.Fatal("two generated secrets were equal")
	}

	lower := strings.ToLower(secret)
	spaced := lower[0:4] + " " + lower[4:8] + "-" + lower[8:]
	if got, err := DecodeTOTPSecret(spaced); err != nil || string(got) != string(decoded) {
		t.Fatalf("decoding with spaces, dashes and lower case failed: %v", err)
	}
	for _, bad := range []string{"", " ", "not base32!", "A"} {
		if _, err := DecodeTOTPSecret(bad); !errors.Is(err, ErrTOTPSecret) {
			t.Errorf("DecodeTOTPSecret(%q) err = %v, want ErrTOTPSecret", bad, err)
		}
	}
}

func TestVerifyTOTPWindowAndReplay(t *testing.T) {
	secret, err := NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := DecodeTOTPSecret(secret)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Unix(1700000040, 0) // exactly on a 30-second step
	step := TOTPStep(t0)

	codeAt := func(offset int64) string { return TOTPCodeAt(raw, t0.Add(time.Duration(offset)*30*time.Second)) }
	current, previous, next := codeAt(0), codeAt(-1), codeAt(1)

	for _, tc := range []struct {
		name     string
		code     string
		lastStep int64
		wantStep int64
		ok       bool
	}{
		{"current", current, 0, step, true},
		{"one step back", previous, 0, step - 1, true},
		{"one step forward", next, 0, step + 1, true},
		{"two steps back", codeAt(-2), 0, 0, false},
		{"two steps forward", codeAt(2), 0, 0, false},
		{"current already used", current, step, 0, false},
		{"previous at last step", previous, step - 1, 0, false},
		{"future already used", next, step + 1, 0, false},
		{"older than last step", current, step + 1, 0, false},
		{"trimmed", "  " + current + " ", 0, step, true},
		{"too short", current[:5], 0, 0, false},
		{"too long", current + "0", 0, 0, false},
		{"letters", "abcdef", 0, 0, false},
		{"empty", "", 0, 0, false},
	} {
		gotStep, ok := VerifyTOTP(raw, tc.code, t0, tc.lastStep)
		if ok != tc.ok || gotStep != tc.wantStep {
			t.Errorf("%s: VerifyTOTP = (%d, %v), want (%d, %v)", tc.name, gotStep, ok, tc.wantStep, tc.ok)
		}
	}
}
