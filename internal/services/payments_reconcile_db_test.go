package services_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/fakes"
	"github.com/rafa/go-shop/internal/services"
)

// spyContext records when Done is evaluated, so a test can wait until
// CheckPayment is waiting on another check's result.
type spyContext struct {
	context.Context
	once   sync.Once
	called chan struct{}
}

func newSpyContext(parent context.Context) *spyContext {
	return &spyContext{Context: parent, called: make(chan struct{})}
}

func (c *spyContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.called) })
	return c.Context.Done()
}

func waitSpyJoined(t *testing.T, c *spyContext) {
	t.Helper()
	select {
	case <-c.called:
	case <-time.After(time.Second):
		t.Fatal("check did not wait on the leader")
	}
}

func paymentFinalChecked(t *testing.T, f *paymentFixture, id uuid.UUID) *time.Time {
	t.Helper()
	var at *time.Time
	if err := f.pool.QueryRow(context.Background(),
		`SELECT final_checked_at FROM payments WHERE id = $1`, id).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at
}

func waitPaymentStatus(t *testing.T, f *paymentFixture, id uuid.UUID, want string) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		got, err := f.pay.GetPayment(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("payment status = %s, want %s", got.Status, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestFastWindowRecordsPaymentSettledAtFiveMinutes(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(5*time.Minute + 2*time.Second)
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	if err := f.pay.CheckDue(ctx, false); err != nil {
		t.Fatal(err)
	}
	got, err := f.pay.GetPayment(ctx, p.ID)
	if err != nil || got.Status != services.PaymentPaid {
		t.Fatalf("payment in the fast grace window = %+v, %v", got, err)
	}
	order, err := f.svc.Orders.Get(ctx, orderID)
	if err != nil || order.PaidAt == nil {
		t.Fatalf("order after late fast check = %+v, %v", order, err)
	}
	invoices := f.wallet.Invoices()
	if _, err := f.pay.CreateInvoice(ctx, orderID); !errors.Is(err, services.ErrOrderNotPayable) {
		t.Fatalf("invoice after payment err = %v, want ErrOrderNotPayable", err)
	}
	if f.wallet.Invoices() != invoices {
		t.Fatal("a new wallet invoice was made after the order was paid")
	}
}

func TestCreateInvoiceRefusesWhilePreviousInvoiceUnchecked(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 10)
	p1, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(6 * time.Minute)
	f.wallet.Set(func(w *fakes.Wallet) { w.VerifyMode = "error" })
	invoices := f.wallet.Invoices()
	if _, err := f.pay.CreateInvoice(ctx, orderID); !errors.Is(err, services.ErrPreviousInvoiceUnchecked) {
		t.Fatalf("invoice while previous unchecked err = %v, want ErrPreviousInvoiceUnchecked", err)
	}
	if f.wallet.Invoices() != invoices {
		t.Fatal("a new wallet invoice was made while the previous one was unchecked")
	}
	payments, err := f.pay.PaymentsForOrder(ctx, orderID)
	if err != nil || len(payments) != 1 || payments[0].ID != p1.ID {
		t.Fatalf("payments after refusal = %+v, %v", payments, err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.VerifyMode = "ok" })
	p2, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil || p2.ID == p1.ID {
		t.Fatalf("new invoice after previous answered not paid = %+v, %v", p2, err)
	}
	if f.wallet.Invoices() != invoices+1 {
		t.Fatalf("wallet invoices = %d, want %d", f.wallet.Invoices(), invoices+1)
	}
}

func TestIndeterminateWalletAnswerRefusesReplacement(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 10)
	p1, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(6 * time.Minute)
	f.wallet.Set(func(w *fakes.Wallet) { w.VerifyMode = "wrong"; w.Settled = true })
	invoices := f.wallet.Invoices()
	if _, err := f.pay.CreateInvoice(ctx, orderID); !errors.Is(err, services.ErrPreviousInvoiceUnchecked) {
		t.Fatalf("invoice while wallet proof indeterminate err = %v, want ErrPreviousInvoiceUnchecked", err)
	}
	if f.wallet.Invoices() != invoices {
		t.Fatal("a new wallet invoice was made while the wallet proof was indeterminate")
	}
	payments, err := f.pay.PaymentsForOrder(ctx, orderID)
	if err != nil || len(payments) != 1 || payments[0].ID != p1.ID || payments[0].Status != services.PaymentPending {
		t.Fatalf("payments after indeterminate answer = %+v, %v", payments, err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.VerifyMode = "ok" })
	paid, err := f.pay.CheckPayment(ctx, p1.ID)
	if err != nil || paid.Status != services.PaymentPaid {
		t.Fatalf("later successful check = %+v, %v", paid, err)
	}
	order, err := f.svc.Orders.Get(ctx, orderID)
	if err != nil || order.PaidAt == nil {
		t.Fatalf("order after later successful check = %+v, %v", order, err)
	}
}

