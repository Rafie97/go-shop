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

func TestCustomRoleHierarchy(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := auth.New(pool, time.Hour)
	svc := services.New(pool)
	ownerID := newOwner(t, svc, a)

	// A custom role with manage_staff has the same limited reach.
	hrPerms := []string{auth.PermOrders, auth.PermRefundWithin, auth.PermItems, auth.PermReviews, auth.PermManageStaff, auth.PermActivityLog}
	hrRole, err := svc.Roles.Create(ctx, ownerID, "HR", hrPerms)
	if err != nil {
		t.Fatal(err)
	}
	hr, err := svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "hr1", Password: "password123", Name: "HR One", RoleID: hrRole.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	hrCoworker, err := svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "hr2", Password: "password123", Name: "HR Two", RoleID: hrRole.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Users.CreateStaff(ctx, hr.ID, services.CreateStaffInput{
		Username: "cashier2", Password: "password123", Name: "Cashier Two", RoleID: auth.RoleCashierID,
	}); err != nil {
		t.Fatalf("HR creating cashier: %v", err)
	}
	equalHR, err := svc.Roles.Create(ctx, ownerID, "HR Two Role", hrPerms)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Users.CreateStaff(ctx, hr.ID, services.CreateStaffInput{
		Username: "hr3", Password: "password123", Name: "HR Three", RoleID: equalHR.ID,
	}); !errors.Is(err, services.ErrNotAllowed) {
		t.Fatalf("HR assigning equal custom role err = %v, want ErrNotAllowed", err)
	}
	if _, err := svc.Users.CreateStaff(ctx, hr.ID, services.CreateStaffInput{
		Username: "manager2", Password: "password123", Name: "Manager Two", RoleID: auth.RoleManagerID,
	}); err != nil {
		// Manager's 4 permissions are a strict subset of HR's 6.
		t.Fatalf("HR creating manager: %v", err)
	}
	if err := svc.Users.SetDisabled(ctx, hr.ID, hrCoworker.ID, true); !errors.Is(err, services.ErrNotAllowed) {
		t.Fatalf("HR disabling equal-role coworker err = %v, want ErrNotAllowed", err)
	}
}
