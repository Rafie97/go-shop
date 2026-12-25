package services_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/fakes"
	"github.com/rafa/go-shop/internal/lightning"
	"github.com/rafa/go-shop/internal/price"
	"github.com/rafa/go-shop/internal/safehttp"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/internal/testdb"
)

type payClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *payClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *payClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type paymentFixture struct {
	svc    *services.Services
	pay    *services.PaymentsService
	wallet *fakes.Wallet
	feed   *fakes.PriceFeed
	clock  *payClock
	pool   *pgxpool.Pool
}

func newPaymentFixtureBitcoinOff(t *testing.T) *paymentFixture {
	t.Helper()
	pool := testdb.New(t)
	wallet := fakes.NewWallet()
	t.Cleanup(wallet.Close)
	feed := fakes.NewPriceFeed()
	t.Cleanup(feed.Close)
	clock := &payClock{t: time.Now().UTC()}
	wallet.Set(func(w *fakes.Wallet) { w.Now = clock.Now })
	feed.SetPrices("100000.00", clock.Now())
	hc := safehttp.ForTests()
	pay := services.NewPaymentsService(pool,
		lightning.ForTests(hc),
		price.NewWithURLs(hc, feed.CoinbaseURL(), feed.KrakenURL()))
	pay.Now = clock.Now
	svc := services.New(pool)
	svc.Payments = pay
	svc.Bitcoin.Now = clock.Now
	return &paymentFixture{svc: svc, pay: pay, wallet: wallet, feed: feed, clock: clock, pool: pool}
}

func newPaymentFixture(t *testing.T) *paymentFixture {
	t.Helper()
	f := newPaymentFixtureBitcoinOff(t)
	at := f.clock.Now().UTC().Truncate(time.Microsecond)
	if _, err := f.pool.Exec(context.Background(), `
		INSERT INTO app_settings (key, value, updated_at) VALUES
			('bitcoin_address', $1, NOW()),
			('bitcoin_address_at', $2, NOW()),
			('bitcoin_verified', '1', NOW()),
			('bitcoin_enabled', '1', NOW()),
			('bitcoin_verified_at', $3, NOW())`,
		f.wallet.Address("shop"), at.Format(time.RFC3339Nano), at.UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *paymentFixture) createOrder(t *testing.T, amount float64) uuid.UUID {
	t.Helper()
	return f.createOrderAt(t, amount, f.clock.Now())
}

func (f *paymentFixture) createOrderAt(t *testing.T, amount float64, createdAt time.Time) uuid.UUID {
	t.Helper()
	receipt := &services.Receipt{
		ID: uuid.New(), Amount: amount, Subtotal: amount, ItemCount: 1, CreatedAt: createdAt,
	}
	placed, err := f.svc.Orders.Place(context.Background(), "guest", uuid.New(), receipt)
	if err != nil {
		t.Fatal(err)
	}
	return placed.ID
}

func TestCreateInvoicePricesAndReuses(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	orderID := f.createOrder(t, 10.00)
	p, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != services.PaymentPending || p.AmountSat != 10000 || p.USDPerBTC != 100000 ||
		p.OrderID == nil || *p.OrderID != orderID || p.Invoice == "" || p.VerifyURL == "" {
		t.Fatalf("payment = %+v", p)
	}
	again, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil || again.ID != p.ID || again.Invoice != p.Invoice {
		t.Fatalf("reuse = %+v, %v", again, err)
	}
	if f.wallet.Invoices() != 1 {
		t.Fatalf("wallet invoices = %d, want 1", f.wallet.Invoices())
	}

	f.clock.Advance(6 * time.Minute)
	next, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil || next.ID == p.ID {
		t.Fatalf("invoice after reuse window = %+v, %v", next, err)
	}
	if f.wallet.Invoices() != 2 {
		t.Fatalf("wallet invoices = %d, want 2", f.wallet.Invoices())
	}
	for i := 0; i < 3; i++ {
		f.clock.Advance(6 * time.Minute)
		if _, err := f.pay.CreateInvoice(ctx, orderID); err != nil {
			t.Fatalf("invoice %d: %v", i+3, err)
		}
	}
	f.clock.Advance(6 * time.Minute)
	if _, err := f.pay.CreateInvoice(ctx, orderID); !errors.Is(err, services.ErrInvoiceLimitPerOrder) {
		t.Fatalf("sixth invoice err = %v", err)
	}
	if f.wallet.Invoices() != 5 {
		t.Fatalf("wallet invoices after limit = %d, want 5", f.wallet.Invoices())
	}
	payments, err := f.pay.PaymentsForOrder(ctx, orderID)
	if err != nil || len(payments) != 5 {
		t.Fatalf("PaymentsForOrder = %d, %v", len(payments), err)
	}
}
