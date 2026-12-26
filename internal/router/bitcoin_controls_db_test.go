package router

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/services"
)

func seedBitcoinControlState(t *testing.T, f *bitcoinFixture, address string, verified, enabled bool) {
	t.Helper()
	at := time.Now().UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano)
	verifiedValue, enabledValue := "0", "0"
	if verified {
		verifiedValue = "1"
	}
	if enabled {
		enabledValue = "1"
	}
	if _, err := f.pool.Exec(context.Background(), `
		INSERT INTO app_settings (key, value) VALUES
			('bitcoin_address', $1),
			('bitcoin_address_at', $2),
			('bitcoin_verified', $3),
			('bitcoin_enabled', $4)`, address, at, verifiedValue, enabledValue); err != nil {
		t.Fatal(err)
	}
}

func TestBitcoinReEnableButtonForVerifiedOffOwner(t *testing.T) {
	f := newBitcoinFixture(t)
	ctx := context.Background()
	ownerID := seedOwner(t, f.h)
	ownerToken := mustSession(t, f.h, ownerID)
	_, recovery := linkViaHTTP(t, f.r, ownerToken)
	address := f.wallet.Address("shop")
	seedBitcoinControlState(t, f, address, true, false)

	rec := doRequest(f.r, http.MethodGet, "/admin/bitcoin", ownerToken)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Bitcoin is off.") ||
		!strings.Contains(body, `action="/admin/bitcoin/on"`) ||
		!strings.Contains(body, "Turn bitcoin on again") {
		t.Fatalf("verified/off owner page = %d:\n%s", rec.Code, body)
	}

	admin, err := f.h.Services.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "admin1", Password: "password123", Name: "Admin", RoleID: auth.RoleAdminID,
	})
	if err != nil {
		t.Fatal(err)
	}
	adminToken := mustSession(t, f.h, admin.ID)
	rec = doRequest(f.r, http.MethodGet, "/admin/bitcoin", adminToken)
	body = rec.Body.String()
	if rec.Code != http.StatusOK || strings.Contains(body, "Turn bitcoin on again") ||
		strings.Contains(body, `action="/admin/bitcoin/on"`) {
		t.Fatalf("verified/off non-owner page = %d:\n%s", rec.Code, body)
	}
	if rec := postForm(f.r, "/admin/bitcoin/on", nil, adminToken); rec.Code != http.StatusForbidden {
		t.Fatalf("non-owner bitcoin on = %d, want 403", rec.Code)
	}

	rec = postForm(f.r, "/admin/bitcoin/on", nil, ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "data-confirm-form") {
		t.Fatalf("bitcoin on without confirmation = %d", rec.Code)
	}
	if settings, _ := f.h.Services.Bitcoin.Get(ctx); settings.Enabled {
		t.Fatal("bitcoin on without confirmation enabled bitcoin")
	}
	rec = postValues(f.r, "/admin/bitcoin/on", confirmed(nil, "password123", recovery[0]), ownerToken)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/bitcoin?msg=on" {
		t.Fatalf("confirmed bitcoin on = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if !f.h.Services.Bitcoin.Ready(ctx) {
		t.Fatal("confirmed bitcoin on did not enable the verified address")
	}
	rec = doRequest(f.r, http.MethodGet, "/admin/bitcoin", ownerToken)
	body = rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Bitcoin is on.") ||
		strings.Contains(body, "Turn bitcoin on again") || strings.Contains(body, `action="/admin/bitcoin/on"`) {
		t.Fatalf("enabled owner page = %d:\n%s", rec.Code, body)
	}
}

func TestBitcoinReEnableButtonHiddenWhenUnverifiedOff(t *testing.T) {
	f := newBitcoinFixture(t)
	ownerID := seedOwner(t, f.h)
	ownerToken := mustSession(t, f.h, ownerID)
	seedBitcoinControlState(t, f, f.wallet.Address("shop"), false, false)

	rec := doRequest(f.r, http.MethodGet, "/admin/bitcoin", ownerToken)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || strings.Contains(body, "Turn bitcoin on again") ||
		strings.Contains(body, `action="/admin/bitcoin/on"`) {
		t.Fatalf("unverified/off owner page = %d:\n%s", rec.Code, body)
	}
	if !strings.Contains(body, "Get a test invoice") {
		t.Fatalf("unverified/off owner page missing test form:\n%s", body)
	}
}

func TestBitcoinReEnableButtonHiddenWhenEnabled(t *testing.T) {
	f := newBitcoinFixture(t)
	ownerID := seedOwner(t, f.h)
	ownerToken := mustSession(t, f.h, ownerID)
	seedBitcoinControlState(t, f, f.wallet.Address("shop"), true, true)

	rec := doRequest(f.r, http.MethodGet, "/admin/bitcoin", ownerToken)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Bitcoin is on.") ||
		strings.Contains(body, "Turn bitcoin on again") || strings.Contains(body, `action="/admin/bitcoin/on"`) {
		t.Fatalf("enabled owner page = %d:\n%s", rec.Code, body)
	}
}
