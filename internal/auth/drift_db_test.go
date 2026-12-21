package auth

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestTOTPDriftAndReplayAcrossRequests(t *testing.T) {
	a, ctx, userID, _, clock := newAuthWithOwner(t)
	linkTestAuthenticator(t, a, ctx, userID, clock.now)

	var encrypted string
	if err := a.pool.QueryRow(ctx, `SELECT secret FROM user_authenticators WHERE user_id = $1`, userID).Scan(&encrypted); err != nil {
		t.Fatal(err)
	}
	plain, err := DecryptSecret(a.appKey, encrypted)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := DecodeTOTPSecret(plain)
	t0 := clock.now

	// Allow checking the earlier step by clearing the linking step.
	if _, err := a.pool.Exec(ctx, `UPDATE user_authenticators SET last_step = 0 WHERE user_id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	previous := TOTPCodeAt(raw, t0.Add(-30*time.Second))
	if err := a.VerifySecondFactor(ctx, userID, previous, t0); err != nil {
		t.Fatalf("previous step: %v", err)
	}
	if err := a.VerifySecondFactor(ctx, userID, previous, t0); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("previous replay err = %v", err)
	}
	future := TOTPCodeAt(raw, t0.Add(30*time.Second))
	if err := a.VerifySecondFactor(ctx, userID, future, t0); err != nil {
		t.Fatalf("one step forward: %v", err)
	}
	if err := a.VerifySecondFactor(ctx, userID, TOTPCodeAt(raw, t0.Add(60*time.Second)), t0); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("two steps forward err = %v", err)
	}
	if err := a.VerifySecondFactor(ctx, userID, TOTPCodeAt(raw, t0.Add(-60*time.Second)), t0); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("two steps back err = %v", err)
	}
}

func TestSameCodeAndRecoveryCodeOnlyOneRequestPasses(t *testing.T) {
	a, ctx, userID, _, clock := newAuthWithOwner(t)
	_, codes := linkTestAuthenticator(t, a, ctx, userID, clock.now)
	now := clock.now

	var encrypted string
	if err := a.pool.QueryRow(ctx, `SELECT secret FROM user_authenticators WHERE user_id = $1`, userID).Scan(&encrypted); err != nil {
		t.Fatal(err)
	}
	plain, _ := DecryptSecret(a.appKey, encrypted)
	raw, _ := DecodeTOTPSecret(plain)
	next := TOTPCodeAt(raw, now.Add(30*time.Second))

	runTwice := func(code string) (okCount, badCount int) {
		start := make(chan struct{})
		results := make(chan error, 2)
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				results <- a.VerifySecondFactor(ctx, userID, code, now)
			}()
		}
		close(start)
		wg.Wait()
		close(results)
		for err := range results {
			switch {
			case err == nil:
				okCount++
			case errors.Is(err, ErrInvalidCode):
				badCount++
			default:
				t.Fatalf("unexpected error: %v", err)
			}
		}
		return okCount, badCount
	}

	if ok, bad := runTwice(next); ok != 1 || bad != 1 {
		t.Fatalf("concurrent TOTP: %d passed, %d rejected; want 1 and 1", ok, bad)
	}
	if ok, bad := runTwice(codes[0]); ok != 1 || bad != 1 {
		t.Fatalf("concurrent recovery code: %d passed, %d rejected; want 1 and 1", ok, bad)
	}
	status, _ := a.AuthenticatorStatus(ctx, userID)
	if status.RecoveryRemaining != RecoveryCodeCount-1 {
		t.Fatalf("recovery remaining = %d, want %d", status.RecoveryRemaining, RecoveryCodeCount-1)
	}
}
