package auth

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrUserNotFound       = errors.New("user not found")
	ErrUserExists         = errors.New("user already exists")
	ErrSetupComplete      = errors.New("setup already complete")
)

type Auth struct {
	pool     *pgxpool.Pool
	Sessions *SessionManager
	*Middleware
}

func New(pool *pgxpool.Pool, sessionExpiry time.Duration) *Auth {
	sessions := NewSessionManager(pool, sessionExpiry)
	return &Auth{
		pool:       pool,
		Sessions:   sessions,
		Middleware: NewMiddleware(sessions),
	}
}

type RegisterInput struct {
	Username string
	Email    string
	Password string
	Name     string
	Role     string
}

func (a *Auth) Register(ctx context.Context, input RegisterInput) (*SessionData, error) {
	// Check if user exists
	var exists bool
	err := a.pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM users WHERE username = $1 OR (email = $2 AND email != ''))`,
		input.Username, input.Email,
	).Scan(&exists)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, ErrUserExists
	}

	// Hash password
	hash, err := HashPassword(input.Password)
	if err != nil {
		return nil, err
	}

	// Default role
	if input.Role == "" {
		input.Role = "user"
	}

	// Create user
	var userID uuid.UUID
	err = a.pool.QueryRow(ctx,
		`INSERT INTO users (username, email, password_hash, name, role)
		 VALUES ($1, $2, $3, $4, $5)
		 RETURNING id`,
		input.Username, input.Email, hash, input.Name, input.Role,
	).Scan(&userID)
	if err != nil {
		return nil, err
	}

	// Create session
	return a.Sessions.Create(ctx, userID)
}

// CreateFirstAdmin creates the initial admin account. Concurrent setup
// requests are serialised with an advisory transaction lock and the admin
// count is re-checked inside the transaction, so only one request can win and
// a second request is rejected with ErrSetupComplete once an admin exists.
func (a *Auth) CreateFirstAdmin(ctx context.Context, input RegisterInput) error {
	hash, err := HashPassword(input.Password)
	if err != nil {
		return err
	}

	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-setup'))`); err != nil {
		return err
	}

	var admins int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&admins); err != nil {
		return err
	}
	if admins > 0 {
		return ErrSetupComplete
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO users (username, email, password_hash, name, role)
		VALUES ($1, NULLIF($2, ''), $3, $4, 'admin')
	`, input.Username, input.Email, hash, input.Name); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

type LoginInput struct {
	Username string
	Password string
}

func (a *Auth) Login(ctx context.Context, input LoginInput) (*SessionData, error) {
	var userID uuid.UUID
	var hash string

	err := a.pool.QueryRow(ctx,
		`SELECT id, password_hash FROM users WHERE username = $1`,
		input.Username,
	).Scan(&userID, &hash)
	if err != nil {
		return nil, ErrInvalidCredentials
	}

	if !CheckPassword(input.Password, hash) {
		return nil, ErrInvalidCredentials
	}

	return a.Sessions.Create(ctx, userID)
}

func (a *Auth) Logout(ctx context.Context, token string) error {
	return a.Sessions.Delete(ctx, token)
}

func (a *Auth) IsSetupComplete(ctx context.Context) (bool, error) {
	var count int
	err := a.pool.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}
