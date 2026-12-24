package router

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/rafa/go-shop/internal/auth"
)

func TestAuthenticatorLinkingThroughRouter(t *testing.T) {
	h, r, pool := newPermRouter(t)
	ctx := context.Background()
	ownerID := seedOwner(t, h)
	ownerToken := mustSession(t, h, ownerID)

	secret, recovery := linkViaHTTP(t, r, ownerToken)
	var stored string
	if err := pool.QueryRow(ctx, `SELECT secret FROM user_authenticators WHERE user_id = $1`, ownerID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == secret || stored == "" {
		t.Fatalf("stored secret should be encrypted, got %q", stored)
	}
	if _, err := auth.DecodeTOTPSecret(secret); err != nil {
		t.Fatalf("generated secret is not valid base32: %v", err)
	}
	if len(recovery) != auth.RecoveryCodeCount {
		t.Fatalf("recovery codes = %d", len(recovery))
	}

	// Recovery codes can be replaced only after confirming it's you, and the
	// old ones stop working.
	rec := postForm(r, "/admin/authenticator/recovery-codes", url.Values{}, ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "data-confirm-form") {
		t.Fatalf("recovery codes without confirmation = %d", rec.Code)
	}
	form := confirmForm(nil, "password123", recovery[0])
	rec = postForm(r, "/admin/authenticator/recovery-codes", form, ownerToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("new recovery codes = %d", rec.Code)
	}
	fresh := recoveryPattern.FindAllStringSubmatch(rec.Body.String(), -1)
	if len(fresh) != auth.RecoveryCodeCount {
		t.Fatalf("new recovery codes shown = %d", len(fresh))
	}
	for _, old := range recovery {
		for _, nw := range fresh {
			if old == nw[1] {
				t.Fatal("regenerated recovery codes reused an old code")
			}
		}
	}
}

func TestSensitiveAdminRoutesRequireConfirmation(t *testing.T) {
	h, r, _ := newPermRouter(t)
	ctx := context.Background()
	ownerID := seedOwner(t, h)
	ownerToken := mustSession(t, h, ownerID)
	rec := postConfirmed(r, "/admin/roles", url.Values{"name": {"Stocker"}, "permissions": {auth.PermItems}}, ownerToken, "password123")
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("setup role = %d", rec.Code)
	}
	roles, err := h.Services.Roles.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stockerID := auth.RoleCashierID
	for _, role := range roles {
		if role.Name == "Stocker" {
			stockerID = role.ID
		}
	}
	if stockerID == auth.RoleCashierID {
		t.Fatal("Stocker role not created")
	}

	expected := map[string]bool{
		"POST /roles":             true,
		"POST /roles/{id}":        true,
		"POST /roles/{id}/delete": true,
		"POST /roles/transfer":    true,
	}
	seen := map[string]bool{}
	for _, rt := range adminRoutes() {
		if !rt.owner || rt.method == http.MethodGet {
			if requiresConfirm(rt) {
				t.Fatalf("non-owner route %s %s should not be automatically sensitive", rt.method, rt.pattern)
			}
			continue
		}
		if !requiresConfirm(rt) {
			t.Fatalf("owner mutation %s %s must require confirmation", rt.method, rt.pattern)
		}
		key := rt.method + " " + rt.pattern
		seen[key] = true

		path := adminPath(rt.pattern)
		if rt.pattern == "/roles/{id}" || rt.pattern == "/roles/{id}/delete" {
			path = "/admin/roles/" + stockerID.String()
			if strings.HasSuffix(rt.pattern, "/delete") {
				path += "/delete"
			}
		}
		rec := postForm(r, path, url.Values{}, ownerToken)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "data-confirm-form") {
			t.Fatalf("%s %s without confirmation = %d", rt.method, rt.pattern, rec.Code)
		}
	}
	for key := range expected {
		if !seen[key] {
			t.Fatalf("expected sensitive route %s is not registered", key)
		}
	}
	if role, err := h.Services.Roles.Get(ctx, stockerID); err != nil || role.Name != "Stocker" {
		t.Fatal("unconfirmed sensitive requests changed a role")
	}
}
