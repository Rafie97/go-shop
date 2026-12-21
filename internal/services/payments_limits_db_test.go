package services_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/services"
)

func TestInvoiceLimitsUnderConcurrency(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	address := f.wallet.Address("shop")
	orderIDs := make([]uuid.UUID, 5)
	for i := range orderIDs {
		orderIDs[i] = f.createOrder(t, 1)
	}
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO payments (address, payment_hash, invoice, verify_url, amount_sat, usd_per_btc, status, expires_at, created_at)
		SELECT 'a', 'seed-' || g, 'pr', 'v', 1000, 0, 'pending', $1, $2 FROM generate_series(1, 198) g`,
		f.clock.Now().Add(time.Hour), f.clock.Now()); err != nil {
		t.Fatal(err)
	}

	const requests = 50
	start := make(chan struct{})
	errs := make(chan error, requests)
	var wg sync.WaitGroup
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, err := f.pay.CreateInvoice(ctx, orderIDs[i%len(orderIDs)], address)
			errs <- err
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)

	ok, limited := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, services.ErrTooManyOpenInvoices):
			limited++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 2*10 || limited != 3*10 {
		t.Fatalf("ok=%d limited=%d, want 20 and 30", ok, limited)
	}
	var pending int
	if err := f.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM payments WHERE status = 'pending' AND created_at > $1`,
		f.clock.Now().Add(-services.InvoiceReuseWindow)).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if pending != services.MaxUnpaidInvoices {
		t.Fatalf("pending invoices = %d, want %d", pending, services.MaxUnpaidInvoices)
	}
	for _, orderID := range orderIDs {
		payments, err := f.pay.PaymentsForOrder(ctx, orderID)
		if err != nil || len(payments) > services.MaxInvoicesPerOrder {
			t.Fatalf("order payments = %d, %v", len(payments), err)
		}
	}
}

func TestMaxInvoicesPerOrderUnderConcurrency(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 1)
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO payments (order_id, address, payment_hash, invoice, verify_url, amount_sat, usd_per_btc, status, expires_at, created_at)
		SELECT $1, 'a', 'old-' || g, 'pr', 'v', 1000, 0, 'pending', $2, $3 FROM generate_series(1, 5) g`,
		orderID, f.clock.Now().Add(time.Hour), f.clock.Now().Add(-6*time.Minute)); err != nil {
		t.Fatal(err)
	}
	address := f.wallet.Address("shop")
	before := f.wallet.Invoices()

	start := make(chan struct{})
	errs := make(chan error, 20)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := f.pay.CreateInvoice(ctx, orderID, address)
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if !errors.Is(err, services.ErrInvoiceLimitPerOrder) {
			t.Fatalf("err = %v, want ErrInvoiceLimitPerOrder", err)
		}
	}
	if f.wallet.Invoices() != before {
		t.Fatalf("wallet issued %d invoices past the order limit", f.wallet.Invoices()-before)
	}
}
