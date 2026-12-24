package services_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/internal/testdb"
)

// newOwner creates the first owner through setup and returns its user ID.
func newOwner(t *testing.T, svc *services.Services, a *auth.Auth) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	if err := a.CreateFirstAdmin(ctx, auth.RegisterInput{Username: "boss", Password: "password123", Name: "Boss"}); err != nil {
		t.Fatalf("creating first owner: %v", err)
	}
	users, err := svc.Users.GetAll(ctx)
	if err != nil || len(users) != 1 {
		t.Fatalf("users = %v, err = %v", users, err)
	}
	if !users[0].IsOwner || users[0].RoleName != auth.RoleAdmin {
		t.Fatalf("first user = %+v, want an owner in the Admin role", users[0])
	}
	return users[0].ID
}

func TestOwnerCannotBeDisabledDemotedOrReset(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := auth.New(pool, time.Hour)
	svc := services.New(pool)
	ownerID := newOwner(t, svc, a)

	staff, err := svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "mia", Password: "password123", Name: "Mia", RoleID: auth.RoleManagerID,
	})
	if err != nil {
		t.Fatal(err)
	}
	admin, err := svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "alex", Password: "password123", Name: "Alex", RoleID: auth.RoleAdminID,
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.Users.UpdateRole(ctx, ownerID, ownerID, auth.RoleCashierID); !errors.Is(err, services.ErrOwnerProtected) {
		t.Fatalf("owner demote self err = %v, want ErrOwnerProtected", err)
	}
	if err := svc.Users.SetDisabled(ctx, ownerID, ownerID, true); !errors.Is(err, services.ErrOwnerProtected) {
		t.Fatalf("owner disable self err = %v, want ErrOwnerProtected", err)
	}
	if err := svc.Users.ResetPassword(ctx, ownerID, ownerID, "newpassword1"); !errors.Is(err, services.ErrOwnerProtected) {
		t.Fatalf("owner reset self err = %v, want ErrOwnerProtected", err)
	}

	// An admin with manage_staff is refused too.
	if _, err := svc.Users.UpdateRole(ctx, admin.ID, ownerID, auth.RoleCashierID); !errors.Is(err, services.ErrOwnerProtected) {
		t.Fatalf("admin demote owner err = %v, want ErrOwnerProtected", err)
	}
	if err := svc.Users.SetDisabled(ctx, admin.ID, ownerID, true); !errors.Is(err, services.ErrOwnerProtected) {
		t.Fatalf("admin disable owner err = %v, want ErrOwnerProtected", err)
	}
	if err := svc.Users.ResetPassword(ctx, admin.ID, ownerID, "newpassword1"); !errors.Is(err, services.ErrOwnerProtected) {
		t.Fatalf("admin reset owner err = %v, want ErrOwnerProtected", err)
	}

	got, err := svc.Users.GetByID(ctx, ownerID)
	if err != nil || !got.IsOwner || got.Disabled || got.RoleID != auth.RoleAdminID {
		t.Fatalf("owner changed despite guards: %+v err=%v", got, err)
	}

	// The database refuses a second owner.
	if _, err := pool.Exec(ctx, `UPDATE users SET is_owner = TRUE WHERE id = $1`, staff.ID); err == nil {
		t.Fatal("database allowed a second owner")
	}
}

