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
	if !strings.Contains(body, "Save the same address again before testing it.") ||
		!strings.Contains(body, "The address has not passed its test payment yet.") {
		t.Fatalf("legacy page missing re-save prompt:\n%s", body)
	}
	if strings.Contains(body, "Get a test invoice") || strings.Contains(body, `action="/admin/bitcoin/test"`) {
		t.Fatalf("legacy page still offers a test invoice:\n%s", body)
	}

	_, recovery := linkViaHTTP(t, f.r, ownerToken)
	invoicesBefore := f.wallet.Invoices()
	rec = postValues(f.r, "/admin/bitcoin/test", confirmed(nil, "password123", recovery[0]), ownerToken)
	if rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `<span class="toast-message">Save the same address again before testing it.</span>`) {
		t.Fatalf("legacy test invoice request = %d %q", rec.Code, rec.Body.String())
	}
	if f.wallet.Invoices() != invoicesBefore {
		t.Fatalf("legacy test invoice request called the wallet: %d -> %d", invoicesBefore, f.wallet.Invoices())
	}

	rec = postValues(f.r, "/admin/bitcoin/address", confirmed(map[string]string{"address": address}, "password123", recovery[1]), ownerToken)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("re-saving legacy address = %d %q", rec.Code, rec.Body.String())
	}
	settings, err := f.h.Services.Bitcoin.Get(ctx)
	if err != nil || settings.Address != address || settings.AddressAt == nil || settings.Verified || settings.Enabled {
		t.Fatalf("settings after legacy re-save = %+v, %v", settings, err)
	}
	rec = doRequest(f.r, http.MethodGet, "/admin/bitcoin", ownerToken)
	body = rec.Body.String()
	if rec.Code != http.StatusOK || strings.Contains(body, "Bitcoin is on.") ||
		strings.Contains(body, "Turn bitcoin on again") {
		t.Fatalf("page after legacy recovery = %d %q", rec.Code, body)
	}
	if !strings.Contains(body, "Bitcoin address changed") || !strings.Contains(body, "Get a test invoice") {
		t.Fatalf("page after legacy recovery missing banner or test form:\n%s", body)
	}
	if settings.Ready() {
		t.Fatal("legacy recovery left bitcoin ready")
	}
	var action, oldValue, newValue string
	if err := f.pool.QueryRow(ctx, `
		SELECT action, COALESCE(old_value, ''), COALESCE(new_value, '')
		FROM activity_log WHERE action LIKE 'bitcoin.%' ORDER BY created_at DESC LIMIT 1`).Scan(&action, &oldValue, &newValue); err != nil {
		t.Fatal(err)
	}
	if action != services.ActivityBitcoinAddressChanged || oldValue != address || newValue != address {
		t.Fatalf("legacy recovery activity = %q %q -> %q", action, oldValue, newValue)
	}

	invoicesBefore = f.wallet.Invoices()
	rec = postValues(f.r, "/admin/bitcoin/test", confirmed(nil, "password123", recovery[2]), ownerToken)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/bitcoin" {
		t.Fatalf("test invoice after legacy re-save = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if f.wallet.Invoices() != invoicesBefore+1 {
		t.Fatalf("test invoice after legacy re-save called the wallet %d times, want 1", f.wallet.Invoices()-invoicesBefore)
	}
	payments, err := f.h.Services.Payments.TestInvoices(ctx, address)
	if err != nil || len(payments) != 1 || payments[0].Status != services.PaymentPending || payments[0].OrderID != nil {
		t.Fatalf("test invoices after legacy re-save = %+v, %v", payments, err)
	}
	settings, err = f.h.Services.Bitcoin.Get(ctx)
	if err != nil || settings.AddressAt == nil || settings.Verified || settings.Enabled || settings.Ready() {
		t.Fatalf("test invoice changed bitcoin settings = %+v, %v", settings, err)
	}
}
