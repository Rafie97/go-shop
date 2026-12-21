package router

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/services"
)

func TestBitcoinAddressNeedsConfirmAndAuthenticator(t *testing.T) {
	f := newBitcoinFixture(t)
	ctx := context.Background()
	ownerID := seedOwner(t, f.h)
	ownerToken := mustSession(t, f.h, ownerID)
	address := f.wallet.Address("shop")

	// Without a linked authenticator the owner is asked to link one first.
	rec := postConfirmed(f.r, "/admin/bitcoin/address", url.Values{"address": {address}}, ownerToken, "password123")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Link an authenticator app first") {
		t.Fatalf("address without authenticator = %d", rec.Code)
	}
	if settings, _ := f.h.Services.Bitcoin.Get(ctx); settings.Address != "" {
		t.Fatal("address saved without an authenticator")
	}

	_, recovery := linkViaHTTP(t, f.r, ownerToken)
	// A confirmed post without the password or code fails.
	rec = postForm(f.r, "/admin/bitcoin/address", url.Values{"address": {address}}, ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "data-confirm-form") {
		t.Fatalf("address without confirmation = %d", rec.Code)
	}
	rec = postValues(f.r, "/admin/bitcoin/address", confirmed(map[string]string{"address": address}, "password123", "000000"), ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Wrong password or code.") {
		t.Fatalf("address with bad code = %d", rec.Code)
	}
	rec = postValues(f.r, "/admin/bitcoin/address", confirmed(map[string]string{"address": "bad"}, "password123", recovery[0]), ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "not a valid Lightning address") {
		t.Fatalf("bad address = %d", rec.Code)
	}
	// A recovery code used for a failed attempt is spent; a fresh one works.
	rec = postValues(f.r, "/admin/bitcoin/address", confirmed(map[string]string{"address": address}, "password123", recovery[1]), ownerToken)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/bitcoin?msg=saved" {
		t.Fatalf("address save = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	settings, err := f.h.Services.Bitcoin.Get(ctx)
	if err != nil || settings.Address != address || settings.Verified || settings.Enabled {
		t.Fatalf("settings after save = %+v, %v", settings, err)
	}

	// Non-owners: an admin with bitcoin_emergency can see the page and turn
	// bitcoin off, but cannot change the address; a manager cannot even look.
	admin, err := f.h.Services.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "admin1", Password: "password123", Name: "Admin", RoleID: auth.RoleAdminID,
	})
	if err != nil {
		t.Fatal(err)
	}
	manager, err := f.h.Services.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "mia", Password: "password123", Name: "Mia", RoleID: auth.RoleManagerID,
	})
	if err != nil {
		t.Fatal(err)
	}
	adminToken := mustSession(t, f.h, admin.ID)
	managerToken := mustSession(t, f.h, manager.ID)
	if rec := doRequest(f.r, http.MethodGet, "/admin/bitcoin", adminToken); rec.Code != http.StatusOK {
		t.Fatalf("admin GET bitcoin = %d", rec.Code)
	}
	if rec := postForm(f.r, "/admin/bitcoin/address", url.Values{"address": {f.wallet.Address("evil")}}, adminToken); rec.Code != http.StatusForbidden {
		t.Fatalf("admin address change = %d, want 403", rec.Code)
	}
	if rec := postForm(f.r, "/admin/bitcoin/off", nil, adminToken); rec.Code != http.StatusSeeOther {
		t.Fatalf("admin bitcoin off = %d", rec.Code)
	}
	if rec := postForm(f.r, "/admin/bitcoin/on", nil, adminToken); rec.Code != http.StatusForbidden {
		t.Fatalf("admin bitcoin on = %d, want 403", rec.Code)
	}
	if rec := doRequest(f.r, http.MethodGet, "/admin/bitcoin", managerToken); rec.Code != http.StatusForbidden {
		t.Fatalf("manager GET bitcoin = %d, want 403", rec.Code)
	}
	if rec := postForm(f.r, "/admin/bitcoin/off", nil, managerToken); rec.Code != http.StatusForbidden {
		t.Fatalf("manager bitcoin off = %d, want 403", rec.Code)
	}

	// Every change is in the activity log.
	rows, err := f.pool.Query(ctx, `SELECT action FROM activity_log WHERE action LIKE 'bitcoin.%' ORDER BY created_at`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var actions []string
	for rows.Next() {
		var action string
		if err := rows.Scan(&action); err != nil {
			t.Fatal(err)
		}
		actions = append(actions, action)
	}
	joined := strings.Join(actions, ",")
	for _, want := range []string{"bitcoin.address.set", "bitcoin.off"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("activity actions = %q, missing %q", joined, want)
		}
	}
}
