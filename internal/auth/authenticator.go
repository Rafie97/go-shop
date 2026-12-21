package auth

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var (
	ErrNoPendingLink   = errors.New("no authenticator link in progress")
	ErrNoAuthenticator = errors.New("no authenticator linked")
)

// AuthenticatorStatus describes one user's authenticator and recovery codes.
type AuthenticatorStatus struct {
	Confirmed         bool
	Pending           bool
	RecoveryRemaining int
}

// HasConfirmedAuthenticator reports whether userID has a finished
// authenticator link. A pending link does not count.
func (a *Auth) HasConfirmedAuthenticator(ctx context.Context, userID uuid.UUID) (bool, error) {
	var ok bool
	err := a.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM user_authenticators WHERE user_id = $1 AND secret IS NOT NULL)`,
		userID).Scan(&ok)
	return ok, err
}

// AuthenticatorStatus returns the authenticator state and how many unused
// recovery codes remain.
func (a *Auth) AuthenticatorStatus(ctx context.Context, userID uuid.UUID) (*AuthenticatorStatus, error) {
	var status AuthenticatorStatus
	err := a.pool.QueryRow(ctx, `
		SELECT
			EXISTS (SELECT 1 FROM user_authenticators WHERE user_id = $1 AND secret IS NOT NULL),
			EXISTS (SELECT 1 FROM user_authenticators WHERE user_id = $1 AND pending_secret IS NOT NULL)
	`, userID).Scan(&status.Confirmed, &status.Pending)
	if err != nil {
		return nil, err
	}
	err = a.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM recovery_codes WHERE user_id = $1 AND used_at IS NULL`, userID,
	).Scan(&status.RecoveryRemaining)
	if err != nil {
		return nil, err
	}
	return &status, nil
}

// BeginLinking creates a new pending authenticator secret and returns it in
// base32 so the page can show its QR code. An existing confirmed secret stays
// active until the new one is confirmed.
func (a *Auth) BeginLinking(ctx context.Context, userID uuid.UUID, now time.Time) (string, error) {
	secret, err := NewTOTPSecret()
	if err != nil {
		return "", err
	}
	encrypted, err := EncryptSecret(a.appKey, secret)
	if err != nil {
		return "", err
	}
	_, err = a.pool.Exec(ctx, `
		INSERT INTO user_authenticators (user_id, pending_secret, created_at)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id) DO UPDATE SET pending_secret = EXCLUDED.pending_secret`,
		userID, encrypted, now)
	if err != nil {
		return "", err
	}
	return secret, nil
}

// PendingSecret returns the base32 secret of a link in progress, so the
// linking page can refresh its QR code. It never returns a confirmed secret.
func (a *Auth) PendingSecret(ctx context.Context, userID uuid.UUID) (string, error) {
	var encrypted *string
	err := a.pool.QueryRow(ctx,
		`SELECT pending_secret FROM user_authenticators WHERE user_id = $1`, userID).Scan(&encrypted)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (encrypted == nil || *encrypted == "")) {
		return "", ErrNoPendingLink
	}
	if err != nil {
		return "", err
	}
	secret, err := DecryptSecret(a.appKey, *encrypted)
	if err != nil {
		return "", ErrNoPendingLink
	}
	return secret, nil
}
