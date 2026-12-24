package auth

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func mustChallenge(t *testing.T, a *Auth, userID uuid.UUID, username string, epoch int) string {
	t.Helper()
	token, err := a.NewLoginChallenge(userID, username, epoch)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestLoginChallengeFlow(t *testing.T) {
	a, ctx, userID, _, clock := newAuthWithOwner(t)
	now := clock.now
	secret, recovery := linkTestAuthenticator(t, a, ctx, userID, now)
	raw, _ := DecodeTOTPSecret(secret)

	challenge := mustChallenge(t, a, userID, "owner", 0)
	ch, err := a.VerifyLoginChallenge(challenge)
	if err != nil || ch.UserID != userID || ch.Username != "owner" || ch.DeviceEpoch != 0 || !ch.ExpiresAt.After(now) {
		t.Fatalf("challenge = %+v, %v", ch, err)
	}
	for _, bad := range []string{"", "x", challenge + "x", strings.Replace(challenge, "lc1", "lc2", 1)} {
		if _, err := a.VerifyLoginChallenge(bad); !errors.Is(err, ErrChallengeInvalid) {
			t.Errorf("bad challenge %q err = %v, want ErrChallengeInvalid", bad, err)
		}
	}
	clock.now = now.Add(LoginChallengeLifetime + time.Second)
	if _, err := a.VerifyLoginChallenge(challenge); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("expired challenge err = %v", err)
	}
	clock.now = now

	if _, err := a.CompleteLoginChallenge(ctx, nil, "123456"); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("nil challenge err = %v", err)
	}
	if _, err := a.CompleteLoginChallenge(ctx, ch, TOTPCodeAt(raw, now.Add(60*time.Second))); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("wrong code err = %v, want ErrInvalidCode", err)
	}
	valid := TOTPCodeAt(raw, now.Add(30*time.Second))
	session, err := a.CompleteLoginChallenge(ctx, ch, valid)
	if err != nil || session.UserID != userID || session.DeviceEpoch != 0 {
		t.Fatalf("complete challenge = %+v, %v", session, err)
	}
	if _, err := a.CompleteLoginChallenge(ctx, ch, valid); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("replayed challenge code err = %v", err)
	}

	clock.now = now
	ch2, _ := a.VerifyLoginChallenge(mustChallenge(t, a, userID, "owner", 0))
	if _, err := a.pool.Exec(ctx, `UPDATE users SET device_epoch = 1 WHERE id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.CompleteLoginChallenge(ctx, ch2, recovery[0]); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("epoch mismatch err = %v", err)
	}
	ch3, _ := a.VerifyLoginChallenge(mustChallenge(t, a, userID, "ghost", 0))
	if _, err := a.CompleteLoginChallenge(ctx, ch3, recovery[0]); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("username mismatch err = %v", err)
	}
	ch4, _ := a.VerifyLoginChallenge(mustChallenge(t, a, userID, "owner", 1))
	if _, err := a.pool.Exec(ctx, `UPDATE users SET disabled = TRUE WHERE id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.CompleteLoginChallenge(ctx, ch4, recovery[0]); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("disabled challenge err = %v", err)
	}
	if _, err := a.pool.Exec(ctx, `UPDATE users SET disabled = FALSE WHERE id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	ch5, _ := a.VerifyLoginChallenge(mustChallenge(t, a, userID, "owner", 1))
	if _, err := a.pool.Exec(ctx, `DELETE FROM user_authenticators WHERE user_id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.CompleteLoginChallenge(ctx, ch5, recovery[0]); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("missing authenticator err = %v", err)
	}
	ch6, _ := a.VerifyLoginChallenge(mustChallenge(t, a, uuid.New(), "ghost", 0))
	if _, err := a.CompleteLoginChallenge(ctx, ch6, recovery[0]); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("unknown user challenge err = %v", err)
	}

	a.SetAppKey(nil)
	if _, err := a.NewLoginChallenge(userID, "owner", 0); !errors.Is(err, errMissingAppKey) {
		t.Fatalf("NewLoginChallenge without key err = %v", err)
	}
	if _, err := a.VerifyLoginChallenge(challenge); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("VerifyLoginChallenge without key err = %v", err)
	}
}
