package services_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/fakes"
	"github.com/rafa/go-shop/internal/services"
)

func TestReUsedAddressNeedsANewTestPayment(t *testing.T) {
	f := newPaymentFixtureBitcoinOff(t)
	ctx := context.Background()
	ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
	b := f.svc.Bitcoin
	b.Now = f.clock.Now
	first := f.wallet.Address("shop")
	second := f.wallet.Address("other")

	if _, err := b.SetAddress(ctx, ownerID, first); err != nil {
		t.Fatal(err)
	}
	test, err := f.pay.CreateTestInvoice(ctx, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	paid, err := f.pay.CheckPayment(ctx, test.ID)
	if err != nil || paid.Status != services.PaymentPaid {
		t.Fatalf("test payment = %+v, %v", paid, err)
	}
	if err := b.ConfirmTest(ctx, ownerID, paid); err != nil {
		t.Fatalf("first ConfirmTest: %v", err)
	}

	// Change away and back again.
	f.clock.Advance(time.Minute)
	if _, err := b.SetAddress(ctx, ownerID, second); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(time.Minute)
	if _, err := b.SetAddress(ctx, ownerID, first); err != nil {
		t.Fatal(err)
	}
	if err := b.ConfirmTest(ctx, ownerID, paid); !errors.Is(err, services.ErrBitcoinTestPayment) {
		t.Fatalf("old paid test invoice after re-adding the address err = %v, want ErrBitcoinTestPayment", err)
	}
	settings, _ := b.Get(ctx)
	if settings.Verified || settings.Enabled {
		t.Fatalf("settings after the stale test = %+v, want not verified", settings)
	}

	// A test invoice made after the address was saved confirms it.
	f.clock.Advance(time.Minute)
	fresh, err := f.pay.CreateTestInvoice(ctx, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	paidFresh, err := f.pay.CheckPayment(ctx, fresh.ID)
	if err != nil || paidFresh.Status != services.PaymentPaid {
		t.Fatalf("fresh test payment = %+v, %v", paidFresh, err)
	}
	if err := b.ConfirmTest(ctx, ownerID, paidFresh); err != nil {
		t.Fatalf("ConfirmTest with a fresh invoice: %v", err)
	}
	if settings, _ := b.Get(ctx); !settings.Verified || !settings.Enabled {
		t.Fatalf("settings after the fresh test = %+v", settings)
	}
}
