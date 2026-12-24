package auth

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrUserNotFound       = errors.New("user not found")
	ErrUserExists         = errors.New("user already exists")
	ErrSetupComplete      = errors.New("setup already complete")
	ErrCodeRequired       = errors.New("authenticator code required")
	ErrInvalidCode        = errors.New("invalid authenticator code")
)

type Auth struct {
	pool       *pgxpool.Pool
	Sessions   *SessionManager
	LoginGuard *LoginGuard
	// Devices signs staff device cookies. Nil disables the known-device
	// login lane (every attempt then uses the shared guard).
	Devices *DeviceCookies
	// appKey is the persisted app secret; internal/keys derives purpose keys
	// (authenticator encryption, recovery codes, challenges, resets) from it.
	appKey []byte
	// now is the clock for authenticator checks (tests replace it).
	now func() time.Time
	// codes limits how many wrong authenticator and recovery codes one account
	// may try before code entry is locked for a while.
	codes *codeGuard
	*Middleware
}

func New(pool *pgxpool.Pool, sessionExpiry time.Duration) *Auth {
	sessions := NewSessionManager(pool, sessionExpiry)
	return &Auth{
		pool:       pool,
		Sessions:   sessions,
		LoginGuard: NewLoginGuard(4, 3, 5, 500*time.Millisecond, 8*time.Second),
		Middleware: NewMiddleware(sessions),
		now:        time.Now,
		codes:      newCodeGuard(),
	}
}

// SetAppKey sets the app secret used to derive authenticator, challenge and
// reset keys. Call it once at startup.
func (a *Auth) SetAppKey(key []byte) {
	a.appKey = key
}

func (a *Auth) currentTime() time.Time {
	if a.now != nil {
		return a.now()
	}
	return time.Now()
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

// CodeRequiredError is returned by Login when the password was right but an
// authenticator code is still needed. It unwraps to ErrCodeRequired.
type CodeRequiredError struct {
	UserID      uuid.UUID
	Username    string
	DeviceEpoch int
}

func (e *CodeRequiredError) Error() string { return ErrCodeRequired.Error() }
func (e *CodeRequiredError) Unwrap() error { return ErrCodeRequired }

type LoginInput struct {
	Username string
	Password string
	Code     string
}

// Login signs in from an unknown device. An account with a confirmed
// authenticator must also give a code (or a one-time recovery code).
func (a *Auth) Login(ctx context.Context, input LoginInput) (*SessionData, error) {
	return a.login(ctx, input, false)
}

// LoginWithDevice is Login for a browser that presented a valid staff device
// cookie: a known device skips the authenticator code.
func (a *Auth) LoginWithDevice(ctx context.Context, input LoginInput, knownDevice bool) (*SessionData, error) {
	return a.login(ctx, input, knownDevice)
}

func (a *Auth) login(ctx context.Context, input LoginInput, knownDevice bool) (*SessionData, error) {
	var userID uuid.UUID
	var hash string
	var disabled bool
	var epoch int
	var hasAuthenticator bool

	err := a.pool.QueryRow(ctx, `
		SELECT u.id, u.password_hash, u.disabled, u.device_epoch,
		       EXISTS (SELECT 1 FROM user_authenticators ua WHERE ua.user_id = u.id AND ua.secret IS NOT NULL)
		FROM users u WHERE u.username = $1`,
		input.Username,
	).Scan(&userID, &hash, &disabled, &epoch, &hasAuthenticator)
	if err != nil {
		CheckPassword(input.Password, dummyPasswordHash)
		return nil, ErrInvalidCredentials
	}

	if !CheckPassword(input.Password, hash) || disabled {
		return nil, ErrInvalidCredentials
	}
	if hasAuthenticator && !knownDevice {
		code := strings.TrimSpace(input.Code)
		if code == "" {
			return nil, &CodeRequiredError{UserID: userID, Username: input.Username, DeviceEpoch: epoch}
		}
		if err := a.VerifySecondFactor(ctx, userID, code, a.currentTime()); err != nil {
			if errors.Is(err, ErrInvalidCode) {
				return nil, ErrInvalidCode
			}
			return nil, err
		}
	}

	session, err := a.Sessions.CreateIfUnchanged(ctx, userID, epoch)
	if err != nil {
		if errors.Is(err, ErrSessionStale) {
			return nil, ErrInvalidCredentials
		}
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
