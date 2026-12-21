package auth

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// VerifySecondFactor accepts either a TOTP code (once per time step, one step
// of clock drift allowed) or an unused recovery code (once). A confirmed
// authenticator is required; unknown accounts simply fail.
func (a *Auth) VerifySecondFactor(ctx context.Context, userID uuid.UUID, code string, now time.Time) error {
	if len(a.appKey) == 0 {
		return ErrInvalidCode
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return ErrInvalidCode
	}
	if isTOTPFormat(code) {
		var encrypted string
		var lastStep int64
		err := a.pool.QueryRow(ctx,
			`SELECT secret, last_step FROM user_authenticators WHERE user_id = $1 AND secret IS NOT NULL`,
			userID).Scan(&encrypted, &lastStep)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalidCode
		}
		if err != nil {
			return err
		}
		plain, err := DecryptSecret(a.appKey, encrypted)
		if err != nil {
			return ErrInvalidCode
		}
		secret, err := DecodeTOTPSecret(plain)
		if err != nil {
			return ErrInvalidCode
		}
		step, ok := VerifyTOTP(secret, code, now, lastStep)
		if !ok {
			return ErrInvalidCode
		}
		// Only one of two requests with the same step can advance it.
		tag, err := a.pool.Exec(ctx,
			`UPDATE user_authenticators SET last_step = $2 WHERE user_id = $1 AND last_step < $2`,
			userID, step)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrInvalidCode
		}
		return nil
	}

	normalized, ok := NormalizeRecoveryCode(code)
	if !ok {
		return ErrInvalidCode
	}
	tag, err := a.pool.Exec(ctx,
		`UPDATE recovery_codes SET used_at = $3 WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL`,
		userID, a.recoveryHash(userID, normalized), now)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrInvalidCode
	}
	return nil
}

func isTOTPFormat(code string) bool {
	if len(code) != TOTPDigits {
		return false
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