func TestIndeterminateFinalAnswerKeepsInvoiceEligible(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(services.PollMaxAge + time.Minute)
	f.wallet.Set(func(w *fakes.Wallet) { w.VerifyMode = "settled-only"; w.Settled = true })
	if err := f.pay.CheckDue(ctx, true); err == nil {
		t.Fatal("indeterminate final answer was not an error")
	}
	if paymentFinalChecked(t, f, p.ID) != nil {
		t.Fatal("an indeterminate answer was recorded as the final answer")
	}
	if got, err := f.pay.GetPayment(ctx, p.ID); err != nil || got.Status == services.PaymentPaid {
		t.Fatalf("payment after indeterminate answer = %+v, %v", got, err)
	}
	if order, _ := f.svc.Orders.Get(ctx, orderID); order.PaidAt != nil {
		t.Fatal("indeterminate answer marked the order paid")
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.VerifyMode = "ok" })
	f.clock.Advance(services.PollFinalEvery + time.Minute)
	if err := f.pay.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	paid, err := f.pay.GetPayment(ctx, p.ID)
	if err != nil || paid.Status != services.PaymentPaid {
		t.Fatalf("payment after later successful final check = %+v, %v", paid, err)
	}
}

func TestFirstPassRecordsPaymentAfterServerWasOff(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 10)
	if _, err := f.pay.CreateInvoice(ctx, orderID); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(23 * time.Hour)
	if err := f.pay.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(7 * time.Hour)
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	restarted := services.NewPaymentsService(f.pool, f.pay.Wallet, f.pay.Prices)
	restarted.Now = f.clock.Now
	if err := restarted.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	order, err := f.svc.Orders.Get(ctx, orderID)
	if err != nil || order.PaidAt == nil {
		t.Fatalf("order after a restart at hour 30 = %+v, %v", order, err)
	}
}

func TestFinalCheckRetriesSixHoursAfterWalletError(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(services.PollMaxAge + time.Minute)
	f.wallet.Set(func(w *fakes.Wallet) { w.VerifyMode = "error" })
	if err := f.pay.CheckDue(ctx, true); err == nil {
		t.Fatal("wallet error at the final check was swallowed")
	}
	if paymentFinalChecked(t, f, p.ID) != nil {
		t.Fatal("a wallet error was recorded as the final answer")
	}
	calls := f.wallet.Calls()
	f.clock.Advance(5 * time.Hour)
	if err := f.pay.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	if f.wallet.Calls() != calls {
		t.Fatal("final check retried before 6 hours")
	}
	f.clock.Advance(time.Hour + time.Minute)
	f.wallet.Set(func(w *fakes.Wallet) { w.VerifyMode = "ok"; w.Settled = true })
	if err := f.pay.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	if f.wallet.Calls() != calls+1 {
		t.Fatalf("wallet calls after 6 hours = %d, want 1", f.wallet.Calls()-calls)
	}
	got, err := f.pay.GetPayment(ctx, p.ID)
	if err != nil || got.Status != services.PaymentPaid {
		t.Fatalf("payment after retried final check = %+v, %v", got, err)
	}
}

func TestFinalCheckRunsAtOnceWhenLastCheckWasBeforeDay(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	created := f.clock.Now()
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(23 * time.Hour)
	if err := f.pay.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := f.pay.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	calls := f.wallet.Calls()
	f.clock.Advance(created.Add(services.PollMaxAge + time.Minute).Sub(f.clock.Now()))
	if err := f.pay.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	if f.wallet.Calls() != calls+1 {
		t.Fatalf("final check at 24 hours = %d calls, want 1", f.wallet.Calls()-calls)
	}
	if paymentFinalChecked(t, f, p.ID) == nil {
		t.Fatal("final answer not recorded at 24 hours")
	}
}

func TestFinalUnpaidAnswerStopsChecksForAWeek(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(services.PollMaxAge + time.Minute)
	if err := f.pay.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	if paymentFinalChecked(t, f, p.ID) == nil {
		t.Fatal("final answer not recorded")
	}
	calls := f.wallet.Calls()
	for i := 0; i < 7; i++ {
		f.clock.Advance(24 * time.Hour)
		if err := f.pay.CheckDue(ctx, true); err != nil {
			t.Fatal(err)
		}
		if f.wallet.Calls() != calls {
			t.Fatalf("wallet called again on day %d after the final answer", i+1)
		}
	}
}

