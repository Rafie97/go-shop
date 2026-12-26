package router

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/rafa/go-shop/internal/services"
)

func seedLegacyBitcoinSettings(t *testing.T, f *bitcoinFixture, address string) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), `
		INSERT INTO app_settings (key, value) VALUES
			('bitcoin_address', $1),
			('bitcoin_verified', '1'),
			('bitcoin_enabled', '1')`, address); err != nil {
		t.Fatal(err)
	}
}

func TestBitcoinAdminPageDoesNotShowLegacySettingsAsEnabled(t *testing.T) {
	f := newBitcoinFixture(t)
	ctx := context.Background()
	ownerID := seedOwner(t, f.h)
	ownerToken := mustSession(t, f.h, ownerID)
	address := f.wallet.Address("shop")
	seedLegacyBitcoinSettings(t, f, address)

	rec := doRequest(f.r, http.MethodGet, "/admin/bitcoin", ownerToken)
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("bitcoin page with legacy settings = %d", rec.Code)
	}
	if strings.Contains(body, "Bitcoin is on.") || strings.Contains(body, "The address passed its test;") ||
		strings.Contains(body, "Turn bitcoin on again") {
		t.Fatalf("legacy settings shown as enabled or verified:\n%s", body)
	}
	if !strings.Contains(body, "The address has not passed its test payment yet.") ||
		!strings.Contains(body, "Get a test invoice") {
		t.Fatalf("legacy page missing recovery prompts:\n%s", body)
	}

	_, recovery := linkViaHTTP(t, f.r, ownerToken)
	rec = postValues(f.r, "/admin/bitcoin/address", confirmed(map[string]string{"address": address}, "password123", recovery[0]), ownerToken)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("re-saving legacy address = %d %q", rec.Code, rec.Body.String())
	}
	settings, err := f.h.Services.Bitcoin.Get(ctx)
	if err != nil || settings.Address != address || settings.AddressAt == nil || settings.Verified || settings.Enabled {
		t.Fatalf("settings after legacy re-save = %+v, %v", settings, err)
	}
	rec = doRequest(f.r, http.MethodGet, "/admin/bitcoin", ownerToken)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "Bitcoin is on.") {
		t.Fatalf("page after legacy recovery = %d", rec.Code)
	}
	if settings.Ready() {
		t.Fatal("legacy recovery left bitcoin ready")
	}
	var action string
	if err := f.pool.QueryRow(ctx, `SELECT action FROM activity_log WHERE action LIKE 'bitcoin.%' ORDER BY created_at DESC LIMIT 1`).Scan(&action); err != nil {
		t.Fatal(err)
	}
	if action != services.ActivityBitcoinAddressChanged {
		t.Fatalf("legacy recovery action = %q", action)
	}
}
