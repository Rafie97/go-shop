package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/rafa/go-shop/internal/keys"
)

// OwnerResetLifetime is how long a reset-owner link works.
const OwnerResetLifetime = time.Hour

var ErrResetInvalid = errors.New("reset link is invalid or has expired")

func (a *Auth) resetHash(token string) string {
	m := hmac.New(sha256.New, keys.DeriveKey(a.appKey, keys.PurposeOwnerReset))
	m.Write([]byte("owner-reset|"))
	m.Write([]byte(token))
	return hex.EncodeToString(m.Sum(nil))
}

// CreateOwnerReset makes a one-time reset link token for the owner. Earlier
// unused links stop working.
func (a *Auth) CreateOwnerReset(ctx context.Context, now time.Time) (token, username string, expiresAt time.Time, err error) {
	if len(a.appKey) == 0 {
		return "", "", time.Time{}, errMissingAppKey
	}
	var userID uuid.UUID
	err = a.pool.QueryRow(ctx, `SELECT id, username FROM users WHERE is_owner AND NOT disabled`).Scan(&userID, &username)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", time.Time{}, ErrUserNotFound
	}
	if err != nil {
		return "", "", time.Time{}, err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", time.Time{}, err
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	expiresAt = now.Add(OwnerResetLifetime)

	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return "", "", time.Time{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM owner_resets WHERE user_id = $1 AND used_at IS NULL`, userID); err != nil {
		return "", "", time.Time{}, err
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO owner_resets (user_id, token_hash, expires_at, created_at) VALUES ($1, $2, $3, $4)`,
		userID, a.resetHash(token), expiresAt, now); err != nil {
		return "", "", time.Time{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", "", time.Time{}, err
	}
	return token, username, expiresAt, nil
}

// ResetOwner uses a reset link: it sets a new password, removes the old
// authenticator and recovery codes, ends every session, bumps device_epoch
// (invalidating device cookies) and marks the link used. It returns a fresh
// session so the owner can go straight on to link a new app.
func (a *Auth) ResetOwner(ctx context.Context, token, newPassword string, now time.Time) (*SessionData, error) {
	if len(a.appKey) == 0 {
		return nil, errMissingAppKey
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, ErrResetInvalid
	}
	tokenHash := a.resetHash(token)

	var usable bool
	if err := a.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM owner_resets r
			JOIN users u ON u.id = r.user_id
			WHERE r.token_hash = $1 AND r.used_at IS NULL AND r.expires_at > $2
			  AND u.is_owner AND NOT u.disabled
		)`, tokenHash, now).Scan(&usable); err != nil {
		return nil, err
	}
	if !usable {
		return nil, ErrResetInvalid
	}

	check, err := a.LoginGuard.AcquirePasswordCheck(ctx)
	if err != nil {
		return nil, err
	}
	defer check.Release()

	hash, err := HashPassword(newPassword)
	if err != nil {
		return nil, err
	}

	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var resetID, userID uuid.UUID
	var expiresAt time.Time
	var usedAt sql.NullTime
	err = tx.QueryRow(ctx,
		`SELECT id, user_id, expires_at, used_at FROM owner_resets WHERE token_hash = $1 FOR UPDATE`,
		tokenHash,
	).Scan(&resetID, &userID, &expiresAt, &usedAt)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (usedAt.Valid || !expiresAt.After(now))) {
		return nil, ErrResetInvalid
	}
	if err != nil {
		return nil, err
	}

	var epoch int
	err = tx.QueryRow(ctx, `
		UPDATE users SET password_hash = $2, device_epoch = device_epoch + 1, updated_at = $3
		WHERE id = $1 AND is_owner AND NOT disabled
		RETURNING device_epoch`, userID, hash, now).Scan(&epoch)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrResetInvalid
	}
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE owner_resets SET used_at = $2 WHERE id = $1`, resetID, now); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, userID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM user_authenticators WHERE user_id = $1`, userID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM recovery_codes WHERE user_id = $1`, userID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	session, err := a.Sessions.CreateIfUnchanged(ctx, userID, epoch)
	if err != nil {
		return nil, err
	}
	session.DeviceEpoch = epoch
	return session, nil
}
