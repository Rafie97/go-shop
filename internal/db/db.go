package db

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

func Connect(databaseURL string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parsing database URL: %w", err)
	}

	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		return nil, fmt.Errorf("creating connection pool: %w", err)
	}

	if err := pool.Ping(context.Background()); err != nil {
		return nil, fmt.Errorf("pinging database: %w", err)
	}

	return pool, nil
}

func Migrate(pool *pgxpool.Pool) error {
	return runMigrationStatements(pool)
}

func runMigrationStatements(pool *pgxpool.Pool) error {
	// Inline essential schema for when embed doesn't work
	statements := []string{
		`CREATE TABLE IF NOT EXISTS items (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			barcode VARCHAR(255) UNIQUE,
			name VARCHAR(255) NOT NULL,
			category VARCHAR(255),
			image_link TEXT,
			price DECIMAL(10, 2) NOT NULL DEFAULT 0,
			promo BOOLEAN NOT NULL DEFAULT FALSE,
			stock INTEGER NOT NULL DEFAULT 0,
			location_id UUID,
			is_recipe BOOLEAN NOT NULL DEFAULT FALSE,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS users (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			email VARCHAR(255) UNIQUE,
			username VARCHAR(255) UNIQUE NOT NULL,
			password_hash VARCHAR(255) NOT NULL,
			name VARCHAR(255),
			role VARCHAR(50) NOT NULL DEFAULT 'user',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS sessions (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			token VARCHAR(255) UNIQUE NOT NULL,
			expires_at TIMESTAMPTZ NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS cart_items (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			item_id UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
			quantity INTEGER NOT NULL DEFAULT 1,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE(user_id, item_id)
		)`,
		`CREATE TABLE IF NOT EXISTS store_maps (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			store_id VARCHAR(255) UNIQUE NOT NULL DEFAULT 'main',
			map_width INTEGER NOT NULL DEFAULT 10,
			map_height INTEGER NOT NULL DEFAULT 10,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS aisles (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			store_map_id UUID NOT NULL REFERENCES store_maps(id) ON DELETE CASCADE,
			coordinate_x INTEGER NOT NULL,
			coordinate_y INTEGER NOT NULL,
			label VARCHAR(50),
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE(store_map_id, coordinate_x, coordinate_y)
		)`,
		`CREATE TABLE IF NOT EXISTS walls (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			store_map_id UUID NOT NULL REFERENCES store_maps(id) ON DELETE CASCADE,
			coordinate_x INTEGER NOT NULL,
			coordinate_y INTEGER NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE(store_map_id, coordinate_x, coordinate_y)
		)`,
		`CREATE TABLE IF NOT EXISTS app_settings (
			key VARCHAR(255) PRIMARY KEY,
			value TEXT,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
	}

	for _, stmt := range statements {
		if _, err := pool.Exec(context.Background(), stmt); err != nil {
			if !strings.Contains(err.Error(), "already exists") {
				return fmt.Errorf("running migration: %w", err)
			}
		}
	}

	return nil
}

type Queries struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Queries {
	return &Queries{pool: pool}
}

func (q *Queries) Pool() *pgxpool.Pool {
	return q.pool
}
