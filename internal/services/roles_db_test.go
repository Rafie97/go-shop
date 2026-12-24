package services_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/models"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/internal/testdb"
)

func TestRolesOwnerOnlyAndDeleteInUse(t *testing.T) {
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

	// The owner creates a custom role; unknown permissions are ignored.
	role, err := svc.Roles.Create(ctx, ownerID, "Stocker", []string{auth.PermItems, "owner", "backup", auth.PermItems})
	if err != nil {
		t.Fatal(err)
	}
	if len(role.Permissions) != 1 || role.Permissions[0] != auth.PermItems {
		t.Fatalf("stored permissions = %v, want only items", role.Permissions)
	}

	// Nobody but the owner can create, edit or delete a role, whatever
	// permissions they have.
	if _, err := svc.Roles.Create(ctx, admin.ID, "Other", nil); !errors.Is(err, services.ErrOwnerOnly) {
		t.Fatalf("admin role create err = %v, want ErrOwnerOnly", err)
	}
	if _, err := svc.Roles.Update(ctx, admin.ID, role.ID, "Hacked", auth.AllPermissionNames()); !errors.Is(err, services.ErrOwnerOnly) {
		t.Fatalf("admin role update err = %v, want ErrOwnerOnly", err)
	}
	if err := svc.Roles.Delete(ctx, admin.ID, role.ID); !errors.Is(err, services.ErrOwnerOnly) {
		t.Fatalf("admin role delete err = %v, want ErrOwnerOnly", err)
	}

	renamed, err := svc.Roles.Update(ctx, ownerID, role.ID, "Stocker 2", []string{auth.PermItems, auth.PermReviews, "junk"})
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Name != "Stocker 2" || len(renamed.Permissions) != 2 {
		t.Fatalf("updated role = %+v", renamed)
	}

	// Duplicate names are refused, whatever the case.
	if _, err := svc.Roles.Create(ctx, ownerID, "manager", nil); !errors.Is(err, services.ErrRoleNameTaken) {
		t.Fatalf("duplicate role name err = %v, want ErrRoleNameTaken", err)
	}

	// A role in use cannot be deleted.
	staff, err := svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "stock1", Password: "password123", Name: "Stock One", RoleID: role.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Roles.Delete(ctx, ownerID, role.ID); !errors.Is(err, services.ErrRoleInUse) {
		t.Fatalf("delete role in use err = %v, want ErrRoleInUse", err)
	}

	// Move the user away, then the role can be deleted.
	if _, err := svc.Users.UpdateRole(ctx, ownerID, staff.ID, auth.RoleCashierID); err != nil {
		t.Fatal(err)
	}
	if err := svc.Roles.Delete(ctx, ownerID, role.ID); err != nil {
		t.Fatalf("deleting unused role: %v", err)
	}
	if _, err := svc.Roles.Get(ctx, role.ID); !errors.Is(err, services.ErrRoleNotFound) {
		t.Fatalf("deleted role get err = %v, want ErrRoleNotFound", err)
	}
}

