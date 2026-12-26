package services_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/rafa/go-shop/internal/fakes"
	"github.com/rafa/go-shop/internal/lightning"
	"github.com/rafa/go-shop/internal/services"
)

func TestCreateInvoiceRefusals(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	if _, err := f.pay.CreateInvoice(ctx, uuid.New()); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("missing order err = %v", err)
	}
	done := f.createOrder(t, 5)
	if err := f.svc.Orders.Close(ctx, done, services.OrderDone); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pay.CreateInvoice(ctx, done); !errors.Is(err, services.ErrOrderNotPayable) {
		t.Fatalf("done order err = %v", err)
	}
	cancelled := f.createOrder(t, 5)
	if err := f.svc.Orders.Close(ctx, cancelled, services.OrderCancelled); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pay.CreateInvoice(ctx, cancelled); !errors.Is(err, services.ErrOrderNotPayable) {
		t.Fatalf("cancelled order err = %v", err)
	}
	paid := f.createOrder(t, 5)
	if _, err := f.pool.Exec(ctx, `UPDATE orders SET paid_at = NOW() WHERE id = $1`, paid); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pay.CreateInvoice(ctx, paid); !errors.Is(err, services.ErrOrderNotPayable) {
		t.Fatalf("paid order err = %v", err)
	}
	old := f.createOrderAt(t, 5, f.clock.Now().Add(-25*time.Hour))
	if _, err := f.pay.CreateInvoice(ctx, old); !errors.Is(err, services.ErrOrderNotPayable) {
		t.Fatalf("old order err = %v", err)
	}
	zero := f.createOrder(t, 0)
	if _, err := f.pay.CreateInvoice(ctx, zero); !errors.Is(err, services.ErrOrderNotPayable) {
		t.Fatalf("zero total err = %v", err)
	}

	good := f.createOrder(t, 5)
	if _, err := f.pool.Exec(ctx, `UPDATE app_settings SET value = 'bad address' WHERE key = 'bitcoin_address'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pay.CreateInvoice(ctx, good); !errors.Is(err, lightning.ErrAddress) {
		t.Fatalf("bad address err = %v", err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE app_settings SET value = $1 WHERE key = 'bitcoin_address'`, f.wallet.Address("shop")); err != nil {
		t.Fatal(err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.Down = true })
	if _, err := f.pay.CreateInvoice(ctx, good); err == nil {
		t.Fatal("wallet down succeeded")
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.Down = false })
	if left, err := f.pay.PaymentsForOrder(ctx, good); err != nil || len(left) != 0 {
		t.Fatalf("failed attempts stored %d payments, %v", len(left), err)
	}
}

func TestCreateInvoicePriceFailure(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 5)
	f.feed.SetCoinbase(503, "down", f.clock.Now())
	if _, err := f.pay.CreateInvoice(ctx, orderID); err == nil {
		t.Fatal("price failure still created an invoice")
	}
	if f.wallet.Invoices() != 0 {
		t.Fatalf("wallet was called %d times despite the price failure", f.wallet.Invoices())
	}
}
