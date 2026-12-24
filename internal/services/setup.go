package services

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/auth"
)

type SetupService struct {
	pool *pgxpool.Pool
	code string
}

func NewSetupService(pool *pgxpool.Pool) *SetupService {
	return &SetupService{pool: pool, code: generateSetupCode()}
}

// Code returns the one-time setup code that is printed in the server log at
// startup. It is only accepted while no admin account exists.
func (s *SetupService) Code() string {
	return s.code
}

// VerifyCode compares a submitted setup code with the generated one in
// constant time. Input is trimmed and lower-cased so the log code can be
// typed in either case.
func (s *SetupService) VerifyCode(input string) bool {
	input = strings.ToLower(strings.TrimSpace(input))
	if len(input) != len(s.code) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(input), []byte(s.code)) == 1
}

func generateSetupCode() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "unavailable"
	}
	return hex.EncodeToString(b)
}

func (s *SetupService) IsComplete(ctx context.Context) (bool, error) {
	var count int
	err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE is_owner`).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// EnsureOwner promotes the oldest enabled admin to owner when the store has
// no owner yet. It returns the promoted username, or "" when an owner already
// exists. The server calls it at startup, before it listens, so an upgraded
// store always has exactly one owner and nobody is locked out.
func (s *SetupService) EnsureOwner(ctx context.Context) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-staff'))`); err != nil {
		return "", err
	}

	var hasOwner bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE is_owner)`).Scan(&hasOwner); err != nil {
		return "", err
	}
	if hasOwner {
		return "", nil
	}

	var id uuid.UUID
	var username string
	err = tx.QueryRow(ctx, `
		SELECT u.id, u.username
		FROM users u
		JOIN roles r ON r.id = u.role_id
		WHERE (r.id = $1 OR r.name = $2) AND NOT u.disabled
		ORDER BY u.created_at ASC, u.id ASC
		LIMIT 1
		FOR UPDATE OF u
	`, auth.RoleAdminID, auth.RoleAdmin).Scan(&id, &username)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}

	if _, err := tx.Exec(ctx, `UPDATE users SET is_owner = TRUE, updated_at = NOW() WHERE id = $1`, id); err != nil {
		return "", err
	}
	if err := recordActivity(ctx, tx, ActivityEntryInput{
		ActorUsername: "system",
		Action:        ActivityOwnerPromote,
		Target:        username,
		NewValue:      "owner",
	}); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return username, nil
}

func (s *SetupService) GetStatus(ctx context.Context) (map[string]interface{}, error) {
	isComplete, err := s.IsComplete(ctx)
	if err != nil {
		return nil, err
	}

	return map[string]interface{}{
		"setup_complete": isComplete,
	}, nil
}
