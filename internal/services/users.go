package services

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/models"
)

var (
	ErrUserNotFound    = errors.New("user not found")
	ErrUserExists      = errors.New("username or email already exists")
	ErrInvalidPassword = errors.New("invalid current password")
	ErrNotAllowed      = errors.New("you cannot manage this account")
	ErrOwnerProtected  = errors.New("the owner cannot be disabled, demoted or removed")
	ErrForbidden       = errors.New("you do not have permission to do that")
)

// hashPassword is the expensive step of ChangeOwnPassword. Tests replace it to
// stall the change after verifying the current password.
var hashPassword = auth.HashPassword

type UsersService struct {
	pool *pgxpool.Pool
}

func NewUsersService(pool *pgxpool.Pool) *UsersService {
	return &UsersService{pool: pool}
}

const userColumns = `u.id, u.username, COALESCE(u.email, ''), COALESCE(u.name, ''),
	COALESCE(u.role_id, '00000000-0000-0000-0000-000000000000'::uuid), COALESCE(r.name, ''),
	u.is_owner, u.disabled, u.created_at, u.updated_at`
const userFrom = ` FROM users u LEFT JOIN roles r ON r.id = u.role_id`

func scanUser(row pgx.Row) (*models.User, error) {
	var user models.User
	err := row.Scan(
		&user.ID, &user.Username, &user.Email, &user.Name, &user.RoleID, &user.RoleName,
		&user.IsOwner, &user.Disabled, &user.CreatedAt, &user.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (s *UsersService) GetAll(ctx context.Context) ([]models.User, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+userColumns+userFrom+` ORDER BY u.created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []models.User
	for rows.Next() {
		var user models.User
		err := rows.Scan(
			&user.ID, &user.Username, &user.Email, &user.Name, &user.RoleID, &user.RoleName,
			&user.IsOwner, &user.Disabled, &user.CreatedAt, &user.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

func (s *UsersService) GetByID(ctx context.Context, id uuid.UUID) (*models.User, error) {
	return scanUser(s.pool.QueryRow(ctx, `SELECT `+userColumns+userFrom+` WHERE u.id = $1`, id))
}

// actorInfo is the signed-in user as read inside a transaction. Permissions
// come from the database, so they are current when the change commits.
type actorInfo struct {
	ID       uuid.UUID
	Username string
	IsOwner  bool
	Perms    []string
}

func loadActorTx(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*actorInfo, error) {
	var a actorInfo
	var perms []string
	err := tx.QueryRow(ctx, `
		SELECT u.id, u.username, u.is_owner, COALESCE(r.permissions, '{}')
		FROM users u LEFT JOIN roles r ON r.id = u.role_id
		WHERE u.id = $1 AND NOT u.disabled
	`, id).Scan(&a.ID, &a.Username, &a.IsOwner, &perms)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrForbidden
	}
	if err != nil {
		return nil, err
	}
	a.Perms = auth.NormalizePermissions(perms)
	return &a, nil
}

// targetInfo is a staff account as read inside a transaction, with its role's
// permissions.
type targetInfo struct {
	ID        uuid.UUID
	Username  string
	IsOwner   bool
	Disabled  bool
	RoleID    uuid.UUID
	RoleName  string
	RolePerms []string
}

func loadTargetTx(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*targetInfo, error) {
	var t targetInfo
	var perms []string
	err := tx.QueryRow(ctx, `
		SELECT u.id, u.username, u.is_owner, u.disabled,
		       COALESCE(u.role_id, '00000000-0000-0000-0000-000000000000'::uuid),
		       COALESCE(r.name, ''), COALESCE(r.permissions, '{}')
		FROM users u LEFT JOIN roles r ON r.id = u.role_id
		WHERE u.id = $1
		FOR UPDATE OF u
	`, id).Scan(&t.ID, &t.Username, &t.IsOwner, &t.Disabled, &t.RoleID, &t.RoleName, &perms)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	t.RolePerms = auth.NormalizePermissions(perms)
	return &t, nil
}

func permissionSet(perms []string) map[string]bool {
	set := make(map[string]bool, len(perms))
	for _, p := range auth.NormalizePermissions(perms) {
		set[p] = true
	}
	return set
}

// strictSubset reports whether child has fewer permissions than parent and
// every one of them is in parent.
func strictSubset(child, parent []string) bool {
	c := permissionSet(child)
	p := permissionSet(parent)
	if len(c) >= len(p) {
		return false
	}
	for name := range c {
		if !p[name] {
			return false
		}
	}
	return true
}

// CanManage reports whether an actor may create, reset, disable or move a
// target account: the actor must be the owner, or hold manage_staff and have
// strictly more permissions than the target's role. The owner can never be
// managed this way.
func CanManage(actorIsOwner bool, actorPerms []string, targetIsOwner bool, targetPerms []string) bool {
	if targetIsOwner {
		return false
	}
	if actorIsOwner {
		return true
	}
	if !auth.HasPermission(false, actorPerms, auth.PermManageStaff) {
		return false
	}
	return strictSubset(targetPerms, actorPerms)
}

// CanAssignRole reports whether an actor may give rolePerms to someone: the
// owner may give any role, anyone else must have strictly more permissions
// than the role.
func CanAssignRole(actorIsOwner bool, actorPerms []string, rolePerms []string) bool {
	if actorIsOwner {
		return true
	}
	if !auth.HasPermission(false, actorPerms, auth.PermManageStaff) {
		return false
	}
	return strictSubset(rolePerms, actorPerms)
}

// AssignableRoles returns the roles an actor may give to staff.
func AssignableRoles(actorIsOwner bool, actorPerms []string, roles []models.Role) []models.Role {
	out := make([]models.Role, 0, len(roles))
	for _, role := range roles {
		if CanAssignRole(actorIsOwner, actorPerms, role.Permissions) {
			out = append(out, role)
		}
	}
	return out
}

type CreateStaffInput struct {
	Username string
	Email    string
	Name     string
	Password string
	RoleID   uuid.UUID
}

// CreateStaff creates a staff account without signing it in. The actor must
// be able to manage the new account: the owner, or a user with manage_staff
// whose role has strictly more permissions than the role being given.
func (s *UsersService) CreateStaff(ctx context.Context, actorID uuid.UUID, input CreateStaffInput) (*models.User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-staff'))`); err != nil {
		return nil, err
	}
	actor, err := loadActorTx(ctx, tx, actorID)
	if err != nil {
		return nil, err
	}
	if !auth.HasPermission(actor.IsOwner, actor.Perms, auth.PermManageStaff) {
		return nil, ErrForbidden
	}

	var rolePerms []string
	err = tx.QueryRow(ctx, `SELECT permissions FROM roles WHERE id = $1`, input.RoleID).Scan(&rolePerms)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRoleNotFound
	}
	if err != nil {
		return nil, err
	}
	if !CanAssignRole(actor.IsOwner, actor.Perms, rolePerms) {
		return nil, ErrNotAllowed
	}

	var exists bool
	if err := tx.QueryRow(ctx,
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

	var newID uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO users (username, email, password_hash, name, role_id)
		VALUES ($1, NULLIF($2, ''), $3, $4, $5)
		RETURNING id`,
		input.Username, input.Email, hash, input.Name, input.RoleID,
	).Scan(&newID); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrUserExists
		}
		return nil, err
	}

	user, err := scanUser(tx.QueryRow(ctx, `SELECT `+userColumns+userFrom+` WHERE u.id = $1`, newID))
	if err != nil {
		return nil, err
	}

	if err := recordActivity(ctx, tx, ActivityEntryInput{
		ActorID: actor.ID, ActorUsername: actor.Username,
		Action: ActivityStaffCreate, Target: user.Username, NewValue: user.RoleName,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return user, nil
}

// UpdateRole moves a user to another role. It enforces who can manage whom
// inside the transaction. The owner cannot be moved, and a role change ends
// that user's sessions.
func (s *UsersService) UpdateRole(ctx context.Context, actorID, targetID, roleID uuid.UUID) (*models.User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-staff'))`); err != nil {
		return nil, err
	}
	actor, err := loadActorTx(ctx, tx, actorID)
	if err != nil {
		return nil, err
	}
	if !auth.HasPermission(actor.IsOwner, actor.Perms, auth.PermManageStaff) {
		return nil, ErrForbidden
	}

	target, err := loadTargetTx(ctx, tx, targetID)
	if err != nil {
		return nil, err
	}
	if target.IsOwner {
		return nil, ErrOwnerProtected
	}
	if !CanManage(actor.IsOwner, actor.Perms, target.IsOwner, target.RolePerms) {
		return nil, ErrNotAllowed
	}

	var rolePerms []string
	err = tx.QueryRow(ctx, `SELECT permissions FROM roles WHERE id = $1`, roleID).Scan(&rolePerms)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRoleNotFound
	}
	if err != nil {
		return nil, err
	}
	if !CanAssignRole(actor.IsOwner, actor.Perms, rolePerms) {
		return nil, ErrNotAllowed
	}

	if _, err := tx.Exec(ctx, `UPDATE users SET role_id = $2, updated_at = NOW() WHERE id = $1`, targetID, roleID); err != nil {
		return nil, err
	}
	user, err := scanUser(tx.QueryRow(ctx, `SELECT `+userColumns+userFrom+` WHERE u.id = $1`, targetID))
	if err != nil {
		return nil, err
	}

	if target.RoleID != roleID {
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, targetID); err != nil {
			return nil, err
		}
		oldName := target.RoleName
		if oldName == "" {
			oldName = "no role"
		}
		newName := user.RoleName
		if newName == "" {
			newName = "no role"
		}
		if err := recordActivity(ctx, tx, ActivityEntryInput{
			ActorID: actor.ID, ActorUsername: actor.Username,
			Action: ActivityStaffRole, Target: target.Username,
			OldValue: oldName, NewValue: newName,
		}); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return user, nil
}

