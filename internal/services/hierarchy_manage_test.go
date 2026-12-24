package services_test

import (
	"context"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/internal/testdb"
)

func TestAdminCanManageLowerRoles(t *testing.T) {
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
	manager, err := svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "manager1", Password: "password123", Name: "Manager One", RoleID: auth.RoleManagerID,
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

	stocker, err := svc.Roles.Create(ctx, ownerID, "Stocker", []string{auth.PermItems})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Users.CreateStaff(ctx, admin.ID, services.CreateStaffInput{
		Username: "stock1", Password: "password123", Name: "Stock One", RoleID: stocker.ID,
	}); err != nil {
		t.Fatalf("admin creating stocker: %v", err)
	}
	if _, err := svc.Users.UpdateRole(ctx, admin.ID, manager.ID, auth.RoleCashierID); err != nil {
		t.Fatalf("admin moving manager to cashier: %v", err)
	}
	if _, err := svc.Users.UpdateRole(ctx, admin.ID, cashier.ID, auth.RoleManagerID); err != nil {
		t.Fatalf("admin moving cashier to manager: %v", err)
	}

	// The owner can manage an admin.
	if _, err := svc.Users.UpdateRole(ctx, ownerID, admin.ID, auth.RoleManagerID); err != nil {
		t.Fatalf("owner moving admin: %v", err)
	}
}
