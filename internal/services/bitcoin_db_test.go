package services_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/fakes"
	"github.com/rafa/go-shop/internal/services"
)

func TestBitcoinSettingsLifecycle(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	b := f.svc.Bitcoin
	b.Now = f.clock.Now
	address := f.wallet.Address("shop")

	settings, err := b.Get(ctx)
	if err != nil || settings.Address != "" || settings.Verified || settings.Enabled || settings.ChangedRecently(b.Now()) {
		t.Fatalf("fresh settings = %+v, %v", settings, err)
	}
	if b.Ready(ctx) {
		t.Fatal("fresh settings are ready")
	}
	if _, err := b.SetAddress(ctx, "not an address"); !errors.Is(err, services.ErrBitcoinAddress) {
		t.Fatalf("bad address err = %v", err)
	}
	if err := b.TurnOn(ctx); !errors.Is(err, services.ErrBitcoinNotTested) {
		t.Fatalf("TurnOn without address err = %v", err)
	}
	if err := b.ConfirmTest(ctx, nil); !errors.Is(err, services.ErrBitcoinTestPayment) {
		t.Fatalf("ConfirmTest(nil) err = %v", err)
	}

	settings, err = b.SetAddress(ctx, address)
	if err != nil || settings.Address != address || settings.Verified || settings.Enabled || settings.ChangedAt != nil {
		t.Fatalf("after SetAddress = %+v, %v", settings, err)
	}
	if err := b.TurnOn(ctx); !errors.Is(err, services.ErrBitcoinNotTested) {
		t.Fatalf("TurnOn before test err = %v", err)
	}

	test, err := f.pay.CreateTestInvoice(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ConfirmTest(ctx, test); !errors.Is(err, services.ErrBitcoinTestPayment) {
		t.Fatalf("ConfirmTest(pending) err = %v", err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	paid, err := f.pay.CheckPayment(ctx, test.ID)
	if err != nil || paid.Status != services.PaymentPaid {
		t.Fatalf("test payment = %+v, %v", paid, err)
	}
	orderID := f.createOrder(t, 1)
	orderPayment, err := f.pay.CreateInvoice(ctx, orderID, address)
	if err != nil {
		t.Fatal(err)
	}
	paidOrder, err := f.pay.CheckPayment(ctx, orderPayment.ID)
	if err != nil || paidOrder.Status != services.PaymentPaid {
		t.Fatalf("order payment = %+v, %v", paidOrder, err)
	}
	if err := b.ConfirmTest(ctx, paidOrder); !errors.Is(err, services.ErrBitcoinTestPayment) {
		t.Fatalf("ConfirmTest(order payment) err = %v", err)
	}
	if err := b.ConfirmTest(ctx, paid); err != nil {
		t.Fatalf("ConfirmTest: %v", err)
	}
	settings, _ = b.Get(ctx)
	if !settings.Verified || !settings.Enabled || settings.VerifiedAt == nil || !b.Ready(ctx) {
		t.Fatalf("after ConfirmTest = %+v ready=%v", settings, b.Ready(ctx))
	}

	// Re-submitting the same address keeps the verified state.
	same, err := b.SetAddress(ctx, address)
	if err != nil || !same.Verified || !same.Enabled || same.ChangedAt != nil {
		t.Fatalf("re-saving same address = %+v, %v", same, err)
	}

	if err := b.EmergencyOff(ctx); err != nil {
		t.Fatal(err)
	}
	if b.Ready(ctx) {
		t.Fatal("still ready after EmergencyOff")
	}
	if err := b.TurnOn(ctx); err != nil {
		t.Fatalf("TurnOn: %v", err)
	}
	if !b.Ready(ctx) {
		t.Fatal("not ready after TurnOn")
	}

	// A changed address needs a new test and starts the 7-day banner.
	newAddress := f.wallet.Address("shop2")
	changedAt := f.clock.Now()
	changed, err := b.SetAddress(ctx, newAddress)
	if err != nil || changed.Address != newAddress || changed.Verified || changed.Enabled || changed.ChangedAt == nil {
		t.Fatalf("after change = %+v, %v", changed, err)
	}
	if !changed.ChangedRecently(changedAt.Add(6 * 24 * time.Hour)) {
		t.Fatal("banner should show within 7 days")
	}
	if changed.ChangedRecently(changedAt.Add(8 * 24 * time.Hour)) {
		t.Fatal("banner should hide after 7 days")
	}
	if err := b.TurnOn(ctx); !errors.Is(err, services.ErrBitcoinNotTested) {
		t.Fatalf("TurnOn on untested new address err = %v", err)
	}
	// The old address's paid test cannot confirm the new address.
	if err := b.ConfirmTest(ctx, paid); !errors.Is(err, services.ErrBitcoinAddress) {
		t.Fatalf("ConfirmTest for old address err = %v", err)
	}
}
