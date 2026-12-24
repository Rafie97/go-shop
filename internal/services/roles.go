package services

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/models"
)

var (
	ErrRoleNotFound                     = errors.New("role not found")
	ErrRoleNameTaken                    = errors.New("a role with that name already exists")
	ErrRoleNameEmpty                    = errors.New("enter a role name")
	ErrRoleNameLong                     = errors.New("the role name can be at most 255 characters")
	ErrRoleInUse                        = errors.New("the role is held by a staff account")
	ErrOwnerOnly                        = errors.New("only the owner can do that")
	ErrTransferTargetNeedsAuthenticator = errors.New("the new owner must link an authenticator app first")
)

type RolesService struct {
	pool *pgxpool.Pool
}

func NewRolesService(pool *pgxpool.Pool) *RolesService {
	return &RolesService{pool: pool}
}

const roleColumns = `id, name, permissions, created_at, updated_at`

func scanRole(row pgx.Row) (*models.Role, error) {
	var role models.Role
	var perms []string
	if err := row.Scan(&role.ID, &role.Name, &perms, &role.CreatedAt, &role.UpdatedAt); err != nil {
		return nil, err
	}
	role.Permissions = auth.NormalizePermissions(perms)
	return &role, nil
}

// List returns every role ordered by name.
func (s *RolesService) List(ctx context.Context) ([]models.Role, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+roleColumns+` FROM roles ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	roles := []models.Role{}
	for rows.Next() {
		var role models.Role
		var perms []string
		if err := rows.Scan(&role.ID, &role.Name, &perms, &role.CreatedAt, &role.UpdatedAt); err != nil {
			return nil, err
		}
		role.Permissions = auth.NormalizePermissions(perms)
		roles = append(roles, role)
	}
	return roles, rows.Err()
}

// Get returns one role. Unknown permissions in the row are dropped.
func (s *RolesService) Get(ctx context.Context, id uuid.UUID) (*models.Role, error) {
	role, err := scanRole(s.pool.QueryRow(ctx, `SELECT `+roleColumns+` FROM roles WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRoleNotFound
	}
	return role, err
}

func validateRoleName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", ErrRoleNameEmpty
	}
	if utf8.RuneCountInString(name) > 255 {
		return "", ErrRoleNameLong
	}
	return name, nil
}

func mapRoleWriteError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrRoleNameTaken
	}
	return err
}

