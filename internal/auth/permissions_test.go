package auth

import "testing"

func TestPermissionListIsFixed(t *testing.T) {
	defs := AllPermissions()
	if len(defs) != 8 {
		t.Fatalf("permission count = %d, want 8", len(defs))
	}
	seen := map[string]bool{}
	for _, d := range defs {
		if d.Name == "" || d.Label == "" {
			t.Fatalf("incomplete definition: %+v", d)
		}
		if seen[d.Name] {
			t.Fatalf("duplicate permission %q", d.Name)
		}
		seen[d.Name] = true
		if !ValidPermission(d.Name) {
			t.Fatalf("ValidPermission(%q) = false", d.Name)
		}
	}
	for _, bogus := range []string{"", "owner", "backup", "roles", "admin", "manage_staff ", "ORDERS"} {
		if ValidPermission(bogus) {
			t.Fatalf("ValidPermission(%q) = true, want false", bogus)
		}
	}
}

func TestNormalizePermissionsDropsUnknownAndDuplicates(t *testing.T) {
	in := []string{PermReviews, "owner", PermItems, PermItems, "backup", PermOrders}
	got := NormalizePermissions(in)
	want := []string{PermOrders, PermItems, PermReviews}
	if len(got) != len(want) {
		t.Fatalf("NormalizePermissions = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("NormalizePermissions = %v, want %v", got, want)
		}
	}
}

func TestHasPermission(t *testing.T) {
	perms := []string{PermOrders, "owner", "backup"}

	if !HasPermission(false, perms, PermOrders) {
		t.Fatal("orders permission not granted")
	}
	if HasPermission(false, perms, PermItems) {
		t.Fatal("items permission granted without it")
	}
	// A stored name that is not a permission can never grant anything,
	// including what looks like an owner-only action.
	for _, bogus := range []string{"owner", "backup", "roles", "transfer_ownership"} {
		if HasPermission(false, perms, bogus) {
			t.Fatalf("stored permission %q granted a check", bogus)
		}
	}
	// The owner passes every valid permission, but unknown names still do not
	// match.
	for _, def := range AllPermissions() {
		if !HasPermission(true, nil, def.Name) {
			t.Fatalf("owner refused %q", def.Name)
		}
	}
	if HasPermission(true, nil, "owner") {
		t.Fatal("owner check matched an unknown permission name")
	}

	var nilSession *SessionData
	if nilSession.HasPermission(PermOrders) {
		t.Fatal("nil session granted a permission")
	}
	if !(&SessionData{IsOwner: true}).HasPermission(PermOrders) {
		t.Fatal("owner session refused a permission")
	}
	if (&SessionData{Permissions: []string{PermItems, "junk"}}).HasPermission(PermOrders) {
		t.Fatal("session granted a permission it lacks")
	}
}

func TestPermissionLabelsSkipsUnknownNames(t *testing.T) {
	got := PermissionLabels([]string{PermReviews, "owner", PermOrders, PermOrders})
	if len(got) != 2 || got[0] != "See, finish and cancel orders" || got[1] != "Moderate reviews" {
		t.Fatalf("labels = %q", got)
	}
}
