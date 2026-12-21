package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestResetOwnerEndsSessionsAndClearsAuthenticator(t *testing.T) {
	a, ctx, userID, key, clock := newAuthWithOwner(t)
	now := clock.now
	linkTestAuthenticator(t, a, ctx, userID, now)

	old, err := a.LoginWithDevice(ctx, LoginInput{Username: "owner", Password: "password123"}, true)
	if err != nil {
		t.Fatal(err)
	}
	token, _, _, err := a.CreateOwnerReset(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.ResetOwner(ctx, token, "newpassword1", now)
	if err != nil {
		t.Fatalf("ResetOwner: %v", err)
	}
	if session.UserID != userID || session.DeviceEpoch != 1 {
		t.Fatalf("new session = %+v, want device epoch 1", session)
	}
	if _, err := a.Sessions.Validate(ctx, old.Token); err == nil {
		t.Fatal("old session still valid after reset")
	}
	if _, err := a.Sessions.Validate(ctx, session.Token); err != nil {
		t.Fatalf("new session invalid: %v", err)
	}
	if _, err := a.Login(ctx, LoginInput{Username: "owner", Password: "password123"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password login err = %v, want ErrInvalidCredentials", err)
	}
	fresh, err := a.Login(ctx, LoginInput{Username: "owner", Password: "newpassword1"})
	if err != nil {
		t.Fatalf("new password login: %v", err)
	}
	if fresh.DeviceEpoch != 1 {
		t.Fatalf("fresh device epoch = %d, want 1", fresh.DeviceEpoch)
	}
	status, _ := a.AuthenticatorStatus(ctx, userID)
	if status.Confirmed || status.Pending || status.RecoveryRemaining != 0 {
		t.Fatalf("authenticator after reset = %+v", status)
	}
	var recoveryRows int
	if err := a.pool.QueryRow(ctx, `SELECT COUNT(*) FROM recovery_codes WHERE user_id = $1`, userID).Scan(&recoveryRows); err != nil {
		t.Fatal(err)
	}
	if recoveryRows != 0 {
		t.Fatalf("recovery rows after reset = %d, want 0", recoveryRows)
	}
	if _, err := a.ResetOwner(ctx, token, "anotherpass1", now); !errors.Is(err, ErrResetInvalid) {
		t.Fatalf("reset token reuse err = %v, want ErrResetInvalid", err)
	}

	a.Devices = NewDeviceCookies(key, false)
	req := httptest.NewRequest(http.MethodPost, "/admin/roles", nil)
	req.AddCookie(a.DeviceCookieFor(userID, 0, "old-device"))
	if _, known := a.KnownDevice(ctx, req, "owner"); known {
		t.Fatal("old device cookie is still a known device after reset")
	}
}