func ensureRoleNameFree(ctx context.Context, tx pgx.Tx, name string, exceptID uuid.UUID) error {
	var exists bool
	if err := tx.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM roles WHERE lower(name) = lower($1) AND id <> $2)`,
		name, exceptID,
	).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return ErrRoleNameTaken
	}
	return nil
}

// roleSummary is the old/new value written to the activity log. It uses the
// labels from the roles page, joined with semicolons because labels contain
// commas.
func roleSummary(role *models.Role) string {
	labels := auth.PermissionLabels(role.Permissions)
	if len(labels) == 0 {
		return role.Name + ": no permissions"
	}
	return role.Name + ": " + strings.Join(labels, "; ")
}

// requireOwnerTx loads the actor inside the transaction and allows only an
// enabled owner to continue.
func requireOwnerTx(ctx context.Context, tx pgx.Tx, actorID uuid.UUID) (*actorInfo, error) {
	actor, err := loadActorTx(ctx, tx, actorID)
	if err != nil {
		return nil, err
	}
	if !actor.IsOwner {
		return nil, ErrOwnerOnly
	}
	return actor, nil
}

// Create adds a role. Only the owner can create roles, whatever permissions
// a role claims.
func (s *RolesService) Create(ctx context.Context, actorID uuid.UUID, name string, perms []string) (*models.Role, error) {
	name, err := validateRoleName(name)
	if err != nil {
		return nil, err
	}
	perms = auth.NormalizePermissions(perms)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-staff'))`); err != nil {
		return nil, err
	}
	actor, err := requireOwnerTx(ctx, tx, actorID)
	if err != nil {
		return nil, err
	}
	if err := ensureRoleNameFree(ctx, tx, name, uuid.Nil); err != nil {
		return nil, err
	}

	role, err := scanRole(tx.QueryRow(ctx, `
		INSERT INTO roles (name, permissions) VALUES ($1, $2)
		RETURNING `+roleColumns, name, perms))
	if err != nil {
		return nil, mapRoleWriteError(err)
	}
	if err := recordActivity(ctx, tx, ActivityEntryInput{
		ActorID: actor.ID, ActorUsername: actor.Username,
		Action: ActivityRoleCreate, Target: role.Name, NewValue: roleSummary(role),
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return role, nil
}

func samePermissions(a, b []string) bool {
	a = auth.NormalizePermissions(a)
	b = auth.NormalizePermissions(b)
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Update changes a role's name and permissions. Only the owner can do it.
func (s *RolesService) Update(ctx context.Context, actorID, id uuid.UUID, name string, perms []string) (*models.Role, error) {
	name, err := validateRoleName(name)
	if err != nil {
		return nil, err
	}
	perms = auth.NormalizePermissions(perms)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-staff'))`); err != nil {
		return nil, err
	}
	actor, err := requireOwnerTx(ctx, tx, actorID)
	if err != nil {
		return nil, err
	}

	old, err := scanRole(tx.QueryRow(ctx, `SELECT `+roleColumns+` FROM roles WHERE id = $1 FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRoleNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := ensureRoleNameFree(ctx, tx, name, id); err != nil {
		return nil, err
	}

	updated, err := scanRole(tx.QueryRow(ctx, `
		UPDATE roles SET name = $2, permissions = $3, updated_at = NOW()
		WHERE id = $1
		RETURNING `+roleColumns, id, name, perms))
	if err != nil {
		return nil, mapRoleWriteError(err)
	}

	if old.Name != updated.Name || !samePermissions(old.Permissions, updated.Permissions) {
		if err := recordActivity(ctx, tx, ActivityEntryInput{
			ActorID: actor.ID, ActorUsername: actor.Username,
			Action: ActivityRoleUpdate, Target: updated.Name,
			OldValue: roleSummary(old), NewValue: roleSummary(updated),
		}); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return updated, nil
}

// Delete removes a role that nobody holds. Only the owner can do it.
func (s *RolesService) Delete(ctx context.Context, actorID, id uuid.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-staff'))`); err != nil {
		return err
	}
	actor, err := requireOwnerTx(ctx, tx, actorID)
	if err != nil {
		return err
	}

	role, err := scanRole(tx.QueryRow(ctx, `SELECT `+roleColumns+` FROM roles WHERE id = $1 FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrRoleNotFound
	}
	if err != nil {
		return err
	}

	var inUse bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE role_id = $1)`, id).Scan(&inUse); err != nil {
		return err
	}
	if inUse {
		return ErrRoleInUse
	}

	if _, err := tx.Exec(ctx, `DELETE FROM roles WHERE id = $1`, id); err != nil {
		return err
	}
	if err := recordActivity(ctx, tx, ActivityEntryInput{
		ActorID: actor.ID, ActorUsername: actor.Username,
		Action: ActivityRoleDelete, Target: role.Name, OldValue: roleSummary(role),
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ensureAdminRoleTx returns the top staff role for a former owner. The seeded
// Admin role keeps its fixed ID across renames; if the owner deleted it, a
// new Admin role with every permission is created.
func ensureAdminRoleTx(ctx context.Context, tx pgx.Tx) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM roles WHERE id = $1`, auth.RoleAdminID).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, err
	}
	err = tx.QueryRow(ctx, `SELECT id FROM roles WHERE name = $1 LIMIT 1`, auth.RoleAdmin).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, err
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO roles (name, permissions) VALUES ($1, $2)
		RETURNING id`, auth.RoleAdmin, auth.AllPermissionNames()).Scan(&id)
	return id, err
}

// TransferOwnership makes target the owner and the old owner an admin, in one
// transaction. Concurrent transfers are serialised and re-check the actor is
// still the owner, so there is never a moment with two owners or none.
func (s *RolesService) TransferOwnership(ctx context.Context, actorID, targetID uuid.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-staff'))`); err != nil {
		return err
	}
	actor, err := requireOwnerTx(ctx, tx, actorID)
	if err != nil {
		return err
	}

	target, err := loadTargetTx(ctx, tx, targetID)
	if err != nil {
		return err
	}
	if target.IsOwner {
		return ErrOwnerProtected
	}
	if target.Disabled || target.RoleID == uuid.Nil {
		return ErrNotAllowed
	}

	var hasAuthenticator bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM user_authenticators
			WHERE user_id = $1 AND secret IS NOT NULL
		)`, target.ID).Scan(&hasAuthenticator); err != nil {
		return err
	}
	if !hasAuthenticator {
		return ErrTransferTargetNeedsAuthenticator
	}

	adminRoleID, err := ensureAdminRoleTx(ctx, tx)
	if err != nil {
		return err
	}

	// Clear the old owner before marking the new one, so the single-owner
	// unique index never sees two at once.
	if _, err := tx.Exec(ctx, `
		UPDATE users SET is_owner = FALSE, role_id = $2, updated_at = NOW()
		WHERE id = $1`, actor.ID, adminRoleID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE users SET is_owner = TRUE, updated_at = NOW()
		WHERE id = $1`, target.ID); err != nil {
		return err
	}

	if err := recordActivity(ctx, tx, ActivityEntryInput{
		ActorID: actor.ID, ActorUsername: actor.Username,
		Action: ActivityOwnerTransfer, Target: target.Username,
		OldValue: actor.Username, NewValue: target.Username,
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