func TestWalletThatNeverAnswersStopsAtThirtyDays(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	created := f.clock.Now()
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.VerifyMode = "error" })
	f.clock.Advance(services.PollMaxAge + time.Minute)
	if err := f.pay.CheckDue(ctx, true); err == nil {
		t.Fatal("wallet error was swallowed")
	}
	if paymentFinalChecked(t, f, p.ID) != nil {
		t.Fatal("an error was recorded as the final answer")
	}
	calls := f.wallet.Calls()
	f.clock.Advance(services.PollFinalEvery + time.Minute)
	if err := f.pay.CheckDue(ctx, true); err == nil {
		t.Fatal("wallet error was swallowed")
	}
	if f.wallet.Calls() == calls {
		t.Fatal("unanswered final check did not retry after 6 hours")
	}
	f.clock.Advance(created.Add(services.PollGiveUpAge + time.Hour).Sub(f.clock.Now()))
	f.wallet.Set(func(w *fakes.Wallet) { w.VerifyMode = "ok"; w.Settled = true })
	calls = f.wallet.Calls()
	if err := f.pay.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	if f.wallet.Calls() != calls {
		t.Fatal("wallet was called after the 30-day limit")
	}
	if order, _ := f.svc.Orders.Get(ctx, orderID); order.PaidAt != nil {
		t.Fatal("order was marked paid after the 30-day limit")
	}
}

func TestLongLivedInvoiceStaysOnSixHourStepUntilExpired(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	f.wallet.Set(func(w *fakes.Wallet) { w.Expiry = 48 * time.Hour })
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(services.PollMaxAge + time.Minute)
	if err := f.pay.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	if paymentFinalChecked(t, f, p.ID) != nil {
		t.Fatal("final answer recorded before the invoice expired")
	}
	calls := f.wallet.Calls()
	f.clock.Advance(5 * time.Hour)
	if err := f.pay.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	if f.wallet.Calls() != calls {
		t.Fatal("invoice on its 6-hour step was checked early")
	}
	f.clock.Advance(time.Hour + time.Minute)
	if err := f.pay.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	if f.wallet.Calls() != calls+1 {
		t.Fatal("invoice on its 6-hour step was not checked")
	}
	if paymentFinalChecked(t, f, p.ID) != nil {
		t.Fatal("final answer recorded while the invoice was still valid")
	}
	f.clock.Advance(18 * time.Hour)
	if err := f.pay.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	if paymentFinalChecked(t, f, p.ID) == nil {
		t.Fatal("final answer not recorded after the invoice expired")
	}
	calls = f.wallet.Calls()
	f.clock.Advance(7 * 24 * time.Hour)
	if err := f.pay.CheckDue(ctx, true); err != nil {
		t.Fatal(err)
	}
	if f.wallet.Calls() != calls {
		t.Fatal("wallet called after the expired invoice's final answer")
	}
}

func TestCheckPaymentSharesOneWalletCall(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	var once sync.Once
	held := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseFn := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseFn()
	f.wallet.Set(func(w *fakes.Wallet) {
		w.HoldVerify = func(hashHex string) <-chan struct{} {
			if hashHex != p.PaymentHash {
				return nil
			}
			once.Do(func() { close(held) })
			return release
		}
	})
	type result struct {
		payment *services.Payment
		err     error
	}
	leaderCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	leader := make(chan result, 1)
	go func() {
		got, err := f.pay.CheckPayment(leaderCtx, p.ID)
		leader <- result{got, err}
	}()
	<-held
	waiters := make([]*spyContext, 9)
	results := make([]result, len(waiters))
	var wg sync.WaitGroup
	for i := range waiters {
		waiters[i] = newSpyContext(context.Background())
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			got, err := f.pay.CheckPayment(waiters[i], p.ID)
			results[i] = result{got, err}
		}(i)
	}
	for _, spy := range waiters {
		waitSpyJoined(t, spy)
	}
	releaseFn()
	wg.Wait()
	lead := <-leader
	if lead.err != nil || lead.payment == nil || lead.payment.Status != services.PaymentPaid {
		t.Fatalf("leader = %+v, %v", lead.payment, lead.err)
	}
	for i, got := range results {
		if got.err != nil || got.payment == nil || got.payment.Status != services.PaymentPaid {
			t.Fatalf("waiter %d = %+v, %v", i, got.payment, got.err)
		}
	}
	if f.wallet.Calls() != 1 {
		t.Fatalf("wallet calls = %d, want 1", f.wallet.Calls())
	}
}

