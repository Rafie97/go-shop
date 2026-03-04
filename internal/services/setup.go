package services

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

type SetupService struct {
	pool *pgxpool.Pool
}

func NewSetupService(pool *pgxpool.Pool) *SetupService {
	return &SetupService{pool: pool}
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
