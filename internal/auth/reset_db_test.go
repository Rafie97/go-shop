package auth

import (
	"errors"
	"testing"
)

func TestCreateOwnerResetStoresHashAndInvalidatesOldLinks(t *testing.T) {
	a, ctx, userID, _, clock := newAuthWithOwner(t)
	now := clock.now

	token1, username, expires, err := a.CreateOwnerReset(ctx, now)
	if err != nil || username != "owner" || len(token1) < 20 || !expires.Equal(now.Add(OwnerResetLifetime)) {
		t.Fatalf("CreateOwnerReset = %q %q %v %v", token1, username, expires, err)
	}
	var stored string
	if err := a.pool.QueryRow(ctx,
		`SELECT token_hash FROM owner_resets WHERE user_id = $1 AND used_at IS NULL`, userID,
	).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == token1 || stored != a.resetHash(token1) {
		t.Fatalf("token was not stored as its hash: %q", stored)
	}

	token2, _, _, err := a.CreateOwnerReset(ctx, now)
	if err != nil || token2 == token1 {
		t.Fatalf("second CreateOwnerReset = %q, %v", token2, err)
	}
	if _, err := a.ResetOwner(ctx, token1, "newpassword1", now); !errors.Is(err, ErrResetInvalid) {
		t.Fatalf("old reset link err = %v, want ErrResetInvalid", err)
	}
	if _, err := a.ResetOwner(ctx, "   ", "newpassword1", now); !errors.Is(err, ErrResetInvalid) {
		t.Fatalf("blank token err = %v, want ErrResetInvalid", err)
	}

	if _, err := a.pool.Exec(ctx, `UPDATE users SET is_owner = FALSE`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ResetOwner(ctx, token2, "newpassword1", now); !errors.Is(err, ErrResetInvalid) {
		t.Fatalf("non-owner reset err = %v, want ErrResetInvalid", err)
	}
	if _, _, _, err := a.CreateOwnerReset(ctx, now); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("CreateOwnerReset without owner err = %v, want ErrUserNotFound", err)
	}

	a.SetAppKey(nil)
	if _, _, _, err := a.CreateOwnerReset(ctx, now); !errors.Is(err, errMissingAppKey) {
		t.Fatalf("CreateOwnerReset without key err = %v", err)
	}
	if _, err := a.ResetOwner(ctx, token2, "newpassword1", now); !errors.Is(err, errMissingAppKey) {
		t.Fatalf("ResetOwner without key err = %v", err)
	}
}
