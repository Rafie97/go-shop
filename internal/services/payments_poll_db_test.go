package services_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/fakes"
	"github.com/rafa/go-shop/internal/services"
)

func TestCheckPaymentConcurrentCountsOnce(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true; w.Slow = 10 * time.Millisecond })

	start := make(chan struct{})
	results := make([]*services.Payment, 2)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i], errs[i] = f.pay.CheckPayment(ctx, p.ID)
		}(i)
	}
	close(start)
	wg.Wait()
	for i := 0; i < 2; i++ {
		if errs[i] != nil || results[i] == nil || results[i].Status != services.PaymentPaid {
			t.Fatalf("check %d = %+v, %v", i, results[i], errs[i])
		}
	}
	order, err := f.svc.Orders.Get(ctx, orderID)
	if err != nil || order.PaidAt == nil || order.Overpaid {
		t.Fatalf("order after concurrent checks = %+v, %v", order, err)
	}
	var paid int
	if err := f.pool.QueryRow(ctx, `SELECT COUNT(*) FROM payments WHERE order_id = $1 AND status = 'paid'`, orderID).Scan(&paid); err != nil || paid != 1 {
		t.Fatalf("paid rows = %d, %v", paid, err)
	}
}

func TestCheckPaymentAfterRestartAndCheckDue(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()

	orderA := f.createOrder(t, 10)
	pA, err := f.pay.CreateInvoice(ctx, orderA)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(services.PollFastAge + time.Minute)
	orderB := f.createOrder(t, 10)
	pB, err := f.pay.CreateInvoice(ctx, orderB)
	if err != nil {
		t.Fatal(err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true; w.Slow = 0 })

	if err := f.pay.CheckDue(ctx, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.pay.GetPayment(ctx, pB.ID); got.Status != services.PaymentPaid {
		t.Fatalf("new payment status = %s, want paid", got.Status)
	}
	if got, _ := f.pay.GetPayment(ctx, pA.ID); got.Status != services.PaymentPending {
		t.Fatalf("old payment status = %s, want pending", got.Status)
	}
	if err := f.pay.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.pay.GetPayment(ctx, pA.ID); got.Status != services.PaymentPaid {
		t.Fatalf("old payment after slow check = %s, want paid", got.Status)
	}

	orderC := f.createOrder(t, 10)
	pC, err := f.pay.CreateInvoice(ctx, orderC)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(services.PollFastAge + time.Minute)
	restarted := services.NewPaymentsService(f.pool, f.pay.Wallet, f.pay.Prices)
	restarted.Now = f.clock.Now
	if got, err := restarted.CheckPayment(ctx, pC.ID); err != nil || got.Status != services.PaymentPaid {
		t.Fatalf("restarted check = %+v, %v", got, err)
	}

	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = false })
	orderE := f.createOrder(t, 10)
	pE, err := f.pay.CreateInvoice(ctx, orderE)
	if err != nil {
		t.Fatal(err)
	}
	old := f.clock.Now().Add(-25 * time.Hour)
	if _, err := f.pool.Exec(ctx, `
		UPDATE payments SET created_at = $2, expires_at = $3 WHERE id = $1`,
		pE.ID, old, old.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	calls := f.wallet.Calls()
	if err := f.pay.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	if f.wallet.Calls() != calls+1 {
		t.Fatalf("final checks for the 25-hour row = %d, want 1", f.wallet.Calls()-calls)
	}
	var status string
	var finalChecked *time.Time
	if err := f.pool.QueryRow(ctx, `SELECT status, final_checked_at FROM payments WHERE id = $1`, pE.ID).Scan(&status, &finalChecked); err != nil || status != services.PaymentExpired || finalChecked == nil {
		t.Fatalf("very old payment = status %q final_checked_at %v, %v", status, finalChecked, err)
	}
	if err := f.pay.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	if f.wallet.Calls() != calls+1 {
		t.Fatal("the row was checked again after its final answer")
	}

	orderD := f.createOrder(t, 10)
	pD, err := f.pay.CreateInvoice(ctx, orderD)
	if err != nil {
		t.Fatal(err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.VerifyMode = "error" })
	if err := f.pay.CheckDue(ctx, false); err == nil {
		t.Fatal("CheckDue swallowed the wallet error")
	}
	if got, _ := f.pay.GetPayment(ctx, pD.ID); got.Status != services.PaymentPending {
		t.Fatalf("payment after wallet error = %s", got.Status)
	}
}
