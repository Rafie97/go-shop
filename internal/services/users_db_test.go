package services_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/internal/testdb"
)

func TestLastAdminCannotBeDemotedOrDisabled(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := auth.New(pool, time.Hour)
	svc := services.New(pool)

	if err := a.CreateFirstAdmin(ctx, auth.RegisterInput{Username: "boss", Password: "password123", Name: "Boss"}); err != nil {
		t.Fatalf("creating first admin: %v", err)
	}

	users, err := svc.Users.GetAll(ctx)
	if err != nil || len(users) != 1 {
		t.Fatalf("users = %v, err = %v", users, err)
	}
	admin := users[0]

	if _, err := svc.Users.UpdateRole(ctx, admin.ID, "manager"); !errors.Is(err, services.ErrLastAdmin) {
		t.Fatalf("demote last admin err = %v, want ErrLastAdmin", err)
	}
	if err := svc.Users.SetDisabled(ctx, admin.ID, true); !errors.Is(err, services.ErrLastAdmin) {
		t.Fatalf("disable last admin err = %v, want ErrLastAdmin", err)
	}

	still, err := svc.Users.GetByID(ctx, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if still.Role != "admin" || still.Disabled {
		t.Fatalf("last admin changed despite guard: %+v", still)
	}

	second, err := svc.Users.CreateStaff(ctx, services.CreateStaffInput{
		Username: "second",
		Password: "password123",
		Name:     "Second",
		Role:     "admin",
	})
	if err != nil {
		t.Fatalf("creating second admin: %v", err)
	}

	// With a second admin, demoting the first is allowed.
	if _, err := svc.Users.UpdateRole(ctx, admin.ID, "manager"); err != nil {
		t.Fatalf("demoting with another admin: %v", err)
	}

	// The second admin is now the last one.
	if _, err := svc.Users.UpdateRole(ctx, second.ID, "manager"); !errors.Is(err, services.ErrLastAdmin) {
		t.Fatalf("demote last admin err = %v, want ErrLastAdmin", err)
	}
	if err := svc.Users.SetDisabled(ctx, second.ID, true); !errors.Is(err, services.ErrLastAdmin) {
		t.Fatalf("disable last admin err = %v, want ErrLastAdmin", err)
	}
}

func TestSessionsEndedOnRolePasswordAndDisable(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := auth.New(pool, time.Hour)
	svc := services.New(pool)

	if err := a.CreateFirstAdmin(ctx, auth.RegisterInput{Username: "boss", Password: "password123", Name: "Boss"}); err != nil {
		t.Fatal(err)
	}
	staff, err := svc.Users.CreateStaff(ctx, services.CreateStaffInput{
		Username: "staff",
		Password: "initialpass1",
		Name:     "Staff",
		Role:     "manager",
	})
	if err != nil {
		t.Fatalf("creating staff: %v", err)
	}

	session, err := a.Login(ctx, auth.LoginInput{Username: "staff", Password: "initialpass1"})
	if err != nil {
		t.Fatalf("staff login: %v", err)
	}

	// A role change ends existing sessions.
	if _, err := svc.Users.UpdateRole(ctx, staff.ID, "admin"); err != nil {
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
	if err := svc.Users.ResetPassword(ctx, staff.ID, "newpassword1"); err != nil {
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
	if err := svc.Users.SetDisabled(ctx, staff.ID, true); err != nil {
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

	if err := a.CreateFirstAdmin(ctx, auth.RegisterInput{Username: "boss", Password: "password123", Name: "Boss"}); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("a", 73)

	if _, err := svc.Users.CreateStaff(ctx, services.CreateStaffInput{
		Username: "longpass", Password: long, Name: "Long", Role: "manager",
	}); !errors.Is(err, auth.ErrPasswordTooLong) {
		t.Fatalf("CreateStaff overlong err = %v, want ErrPasswordTooLong", err)
	}

	staff, err := svc.Users.CreateStaff(ctx, services.CreateStaffInput{
		Username: "staff", Password: "password123", Name: "Staff", Role: "manager",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Users.ResetPassword(ctx, staff.ID, long); !errors.Is(err, auth.ErrPasswordTooLong) {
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

	if err := a.CreateFirstAdmin(ctx, auth.RegisterInput{Username: "boss", Password: "password123", Name: "Boss"}); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.Users.CreateStaff(ctx, services.CreateStaffInput{
		Username: "boss",
		Password: "password123",
		Name:     "Duplicate",
		Role:     "manager",
	}); !errors.Is(err, services.ErrUserExists) {
		t.Fatalf("duplicate username err = %v, want ErrUserExists", err)
	}
}
