package db_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/db"
	"github.com/rafa/go-shop/internal/services"
)

func TestUpgradeFromOldRolesKeepsOneOwnerAndLogsIn(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping DB-backed test")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("connecting to test database: %v", err)
	}
	schema := fmt.Sprintf("goshop_upgrade_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		t.Fatalf("creating schema: %v", err)
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		admin.Close()
		t.Fatalf("parsing test database URL: %v", err)
	}
	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		admin.Close()
		t.Fatalf("creating test pool: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		admin.Close()
	})

	// The old store: users.role with admins, a manager and an old user.
	if _, err := pool.Exec(ctx, `CREATE TABLE users (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		email VARCHAR(255) UNIQUE,
		username VARCHAR(255) UNIQUE NOT NULL,
		password_hash VARCHAR(255) NOT NULL,
		name VARCHAR(255),
		role VARCHAR(50) NOT NULL DEFAULT 'user' CHECK (role IN ('user', 'admin', 'manager')),
		disabled BOOLEAN NOT NULL DEFAULT FALSE,
		device_epoch INTEGER NOT NULL DEFAULT 0,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`); err != nil {
		t.Fatalf("creating legacy users: %v", err)
	}
	hash, err := auth.HashPassword("password123")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	legacyUsers := []struct {
		username string
		role     string
		disabled bool
		age      time.Duration
	}{
		{"olddisabled", "admin", true, 4 * time.Hour},
		{"oldadmin", "admin", false, 3 * time.Hour},
		{"newadmin", "admin", false, 2 * time.Hour},
		{"manager1", "manager", false, time.Hour},
		{"legacyuser", "user", false, 5 * time.Hour},
	}
	for _, u := range legacyUsers {
		if _, err := pool.Exec(ctx, `
			INSERT INTO users (username, name, password_hash, role, disabled, created_at)
			VALUES ($1, $1, $2, $3, $4, $5)`, u.username, hash, u.role, u.disabled, now.Add(-u.age)); err != nil {
			t.Fatalf("inserting legacy user %s: %v", u.username, err)
		}
	}

	if err := db.Migrate(pool); err != nil {
		t.Fatalf("migrating: %v", err)
	}
	if err := db.Migrate(pool); err != nil {
		t.Fatalf("second migrate (idempotency): %v", err)
	}

	var roleColumn int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'users' AND column_name = 'role'`).Scan(&roleColumn); err != nil {
		t.Fatal(err)
	}
	if roleColumn != 0 {
		t.Fatal("users.role was not removed")
	}

	var roleCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM roles`).Scan(&roleCount); err != nil {
		t.Fatal(err)
	}
	if roleCount != 3 {
		t.Fatalf("roles = %d, want the three starting roles", roleCount)
	}
	var adminPerms []string
	if err := pool.QueryRow(ctx, `SELECT permissions FROM roles WHERE id = $1`, auth.RoleAdminID).Scan(&adminPerms); err != nil {
		t.Fatal(err)
	}
	if len(auth.NormalizePermissions(adminPerms)) != len(auth.AllPermissions()) {
		t.Fatalf("Admin permissions = %v, want every permission", adminPerms)
	}

	// Old staff moved to the matching roles; old 'user' accounts get none.
	roleOf := func(username string) (uuid.UUID, bool, bool) {
		var roleID uuid.UUID
		var isNull, owner bool
		if err := pool.QueryRow(ctx, `
			SELECT COALESCE(role_id, '00000000-0000-0000-0000-000000000000'::uuid), role_id IS NULL, is_owner
			FROM users WHERE username = $1`, username).Scan(&roleID, &isNull, &owner); err != nil {
			t.Fatal(err)
		}
		return roleID, isNull, owner
	}
	if roleID, _, owner := roleOf("oldadmin"); roleID != auth.RoleAdminID || owner {
		t.Fatalf("oldadmin role=%s owner=%v", roleID, owner)
	}
	if roleID, _, _ := roleOf("newadmin"); roleID != auth.RoleAdminID {
		t.Fatalf("newadmin role=%s", roleID)
	}
	if roleID, _, _ := roleOf("manager1"); roleID != auth.RoleManagerID {
		t.Fatalf("manager1 role=%s", roleID)
	}
	if roleID, isNull, _ := roleOf("legacyuser"); !isNull || roleID != uuid.Nil {
		t.Fatalf("legacyuser should have no role, got %s (null=%v)", roleID, isNull)
	}
	// The oldest enabled admin becomes the owner; disabled ones are skipped.
	a := auth.New(pool, time.Hour)
	svc := services.New(pool)
	setupDone, err := svc.Setup.IsComplete(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if setupDone {
		t.Fatal("setup should be incomplete until an owner exists")
	}

	promoted, err := svc.Setup.EnsureOwner(ctx)
	if err != nil {
		t.Fatalf("EnsureOwner: %v", err)
	}
	if promoted != "oldadmin" {
		t.Fatalf("promoted = %q, want oldadmin", promoted)
	}
	again, err := svc.Setup.EnsureOwner(ctx)
	if err != nil || again != "" {
		t.Fatalf("second EnsureOwner = %q err=%v, want no change", again, err)
	}
	var owners int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE is_owner`).Scan(&owners); err != nil {
		t.Fatal(err)
	}
	if owners != 1 {
		t.Fatalf("owners = %d, want 1", owners)
	}
	if _, _, owner := roleOf("oldadmin"); !owner {
		t.Fatal("oldadmin is not the owner")
	}

	// Everyone who could log in before still can.
	for _, username := range []string{"oldadmin", "newadmin", "manager1"} {
		session, err := a.Login(ctx, auth.LoginInput{Username: username, Password: "password123"})
		if err != nil {
			t.Fatalf("%s login after upgrade: %v", username, err)
		}
		validated, err := a.Sessions.Validate(ctx, session.Token)
		if err != nil || validated.RoleName == "" {
			t.Fatalf("%s session after upgrade = %+v err=%v", username, validated, err)
		}
	}
	// The old 'user' account has no role and no permissions.
	legacySession, err := a.Login(ctx, auth.LoginInput{Username: "legacyuser", Password: "password123"})
	if err != nil {
		t.Fatalf("legacyuser login: %v", err)
	}
	if legacySession.IsOwner || legacySession.RoleName != "" || legacySession.HasPermission(auth.PermOrders) {
		t.Fatalf("legacyuser session = %+v, want no role or permissions", legacySession)
	}

	// Roles are seeded once: a renamed role stays renamed after a restart.
	if _, err := pool.Exec(ctx, `UPDATE roles SET name = 'Boss' WHERE id = $1`, auth.RoleAdminID); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(pool); err != nil {
		t.Fatalf("migrate after rename: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM roles`).Scan(&roleCount); err != nil {
		t.Fatal(err)
	}
	if roleCount != 3 {
		t.Fatalf("roles after rename+restart = %d, want 3 (no re-seed)", roleCount)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM roles WHERE name = 'Boss'`).Scan(&roleCount); err != nil {
		t.Fatal(err)
	}
	if roleCount != 1 {
		t.Fatal("renamed role was replaced on restart")
	}
}