// ResetPassword sets a new password for another account, ends all its
// sessions and invalidates its staff device cookies (device_epoch bump).
func (s *UsersService) ResetPassword(ctx context.Context, actorID, targetID uuid.UUID, newPassword string) error {
	hash, err := auth.HashPassword(newPassword)
	if err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-staff'))`); err != nil {
		return err
	}
	actor, err := loadActorTx(ctx, tx, actorID)
	if err != nil {
		return err
	}
	if !auth.HasPermission(actor.IsOwner, actor.Perms, auth.PermManageStaff) {
		return ErrForbidden
	}

	target, err := loadTargetTx(ctx, tx, targetID)
	if err != nil {
		return err
	}
	if target.IsOwner {
		return ErrOwnerProtected
	}
	if !CanManage(actor.IsOwner, actor.Perms, target.IsOwner, target.RolePerms) {
		return ErrNotAllowed
	}

	if _, err := tx.Exec(ctx, `
		UPDATE users SET password_hash = $2, device_epoch = device_epoch + 1, updated_at = NOW()
		WHERE id = $1`, targetID, hash); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, targetID); err != nil {
		return err
	}
	// Never log the password or its hash, only that it was reset.
	if err := recordActivity(ctx, tx, ActivityEntryInput{
		ActorID: actor.ID, ActorUsername: actor.Username,
		Action: ActivityStaffPasswordReset, Target: target.Username,
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ChangeOwnPassword verifies the current password and then resets it, ending
// every session of that user (including the caller's).
func (s *UsersService) ChangeOwnPassword(ctx context.Context, id uuid.UUID, currentPassword, newPassword string) error {
	var hash, username string
	var epoch int
	err := s.pool.QueryRow(ctx, `SELECT password_hash, username, device_epoch FROM users WHERE id = $1`, id).Scan(&hash, &username, &epoch)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUserNotFound
		}
		return err
	}
	if !auth.CheckPassword(currentPassword, hash) {
		return ErrInvalidPassword
	}
	newHash, err := hashPassword(newPassword)
	if err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, `
		UPDATE users SET password_hash = $2, device_epoch = device_epoch + 1, updated_at = NOW()
		WHERE id = $1 AND password_hash = $3 AND device_epoch = $4 AND NOT disabled`,
		id, newHash, hash, epoch)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrInvalidPassword
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, id); err != nil {
		return err
	}
	if err := recordActivity(ctx, tx, ActivityEntryInput{
		ActorID: id, ActorUsername: username, Action: ActivityStaffPasswordChange, Target: username,
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SetDisabled enables or disables an account. Disabling ends that user's
// sessions and invalidates their device cookies. The owner cannot be disabled.
func (s *UsersService) SetDisabled(ctx context.Context, actorID, targetID uuid.UUID, disabled bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-staff'))`); err != nil {
		return err
	}
	actor, err := loadActorTx(ctx, tx, actorID)
	if err != nil {
		return err
	}
	if !auth.HasPermission(actor.IsOwner, actor.Perms, auth.PermManageStaff) {
		return ErrForbidden
	}

	target, err := loadTargetTx(ctx, tx, targetID)
	if err != nil {
		return err
	}
	if target.IsOwner {
		return ErrOwnerProtected
	}
	if !CanManage(actor.IsOwner, actor.Perms, target.IsOwner, target.RolePerms) {
		return ErrNotAllowed
	}

	if _, err := tx.Exec(ctx, `
		UPDATE users SET disabled = $2,
			device_epoch = device_epoch + CASE WHEN $2 THEN 1 ELSE 0 END,
			updated_at = NOW()
		WHERE id = $1`, targetID, disabled); err != nil {
		return err
	}
	if disabled {
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, targetID); err != nil {
			return err
		}
	}

	oldState, newState := "active", "disabled"
	action := ActivityStaffDisable
	if !disabled {
		oldState, newState = "disabled", "active"
		action = ActivityStaffEnable
	}
	if err := recordActivity(ctx, tx, ActivityEntryInput{
		ActorID: actor.ID, ActorUsername: actor.Username,
		Action: action, Target: target.Username, OldValue: oldState, NewValue: newState,
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *UsersService) Count(ctx context.Context) (int64, error) {
	var count int64
	err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&count)
	return count, err
}
