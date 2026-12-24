package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/rafa/go-shop/internal/keys"
)

const (
	// RecoveryCodeCount is how many one-time recovery codes linking shows.
	RecoveryCodeCount = 8
	recoveryCodeBytes = 10 // 16 base32 characters
)

type execQuerier interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

func newRecoveryCode() (formatted, normalized string, err error) {
	raw := make([]byte, recoveryCodeBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	encoded := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
	return encoded[0:4] + "-" + encoded[4:8] + "-" + encoded[8:12] + "-" + encoded[12:16], encoded, nil
}

// NormalizeRecoveryCode returns the canonical form of a recovery code, or
// false when the input is not a recovery code (for example a 6-digit TOTP).
func NormalizeRecoveryCode(input string) (string, bool) {
	clean := strings.ToUpper(strings.NewReplacer("-", "", " ", "", "\t", "").Replace(strings.TrimSpace(input)))
	if len(clean) != recoveryCodeBytes*8/5 {
		return "", false
	}
	for _, r := range clean {
		if !((r >= 'A' && r <= 'Z') || (r >= '2' && r <= '7')) {
			return "", false
		}
	}
	return clean, true
}

func (a *Auth) recoveryHash(userID uuid.UUID, normalized string) string {
	m := hmac.New(sha256.New, keys.DeriveKey(a.appKey, keys.PurposeRecoveryCode))
	m.Write([]byte(userID.String()))
	m.Write([]byte("|"))
	m.Write([]byte(normalized))
	return hex.EncodeToString(m.Sum(nil))
}

func (a *Auth) insertRecoveryCodes(ctx context.Context, q execQuerier, userID uuid.UUID, now time.Time) ([]string, error) {
	codes := make([]string, 0, RecoveryCodeCount)
	seen := make(map[string]bool, RecoveryCodeCount)
	for len(codes) < RecoveryCodeCount {
		formatted, normalized, err := newRecoveryCode()
		if err != nil {
			return nil, err
		}
		if seen[normalized] {
			continue
		}
		seen[normalized] = true
		if _, err := q.Exec(ctx,
			`INSERT INTO recovery_codes (user_id, code_hash, created_at) VALUES ($1, $2, $3)`,
			userID, a.recoveryHash(userID, normalized), now); err != nil {
			return nil, err
		}
		codes = append(codes, formatted)
	}
	return codes, nil
}

// ConfirmLinking checks the first authenticator code against the pending
// secret. On success the pending secret becomes the confirmed one, its step
// is marked used, and a fresh set of recovery codes is returned (shown once).
func (a *Auth) ConfirmLinking(ctx context.Context, userID uuid.UUID, code string, now time.Time) ([]string, error) {
	if len(a.appKey) == 0 {
		return nil, errMissingAppKey
	}
	if a.codeLocked(userID, now) {
		return nil, ErrCodeLocked
	}
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var pending *string
	err = tx.QueryRow(ctx,
		`SELECT pending_secret FROM user_authenticators WHERE user_id = $1 FOR UPDATE`, userID,
	).Scan(&pending)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (pending == nil || *pending == "")) {
		return nil, ErrNoPendingLink
	}
	if err != nil {
		return nil, err
	}
	plain, err := DecryptSecret(a.appKey, *pending)
	if err != nil {
		return nil, ErrNoPendingLink
	}
	secret, err := DecodeTOTPSecret(plain)
	if err != nil {
		return nil, ErrNoPendingLink
	}
	step, ok := VerifyTOTP(secret, code, now, 0)
	if !ok {
		return nil, a.codeFailed(ctx, userID, now)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE user_authenticators
		SET secret = $2, pending_secret = NULL, last_step = $3, confirmed_at = $4
		WHERE user_id = $1`, userID, *pending, step, now); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM recovery_codes WHERE user_id = $1`, userID); err != nil {
		return nil, err
	}
	codes, err := a.insertRecoveryCodes(ctx, tx, userID, now)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	a.codeSucceeded(userID)
	return codes, nil
}

// RegenerateRecoveryCodes replaces the user's recovery codes. The old ones
// stop working immediately.
func (a *Auth) RegenerateRecoveryCodes(ctx context.Context, userID uuid.UUID, now time.Time) ([]string, error) {
	if len(a.appKey) == 0 {
		return nil, errMissingAppKey
	}
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var confirmed bool
	if err := tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM user_authenticators WHERE user_id = $1 AND secret IS NOT NULL)`, userID,
	).Scan(&confirmed); err != nil {
		return nil, err
	}
	if !confirmed {
		return nil, ErrNoAuthenticator
	}
	if _, err := tx.Exec(ctx, `DELETE FROM recovery_codes WHERE user_id = $1`, userID); err != nil {
		return nil, err
	}
	codes, err := a.insertRecoveryCodes(ctx, tx, userID, now)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return codes, nil
}
