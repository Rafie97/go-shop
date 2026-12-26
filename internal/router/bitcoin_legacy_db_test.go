package router

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/fakes"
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

func TestBitcoinLegacyReSaveHidesOldPendingTestInvoice(t *testing.T) {
	f := newBitcoinFixture(t)
	ctx := context.Background()
	clock := &routerClock{t: time.Now().UTC()}
	f.h.Services.Bitcoin.Now = clock.Now
	f.h.Services.Payments.Now = clock.Now
	f.wallet.Set(func(w *fakes.Wallet) { w.Now = clock.Now; w.Settled = false })
	ownerID := seedOwner(t, f.h)
	ownerToken := mustSession(t, f.h, ownerID)
	_, recovery := linkViaHTTP(t, f.r, ownerToken)
	address := f.wallet.Address("shop")

	if _, err := f.h.Services.Bitcoin.SetAddress(ctx, ownerID, address); err != nil {
		t.Fatal(err)
	}
	old, err := f.h.Services.Payments.CreateTestInvoice(ctx, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	// Stand in for an invoice made by the old build before address versions
	// existed.
	if _, err := f.pool.Exec(ctx, `DELETE FROM app_settings WHERE key = 'bitcoin_address_at'`); err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Second)
	rec := postValues(f.r, "/admin/bitcoin/address", confirmed(map[string]string{"address": address}, "password123", recovery[0]), ownerToken)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("re-saving legacy address = %d %q", rec.Code, rec.Body.String())
	}
	settings, err := f.h.Services.Bitcoin.Get(ctx)
	if err != nil || settings.AddressAt == nil || !old.CreatedAt.Before(*settings.AddressAt) {
		t.Fatalf("settings after legacy re-save = %+v, old invoice created %v, %v", settings, old.CreatedAt, err)
	}

	rec = doRequest(f.r, http.MethodGet, "/admin/bitcoin", ownerToken)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || strings.Contains(body, old.Invoice) ||
		strings.Contains(body, "The test payment arrived") {
		t.Fatalf("old pending test invoice still shown after legacy re-save = %d:\n%s", rec.Code, body)
	}
	if !strings.Contains(body, "Get a test invoice") || !strings.Contains(body, `action="/admin/bitcoin/test"`) {
		t.Fatalf("page after legacy re-save does not offer a fresh test invoice:\n%s", body)
	}

	rec = postForm(f.r, "/admin/bitcoin/test", nil, ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "data-confirm-form") {
		t.Fatalf("fresh test invoice without confirmation = %d", rec.Code)
	}
	invoicesBefore := f.wallet.Invoices()
	rec = postValues(f.r, "/admin/bitcoin/test", confirmed(nil, "password123", recovery[1]), ownerToken)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/bitcoin" {
		t.Fatalf("fresh test invoice after legacy re-save = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if f.wallet.Invoices() != invoicesBefore+1 {
		t.Fatalf("fresh test invoice called the wallet %d times, want 1", f.wallet.Invoices()-invoicesBefore)
	}
	payments, err := f.h.Services.Payments.TestInvoices(ctx, address)
	if err != nil || len(payments) != 2 {
		t.Fatalf("test invoices after fresh attempt = %+v, %v", payments, err)
	}
	fresh := payments[0]
	if fresh.ID == old.ID || fresh.Status != services.PaymentPending || fresh.CreatedAt.Before(*settings.AddressAt) {
		t.Fatalf("fresh test invoice = %+v, old = %+v", fresh, old)
	}

	rec = doRequest(f.r, http.MethodGet, "/admin/bitcoin", ownerToken)
	body = rec.Body.String()
	if rec.Code != http.StatusOK || strings.Contains(body, old.Invoice) {
		t.Fatalf("page shows old test invoice after fresh one = %d:\n%s", rec.Code, body)
	}
	if !strings.Contains(body, fresh.Invoice) || !strings.Contains(body, "The test payment arrived") ||
		!strings.Contains(body, "data:image/png;base64,") {
		t.Fatalf("page missing fresh test invoice = %d:\n%s", rec.Code, body)
	}
}
