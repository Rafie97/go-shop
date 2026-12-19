package services

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/models"
)

var (
	ErrLastAdmin       = errors.New("cannot remove the last admin")
	ErrUserNotFound    = errors.New("user not found")
	ErrUserExists      = errors.New("username or email already exists")
	ErrInvalidPassword = errors.New("invalid current password")
)

type UsersService struct {
	pool *pgxpool.Pool
}

func NewUsersService(pool *pgxpool.Pool) *UsersService {
	return &UsersService{pool: pool}
}

const userColumns = `id, username, COALESCE(email, ''), COALESCE(name, ''), role, disabled, created_at, updated_at`

func scanUser(row pgx.Row) (*models.User, error) {
	var user models.User
	err := row.Scan(
		&user.ID, &user.Username, &user.Email, &user.Name, &user.Role, &user.Disabled,
		&user.CreatedAt, &user.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (s *UsersService) GetAll(ctx context.Context) ([]models.User, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+userColumns+` FROM users ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []models.User
	for rows.Next() {
		var user models.User
		err := rows.Scan(
			&user.ID, &user.Username, &user.Email, &user.Name, &user.Role, &user.Disabled,
			&user.CreatedAt, &user.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

func (s *UsersService) GetByID(ctx context.Context, id uuid.UUID) (*models.User, error) {
	user, err := scanUser(s.pool.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	return user, err
}

type CreateStaffInput struct {
	Username string
	Email    string
	Name     string
	Password string
	Role     string
}

// CreateStaff creates a staff account without signing it in. Role must be
// "admin" or "manager" (validated by the caller).
func (s *UsersService) CreateStaff(ctx context.Context, input CreateStaffInput) (*models.User, error) {
	var exists bool
	if err := s.pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM users WHERE username = $1 OR (email = $2 AND $2 <> ''))`,
		input.Username, input.Email,
	).Scan(&exists); err != nil {
		return nil, err
	}
	if exists {
		return nil, ErrUserExists
	}

	hash, err := auth.HashPassword(input.Password)
	if err != nil {
		return nil, err
	}

	user, err := scanUser(s.pool.QueryRow(ctx, `
		INSERT INTO users (username, email, password_hash, name, role)
		VALUES ($1, NULLIF($2, ''), $3, $4, $5)
		RETURNING `+userColumns,
		input.Username, input.Email, hash, input.Name, input.Role,
	))
	if err != nil {
		return nil, err
	}
	return user, nil
}

// UpdateRole changes a user's role. It is serialised with an advisory lock,
// refuses to remove the last enabled admin, and ends that user's sessions so
// the new role takes effect on the next login.
func (s *UsersService) UpdateRole(ctx context.Context, id uuid.UUID, role string) (*models.User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-admins'))`); err != nil {
		return nil, err
	}

	var currentRole string
	if err := tx.QueryRow(ctx, `SELECT role FROM users WHERE id = $1 FOR UPDATE`, id).Scan(&currentRole); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, err
	}

	if currentRole == "admin" && role != "admin" {
		var otherAdmins int
		if err := tx.QueryRow(ctx,
			`SELECT COUNT(*) FROM users WHERE role = 'admin' AND NOT disabled AND id <> $1`, id,
		).Scan(&otherAdmins); err != nil {
			return nil, err
		}
		if otherAdmins == 0 {
			return nil, ErrLastAdmin
		}
	}

	user, err := scanUser(tx.QueryRow(ctx, `
		UPDATE users SET role = $2, updated_at = NOW() WHERE id = $1
		RETURNING `+userColumns, id, role))
	if err != nil {
		return nil, err
	}

	if currentRole != role {
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, id); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return user, nil
}

// ResetPassword sets a new password for the user, ends all their sessions
// and invalidates their staff device cookies (device_epoch bump).
func (s *UsersService) ResetPassword(ctx context.Context, id uuid.UUID, newPassword string) error {
	hash, err := auth.HashPassword(newPassword)
	if err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, `UPDATE users SET password_hash = $2, device_epoch = device_epoch + 1, updated_at = NOW() WHERE id = $1`, id, hash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrUserNotFound
	}

	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ChangeOwnPassword verifies the current password and then resets it, ending
// every session of that user (including the caller's).
func (s *UsersService) ChangeOwnPassword(ctx context.Context, id uuid.UUID, currentPassword, newPassword string) error {
	var hash string
	err := s.pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, id).Scan(&hash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUserNotFound
		}
		return err
	}
	if !auth.CheckPassword(currentPassword, hash) {
		return ErrInvalidPassword
	}
	return s.ResetPassword(ctx, id, newPassword)
}

// SetDisabled enables or disables an account. Disabling ends that user's
// sessions and invalidates their device cookies, and is refused when it would remove the last enabled admin.
func (s *UsersService) SetDisabled(ctx context.Context, id uuid.UUID, disabled bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-admins'))`); err != nil {
		return err
	}

	var role string
	if err := tx.QueryRow(ctx, `SELECT role FROM users WHERE id = $1 FOR UPDATE`, id).Scan(&role); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUserNotFound
		}
		return err
	}

	if disabled && role == "admin" {
		var otherAdmins int
		if err := tx.QueryRow(ctx,
			`SELECT COUNT(*) FROM users WHERE role = 'admin' AND NOT disabled AND id <> $1`, id,
		).Scan(&otherAdmins); err != nil {
			return err
		}
		if otherAdmins == 0 {
			return ErrLastAdmin
		}
	}

	if _, err := tx.Exec(ctx, `UPDATE users SET disabled = $2, device_epoch = device_epoch + CASE WHEN $2 THEN 1 ELSE 0 END, updated_at = NOW() WHERE id = $1`, id, disabled); err != nil {
		return err
	}
	if disabled {
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, id); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *UsersService) Count(ctx context.Context) (int64, error) {
	var count int64
	err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&count)
	return count, err
}