func TestSessionsEndedOnRolePasswordAndDisable(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := auth.New(pool, time.Hour)
	svc := services.New(pool)
	ownerID := newOwner(t, svc, a)

	staff, err := svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "staff", Password: "initialpass1", Name: "Staff", RoleID: auth.RoleManagerID,
	})
	if err != nil {
		t.Fatalf("creating staff: %v", err)
	}

	session, err := a.Login(ctx, auth.LoginInput{Username: "staff", Password: "initialpass1"})
	if err != nil {
		t.Fatalf("staff login: %v", err)
	}

	// A role change ends existing sessions.
	if _, err := svc.Users.UpdateRole(ctx, ownerID, staff.ID, auth.RoleAdminID); err != nil {
		t.Fatalf("role change: %v", err)
	}
	if _, err := a.Sessions.Validate(ctx, session.Token); err == nil {
		t.Fatal("session should be invalid after a role change")
	}

	// A password reset ends sessions and replaces the password.
	session, err = a.Login(ctx, auth.LoginInput{Username: "staff", Password: "initialpass1"})
	if err != nil {
		t.Fatalf("login after role change: %v", err)
	}
	if err := svc.Users.ResetPassword(ctx, ownerID, staff.ID, "newpassword1"); err != nil {
		t.Fatalf("password reset: %v", err)
	}
	if _, err := a.Sessions.Validate(ctx, session.Token); err == nil {
		t.Fatal("session should be invalid after a password reset")
	}
	if _, err := a.Login(ctx, auth.LoginInput{Username: "staff", Password: "initialpass1"}); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("old password err = %v, want ErrInvalidCredentials", err)
	}
	session, err = a.Login(ctx, auth.LoginInput{Username: "staff", Password: "newpassword1"})
	if err != nil {
		t.Fatalf("login with new password: %v", err)
	}

	// Self-service change needs the current password and ends sessions.
	if err := svc.Users.ChangeOwnPassword(ctx, staff.ID, "wrong-current", "anotherpass1"); !errors.Is(err, services.ErrInvalidPassword) {
		t.Fatalf("wrong current password err = %v, want ErrInvalidPassword", err)
	}
	if err := svc.Users.ChangeOwnPassword(ctx, staff.ID, "newpassword1", "anotherpass1"); err != nil {
		t.Fatalf("own password change: %v", err)
	}
	if _, err := a.Sessions.Validate(ctx, session.Token); err == nil {
		t.Fatal("session should be invalid after own password change")
	}

	session, err = a.Login(ctx, auth.LoginInput{Username: "staff", Password: "anotherpass1"})
	if err != nil {
		t.Fatalf("login after own password change: %v", err)
	}

	// Disabling ends sessions and blocks login.
	if err := svc.Users.SetDisabled(ctx, ownerID, staff.ID, true); err != nil {
		t.Fatalf("disabling account: %v", err)
	}
	if _, err := a.Sessions.Validate(ctx, session.Token); err == nil {
		t.Fatal("session should be invalid after disabling the account")
	}
	if _, err := a.Login(ctx, auth.LoginInput{Username: "staff", Password: "anotherpass1"}); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("disabled login err = %v, want ErrInvalidCredentials", err)
	}
}

func TestPasswordLengthLimitInStaffAccounts(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := auth.New(pool, time.Hour)
	svc := services.New(pool)
	ownerID := newOwner(t, svc, a)
	long := strings.Repeat("a", 73)

	if _, err := svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "longpass", Password: long, Name: "Long", RoleID: auth.RoleManagerID,
	}); !errors.Is(err, auth.ErrPasswordTooLong) {
		t.Fatalf("CreateStaff overlong err = %v, want ErrPasswordTooLong", err)
	}

	staff, err := svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "staff", Password: "password123", Name: "Staff", RoleID: auth.RoleManagerID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Users.ResetPassword(ctx, ownerID, staff.ID, long); !errors.Is(err, auth.ErrPasswordTooLong) {
		t.Fatalf("ResetPassword overlong err = %v, want ErrPasswordTooLong", err)
	}
	if err := svc.Users.ChangeOwnPassword(ctx, staff.ID, "password123", long); !errors.Is(err, auth.ErrPasswordTooLong) {
		t.Fatalf("ChangeOwnPassword overlong err = %v, want ErrPasswordTooLong", err)
	}
}

func TestCreateStaffRejectsDuplicates(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := auth.New(pool, time.Hour)
	svc := services.New(pool)
	ownerID := newOwner(t, svc, a)

	if _, err := svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "boss",
		Password: "password123",
		Name:     "Duplicate",
		RoleID:   auth.RoleManagerID,
	}); !errors.Is(err, services.ErrUserExists) {
		t.Fatalf("duplicate username err = %v, want ErrUserExists", err)
	}
}
