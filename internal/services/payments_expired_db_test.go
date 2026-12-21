package services_test

import (
	"context"
	"errors"
	"testing"
	"time"

		"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/fakes"
	"github.com/rafa/go-shop/internal/services"
)

func TestExpiredPaymentCountsWhenWalletProvesItLater(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	f.wallet.Set(func(w *fakes.Wallet) { w.Expiry = 5 * time.Second })
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID, f.wallet.Address("shop"))
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(10 * time.Second)
	expired, err := f.pay.CheckPayment(ctx, p.ID)
	if err != nil || expired.Status != services.PaymentExpired {
		t.Fatalf("unpaid expired check = %+v, %v", expired, err)
	}

	// The wallet reports the last-second payment a little late: the expired
	// invoice must still count.
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	late, err := f.pay.CheckPayment(ctx, p.ID)
	if err != nil || late.Status != services.PaymentPaid || late.PaidAt == nil {
		t.Fatalf("late proof on expired invoice = %+v, %v", late, err)
	}
	order, err := f.svc.Orders.Get(ctx, orderID)
	if err != nil || order.PaidAt == nil || order.PaidSat != 10000 {
		t.Fatalf("order after late proof = %+v, %v", order, err)
	}
}

func TestCheckDueKeepsCheckingExpiredPaymentsForADay(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	f.wallet.Set(func(w *fakes.Wallet) { w.Expiry = 5 * time.Second })
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID, f.wallet.Address("shop"))
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(10 * time.Second)
	if err := f.pay.CheckDue(ctx, false); err != nil {
		t.Fatal(err)
	}
	expired, _ := f.pay.GetPayment(ctx, p.ID)
	if expired.Status != services.PaymentExpired {
		t.Fatalf("status after unpaid poll = %s, want expired", expired.Status)
	}

	// Hours later, still within the 24-hour window, the slow poller asks the
	// wallet again and records the payment.
	f.clock.Advance(6 * time.Hour)
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	if err := f.pay.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	paid, _ := f.pay.GetPayment(ctx, p.ID)
	if paid.Status != services.PaymentPaid {
		t.Fatalf("status after slow poll = %s, want paid", paid.Status)
	}
	if order, _ := f.svc.Orders.Get(ctx, orderID); order.PaidAt == nil {
		t.Fatal("order stayed unpaid after the late proof")
	}

	// Past 24 hours the poller stops asking.
	orderB := f.createOrder(t, 10)
	pB, err := f.pay.CreateInvoice(ctx, orderB, f.wallet.Address("shop"))
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(10 * time.Second)
	if _, err := f.pay.CheckPayment(ctx, pB.ID); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(25 * time.Hour)
	calls := f.wallet.Calls()
	if err := f.pay.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	if f.wallet.Calls() != calls {
		t.Fatal("poller checked a payment older than 24 hours")
	}
}

func TestExpiredPaymentAlreadyExpiredStaysExpiredWhenUnpaid(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	f.wallet.Set(func(w *fakes.Wallet) { w.Expiry = 5 * time.Second })
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID, f.wallet.Address("shop"))
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(10 * time.Second)
	if _, err := f.pay.CheckPayment(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	again, err := f.pay.CheckPayment(ctx, p.ID)
	if err != nil || again.Status != services.PaymentExpired || again.PaidAt != nil {
		t.Fatalf("second unpaid check = %+v, %v", again, err)
	}
	if _, err := f.pay.CheckPayment(ctx, uuid.New()); !errors.Is(err, services.ErrPaymentNotFound) {
		t.Fatalf("unknown payment err = %v", err)
	}
}
