package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/testdb"
)

func TestSessionManagerLifecycleAndCleanup(t *testing.T) {
	a, ctx, userID, key, _ := newAuthWithOwner(t)
	first, err := a.Sessions.Create(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.Sessions.Create(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if first.Token == second.Token {
		t.Fatal("session tokens repeated")
	}
	if _, err := a.Sessions.Validate(ctx, first.Token); err != nil {
		t.Fatalf("validate first: %v", err)
	}
	if err := a.Sessions.Delete(ctx, first.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Sessions.Validate(ctx, first.Token); err == nil {
		t.Fatal("deleted session still valid")
	}
	if err := a.Sessions.DeleteForUser(ctx, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Sessions.Validate(ctx, second.Token); err == nil {
		t.Fatal("session survived DeleteForUser")
	}
	if _, err := a.pool.Exec(ctx,
		`INSERT INTO sessions (user_id, token, expires_at) VALUES ($1, 'expired-token', NOW() - interval '1 hour')`,
		userID); err != nil {
		t.Fatal(err)
	}
	if err := a.Sessions.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	var expired int
	if err := a.pool.QueryRow(ctx, `SELECT COUNT(*) FROM sessions WHERE token = 'expired-token'`).Scan(&expired); err != nil {
		t.Fatal(err)
	}
	if expired != 0 {
		t.Fatal("Cleanup kept an expired session")
	}

	a.Devices = nil
	if c := a.DeviceCookieFor(userID, 0, ""); c != nil {
		t.Fatal("DeviceCookieFor without Devices returned a cookie")
	}
	a.Devices = NewDeviceCookies(key, false)
	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.AddCookie(a.DeviceCookieFor(userID, 0, NewDeviceID()))
	if _, known := a.KnownDevice(ctx, req, "nobody"); known {
		t.Fatal("unknown user reported as a known device")
	}
	if _, err := a.pool.Exec(ctx, `UPDATE users SET disabled = TRUE WHERE id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	if _, known := a.KnownDevice(ctx, req, "owner"); known {
		t.Fatal("disabled user reported as a known device")
	}
}

func TestSetupLogoutAndPermissionHelpers(t *testing.T) {
	pool := testdb.New(t)
	a := New(pool, time.Hour)
	ctx := context.Background()

	complete, err := a.IsSetupComplete(ctx)
	if err != nil || complete {
		t.Fatalf("fresh setup complete = %v, %v", complete, err)
	}
	if err := a.CreateFirstAdmin(ctx, RegisterInput{Username: "owner", Password: "password123", Name: "Owner"}); err != nil {
		t.Fatal(err)
	}
	complete, err = a.IsSetupComplete(ctx)
	if err != nil || !complete {
		t.Fatalf("setup complete after create = %v, %v", complete, err)
	}
	session, err := a.Login(ctx, LoginInput{Username: "owner", Password: "password123"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Logout(ctx, session.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Sessions.Validate(ctx, session.Token); err == nil {
		t.Fatal("logout kept the session")
	}

	names := AllPermissionNames()
	if len(names) != len(AllPermissions()) {
		t.Fatalf("names = %d, defs = %d", len(names), len(AllPermissions()))
	}
	for _, name := range names {
		if !ValidPermission(name) {
			t.Fatalf("AllPermissionNames included invalid %q", name)
		}
	}

	codeErr := &CodeRequiredError{UserID: uuid.New(), Username: "owner"}
	if codeErr.Error() != ErrCodeRequired.Error() || !errors.Is(codeErr, ErrCodeRequired) {
		t.Fatalf("CodeRequiredError = %q, Is=%v", codeErr.Error(), errors.Is(codeErr, ErrCodeRequired))
	}
	var as *CodeRequiredError
	if !errors.As(codeErr, &as) || as.Username != "owner" {
		t.Fatal("errors.As failed for CodeRequiredError")
	}

	a.now = nil
	if a.currentTime().IsZero() || time.Since(a.currentTime()) > time.Minute {
		t.Fatal("currentTime fallback is not now")
	}
}

func TestVerifyLoginChallengeRejectsMalformedSignedPayloads(t *testing.T) {
	a := &Auth{}
	a.SetAppKey([]byte("0123456789abcdef0123456789abcdef"))
	a.now = time.Now
	exp := strconv.FormatInt(a.currentTime().Add(time.Minute).Unix(), 10)
	sign := func(payload string) string { return payload + "." + a.challengeMAC(payload) }
	username := base64.RawURLEncoding.EncodeToString([]byte("owner"))
	userID := uuid.New().String()

	for name, token := range map[string]string{
		"bad uuid":       sign("lc1.not-a-uuid.0." + exp + "." + username),
		"bad epoch":      sign("lc1." + userID + ".x." + exp + "." + username),
		"bad expiry":     sign("lc1." + userID + ".0.not-a-number." + username),
		"bad username":   sign("lc1." + userID + ".0." + exp + ".!!!"),
		"negative epoch": sign("lc1." + userID + ".-1." + exp + "." + username),
	} {
		if _, err := a.VerifyLoginChallenge(token); !errors.Is(err, ErrChallengeInvalid) {
			t.Errorf("%s: err = %v, want ErrChallengeInvalid", name, err)
		}
	}
	good, err := a.NewLoginChallenge(uuid.MustParse(userID), "owner", 0)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := a.VerifyLoginChallenge(good)
	if err != nil || ch.Username != "owner" {
		t.Fatalf("good token = %+v, %v", ch, err)
	}
}
