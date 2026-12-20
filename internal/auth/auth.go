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
	pool       *pgxpool.Pool
	Sessions   *SessionManager
	LoginGuard *LoginGuard
	// Devices signs staff device cookies. Nil disables the known-device
	// login lane (every attempt then uses the shared guard).
	Devices *DeviceCookies
	*Middleware
}

func New(pool *pgxpool.Pool, sessionExpiry time.Duration) *Auth {
	sessions := NewSessionManager(pool, sessionExpiry)
	return &Auth{
		pool:       pool,
		Sessions:   sessions,
		LoginGuard: NewLoginGuard(4, 3, 5, 500*time.Millisecond, 8*time.Second),
		Middleware: NewMiddleware(sessions),
	}
}

// dummyPasswordHash is compared against when the username does not exist, so
// an unknown username takes as long as a wrong password.
var dummyPasswordHash = func() string {
	hash, err := HashPassword("go-shop-timing-equalizer")
	if err != nil {
		return ""
	}
	return hash
}()

type RegisterInput struct {
	Username string
	Email    string
	Password string
	Name     string
	Role     string
}

// CreateFirstAdmin creates the initial owner account. Concurrent setup
// requests are serialised with an advisory transaction lock and the owner
// count is re-checked inside the transaction, so only one request can win and
// a second request is rejected with ErrSetupComplete once an owner exists.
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

	var owners int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE is_owner`).Scan(&owners); err != nil {
		return err
	}
	if owners > 0 {
		return ErrSetupComplete
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO users (username, email, password_hash, name, role_id, is_owner)
		VALUES ($1, NULLIF($2, ''), $3, $4, (SELECT id FROM roles WHERE id = $5), TRUE)
	`, input.Username, input.Email, hash, input.Name, RoleAdminID); err != nil {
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
	var disabled bool
	var epoch int

	err := a.pool.QueryRow(ctx,
		`SELECT id, password_hash, disabled, device_epoch FROM users WHERE username = $1`,
		input.Username,
	).Scan(&userID, &hash, &disabled, &epoch)
	if err != nil {
		CheckPassword(input.Password, dummyPasswordHash)
		return nil, ErrInvalidCredentials
	}

	if !CheckPassword(input.Password, hash) {
		return nil, ErrInvalidCredentials
	}
	if disabled {
		return nil, ErrInvalidCredentials
	}

	session, err := a.Sessions.Create(ctx, userID)
	if err != nil {
		return nil, err
	}
	session.DeviceEpoch = epoch
	return session, nil
}

func (a *Auth) Logout(ctx context.Context, token string) error {
	return a.Sessions.Delete(ctx, token)
}

func (a *Auth) IsSetupComplete(ctx context.Context) (bool, error) {
	var count int
	err := a.pool.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE is_owner`).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}
