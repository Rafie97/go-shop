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

func TestStartPollerRecordsPayment(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true; w.Slow = 0 })
	f.pay.PollFast = 10 * time.Millisecond
	f.pay.PollSlow = time.Hour

	pollCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		f.pay.StartPoller(pollCtx)
		close(done)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		got, err := f.pay.GetPayment(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status == services.PaymentPaid {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("poller did not record the payment in time")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("poller did not stop after cancel")
	}
}

func TestOwnerTestInvoice(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
	p, err := f.pay.CreateTestInvoice(ctx, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	if p.OrderID != nil || p.AmountSat != services.OwnerTestAmountSat || p.Status != services.PaymentPending {
		t.Fatalf("test invoice = %+v", p)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	paid, err := f.pay.CheckPayment(ctx, p.ID)
	if err != nil || paid.Status != services.PaymentPaid {
		t.Fatalf("test payment = %+v, %v", paid, err)
	}
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO payments (address, payment_hash, invoice, verify_url, amount_sat, usd_per_btc, status, expires_at, created_at)
		SELECT 'a', 'seed-' || g, 'pr', 'v', 1000, 0, 'pending', $1, $2 FROM generate_series(1, 200) g`,
		f.clock.Now().Add(time.Hour), f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pay.CreateTestInvoice(ctx, ownerID); !errors.Is(err, services.ErrTooManyOpenInvoices) {
		t.Fatalf("test invoice over cap err = %v", err)
	}
}
