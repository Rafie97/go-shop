package auth

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func countPasswordHashes(t *testing.T) *atomic.Int64 {
	t.Helper()
	var calls atomic.Int64
	orig := bcryptHash
	bcryptHash = func(password string) ([]byte, error) {
		calls.Add(1)
		return orig(password)
	}
	t.Cleanup(func() { bcryptHash = orig })
	return &calls
}

func TestResetOwnerChecksTokenBeforeHashing(t *testing.T) {
	a, ctx, userID, _, clock := newAuthWithOwner(t)
	now := clock.now
	calls := countPasswordHashes(t)

	if _, err := a.ResetOwner(ctx, "not-a-real-token", "newpassword1", now); !errors.Is(err, ErrResetInvalid) {
		t.Fatalf("invalid token err = %v, want ErrResetInvalid", err)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("invalid token ran %d password hashes, want 0", n)
	}

	token, _, _, err := a.CreateOwnerReset(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.pool.Exec(ctx,
		`UPDATE owner_resets SET expires_at = $2 WHERE token_hash = $1`,
		a.resetHash(token), now.Add(-time.Second),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ResetOwner(ctx, token, "newpassword1", now); !errors.Is(err, ErrResetInvalid) {
		t.Fatalf("expired token err = %v, want ErrResetInvalid", err)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("expired token ran %d password hashes, want 0", n)
	}

	token, _, _, err = a.CreateOwnerReset(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.ResetOwner(ctx, token, "newpassword1", now); err != nil {
		t.Fatalf("valid reset: %v", err)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("valid reset ran %d password hashes, want 1", n)
	}
	if _, err := a.ResetOwner(ctx, token, "anotherpass1", now); !errors.Is(err, ErrResetInvalid) {
		t.Fatalf("used token err = %v, want ErrResetInvalid", err)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("used token ran %d password hashes, want 1 total", n)
	}

	token, _, _, err = a.CreateOwnerReset(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.pool.Exec(ctx, `UPDATE users SET disabled = TRUE WHERE id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ResetOwner(ctx, token, "newpassword1", now); !errors.Is(err, ErrResetInvalid) {
		t.Fatalf("disabled owner token err = %v, want ErrResetInvalid", err)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("disabled owner token ran %d password hashes, want 1 total", n)
	}
	if _, err := a.pool.Exec(ctx, `UPDATE users SET disabled = FALSE WHERE id = $1`, userID); err != nil {
		t.Fatal(err)
	}

	token, _, _, err = a.CreateOwnerReset(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.pool.Exec(ctx, `UPDATE users SET is_owner = FALSE WHERE id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ResetOwner(ctx, token, "newpassword1", now); !errors.Is(err, ErrResetInvalid) {
		t.Fatalf("non-owner token err = %v, want ErrResetInvalid", err)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("non-owner token ran %d password hashes, want 1 total", n)
	}
}

func TestResetOwnerSharesLoginPasswordCheckCap(t *testing.T) {
	a, ctx, _, _, clock := newAuthWithOwner(t)
	now := clock.now
	a.LoginGuard = NewLoginGuard(2, 5, 10, 0, 0)
	a.LoginGuard.SetMaxWait(50 * time.Millisecond)
	calls := countPasswordHashes(t)

	token, _, _, err := a.CreateOwnerReset(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	held, err := a.LoginGuard.Acquire(ctx, "someone", "198.51.100.7")
	if err != nil {
		t.Fatal(err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			held.Release(true)
		}
	}
	defer release()

	if _, err := a.ResetOwner(ctx, token, "newpassword1", now); !errors.Is(err, ErrLoginTimeout) {
		t.Fatalf("ResetOwner with held shared slot err = %v, want ErrLoginTimeout", err)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("ResetOwner ran %d password hashes while the shared slot was held, want 0", n)
	}

	release()
	session, err := a.ResetOwner(ctx, token, "newpassword1", now)
	if err != nil {
		t.Fatalf("ResetOwner after slot release: %v", err)
	}
	if session == nil {
		t.Fatal("ResetOwner returned no session")
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("ResetOwner ran %d password hashes, want 1", n)
	}
}

type precheckMutationCase struct {
	name string
	sql  string
	args func(tokenHash string, userID uuid.UUID, now time.Time) []any
}

func TestResetOwnerRechecksTokenAfterPrecheck(t *testing.T) {
	runPrecheckMutationCases(t, []precheckMutationCase{
		{
			name: "used after precheck",
			sql:  `UPDATE owner_resets SET used_at = $3 WHERE token_hash = $1 AND user_id = $2`,
			args: func(tokenHash string, userID uuid.UUID, now time.Time) []any { return []any{tokenHash, userID, now} },
		},
		{
			name: "expired after precheck",
			sql:  `UPDATE owner_resets SET expires_at = $3 WHERE token_hash = $1 AND user_id = $2`,
			args: func(tokenHash string, userID uuid.UUID, now time.Time) []any {
				return []any{tokenHash, userID, now.Add(-time.Second)}
			},
		},
		{
			name: "deleted after precheck",
			sql:  `DELETE FROM owner_resets WHERE token_hash = $1 AND user_id = $2`,
			args: func(tokenHash string, userID uuid.UUID, now time.Time) []any { return []any{tokenHash, userID} },
		},
	})
}

func TestResetOwnerRechecksOwnerAfterPrecheck(t *testing.T) {
	runPrecheckMutationCases(t, []precheckMutationCase{
		{
			name: "disabled after precheck",
			sql:  `UPDATE users SET disabled = TRUE WHERE id = $1`,
			args: func(tokenHash string, userID uuid.UUID, now time.Time) []any { return []any{userID} },
		},
		{
			name: "demoted after precheck",
			sql:  `UPDATE users SET is_owner = FALSE WHERE id = $1`,
			args: func(tokenHash string, userID uuid.UUID, now time.Time) []any { return []any{userID} },
		},
	})
}

func runPrecheckMutationCases(t *testing.T, tests []precheckMutationCase) {
	t.Helper()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a, ctx, userID, _, clock := newAuthWithOwner(t)
			now := clock.now
			a.LoginGuard = NewLoginGuard(2, 5, 10, 0, 0)
			token, _, _, err := a.CreateOwnerReset(ctx, now)
			if err != nil {
				t.Fatal(err)
			}
			tokenHash := a.resetHash(token)
			var before string
			if err := a.pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, userID).Scan(&before); err != nil {
				t.Fatal(err)
			}

			orig := bcryptHash
			mutated := false
			var mutationErr error
			bcryptHash = func(password string) ([]byte, error) {
				if !mutated {
					mutated = true
					_, mutationErr = a.pool.Exec(ctx, tc.sql, tc.args(tokenHash, userID, now)...)
				}
				return orig(password)
			}
			t.Cleanup(func() { bcryptHash = orig })

			_, err = a.ResetOwner(ctx, token, "newpassword1", now)
			if !mutated {
				t.Fatal("password hash seam was not reached; test did not exercise the post-precheck window")
			}
			if mutationErr != nil {
				t.Fatalf("mutation after precheck: %v", mutationErr)
			}
			if !errors.Is(err, ErrResetInvalid) {
				t.Fatalf("ResetOwner err = %v, want ErrResetInvalid", err)
			}
			var after string
			if err := a.pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, userID).Scan(&after); err != nil {
				t.Fatal(err)
			}
			if after != before {
				t.Fatal("password changed despite the token or owner becoming invalid")
			}
			check, err := a.LoginGuard.AcquirePasswordCheck(ctx)
			if err != nil {
				t.Fatalf("password-check slot was not returned after rejection: %v", err)
			}
			check.Release()
		})
	}
}

func TestResetOwnerReleasesPasswordSlotOnErrorAndCancel(t *testing.T) {
	t.Run("hash error", func(t *testing.T) {
		a, ctx, _, _, clock := newAuthWithOwner(t)
		now := clock.now
		a.LoginGuard = NewLoginGuard(2, 5, 10, 0, 0)
		token, _, _, err := a.CreateOwnerReset(ctx, now)
		if err != nil {
			t.Fatal(err)
		}

		orig := bcryptHash
		hashErr := errors.New("hash failed")
		bcryptHash = func(string) ([]byte, error) { return nil, hashErr }
		t.Cleanup(func() { bcryptHash = orig })

		if _, err := a.ResetOwner(ctx, token, "newpassword1", now); !errors.Is(err, hashErr) {
			t.Fatalf("ResetOwner err = %v, want hash error", err)
		}
		check, err := a.LoginGuard.AcquirePasswordCheck(ctx)
		if err != nil {
			t.Fatalf("password-check slot was not returned after hash error: %v", err)
		}
		check.Release()

		bcryptHash = orig
		session, err := a.ResetOwner(ctx, token, "newpassword1", now)
		if err != nil {
			t.Fatalf("retry after hash error: %v", err)
		}
		if session == nil {
			t.Fatal("reset after hash error returned no session")
		}
	})

	t.Run("cancel during hash", func(t *testing.T) {
		a, ctx, _, _, clock := newAuthWithOwner(t)
		now := clock.now
		a.LoginGuard = NewLoginGuard(2, 5, 10, 0, 0)
		token, _, _, err := a.CreateOwnerReset(ctx, now)
		if err != nil {
			t.Fatal(err)
		}

		cancelCtx, cancel := context.WithCancel(ctx)
		orig := bcryptHash
		cancelled := false
		bcryptHash = func(password string) ([]byte, error) {
			if !cancelled {
				cancelled = true
				cancel()
			}
			return orig(password)
		}
		t.Cleanup(func() { bcryptHash = orig })

		if _, err := a.ResetOwner(cancelCtx, token, "newpassword1", now); !errors.Is(err, context.Canceled) {
			t.Fatalf("ResetOwner err = %v, want context.Canceled", err)
		}
		if !cancelled {
			t.Fatal("password hash seam was not reached; test did not exercise cancellation while holding the slot")
		}
		check, err := a.LoginGuard.AcquirePasswordCheck(ctx)
		if err != nil {
			t.Fatalf("password-check slot was not returned after cancellation: %v", err)
		}
		check.Release()

		bcryptHash = orig
		session, err := a.ResetOwner(ctx, token, "newpassword1", now)
		if err != nil {
			t.Fatalf("retry after cancellation: %v", err)
		}
		if session == nil {
			t.Fatal("reset after cancellation returned no session")
		}
	})
}
