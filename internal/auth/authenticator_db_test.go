package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/testdb"
)

type testClock struct{ now time.Time }

func (c *testClock) Now() time.Time { return c.now }

func newAuthWithOwner(t *testing.T) (*Auth, context.Context, uuid.UUID, []byte, *testClock) {
	t.Helper()
	pool := testdb.New(t)
	a := New(pool, time.Hour)
	// Wrong-code tests should not wait out real login delays.
	a.LoginGuard = NewLoginGuard(4, 3, 5, time.Millisecond, 2*time.Millisecond)
	key := []byte("0123456789abcdef0123456789abcdef")
	a.SetAppKey(key)
	clock := &testClock{now: time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)}
	a.now = clock.Now
	ctx := context.Background()
	if err := a.CreateFirstAdmin(ctx, RegisterInput{Username: "owner", Password: "password123", Name: "Owner"}); err != nil {
		t.Fatal(err)
	}
	var userID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE username = 'owner'`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	return a, ctx, userID, key, clock
}

func linkTestAuthenticator(t *testing.T, a *Auth, ctx context.Context, userID uuid.UUID, at time.Time) (string, []string) {
	t.Helper()
	secret, err := a.BeginLinking(ctx, userID, at)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := DecodeTOTPSecret(secret)
	if err != nil {
		t.Fatal(err)
	}
	codes, err := a.ConfirmLinking(ctx, userID, TOTPCodeAt(raw, at), at)
	if err != nil {
		t.Fatal(err)
	}
	return secret, codes
}

func TestLinkingLifecycle(t *testing.T) {
	a, ctx, userID, key, clock := newAuthWithOwner(t)
	now := clock.now
	pool := a.pool

	status, err := a.AuthenticatorStatus(ctx, userID)
	if err != nil || status.Confirmed || status.Pending || status.RecoveryRemaining != 0 {
		t.Fatalf("initial status = %+v err=%v", status, err)
	}
	if ok, err := a.HasConfirmedAuthenticator(ctx, userID); err != nil || ok {
		t.Fatalf("HasConfirmedAuthenticator = %v, %v; want false", ok, err)
	}
	if _, err := a.ConfirmLinking(ctx, userID, "123456", now); !errors.Is(err, ErrNoPendingLink) {
		t.Fatalf("confirm without pending err = %v, want ErrNoPendingLink", err)
	}
	if _, err := a.PendingSecret(ctx, userID); !errors.Is(err, ErrNoPendingLink) {
		t.Fatalf("pending secret without link err = %v, want ErrNoPendingLink", err)
	}
	if _, err := a.RegenerateRecoveryCodes(ctx, userID, now); !errors.Is(err, ErrNoAuthenticator) {
		t.Fatalf("regenerate without auth err = %v, want ErrNoAuthenticator", err)
	}

	secret, err := a.BeginLinking(ctx, userID, now)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := DecodeTOTPSecret(secret)
	if pending, err := a.PendingSecret(ctx, userID); err != nil || pending != secret {
		t.Fatalf("PendingSecret = %q, %v; want %q", pending, err, secret)
	}
	status, _ = a.AuthenticatorStatus(ctx, userID)
	if status.Confirmed || !status.Pending || status.RecoveryRemaining != 0 {
		t.Fatalf("pending status = %+v", status)
	}
	var storedSecret, storedPending *string
	if err := pool.QueryRow(ctx,
		`SELECT secret, pending_secret FROM user_authenticators WHERE user_id = $1`, userID,
	).Scan(&storedSecret, &storedPending); err != nil {
		t.Fatal(err)
	}
	if storedSecret != nil {
		t.Fatalf("secret set before confirmation: %q", *storedSecret)
	}
	if storedPending == nil || *storedPending == secret || *storedPending == "" {
		t.Fatalf("pending secret not encrypted: %v", storedPending)
	}
	if plain, err := DecryptSecret(key, *storedPending); err != nil || plain != secret {
		t.Fatalf("pending secret decryption = %q, %v", plain, err)
	}

	if _, err := a.ConfirmLinking(ctx, userID, "000000", now); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("confirm wrong code err = %v, want ErrInvalidCode", err)
	}
	codes, err := a.ConfirmLinking(ctx, userID, TOTPCodeAt(raw, now), now)
	if err != nil || len(codes) != RecoveryCodeCount {
		t.Fatalf("confirm linking = %d codes, %v", len(codes), err)
	}
	seen := map[string]bool{}
	for _, code := range codes {
		if len(code) != 19 || strings.Count(code, "-") != 3 {
			t.Fatalf("recovery code format = %q", code)
		}
		if seen[code] {
			t.Fatalf("duplicate recovery code %q", code)
		}
		seen[code] = true
	}
	status, _ = a.AuthenticatorStatus(ctx, userID)
	if !status.Confirmed || status.Pending || status.RecoveryRemaining != RecoveryCodeCount {
		t.Fatalf("confirmed status = %+v", status)
	}
	if _, err := a.PendingSecret(ctx, userID); !errors.Is(err, ErrNoPendingLink) {
		t.Fatalf("pending secret after confirm err = %v, want ErrNoPendingLink", err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT secret, pending_secret FROM user_authenticators WHERE user_id = $1`, userID,
	).Scan(&storedSecret, &storedPending); err != nil {
		t.Fatal(err)
	}
	if storedSecret == nil || *storedSecret == secret || storedPending != nil {
		t.Fatalf("confirmed secret stored wrong: secret=%v pending=%v", storedSecret, storedPending)
	}

	// The code that finished linking is used up.
	if err := a.VerifySecondFactor(ctx, userID, TOTPCodeAt(raw, now), now); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("linking code reuse err = %v, want ErrInvalidCode", err)
	}
	// The next step (one step of drift) works, once.
	next := TOTPCodeAt(raw, now.Add(30*time.Second))
	if err := a.VerifySecondFactor(ctx, userID, next, now); err != nil {
		t.Fatalf("next code: %v", err)
	}
	if err := a.VerifySecondFactor(ctx, userID, next, now); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("next code replay err = %v", err)
	}
}
