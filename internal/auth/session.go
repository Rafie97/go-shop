package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrSessionStale is returned when the account's password, device epoch or
// enabled state changed before the session could be issued.
var ErrSessionStale = errors.New("account changed before the session was issued")

type SessionManager struct {
	pool   *pgxpool.Pool
	expiry time.Duration
}

func NewSessionManager(pool *pgxpool.Pool, expiry time.Duration) *SessionManager {
	return &SessionManager{
		pool:   pool,
		expiry: expiry,
	}
}

type SessionData struct {
	Token       string
	UserID      uuid.UUID
	Username    string
	Email       string
	Name        string
	RoleName    string
	Permissions []string
	IsOwner     bool
	ExpiresAt   time.Time
	// DeviceEpoch is users.device_epoch as read by Login (zero elsewhere);
	// the staff device cookie is signed with it.
	DeviceEpoch int
}

// HasPermission reports whether this session may use what perm guards. The
// owner passes every valid permission; unknown names never match.
func (s *SessionData) HasPermission(perm string) bool {
	if s == nil {
		return false
	}
	return HasPermission(s.IsOwner, s.Permissions, perm)
}

// sessionUserQuery selects the user and role data every session carries.
const sessionUserQuery = `SELECT u.username, COALESCE(u.email, ''), COALESCE(u.name, ''),
	COALESCE(r.name, ''), COALESCE(r.permissions, '{}'), u.is_owner
	FROM users u LEFT JOIN roles r ON r.id = u.role_id`

// beforeSessionIssue runs at the start of session issuance. Tests replace it
// to commit a credential change between checking credentials and inserting
// the session.
var beforeSessionIssue = func(context.Context) {}

func (sm *SessionManager) Create(ctx context.Context, userID uuid.UUID) (*SessionData, error) {
	return sm.create(ctx, userID, nil)
}

// CreateIfUnchanged issues a session only while the user is enabled and still
// on expectedEpoch. It locks the user row in the inserting transaction, so a
// credential change that committed after the caller checked the password
// either happens before this check (and rejects the stale issue) or after the
// insert (and its session delete removes the new session).
func (sm *SessionManager) CreateIfUnchanged(ctx context.Context, userID uuid.UUID, expectedEpoch int) (*SessionData, error) {
	return sm.create(ctx, userID, &expectedEpoch)
}

func (sm *SessionManager) create(ctx context.Context, userID uuid.UUID, expectedEpoch *int) (*SessionData, error) {
	beforeSessionIssue(ctx)
	token, err := generateToken(32)
	if err != nil {
		return nil, err
	}

	expiresAt := time.Now().Add(sm.expiry)

	tx, err := sm.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if expectedEpoch != nil {
		var epoch int
		var disabled bool
		err := tx.QueryRow(ctx,
			`SELECT device_epoch, disabled FROM users WHERE id = $1 FOR UPDATE`,
			userID,
		).Scan(&epoch, &disabled)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && (disabled || epoch != *expectedEpoch)) {
			return nil, ErrSessionStale
		}
		if err != nil {
			return nil, err
		}
	}

	if _, err := tx.Exec(ctx,
		`INSERT INTO sessions (user_id, token, expires_at) VALUES ($1, $2, $3)`,
		userID, token, expiresAt,
	); err != nil {
		return nil, err
	}

	// Fetch user data
	var session SessionData
	session.Token = token
	session.UserID = userID
	session.ExpiresAt = expiresAt

	err = tx.QueryRow(ctx,
		sessionUserQuery+` WHERE u.id = $1`,
		userID,
	).Scan(&session.Username, &session.Email, &session.Name, &session.RoleName, &session.Permissions, &session.IsOwner)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	session.Permissions = NormalizePermissions(session.Permissions)

	return &session, nil
}

func (sm *SessionManager) Validate(ctx context.Context, token string) (*SessionData, error) {
	var session SessionData
	session.Token = token

	// Role data is read on every request, so a permission change takes effect
	// on the next request.
	err := sm.pool.QueryRow(ctx,
		`SELECT s.user_id, s.expires_at, u.username, COALESCE(u.email, ''), COALESCE(u.name, ''),
		        COALESCE(r.name, ''), COALESCE(r.permissions, '{}'), u.is_owner
		 FROM sessions s
		 JOIN users u ON s.user_id = u.id
		 LEFT JOIN roles r ON r.id = u.role_id
		 WHERE s.token = $1 AND s.expires_at > NOW() AND NOT u.disabled`,
		token,
	).Scan(&session.UserID, &session.ExpiresAt, &session.Username, &session.Email, &session.Name,
		&session.RoleName, &session.Permissions, &session.IsOwner)
	if err != nil {
		return nil, err
	}
	session.Permissions = NormalizePermissions(session.Permissions)

	return &session, nil
}

func (sm *SessionManager) Delete(ctx context.Context, token string) error {
	_, err := sm.pool.Exec(ctx, `DELETE FROM sessions WHERE token = $1`, token)
	return err
}

// DeleteForUser ends every session of one user.
func (sm *SessionManager) DeleteForUser(ctx context.Context, userID uuid.UUID) error {
	_, err := sm.pool.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, userID)
	return err
}

func (sm *SessionManager) Cleanup(ctx context.Context) error {
	_, err := sm.pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at < NOW()`)
	return err
}

func generateToken(length int) (string, error) {
	bytes := make([]byte, length)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(bytes), nil
}
