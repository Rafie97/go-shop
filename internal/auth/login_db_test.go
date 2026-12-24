package auth

import (
	"errors"
	"testing"
	"time"
)

func TestLoginRequiresCodeForNewDevice(t *testing.T) {
	a, ctx, userID, _, clock := newAuthWithOwner(t)
	now := clock.now
	secret, recovery := linkTestAuthenticator(t, a, ctx, userID, now)
	raw, _ := DecodeTOTPSecret(secret)
	countSessions := func() int {
		var n int
		if err := a.pool.QueryRow(ctx, `SELECT COUNT(*) FROM sessions`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := countSessions()

	_, err := a.Login(ctx, LoginInput{Username: "owner", Password: "password123"})
	var need *CodeRequiredError
	if !errors.Is(err, ErrCodeRequired) || !errors.As(err, &need) {
		t.Fatalf("password-only login err = %v, want CodeRequiredError", err)
	}
	if need.UserID != userID || need.Username != "owner" || need.DeviceEpoch != 0 {
		t.Fatalf("challenge data = %+v", need)
	}
	if countSessions() != before {
		t.Fatal("password-only login created a session")
	}

	if _, err := a.Login(ctx, LoginInput{
		Username: "owner", Password: "password123", Code: TOTPCodeAt(raw, now.Add(60*time.Second)),
	}); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("future code login err = %v, want ErrInvalidCode", err)
	}
	next := TOTPCodeAt(raw, now.Add(30*time.Second))
	session, err := a.Login(ctx, LoginInput{Username: "owner", Password: "password123", Code: next})
	if err != nil || session.UserID != userID || session.DeviceEpoch != 0 {
		t.Fatalf("code login = %+v, %v", session, err)
	}
	if countSessions() != before+1 {
		t.Fatalf("sessions = %d, want %d", countSessions(), before+1)
	}
	if _, err := a.Login(ctx, LoginInput{Username: "owner", Password: "password123", Code: next}); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("replayed code login err = %v, want ErrInvalidCode", err)
	}
	if _, err := a.Login(ctx, LoginInput{Username: "owner", Password: "password123", Code: recovery[0]}); err != nil {
		t.Fatalf("recovery code login: %v", err)
	}
	if _, err := a.Login(ctx, LoginInput{Username: "owner", Password: "password123", Code: recovery[0]}); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("recovery replay err = %v", err)
	}
	if _, err := a.LoginWithDevice(ctx, LoginInput{Username: "owner", Password: "password123"}, true); err != nil {
		t.Fatalf("known device login: %v", err)
	}
	if _, err := a.Login(ctx, LoginInput{Username: "owner", Password: "wrong-password", Code: recovery[1]}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password login err = %v", err)
	}

	if _, err := a.pool.Exec(ctx, `UPDATE users SET disabled = TRUE WHERE id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.LoginWithDevice(ctx, LoginInput{Username: "owner", Password: "password123"}, true); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("disabled login err = %v", err)
	}
}