func enrollAuthenticator(t *testing.T, a *auth.Auth, userID uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	secret, err := a.BeginLinking(ctx, userID, now)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := auth.DecodeTOTPSecret(secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.ConfirmLinking(ctx, userID, auth.TOTPCodeAt(raw, now), now); err != nil {
		t.Fatal(err)
	}
}

func TestTransferOwnershipRequiresTargetAuthenticator(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := auth.New(pool, time.Hour)
	a.SetAppKey([]byte("0123456789abcdef0123456789abcdef"))
	svc := services.New(pool)
	ownerID := newOwner(t, svc, a)
	enrollAuthenticator(t, a, ownerID)

	target, err := svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "mia", Password: "password123", Name: "Mia", RoleID: auth.RoleManagerID,
	})
	if err != nil {
		t.Fatal(err)
	}

	// A target with no authenticator cannot become owner, and nothing changes.
	if err := svc.Roles.TransferOwnership(ctx, ownerID, target.ID); !errors.Is(err, services.ErrTransferTargetNeedsAuthenticator) {
		t.Fatalf("transfer to unenrolled target err = %v, want ErrTransferTargetNeedsAuthenticator", err)
	}
	owner, err := svc.Users.GetByID(ctx, ownerID)
	if err != nil || !owner.IsOwner {
		t.Fatalf("owner after refused transfer = %+v err=%v, want owner", owner, err)
	}
	staff, err := svc.Users.GetByID(ctx, target.ID)
	if err != nil || staff.IsOwner || staff.RoleID != auth.RoleManagerID {
		t.Fatalf("target after refused transfer = %+v err=%v, want unchanged manager", staff, err)
	}

	// A pending link does not count until it is confirmed.
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	secret, err := a.BeginLinking(ctx, target.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Roles.TransferOwnership(ctx, ownerID, target.ID); !errors.Is(err, services.ErrTransferTargetNeedsAuthenticator) {
		t.Fatalf("transfer to pending target err = %v, want ErrTransferTargetNeedsAuthenticator", err)
	}

	// With a confirmed authenticator the transfer succeeds.
	raw, err := auth.DecodeTOTPSecret(secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.ConfirmLinking(ctx, target.ID, auth.TOTPCodeAt(raw, now), now); err != nil {
		t.Fatal(err)
	}

	if err := svc.Roles.TransferOwnership(ctx, ownerID, target.ID); err != nil {
		t.Fatalf("transfer to enrolled target: %v", err)
	}
	newOwner, err := svc.Users.GetByID(ctx, target.ID)
	if err != nil || !newOwner.IsOwner {
		t.Fatalf("target after transfer = %+v err=%v, want owner", newOwner, err)
	}
	formerOwner, err := svc.Users.GetByID(ctx, ownerID)
	if err != nil || formerOwner.IsOwner || formerOwner.RoleID != auth.RoleAdminID {
		t.Fatalf("former owner = %+v err=%v, want non-owner admin", formerOwner, err)
	}
}

func TestTransferOwnershipIsAtomicAndConcurrent(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := auth.New(pool, time.Hour)
	a.SetAppKey([]byte("0123456789abcdef0123456789abcdef"))
	svc := services.New(pool)
	ownerID := newOwner(t, svc, a)

	mia, err := svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "mia", Password: "password123", Name: "Mia", RoleID: auth.RoleManagerID,
	})
	if err != nil {
		t.Fatal(err)
	}
	enrollAuthenticator(t, a, mia.ID)
	bob, err := svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "bob", Password: "password123", Name: "Bob", RoleID: auth.RoleManagerID,
	})
	if err != nil {
		t.Fatal(err)
	}
	enrollAuthenticator(t, a, bob.ID)

	// Nobody but the owner can transfer ownership.
	if err := svc.Roles.TransferOwnership(ctx, mia.ID, bob.ID); !errors.Is(err, services.ErrOwnerOnly) {
		t.Fatalf("staff transfer err = %v, want ErrOwnerOnly", err)
	}

	// Two transfers at once leave exactly one owner.
	var wg sync.WaitGroup
	results := make(chan error, 2)
	start := make(chan struct{})
	for _, target := range []uuid.UUID{mia.ID, bob.ID} {
		wg.Add(1)
		go func(target uuid.UUID) {
			defer wg.Done()
			<-start
			results <- svc.Roles.TransferOwnership(ctx, ownerID, target)
		}(target)
	}
	close(start)
	wg.Wait()
	close(results)

	var successes, ownerOnly int
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, services.ErrOwnerOnly):
			ownerOnly++
		default:
			t.Fatalf("unexpected transfer error: %v", err)
		}
	}
	if successes != 1 || ownerOnly != 1 {
		t.Fatalf("successes=%d ownerOnly=%d, want 1 and 1", successes, ownerOnly)
	}

	users, err := svc.Users.GetAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var newOwnerID uuid.UUID
	owners := 0
	for _, u := range users {
		if u.IsOwner {
			owners++
			newOwnerID = u.ID
		}
	}
	if owners != 1 {
		t.Fatalf("owners = %d, want 1", owners)
	}

	oldOwner, err := svc.Users.GetByID(ctx, ownerID)
	if err != nil || oldOwner.IsOwner || oldOwner.RoleID != auth.RoleAdminID {
		t.Fatalf("old owner = %+v err=%v, want a non-owner admin", oldOwner, err)
	}

	// The new owner's session gains owner powers on the next request; the old
	// owner's loses them.
	newSession, err := a.Sessions.Create(ctx, newOwnerID)
	if err != nil {
		t.Fatal(err)
	}
	oldSession, err := a.Sessions.Create(ctx, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := a.Sessions.Validate(ctx, newSession.Token); err != nil || !v.IsOwner {
		t.Fatalf("new owner session = %+v err=%v, want owner", v, err)
	}
	if v, err := a.Sessions.Validate(ctx, oldSession.Token); err != nil || v.IsOwner || v.RoleName != auth.RoleAdmin {
		t.Fatalf("old owner session = %+v err=%v, want non-owner admin", v, err)
	}

	// The former owner cannot transfer again.
	if err := svc.Roles.TransferOwnership(ctx, ownerID, mia.ID); !errors.Is(err, services.ErrOwnerOnly) {
		t.Fatalf("former owner transfer err = %v, want ErrOwnerOnly", err)
	}
}