func TestCancelledLeaderDoesNotFailWaiter(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	var mu sync.Mutex
	verifyCalls := 0
	firstHeld := make(chan struct{})
	firstRelease := make(chan struct{})
	defer close(firstRelease)
	f.wallet.Set(func(w *fakes.Wallet) {
		w.HoldVerify = func(hashHex string) <-chan struct{} {
			if hashHex != p.PaymentHash {
				return nil
			}
			mu.Lock()
			verifyCalls++
			n := verifyCalls
			mu.Unlock()
			if n == 1 {
				close(firstHeld)
				return firstRelease
			}
			return nil
		}
	})
	leaderCtx, cancel := context.WithCancel(ctx)
	leaderDone := make(chan error, 1)
	go func() {
		_, err := f.pay.CheckPayment(leaderCtx, p.ID)
		leaderDone <- err
	}()
	<-firstHeld
	waiterCtx := newSpyContext(context.Background())
	waiterDone := make(chan *services.Payment, 1)
	waiterErr := make(chan error, 1)
	go func() {
		got, err := f.pay.CheckPayment(waiterCtx, p.ID)
		waiterDone <- got
		waiterErr <- err
	}()
	waitSpyJoined(t, waiterCtx)
	cancel()
	if err := <-leaderDone; err == nil {
		t.Fatal("cancelled leader returned no error")
	}
	select {
	case got := <-waiterDone:
		if err := <-waiterErr; err != nil || got == nil || got.Status != services.PaymentPaid {
			t.Fatalf("waiter = %+v, %v", got, err)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter did not retry after the leader was cancelled")
	}
}

func TestTwoServicesCheckPaidInvoiceOnce(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	holds := make(chan struct{}, 2)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseFn := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseFn()
	f.wallet.Set(func(w *fakes.Wallet) {
		w.HoldVerify = func(hashHex string) <-chan struct{} {
			if hashHex != p.PaymentHash {
				return nil
			}
			holds <- struct{}{}
			return release
		}
	})
	pay2 := services.NewPaymentsService(f.pool, f.pay.Wallet, f.pay.Prices)
	pay2.Now = f.clock.Now
	pay3 := services.NewPaymentsService(f.pool, f.pay.Wallet, f.pay.Prices)
	pay3.Now = f.clock.Now
	start := make(chan struct{})
	type result struct {
		payment *services.Payment
		err     error
	}
	results := make([]result, 2)
	var wg sync.WaitGroup
	for i, pay := range []*services.PaymentsService{pay2, pay3} {
		wg.Add(1)
		go func(i int, pay *services.PaymentsService) {
			defer wg.Done()
			<-start
			results[i].payment, results[i].err = pay.CheckPayment(ctx, p.ID)
		}(i, pay)
	}
	close(start)
	<-holds
	<-holds
	releaseFn()
	wg.Wait()
	for i, got := range results {
		if got.err != nil || got.payment == nil || got.payment.Status != services.PaymentPaid {
			t.Fatalf("check %d = %+v, %v", i, got.payment, got.err)
		}
	}
	order, err := f.svc.Orders.Get(ctx, orderID)
	if err != nil || order.PaidAt == nil || order.Overpaid || order.PaidSat != 10000 {
		t.Fatalf("order after two services checked one payment = %+v, %v", order, err)
	}
}

func TestCheckPaymentHalfwayStopRollsBack(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	if _, err := f.pool.Exec(ctx, `
		CREATE FUNCTION stop_order_update() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'stop'; END $$`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `
		CREATE TRIGGER stop_order_update BEFORE UPDATE ON orders
		FOR EACH ROW EXECUTE FUNCTION stop_order_update()`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pay.CheckPayment(ctx, p.ID); err == nil {
		t.Fatal("failed order update did not fail the check")
	}
	got, err := f.pay.GetPayment(ctx, p.ID)
	if err != nil || got.Status != services.PaymentPending || got.PaidAt != nil {
		t.Fatalf("payment after rollback = %+v, %v", got, err)
	}
	order, err := f.svc.Orders.Get(ctx, orderID)
	if err != nil || order.PaidAt != nil || order.PaidSat != 0 {
		t.Fatalf("order after rollback = %+v, %v", order, err)
	}
	if _, err := f.pool.Exec(ctx, `DROP TRIGGER stop_order_update ON orders`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `DROP FUNCTION stop_order_update()`); err != nil {
		t.Fatal(err)
	}
	paid, err := f.pay.CheckPayment(ctx, p.ID)
	if err != nil || paid.Status != services.PaymentPaid {
		t.Fatalf("payment after retry = %+v, %v", paid, err)
	}
	order, err = f.svc.Orders.Get(ctx, orderID)
	if err != nil || order.PaidAt == nil || order.Overpaid || order.PaidSat != 10000 {
		t.Fatalf("order after retry = %+v, %v", order, err)
	}
	var gotCount int
	if err := f.pool.QueryRow(ctx, `SELECT COUNT(*) FROM payments WHERE order_id = $1 AND status = 'paid'`, orderID).Scan(&gotCount); err != nil {
		t.Fatal(err)
	}
	if gotCount != 1 {
		t.Fatalf("paid rows = %d, want 1", gotCount)
	}
}

func TestStartPollerReturnsOnCancelWhileCheckHeld(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	held := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseFn := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseFn()
	var heldOnce sync.Once
	f.wallet.Set(func(w *fakes.Wallet) {
		w.HoldVerify = func(hashHex string) <-chan struct{} {
			if hashHex != p.PaymentHash {
				return nil
			}
			heldOnce.Do(func() { close(held) })
			return release
		}
	})
	f.pay.PollFast = 10 * time.Millisecond
	f.pay.PollSlow = time.Hour
	pollCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		f.pay.StartPoller(pollCtx)
		close(done)
	}()
	select {
	case <-held:
	case <-time.After(time.Second):
		t.Fatal("poller did not start a check")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("StartPoller did not return promptly while a check was held")
	}
	releaseFn()
}

func TestPollerRecordsOtherOrderWhileCheckHeld(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderA := f.createOrder(t, 10)
	pA, err := f.pay.CreateInvoice(ctx, orderA)
	if err != nil {
		t.Fatal(err)
	}
	orderB := f.createOrder(t, 10)
	pB, err := f.pay.CreateInvoice(ctx, orderB)
	if err != nil {
		t.Fatal(err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	held := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseFn := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseFn()
	var heldOnce sync.Once
	f.wallet.Set(func(w *fakes.Wallet) {
		w.HoldVerify = func(hashHex string) <-chan struct{} {
			if hashHex != pA.PaymentHash {
				return nil
			}
			heldOnce.Do(func() { close(held) })
			return release
		}
	})
	f.pay.PollFast = 10 * time.Millisecond
	f.pay.PollSlow = time.Hour
	pollCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		f.pay.StartPoller(pollCtx)
		close(done)
	}()
	select {
	case <-held:
	case <-time.After(time.Second):
		t.Fatal("poller did not start the held check")
	}
	waitPaymentStatus(t, f, pB.ID, services.PaymentPaid)
	releaseFn()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("StartPoller did not return after cancel")
	}
}

func TestPollerFastLaneRunsWhileSlowChecksAreHeld(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	oldHashes := map[string]bool{}
	for i := 0; i < 16; i++ {
		orderID := f.createOrder(t, 10)
		p, err := f.pay.CreateInvoice(ctx, orderID)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.svc.Orders.Close(ctx, orderID, services.OrderDone); err != nil {
			t.Fatal(err)
		}
		oldHashes[p.PaymentHash] = true
	}
	f.clock.Advance(services.PollFastAge + time.Minute)
	orderC := f.createOrder(t, 10)
	pC, err := f.pay.CreateInvoice(ctx, orderC)
	if err != nil {
		t.Fatal(err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	held := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseFn := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseFn()
	var heldOnce sync.Once
	f.wallet.Set(func(w *fakes.Wallet) {
		w.HoldVerify = func(hashHex string) <-chan struct{} {
			if !oldHashes[hashHex] {
				return nil
			}
			heldOnce.Do(func() { close(held) })
			return release
		}
	})
	f.pay.PollFast = 10 * time.Millisecond
	f.pay.PollSlow = time.Hour
	pollCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		f.pay.StartPoller(pollCtx)
		close(done)
	}()
	select {
	case <-held:
	case <-time.After(time.Second):
		t.Fatal("slow lane did not start a held check")
	}
	waitPaymentStatus(t, f, pC.ID, services.PaymentPaid)
	releaseFn()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("StartPoller did not return after cancel")
	}
}
