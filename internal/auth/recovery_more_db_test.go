package auth

import (
	"errors"
	"testing"
	"time"
)

func TestRecoveryCodesAreNormalizedAndRegenerated(t *testing.T) {
	a, ctx, userID, _, clock := newAuthWithOwner(t)
	_, codes := linkTestAuthenticator(t, a, ctx, userID, clock.now)
	now := clock.now

	for _, tc := range []struct {
		input string
		ok    bool
	}{
		{codes[0], true},
		{" " + codes[0] + " ", true},
		{codes[0][:4] + codes[0][5:9] + codes[0][10:14] + codes[0][15:], true},
		{"", false},
		{"ABCD-EFGH-IJKL", false},
		{"ABCD-EFGH-IJKL-MN0P", false},
		{"ABCD-EFGH-IJKL-MNOP", true},
	} {
		normalized, ok := NormalizeRecoveryCode(tc.input)
		if ok != tc.ok {
			t.Errorf("NormalizeRecoveryCode(%q) ok = %v, want %v", tc.input, ok, tc.ok)
			continue
		}
		if ok && len(normalized) != 16 {
			t.Errorf("normalized length = %d", len(normalized))
		}
	}

	spacedLower := codes[1][:4] + " " + codes[1][5:9] + "-" + codes[1][10:14] + " " + codes[1][15:]
	if err := a.VerifySecondFactor(ctx, userID, spacedLower, now); err != nil {
		t.Fatalf("recovery code with spaces and lower case: %v", err)
	}
	if err := a.VerifySecondFactor(ctx, userID, codes[1], now); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("used recovery code err = %v", err)
	}

	fresh, err := a.RegenerateRecoveryCodes(ctx, userID, now)
	if err != nil || len(fresh) != RecoveryCodeCount {
		t.Fatalf("regenerate = %d codes, %v", len(fresh), err)
	}
	for _, oldCode := range codes {
		for _, newCode := range fresh {
			if oldCode == newCode {
				t.Fatalf("new recovery codes repeated old code %q", oldCode)
			}
		}
	}
	if err := a.VerifySecondFactor(ctx, userID, codes[2], now); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("old recovery code after regeneration err = %v", err)
	}
	if err := a.VerifySecondFactor(ctx, userID, fresh[0], now); err != nil {
		t.Fatalf("new recovery code: %v", err)
	}
	status, _ := a.AuthenticatorStatus(ctx, userID)
	if status.RecoveryRemaining != RecoveryCodeCount-1 {
		t.Fatalf("remaining = %d, want %d", status.RecoveryRemaining, RecoveryCodeCount-1)
	}
}

func TestTamperedOrMissingSecretsAreRefused(t *testing.T) {
	a, ctx, userID, _, clock := newAuthWithOwner(t)
	now := clock.now
	if err := a.VerifySecondFactor(ctx, userID, "123456", now); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("code without an authenticator err = %v", err)
	}
	if err := a.VerifySecondFactor(ctx, userID, "not-a-code", now); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("bad recovery code without an authenticator err = %v", err)
	}

	secret, _ := linkTestAuthenticator(t, a, ctx, userID, now)
	raw, _ := DecodeTOTPSecret(secret)
	code := TOTPCodeAt(raw, now.Add(30*time.Second))
	if _, err := a.pool.Exec(ctx, `UPDATE user_authenticators SET secret = 'broken' WHERE user_id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	if err := a.VerifySecondFactor(ctx, userID, code, now); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("broken stored secret err = %v, want ErrInvalidCode", err)
	}

	if _, err := a.pool.Exec(ctx, `UPDATE user_authenticators SET pending_secret = 'broken' WHERE user_id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.PendingSecret(ctx, userID); !errors.Is(err, ErrNoPendingLink) {
		t.Fatalf("PendingSecret broken err = %v", err)
	}
	if _, err := a.ConfirmLinking(ctx, userID, "123456", now); !errors.Is(err, ErrNoPendingLink) {
		t.Fatalf("ConfirmLinking broken err = %v", err)
	}
	badBase32, err := EncryptSecret(a.appKey, "not base32!")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.pool.Exec(ctx, `UPDATE user_authenticators SET pending_secret = $2 WHERE user_id = $1`, userID, badBase32); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ConfirmLinking(ctx, userID, "123456", now); !errors.Is(err, ErrNoPendingLink) {
		t.Fatalf("ConfirmLinking bad base32 err = %v", err)
	}

	a.SetAppKey(nil)
	if _, err := a.BeginLinking(ctx, userID, now); !errors.Is(err, errMissingAppKey) {
		t.Fatalf("BeginLinking without key err = %v", err)
	}
	if _, err := a.RegenerateRecoveryCodes(ctx, userID, now); !errors.Is(err, errMissingAppKey) {
		t.Fatalf("RegenerateRecoveryCodes without key err = %v", err)
	}
	if err := a.VerifySecondFactor(ctx, userID, code, now); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("VerifySecondFactor without key err = %v", err)
	}
}

func TestReplacingAuthenticatorKeepsOldOneUntilConfirmed(t *testing.T) {
	a, ctx, userID, _, clock := newAuthWithOwner(t)
	now := clock.now
	_, oldCodes := linkTestAuthenticator(t, a, ctx, userID, now)
	clock.now = now.Add(30 * time.Second)

	secret2, err := a.BeginLinking(ctx, userID, clock.now)
	if err != nil {
		t.Fatal(err)
	}
	status, _ := a.AuthenticatorStatus(ctx, userID)
	if !status.Confirmed || !status.Pending || status.RecoveryRemaining != RecoveryCodeCount {
		t.Fatalf("replacement status = %+v", status)
	}
	raw2, _ := DecodeTOTPSecret(secret2)
	newCodes, err := a.ConfirmLinking(ctx, userID, TOTPCodeAt(raw2, clock.now), clock.now)
	if err != nil || len(newCodes) != RecoveryCodeCount {
		t.Fatalf("replacement confirm = %d codes, %v", len(newCodes), err)
	}
	if err := a.VerifySecondFactor(ctx, userID, oldCodes[0], clock.now); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("old recovery code after replacement err = %v", err)
	}
	if err := a.VerifySecondFactor(ctx, userID, newCodes[0], clock.now); err != nil {
		t.Fatalf("new recovery code: %v", err)
	}
}