func TestPermissionChangeAppliesOnNextRequest(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := auth.New(pool, time.Hour)
	svc := services.New(pool)
	ownerID := newOwner(t, svc, a)

	role, err := svc.Roles.Create(ctx, ownerID, "Orders only", []string{auth.PermOrders})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "orders1", Password: "password123", Name: "Orders One", RoleID: role.ID,
	}); err != nil {
		t.Fatal(err)
	}
	session, err := a.Login(ctx, auth.LoginInput{Username: "orders1", Password: "password123"})
	if err != nil {
		t.Fatal(err)
	}

	validated, err := a.Sessions.Validate(ctx, session.Token)
	if err != nil {
		t.Fatal(err)
	}
	if !validated.HasPermission(auth.PermOrders) || validated.HasPermission(auth.PermItems) {
		t.Fatalf("initial permissions = %v", validated.Permissions)
	}

	// The owner clears the permission; the same session sees the change on
	// its next request, without logging in again.
	if _, err := svc.Roles.Update(ctx, ownerID, role.ID, "Orders only", nil); err != nil {
		t.Fatal(err)
	}
	validated, err = a.Sessions.Validate(ctx, session.Token)
	if err != nil {
		t.Fatalf("session should stay valid after a permission change: %v", err)
	}
	if validated.HasPermission(auth.PermOrders) {
		t.Fatalf("permission change did not apply on the next request: %v", validated.Permissions)
	}
}

func TestActivityLogRecordsChangesWithoutSecrets(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := auth.New(pool, time.Hour)
	svc := services.New(pool)
	ownerID := newOwner(t, svc, a)

	role, err := svc.Roles.Create(ctx, ownerID, "Stocker", []string{auth.PermItems})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Roles.Update(ctx, ownerID, role.ID, "Stocker", []string{auth.PermItems, auth.PermReviews}); err != nil {
		t.Fatal(err)
	}
	const createPassword = "very-secret-pass-1"
	staff, err := svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "stock1", Password: createPassword, Name: "Stock One", RoleID: role.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Users.UpdateRole(ctx, ownerID, staff.ID, auth.RoleCashierID); err != nil {
		t.Fatal(err)
	}
	const resetPassword = "another-secret-pass-2"
	if err := svc.Users.ResetPassword(ctx, ownerID, staff.ID, resetPassword); err != nil {
		t.Fatal(err)
	}
	if err := svc.Users.SetDisabled(ctx, ownerID, staff.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := svc.Users.SetDisabled(ctx, ownerID, staff.ID, false); err != nil {
		t.Fatal(err)
	}

	entries, total, err := svc.Activity.ListPage(ctx, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total < 7 {
		t.Fatalf("total = %d, want at least 7 entries", total)
	}

	seen := map[string]models.ActivityEntry{}
	for _, e := range entries {
		seen[e.Action] = e
		if e.ActorUsername != "boss" {
			t.Fatalf("actor = %q, want boss", e.ActorUsername)
		}
		for _, value := range []string{e.Target, e.OldValue, e.NewValue} {
			if strings.Contains(value, createPassword) || strings.Contains(value, resetPassword) {
				t.Fatalf("activity log leaked a password: %+v", e)
			}
		}
	}

	if e := seen[services.ActivityRoleCreate]; e.Target != "Stocker" || !strings.Contains(e.NewValue, "Edit items, prices") {
		t.Fatalf("role create entry = %+v", e)
	}
	if e := seen[services.ActivityRoleUpdate]; !strings.Contains(e.OldValue, "Edit items, prices") || !strings.Contains(e.NewValue, "Moderate reviews") {
		t.Fatalf("role update entry = %+v", e)
	}
	if e := seen[services.ActivityStaffCreate]; e.Target != "stock1" || e.NewValue != "Stocker" {
		t.Fatalf("staff create entry = %+v", e)
	}
	if e := seen[services.ActivityStaffRole]; e.OldValue != "Stocker" || e.NewValue != auth.RoleCashier {
		t.Fatalf("staff role entry = %+v", e)
	}
	if e := seen[services.ActivityStaffPasswordReset]; e.OldValue != "" || e.NewValue != "" {
		t.Fatalf("password reset entry = %+v, want no values", e)
	}
	if e := seen[services.ActivityStaffDisable]; e.OldValue != "active" || e.NewValue != "disabled" {
		t.Fatalf("disable entry = %+v", e)
	}
	if e := seen[services.ActivityStaffEnable]; e.OldValue != "disabled" || e.NewValue != "active" {
		t.Fatalf("enable entry = %+v", e)
	}

	// Entries are listed newest first and pages advance by offset.
	page, _, err := svc.Activity.ListPage(ctx, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 2 || page[0].CreatedAt.Before(page[1].CreatedAt) {
		t.Fatalf("page = %+v, want newest first", page)
	}
}
