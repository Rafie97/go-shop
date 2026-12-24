package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestDeviceDecodeAndFromRequestEdgeCases(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	d := NewDeviceCookies(key, true)
	userID := uuid.NewString()
	deviceID := NewDeviceID()
	sign := func(payload string) string { return payload + "." + d.mac(payload) }
	for name, token := range map[string]string{
		"wrong version":  sign("d2." + userID + "." + deviceID + ".0"),
		"bad uuid":       sign("d1.not-a-uuid." + deviceID + ".0"),
		"short device":   sign("d1." + userID + ".short.0"),
		"bad hex":        sign("d1." + userID + "." + strings.Repeat("z", 32) + ".0"),
		"bad epoch":      sign("d1." + userID + "." + deviceID + ".x"),
		"negative epoch": sign("d1." + userID + "." + deviceID + ".-1"),
	} {
		if _, ok := d.Decode(token); ok {
			t.Errorf("%s verified", name)
		}
	}

	valid := DeviceToken{UserID: uuid.MustParse(userID), DeviceID: deviceID, Epoch: 0}
	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.AddCookie(&http.Cookie{Name: "other", Value: d.Encode(valid)})
	req.AddCookie(&http.Cookie{Name: DeviceCookieName + "_wrong", Value: d.Encode(valid)})
	req.AddCookie(d.Cookie(valid))
	if got := d.FromRequest(req); len(got) != 1 || got[0] != valid {
		t.Fatalf("FromRequest = %+v, want just the matching cookie", got)
	}

	req = httptest.NewRequest(http.MethodGet, "/admin", nil)
	for i := 0; i < maxDeviceCookies+2; i++ {
		tok := DeviceToken{UserID: uuid.New(), DeviceID: NewDeviceID(), Epoch: 0}
		req.AddCookie(d.Cookie(tok))
	}
	if got := d.FromRequest(req); len(got) != maxDeviceCookies {
		t.Fatalf("FromRequest cap = %d, want %d", len(got), maxDeviceCookies)
	}
}

func TestClosedPoolErrorPaths(t *testing.T) {
	a, ctx, userID, _, clock := newAuthWithOwner(t)
	now := clock.now
	a.pool.Close()

	if _, _, _, err := a.CreateOwnerReset(ctx, now); err == nil {
		t.Error("CreateOwnerReset on closed pool succeeded")
	}
	if _, err := a.ResetOwner(ctx, "token", "newpassword1", now); err == nil {
		t.Error("ResetOwner on closed pool succeeded")
	}
	if _, err := a.IsSetupComplete(ctx); err == nil {
		t.Error("IsSetupComplete on closed pool succeeded")
	}
	if _, err := a.AuthenticatorStatus(ctx, userID); err == nil {
		t.Error("AuthenticatorStatus on closed pool succeeded")
	}
	if _, err := a.HasConfirmedAuthenticator(ctx, userID); err == nil {
		t.Error("HasConfirmedAuthenticator on closed pool succeeded")
	}
	if _, err := a.BeginLinking(ctx, userID, now); err == nil {
		t.Error("BeginLinking on closed pool succeeded")
	}
	if _, err := a.PendingSecret(ctx, userID); err == nil {
		t.Error("PendingSecret on closed pool succeeded")
	}
	if _, err := a.ConfirmLinking(ctx, userID, "123456", now); err == nil {
		t.Error("ConfirmLinking on closed pool succeeded")
	}
	if _, err := a.RegenerateRecoveryCodes(ctx, userID, now); err == nil {
		t.Error("RegenerateRecoveryCodes on closed pool succeeded")
	}
	if err := a.VerifySecondFactor(ctx, userID, "123456", now); err == nil {
		t.Error("VerifySecondFactor TOTP on closed pool succeeded")
	}
	if err := a.VerifySecondFactor(ctx, userID, "ABCD-EFGH-IJKL-MNOP", now); err == nil {
		t.Error("VerifySecondFactor recovery on closed pool succeeded")
	}
	req := httptest.NewRequest(http.MethodPost, "/admin/roles", nil)
	if err := a.VerifyReauth(ctx, req, userID, "owner", "password123", "", "203.0.113.9"); err == nil {
		t.Error("VerifyReauth on closed pool succeeded")
	}
	ch := &LoginChallenge{UserID: userID, Username: "owner", DeviceEpoch: 0}
	if _, err := a.CompleteLoginChallenge(ctx, ch, "123456"); err == nil {
		t.Error("CompleteLoginChallenge on closed pool succeeded")
	}
	if _, err := a.Sessions.Create(ctx, userID); err == nil {
		t.Error("Sessions.Create on closed pool succeeded")
	}
}
