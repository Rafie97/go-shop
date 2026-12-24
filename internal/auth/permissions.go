package auth

import (
	"slices"

	"github.com/google/uuid"
)

// Permission names. Each one guards a group of admin routes and pages.
// Owner-only actions are checked with users.is_owner instead and are never
// permission names, so no role can grant them.
const (
	PermOrders       = "orders"
	PermRefundWithin = "refund_within_limits"
	PermRefundAbove  = "refund_above_limits"
	PermItems        = "items"
	PermReviews      = "reviews"
	PermManageStaff  = "manage_staff"
	PermBitcoinOff   = "bitcoin_emergency"
	PermActivityLog  = "activity_log"
)

// PermissionDef describes one permission for the roles page.
type PermissionDef struct {
	Name  string
	Label string
}

// permissionDefs is the complete list, in the order the roles page shows.
var permissionDefs = []PermissionDef{
	{PermOrders, "See, finish and cancel orders"},
	{PermRefundWithin, "Refund within the limits"},
	{PermRefundAbove, "Refund above the limits"},
	{PermItems, "Edit items, prices, promos, recipes and the map"},
	{PermReviews, "Moderate reviews"},
	{PermManageStaff, "Manage staff below them"},
	{PermBitcoinOff, "Turn bitcoin off in an emergency"},
	{PermActivityLog, "See the activity log"},
}

// AllPermissions returns the permission list in display order.
func AllPermissions() []PermissionDef {
	out := make([]PermissionDef, len(permissionDefs))
	copy(out, permissionDefs)
	return out
}

// AllPermissionNames returns every valid permission name.
func AllPermissionNames() []string {
	out := make([]string, 0, len(permissionDefs))
	for _, p := range permissionDefs {
		out = append(out, p.Name)
	}
	return out
}

// ValidPermission reports whether name is a permission the app knows.
func ValidPermission(name string) bool {
	for _, p := range permissionDefs {
		if p.Name == name {
			return true
		}
	}
	return false
}

// PermissionLabels returns the labels of the valid names in perms, in display
// order.
func PermissionLabels(perms []string) []string {
	out := make([]string, 0, len(perms))
	for _, p := range permissionDefs {
		if slices.Contains(perms, p.Name) {
			out = append(out, p.Label)
		}
	}
	return out
}

// NormalizePermissions drops unknown permission names and duplicates and
// returns the rest in the canonical order. A stored permission that is not on
// the list is ignored, so it can never grant anything.
func NormalizePermissions(perms []string) []string {
	given := make(map[string]bool, len(perms))
	for _, p := range perms {
		given[p] = true
	}
	out := make([]string, 0, len(perms))
	for _, p := range permissionDefs {
		if given[p.Name] {
			out = append(out, p.Name)
		}
	}
	return out
}

// HasPermission reports whether the owner flag or perms grants perm. Unknown
// names never match. The owner has every valid permission.
func HasPermission(isOwner bool, perms []string, perm string) bool {
	if !ValidPermission(perm) {
		return false
	}
	if isOwner {
		return true
	}
	for _, p := range perms {
		if p == perm {
			return true
		}
	}
	return false
}

// The three starting roles. Their IDs are fixed by the startup migration so
// setup and ownership transfer still find the top role after a rename.
const (
	RoleCashier = "Cashier"
	RoleManager = "Manager"
	RoleAdmin   = "Admin"
)

var (
	RoleCashierID = uuid.MustParse("11111111-1111-4111-8111-111111111111")
	RoleManagerID = uuid.MustParse("22222222-2222-4222-8222-222222222222")
	RoleAdminID   = uuid.MustParse("33333333-3333-4333-8333-333333333333")
)
