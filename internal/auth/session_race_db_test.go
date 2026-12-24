package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
)

type issueCheckpoint struct {
	called bool
	err    error
}

func interceptSessionIssue(t *testing.T, mutate func(context.Context) error) *issueCheckpoint {
	t.Helper()
	orig := beforeSessionIssue
	cp := &issueCheckpoint{}
	beforeSessionIssue = func(ctx context.Context) {
		if cp.called {
			return
		}
		cp.called = true
		cp.err = mutate(ctx)
	}
	t.Cleanup(func() { beforeSessionIssue = orig })
	return cp
}

func commitCredentialChange(ctx context.Context, a *Auth, userID uuid.UUID, disable bool) error {
	hash, err := HashPassword("changedpass1")
	if err != nil {
		return err
	}
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if disable {
		if _, err := tx.Exec(ctx,
			`UPDATE users SET disabled = TRUE, device_epoch = device_epoch + 1 WHERE id = $1`, userID); err != nil {
			return err
		}
	} else {
		if _, err := tx.Exec(ctx,
			`UPDATE users SET password_hash = $2, device_epoch = device_epoch + 1 WHERE id = $1`, userID, hash); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func countUserSessions(t *testing.T, a *Auth, ctx context.Context, userID uuid.UUID) int {
	t.Helper()
	var n int
	if err := a.pool.QueryRow(ctx, `SELECT COUNT(*) FROM sessions WHERE user_id = $1`, userID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestLoginRejectsCredentialChangeBeforeSessionIssue(t *testing.T) {
	for _, tc := range []struct {
		name    string
		disable bool
	}{
		{"password reset", false},
		{"account disabled", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, ctx, userID, _, _ := newAuthWithOwner(t)
			cp := interceptSessionIssue(t, func(ctx context.Context) error {
				return commitCredentialChange(ctx, a, userID, tc.disable)
			})

			session, err := a.Login(ctx, LoginInput{Username: "owner", Password: "password123"})
			if !cp.called {
				t.Fatal("session issue hook was not reached")
			}
			if cp.err != nil {
				t.Fatalf("credential change before session issue: %v", cp.err)
			}
			if err == nil || session != nil {
				t.Fatalf("Login issued a session after %s", tc.name)
			}
			if !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("Login err = %v, want ErrInvalidCredentials", err)
			}
			if n := countUserSessions(t, a, ctx, userID); n != 0 {
				t.Fatalf("Login left %d session rows after %s, want 0", n, tc.name)
			}
		})
	}
}

func TestCompleteLoginChallengeRejectsCredentialChangeBeforeSessionIssue(t *testing.T) {
	for _, tc := range []struct {
		name    string
		disable bool
	}{
		{"password reset", false},
		{"account disabled", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, ctx, userID, _, clock := newAuthWithOwner(t)
			now := clock.now
			_, recovery := linkTestAuthenticator(t, a, ctx, userID, now)
			ch, err := a.VerifyLoginChallenge(mustChallenge(t, a, userID, "owner", 0))
			if err != nil {
				t.Fatal(err)
			}
			cp := interceptSessionIssue(t, func(ctx context.Context) error {
				return commitCredentialChange(ctx, a, userID, tc.disable)
			})

			session, err := a.CompleteLoginChallenge(ctx, ch, recovery[0])
			if !cp.called {
				t.Fatal("session issue hook was not reached")
			}
			if cp.err != nil {
				t.Fatalf("credential change before session issue: %v", cp.err)
			}
			if err == nil || session != nil {
				t.Fatalf("CompleteLoginChallenge issued a session after %s", tc.name)
			}
			if !errors.Is(err, ErrChallengeInvalid) {
				t.Fatalf("CompleteLoginChallenge err = %v, want ErrChallengeInvalid", err)
			}
			if n := countUserSessions(t, a, ctx, userID); n != 0 {
				t.Fatalf("CompleteLoginChallenge left %d session rows after %s, want 0", n, tc.name)
			}
		})
	}
}

func TestResetOwnerRejectsCredentialChangeBeforeSessionIssue(t *testing.T) {
	for _, tc := range []struct {
		name    string
		disable bool
	}{
		{"password change after reset commit", false},
		{"account disabled after reset commit", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, ctx, userID, _, clock := newAuthWithOwner(t)
			now := clock.now
			token, _, _, err := a.CreateOwnerReset(ctx, now)
			if err != nil {
				t.Fatal(err)
			}
			cp := interceptSessionIssue(t, func(ctx context.Context) error {
				return commitCredentialChange(ctx, a, userID, tc.disable)
			})

			session, err := a.ResetOwner(ctx, token, "newpassword1", now)
			if !cp.called {
				t.Fatal("session issue hook was not reached")
			}
			if cp.err != nil {
				t.Fatalf("credential change before session issue: %v", cp.err)
			}
			if err == nil || session != nil {
				t.Fatalf("ResetOwner issued a session after %s", tc.name)
			}
			if !errors.Is(err, ErrSessionStale) {
				t.Fatalf("ResetOwner err = %v, want ErrSessionStale", err)
			}
			if n := countUserSessions(t, a, ctx, userID); n != 0 {
				t.Fatalf("ResetOwner left %d session rows after %s, want 0", n, tc.name)
			}
		})
	}
}
