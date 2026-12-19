package services

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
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
	err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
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
