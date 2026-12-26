package services_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/services"
)

func seedLegacyVerifiedSettings(t *testing.T, f *paymentFixture, address string) {
	t.Helper()
	ctx := context.Background()
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO app_settings (key, value) VALUES
			('bitcoin_address', $1),
			('bitcoin_verified', '1'),
			('bitcoin_enabled', '1'),
			('bitcoin_verified_at', $2)`,
		address, f.clock.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyVerifiedSettingsRecoverOnSameAddressSave(t *testing.T) {
	f := newPaymentFixtureBitcoinOff(t)
	ctx := context.Background()
	ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
	address := f.wallet.Address("shop")
	seedLegacyVerifiedSettings(t, f, address)

	before, err := f.svc.Bitcoin.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if before.Address != address || before.AddressAt != nil || !before.Verified || !before.Enabled || before.Ready() {
		t.Fatalf("legacy settings = %+v ready=%v", before, before.Ready())
	}
	if _, err := f.pool.Exec(ctx, `ALTER TABLE activity_log ADD CONSTRAINT test_no_bitcoin_audit CHECK (action NOT LIKE 'bitcoin.%') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Bitcoin.SetAddress(ctx, ownerID, address); err == nil {
		t.Fatal("legacy recovery succeeded without its audit entry")
	}
	if after := snapshotSettings(t, f); !sameSettings(settingsSnapshot{
		address: before.Address, addressAt: before.AddressAt, verified: before.Verified,
		enabled: before.Enabled, verifiedAt: before.VerifiedAt, changedAt: before.ChangedAt,
	}, after) {
		t.Fatalf("failed legacy recovery changed settings: %+v", after)
	}
	if _, err := f.pool.Exec(ctx, `ALTER TABLE activity_log DROP CONSTRAINT test_no_bitcoin_audit`); err != nil {
		t.Fatal(err)
	}
	recovered, err := f.svc.Bitcoin.SetAddress(ctx, ownerID, address)
	if err != nil {
		t.Fatal(err)
	}
	now := f.clock.Now().UTC().Truncate(time.Microsecond)
	if recovered.Address != address || recovered.AddressAt == nil || !recovered.AddressAt.Equal(now) ||
		recovered.Verified || recovered.Enabled || recovered.Ready() {
		t.Fatalf("recovered settings = %+v, want fresh version and verified/enabled cleared", recovered)
	}
	if recovered.ChangedAt == nil {
		t.Fatal("replacing legacy verified settings did not set the change time")
	}
	var action, oldValue, newValue string
	if err := f.pool.QueryRow(ctx, `
		SELECT action, old_value, new_value FROM activity_log
		WHERE action LIKE 'bitcoin.%' ORDER BY created_at DESC LIMIT 1`).Scan(&action, &oldValue, &newValue); err != nil {
		t.Fatal(err)
	}
	if action != services.ActivityBitcoinAddressChanged || oldValue != address || newValue != address {
		t.Fatalf("legacy recovery activity = %q %q -> %q", action, oldValue, newValue)
	}
	if err := f.svc.Bitcoin.TurnOn(ctx, ownerID); !errors.Is(err, services.ErrBitcoinNotTested) {
		t.Fatalf("TurnOn after legacy recovery err = %v, want ErrBitcoinNotTested", err)
	}
}

func TestLegacySettingsRefuseTestInvoiceBeforeWalletCall(t *testing.T) {
	f := newPaymentFixtureBitcoinOff(t)
	ctx := context.Background()
	ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
	address := f.wallet.Address("shop")
	seedLegacyVerifiedSettings(t, f, address)

	if p, err := f.pay.CreateTestInvoice(ctx, ownerID); !errors.Is(err, services.ErrBitcoinAddress) {
		t.Fatalf("legacy CreateTestInvoice = %+v, %v, want ErrBitcoinAddress", p, err)
	}
	if f.wallet.Invoices() != 0 {
		t.Fatalf("legacy CreateTestInvoice called the wallet %d times", f.wallet.Invoices())
	}
	if countRows(t, f.pool, "payments") != 0 {
		t.Fatal("refused legacy test invoice was stored")
	}

	if _, err := f.svc.Bitcoin.SetAddress(ctx, ownerID, address); err != nil {
		t.Fatal(err)
	}
	test, err := f.pay.CreateTestInvoice(ctx, ownerID)
	if err != nil {
		t.Fatalf("CreateTestInvoice after legacy re-save: %v", err)
	}
	if test.Status != services.PaymentPending || test.OrderID != nil || f.wallet.Invoices() != 1 {
		t.Fatalf("test invoice after legacy re-save = %+v, wallet calls = %d", test, f.wallet.Invoices())
	}
	settings, err := f.svc.Bitcoin.Get(ctx)
	if err != nil || settings.AddressAt == nil || settings.Verified || settings.Enabled || settings.Ready() {
		t.Fatalf("settings after re-save and test invoice = %+v, %v", settings, err)
	}
}
