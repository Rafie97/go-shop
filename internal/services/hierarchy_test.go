package services_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/internal/testdb"
)

func TestAdminCannotCreateEqualOrHigherRole(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := auth.New(pool, time.Hour)
	svc := services.New(pool)
	ownerID := newOwner(t, svc, a)

	admin, err := svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "admin2", Password: "password123", Name: "Admin Two", RoleID: auth.RoleAdminID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Users.CreateStaff(ctx, admin.ID, services.CreateStaffInput{
		Username: "admin3", Password: "password123", Name: "Admin Three", RoleID: auth.RoleAdminID,
	}); !errors.Is(err, services.ErrNotAllowed) {
		t.Fatalf("admin creating admin err = %v, want ErrNotAllowed", err)
	}
	sameAsAdmin, err := svc.Roles.Create(ctx, ownerID, "Supervisor", auth.AllPermissionNames())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Users.CreateStaff(ctx, admin.ID, services.CreateStaffInput{
		Username: "super1", Password: "password123", Name: "Super One", RoleID: sameAsAdmin.ID,
	}); !errors.Is(err, services.ErrNotAllowed) {
		t.Fatalf("admin assigning equal custom role err = %v, want ErrNotAllowed", err)
	}
}

func TestAdminCannotPromoteToOwnRoleOrEditSelf(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := auth.New(pool, time.Hour)
	svc := services.New(pool)
	ownerID := newOwner(t, svc, a)

	admin, err := svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "admin2", Password: "password123", Name: "Admin Two", RoleID: auth.RoleAdminID,
	})
	if err != nil {
		t.Fatal(err)
	}
	cashier, err := svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "cashier1", Password: "password123", Name: "Cashier One", RoleID: auth.RoleCashierID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Users.UpdateRole(ctx, admin.ID, cashier.ID, auth.RoleAdminID); !errors.Is(err, services.ErrNotAllowed) {
		t.Fatalf("admin promoting to admin err = %v, want ErrNotAllowed", err)
	}
	if _, err := svc.Users.UpdateRole(ctx, admin.ID, admin.ID, auth.RoleCashierID); !errors.Is(err, services.ErrNotAllowed) {
		t.Fatalf("admin demoting self err = %v, want ErrNotAllowed", err)
	}
}
