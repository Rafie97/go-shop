package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCodeEntryLocksAfterFiveWrongCodesAndDoubles(t *testing.T) {
	a, ctx, userID, _, clock := newAuthWithOwner(t)
	start := clock.now
	secret, _ := linkTestAuthenticator(t, a, ctx, userID, start)
	raw, _ := DecodeTOTPSecret(secret)

	// Count the wrong attempts at the current clock.
	wrong := func() error {
		return a.VerifySecondFactor(ctx, userID, "000000", clock.now)
	}
	// A valid code at the current clock.
	valid := func() error {
		return a.VerifySecondFactor(ctx, userID, TOTPCodeAt(raw, clock.now.Add(30*time.Second)), clock.now)
	}

	for i := 0; i < 5; i++ {
		if err := wrong(); !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("wrong code %d err = %v, want ErrInvalidCode", i+1, err)
		}
	}
	if err := valid(); !errors.Is(err, ErrCodeLocked) {
		t.Fatalf("valid code while locked err = %v, want ErrCodeLocked", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/admin/roles", nil)
	if err := a.VerifyReauth(ctx, req, userID, "owner", "password123", TOTPCodeAt(raw, clock.now.Add(30*time.Second)), "203.0.113.9"); !errors.Is(err, ErrCodeLocked) {
		t.Fatalf("reauth while locked err = %v, want ErrCodeLocked", err)
	}

	// After 15 minutes codes are accepted again.
	clock.now = start.Add(15*time.Minute + time.Second)
	if err := wrong(); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("after first lock err = %v, want a fresh attempt", err)
	}
	// Five more wrong codes double the lock to 30 minutes.
	for i := 0; i < 4; i++ {
		if err := wrong(); !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("second round wrong code %d err = %v", i+2, err)
		}
	}
	if err := valid(); !errors.Is(err, ErrCodeLocked) {
		t.Fatalf("valid code after second lock err = %v, want ErrCodeLocked", err)
	}
	clock.now = clock.now.Add(16 * time.Minute)
	if err := valid(); !errors.Is(err, ErrCodeLocked) {
		t.Fatalf("16 minutes into a 30-minute lock err = %v, want ErrCodeLocked", err)
	}
	clock.now = clock.now.Add(15 * time.Minute)
	if err := valid(); err != nil {
		t.Fatalf("after the 30-minute lock: %v", err)
	}
	// A successful code clears the lockout count.
	for i := 0; i < 5; i++ {
		if err := wrong(); !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("after success wrong code %d err = %v", i+1, err)
		}
	}
	clock.now = clock.now.Add(15*time.Minute + time.Second)
	if err := valid(); err != nil {
		t.Fatalf("the lock after a success should be 15 minutes again: %v", err)
	}

	var locks int
	if err := a.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM activity_log WHERE action = 'auth.code_lock' AND actor_username = 'owner'`,
	).Scan(&locks); err != nil {
		t.Fatal(err)
	}
	if locks < 3 {
		t.Fatalf("activity_log code_lock rows = %d, want at least 3", locks)
	}
}
