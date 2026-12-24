package router

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/auth"
)

func TestSensitiveActionNeedsPasswordAndCode(t *testing.T) {
	h, r, pool := newPermRouter(t)
	// Wrong-code attempts in this test should not wait out real login delays.
	h.Auth.LoginGuard = auth.NewLoginGuard(4, 3, 5, time.Millisecond, 2*time.Millisecond)
	ctx := context.Background()
	ownerID := seedOwner(t, h)
	ownerToken := mustSession(t, h, ownerID)
	secret, recovery := linkViaHTTP(t, r, ownerToken)
	raw, _ := auth.DecodeTOTPSecret(secret)
	now := time.Now()
	roleFields := func(name string, perms ...string) url.Values {
		return url.Values{"name": {name}, "permissions": perms}
	}
	countStocker := func() int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM roles WHERE name = 'Stocker'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	rec := postForm(r, "/admin/roles", roleFields("Stocker", auth.PermItems), ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "data-confirm-form") ||
		!strings.Contains(rec.Body.String(), `value="Stocker"`) {
		t.Fatalf("role create confirm page = %d", rec.Code)
	}
	rec = postForm(r, "/admin/roles", confirmForm(roleFields("Stocker", auth.PermItems), "password123", ""), ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Wrong password or code.") {
		t.Fatalf("password-only confirm = %d", rec.Code)
	}
	rec = postForm(r, "/admin/roles", confirmForm(roleFields("Stocker", auth.PermItems), "", recovery[0]), ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Wrong password or code.") {
		t.Fatalf("code-only confirm = %d", rec.Code)
	}
	for name, code := range map[string]string{
		"old":    auth.TOTPCodeAt(raw, now.Add(-120*time.Second)),
		"future": auth.TOTPCodeAt(raw, now.Add(120*time.Second)),
	} {
		rec = postForm(r, "/admin/roles", confirmForm(roleFields("Stocker", auth.PermItems), "password123", code), ownerToken)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Wrong password or code.") {
			t.Fatalf("%s code confirm = %d", name, rec.Code)
		}
	}
	if countStocker() != 0 {
		t.Fatal("unconfirmed role create changed the database")
	}

	rec = postForm(r, "/admin/roles", confirmForm(roleFields("Stocker", auth.PermItems), "password123", recovery[0]), ownerToken)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/roles?msg=created" {
		t.Fatalf("confirmed role create = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if countStocker() != 1 {
		t.Fatal("confirmed role create did not create the role")
	}
	roles, _ := h.Services.Roles.List(ctx)
	stockerID := uuid.Nil
	for _, role := range roles {
		if role.Name == "Stocker" {
			stockerID = role.ID
		}
	}

	// The recovery code used above cannot confirm a different action.
	update := confirmForm(roleFields("Stock keeper", auth.PermItems, auth.PermReviews), "password123", recovery[0])
	rec = postForm(r, "/admin/roles/"+stockerID.String(), update, ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Wrong password or code.") {
		t.Fatalf("reused recovery code confirm = %d", rec.Code)
	}

	// A TOTP code works for one action and not for the next one.
	if _, err := pool.Exec(ctx, `UPDATE user_authenticators SET last_step = 0 WHERE user_id = $1`, ownerID); err != nil {
		t.Fatal(err)
	}
	totp := auth.TOTPCodeAt(raw, time.Now())
	rec = postForm(r, "/admin/roles", confirmForm(roleFields("Second", auth.PermOrders), "password123", totp), ownerToken)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("TOTP-confirmed role create = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	reuse := confirmForm(roleFields("Stock keeper", auth.PermItems, auth.PermReviews), "password123", totp)
	rec = postForm(r, "/admin/roles/"+stockerID.String(), reuse, ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Wrong password or code.") {
		t.Fatalf("reused TOTP code confirm = %d", rec.Code)
	}
	if got, err := h.Services.Roles.Get(ctx, stockerID); err != nil || got.Name != "Stocker" {
		t.Fatal("reused code changed the role")
	}
}
