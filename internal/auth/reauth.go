package auth

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ErrReauthFailed is returned when the password or the code is wrong. It
// deliberately does not say which one.
var ErrReauthFailed = errors.New("wrong password or code")

// VerifyReauth is the shared "confirm it's you" check: the signed-in user's
// password, and a valid authenticator (or recovery) code when one is linked.
// Wrong attempts wait in the same throttle as login; a known device uses the
// device lane, so guesses from elsewhere cannot delay it.
func (a *Auth) VerifyReauth(ctx context.Context, r *http.Request, userID uuid.UUID, username, password, code, ipKey string) error {
	attempt, err := a.acquireAttempt(ctx, r, username, ipKey)
	if err != nil {
		return err
	}
	success := false
	defer func() { attempt.Release(success) }()

	var hash string
	var disabled bool
	err = a.pool.QueryRow(ctx,
		`SELECT password_hash, disabled FROM users WHERE id = $1 AND username = $2`, userID, username,
	).Scan(&hash, &disabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrReauthFailed
	}
	if err != nil {
		return err
	}
	if disabled || !CheckPassword(password, hash) {
		return ErrReauthFailed
	}
	has, err := a.HasConfirmedAuthenticator(ctx, userID)
	if err != nil {
		return err
	}
	if has {
		if err := a.VerifySecondFactor(ctx, userID, code, a.currentTime()); err != nil {
			if errors.Is(err, ErrInvalidCode) {
				return ErrReauthFailed
			}
			return err
		}
	}
	success = true
	return nil
}

// acquireAttempt picks the login throttle lane for username: the reserved
// device lane when the request carries a valid device cookie, else the shared
// account lane.
func (a *Auth) acquireAttempt(ctx context.Context, r *http.Request, username, ipKey string) (*LoginAttempt, error) {
	if device, known := a.KnownDevice(ctx, r, username); known {
		return a.LoginGuard.AcquireDevice(ctx, device.DeviceID, username)
	}
	return a.LoginGuard.Acquire(ctx, username, ipKey)
}
