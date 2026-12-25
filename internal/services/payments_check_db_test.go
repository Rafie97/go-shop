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

func TestCheckPaymentProofIdempotenceAndOverpaid(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 10)
	p1, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	checkOrder := func() *services.Order {
		o, err := f.svc.Orders.Get(ctx, orderID)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}

	got, err := f.pay.CheckPayment(ctx, p1.ID)
	if err != nil || got.Status != services.PaymentPending {
		t.Fatalf("unpaid check = %+v, %v", got, err)
	}
	if o := checkOrder(); o.PaidAt != nil || o.Overpaid {
		t.Fatalf("order after unpaid check = %+v", o)
	}
	for _, mode := range []string{"settled-only", "wrong"} {
		f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true; w.VerifyMode = mode })
		got, err := f.pay.CheckPayment(ctx, p1.ID)
		if err == nil || got != nil {
			t.Fatalf("indeterminate mode %s = %+v, %v; want error", mode, got, err)
		}
		if current, err := f.pay.GetPayment(ctx, p1.ID); err != nil || current.Status != services.PaymentPending {
			t.Fatalf("payment after mode %s = %+v, %v; want pending", mode, current, err)
		}
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.VerifyMode = "error" })
	if _, err := f.pay.CheckPayment(ctx, p1.ID); err == nil {
		t.Fatal("wallet verify error was ignored")
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.VerifyMode = "ok" })

	// A second invoice for the same order exists before the first is paid.
	f.clock.Advance(6 * time.Minute)
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = false })
	p2, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil || p2.ID == p1.ID {
		t.Fatalf("second invoice = %+v, %v", p2, err)
	}

	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	paid, err := f.pay.CheckPayment(ctx, p1.ID)
	if err != nil || paid.Status != services.PaymentPaid || paid.PaidAt == nil {
		t.Fatalf("paid = %+v, %v", paid, err)
	}
	o := checkOrder()
	if o.PaidAt == nil || o.Overpaid {
		t.Fatalf("order after first payment = %+v", o)
	}
	firstPaidAt := *o.PaidAt
	calls := f.wallet.Calls()
	again, err := f.pay.CheckPayment(ctx, p1.ID)
	if err != nil || again.Status != services.PaymentPaid || f.wallet.Calls() != calls {
		t.Fatalf("repeat check = %+v, %v, calls %d -> %d", again, err, calls, f.wallet.Calls())
	}

	paid2, err := f.pay.CheckPayment(ctx, p2.ID)
	if err != nil || paid2.Status != services.PaymentPaid {
		t.Fatalf("second paid = %+v, %v", paid2, err)
	}
	o = checkOrder()
	if !o.Overpaid || o.PaidAt == nil || !o.PaidAt.Equal(firstPaidAt) {
		t.Fatalf("order after second payment = %+v", o)
	}
}

func TestCheckPaymentExpiresAndRejectsBadStoredHash(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	f.wallet.Set(func(w *fakes.Wallet) { w.Expiry = 5 * time.Second })
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(10 * time.Second)
	expired, err := f.pay.CheckPayment(ctx, p.ID)
	if err != nil || expired.Status != services.PaymentExpired {
		t.Fatalf("expired = %+v, %v", expired, err)
	}
	// An expired invoice is still checked, in case the wallet reports the
	// payment late; while the wallet says unpaid it stays expired.
	again, err := f.pay.CheckPayment(ctx, p.ID)
	if err != nil || again.Status != services.PaymentExpired {
		t.Fatalf("expired repeat = %+v, %v", again, err)
	}
	if o, _ := f.svc.Orders.Get(ctx, orderID); o.PaidAt != nil {
		t.Fatal("expired payment marked the order paid")
	}

	f.wallet.Set(func(w *fakes.Wallet) { w.Expiry = 10 * time.Minute })
	order2 := f.createOrder(t, 10)
	p2, err := f.pay.CreateInvoice(ctx, order2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE payments SET payment_hash = 'zz' WHERE id = $1`, p2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pay.CheckPayment(ctx, p2.ID); err == nil {
		t.Fatal("bad stored payment hash was accepted")
	}
	if _, err := f.pay.CheckPayment(ctx, uuid.New()); !errors.Is(err, services.ErrPaymentNotFound) {
		t.Fatalf("unknown payment err = %v", err)
	}
}
