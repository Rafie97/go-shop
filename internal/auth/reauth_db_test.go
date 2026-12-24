package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
)

func postRequest(r *http.Request) *http.Request {
	if r == nil {
		r = httptest.NewRequest(http.MethodPost, "/admin/roles", nil)
	}
	return r
}

func TestVerifyReauthWithoutAuthenticator(t *testing.T) {
	a, ctx, userID, _, clock := newAuthWithOwner(t)
	req := httptest.NewRequest(http.MethodPost, "/admin/roles", nil)

	if err := a.VerifyReauth(ctx, req, userID, "owner", "wrong-password", "", "203.0.113.1"); !errors.Is(err, ErrReauthFailed) {
		t.Fatalf("wrong password err = %v, want ErrReauthFailed", err)
	}
	if err := a.VerifyReauth(ctx, req, userID, "owner", "password123", "", "203.0.113.1"); err != nil {
		t.Fatalf("right password without authenticator: %v", err)
	}
	if err := a.VerifyReauth(ctx, httptest.NewRequest(http.MethodPost, "/", nil), uuid.New(), "owner", "password123", "", "203.0.113.1"); !errors.Is(err, ErrReauthFailed) {
		t.Fatalf("unknown user err = %v, want ErrReauthFailed", err)
	}

	if _, err := a.pool.Exec(ctx, `UPDATE users SET disabled = TRUE WHERE id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	a.now = clock.Now
	if err := a.VerifyReauth(ctx, req, userID, "owner", "password123", "", "203.0.113.1"); !errors.Is(err, ErrReauthFailed) {
		t.Fatalf("disabled user err = %v, want ErrReauthFailed", err)
	}
}

func TestVerifyReauthWithAuthenticator(t *testing.T) {
	a, ctx, userID, _, clock := newAuthWithOwner(t)
	secret, recovery := linkTestAuthenticator(t, a, ctx, userID, clock.now)
	raw, _ := DecodeTOTPSecret(secret)
	now := clock.now
	req := httptest.NewRequest(http.MethodPost, "/admin/roles", nil)
	ip := "203.0.113.2"

	next := TOTPCodeAt(raw, now.Add(30*time.Second))
	if err := a.VerifyReauth(ctx, req, userID, "owner", "password123", "", ip); !errors.Is(err, ErrReauthFailed) {
		t.Fatalf("password only err = %v, want ErrReauthFailed", err)
	}
	if err := a.VerifyReauth(ctx, req, userID, "owner", "", next, ip); !errors.Is(err, ErrReauthFailed) {
		t.Fatalf("code only err = %v, want ErrReauthFailed", err)
	}
	if err := a.VerifyReauth(ctx, req, userID, "owner", "wrong-password", next, ip); !errors.Is(err, ErrReauthFailed) {
		t.Fatalf("wrong password plus code err = %v, want ErrReauthFailed", err)
	}
	for _, tc := range []struct {
		name string
		code string
	}{
		{"old code", TOTPCodeAt(raw, now.Add(-60*time.Second))},
		{"future code", TOTPCodeAt(raw, now.Add(60*time.Second))},
		{"code used for linking", TOTPCodeAt(raw, now)},
	} {
		if err := a.VerifyReauth(ctx, req, userID, "owner", "password123", tc.code, ip); !errors.Is(err, ErrReauthFailed) {
			t.Fatalf("%s err = %v, want ErrReauthFailed", tc.name, err)
		}
	}

	// The rejected attempts above did not use up the valid next code.
	if err := a.VerifyReauth(ctx, req, userID, "owner", "password123", next, ip); err != nil {
		t.Fatalf("valid password and code: %v", err)
	}
	if err := a.VerifyReauth(ctx, req, userID, "owner", "password123", next, ip); !errors.Is(err, ErrReauthFailed) {
		t.Fatalf("reused code err = %v, want ErrReauthFailed", err)
	}

	if err := a.VerifyReauth(ctx, req, userID, "owner", "password123", recovery[0], ip); err != nil {
		t.Fatalf("recovery code: %v", err)
	}
	if err := a.VerifyReauth(ctx, req, userID, "owner", "password123", recovery[0], ip); !errors.Is(err, ErrReauthFailed) {
		t.Fatalf("reused recovery code err = %v, want ErrReauthFailed", err)
	}
}

func TestVerifyReauthThrottleAndDeviceLane(t *testing.T) {
	a, ctx, userID, key, clock := newAuthWithOwner(t)
	_, recovery := linkTestAuthenticator(t, a, ctx, userID, clock.now)
	a.Devices = NewDeviceCookies(key, false)
	a.LoginGuard = NewLoginGuard(4, 1, 5, 10*time.Millisecond, 20*time.Millisecond)
	req := httptest.NewRequest(http.MethodPost, "/admin/roles", nil)

	// Hold the account lane, as a slow login would.
	held, err := a.LoginGuard.Acquire(ctx, "owner", "203.0.113.3")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { held.Release(true) })

	a.LoginGuard.SetMaxWait(20 * time.Millisecond)
	if err := a.VerifyReauth(ctx, req, userID, "owner", "password123", recovery[0], "203.0.113.3"); !errors.Is(err, ErrLoginTimeout) {
		t.Fatalf("busy account lane err = %v, want ErrLoginTimeout", err)
	}

	// A known device uses the reserved device lane and is not delayed by it.
	deviceCookie := a.DeviceCookieFor(userID, 0, NewDeviceID())
	knownReq := httptest.NewRequest(http.MethodPost, "/admin/roles", nil)
	knownReq.AddCookie(deviceCookie)
	if err := a.VerifyReauth(ctx, knownReq, userID, "owner", "password123", recovery[0], "203.0.113.3"); err != nil {
		t.Fatalf("known device confirmation: %v", err)
	}

	// A full account queue is refused at once.
	a.LoginGuard = NewLoginGuard(4, 1, 5, 10*time.Millisecond, 20*time.Millisecond)
	held2, err := a.LoginGuard.Acquire(ctx, "owner", "203.0.113.4")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { held2.Release(true) })
	a.LoginGuard.mu.Lock()
	a.LoginGuard.maxAccountQ = 0
	a.LoginGuard.mu.Unlock()
	if err := a.VerifyReauth(ctx, req, userID, "owner", "password123", recovery[1], "203.0.113.4"); !errors.Is(err, ErrLoginBusy) {
		t.Fatalf("full account queue err = %v, want ErrLoginBusy", err)
	}
}
