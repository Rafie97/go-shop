package services_test

import (
	"context"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/fakes"
	"github.com/rafa/go-shop/internal/services"
)

// TestCheckDueBacksOffForAbandonedInvoice counts the wallet checks made after
// the first 5 minutes of one unpaid invoice over 24 hours, with an injected
// clock stepping the real poller intervals.
func TestCheckDueBacksOffForAbandonedInvoice(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID, f.wallet.Address("shop"))
	if err != nil {
		t.Fatal(err)
	}

	if err := f.pay.CheckDue(ctx, false); err != nil {
		t.Fatal(err)
	}
	for elapsed := services.PollFastEvery; elapsed < services.InvoiceReuseWindow; elapsed += services.PollFastEvery {
		f.clock.Advance(services.PollFastEvery)
		if err := f.pay.CheckDue(ctx, false); err != nil {
			t.Fatal(err)
		}
	}
	fastCalls := f.wallet.Calls()
	if fastCalls < 90 {
		t.Fatalf("fast wallet calls in the first 5 minutes = %d, want about 100", fastCalls)
	}

	var calls int
	var lastCheck time.Time
	for elapsed := services.InvoiceReuseWindow + services.PollSlowEvery; elapsed <= services.PollMaxAge; elapsed += services.PollSlowEvery {
		f.clock.Advance(services.PollSlowEvery)
		if err := f.pay.CheckDue(ctx, true); err != nil {
			t.Fatal(err)
		}
		if got := f.wallet.Calls(); got != calls+fastCalls {
			calls = got - fastCalls
			lastCheck = f.clock.Now()
		}
	}
	if calls < 20 || calls > 30 {
		t.Fatalf("wallet calls after the first 5 minutes over 24 hours = %d, want 20 to 30 (10-minute then hourly checks)", calls)
	}

	var checkedAt *time.Time
	if err := f.pool.QueryRow(ctx, `SELECT checked_at FROM payments WHERE id = $1`, p.ID).Scan(&checkedAt); err != nil {
		t.Fatal(err)
	}
	if checkedAt == nil || checkedAt.Sub(lastCheck).Abs() >= time.Microsecond {
		t.Fatalf("checked_at = %v, want the last check time %v", checkedAt, lastCheck)
	}
}

// TestCheckDueRecordsProofFirstReportedAtHour3 shows that a slow poller check
// still marks an old invoice and its order paid when the wallet reports the
// proof at hour 3.
func TestCheckDueRecordsProofFirstReportedAtHour3(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID, f.wallet.Address("shop"))
	if err != nil {
		t.Fatal(err)
	}
	created := f.clock.Now()

	for elapsed := time.Duration(0); elapsed < services.InvoiceReuseWindow; elapsed += services.PollFastEvery {
		if err := f.pay.CheckDue(ctx, false); err != nil {
			t.Fatal(err)
		}
		f.clock.Advance(services.PollFastEvery)
	}
	threeHours := created.Add(3 * time.Hour)
	for f.clock.Now().Before(threeHours) {
		f.clock.Advance(services.PollSlowEvery)
		if err := f.pay.CheckDue(ctx, true); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := f.pay.GetPayment(ctx, p.ID); err != nil || got.Status != services.PaymentExpired {
		t.Fatalf("unpaid invoice at hour 3 = %+v, %v, want expired", got, err)
	}

	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	fourHours := created.Add(4 * time.Hour)
	var paid *services.Payment
	for f.clock.Now().Before(fourHours) {
		f.clock.Advance(services.PollSlowEvery)
		if err := f.pay.CheckDue(ctx, true); err != nil {
			t.Fatal(err)
		}
		got, err := f.pay.GetPayment(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status == services.PaymentPaid {
			paid = got
			break
		}
	}
	if paid == nil || paid.PaidAt == nil {
		t.Fatal("proof first reported at hour 3 was not recorded within an hour")
	}
	if paid.PaidAt.Before(threeHours) || !paid.PaidAt.Before(fourHours) {
		t.Fatalf("paid_at = %v, want between %v and %v", *paid.PaidAt, threeHours, fourHours)
	}
	order, err := f.svc.Orders.Get(ctx, orderID)
	if err != nil || order.PaidAt == nil || order.PaidSat != 10000 {
		t.Fatalf("order after hour 3 proof = %+v, %v", order, err)
	}
}
