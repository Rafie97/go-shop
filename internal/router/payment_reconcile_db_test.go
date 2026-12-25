package router

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/fakes"
)

type routerClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *routerClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *routerClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func enableBitcoinForPayment(t *testing.T, f *bitcoinFixture) {
	t.Helper()
	ownerID := seedOwner(t, f.h)
	ownerToken := mustSession(t, f.h, ownerID)
	_, recovery := linkViaHTTP(t, f.r, ownerToken)
	enableBitcoin(t, f, ownerToken, recovery)
}

func TestOrderPayShowsPaidWhenReconciliationFindsEarlierPayment(t *testing.T) {
	f := newBitcoinFixture(t)
	enableBitcoinForPayment(t, f)
	clock := &routerClock{t: time.Now().UTC()}
	f.h.Services.Payments.Now = clock.Now
	f.wallet.Set(func(w *fakes.Wallet) { w.Now = clock.Now; w.Settled = false })
	orderID := placeOrder(t, f.h, 10)
	rec := postForm(f.r, "/partials/orders/"+orderID.String()+"/pay", nil, "")
	if rec.Code != http.StatusOK || paymentIDPattern.FindStringSubmatch(rec.Body.String()) == nil {
		t.Fatalf("first pay = %d %q", rec.Code, rec.Body.String())
	}
	invoices := f.wallet.Invoices()
	clock.Advance(6 * time.Minute)
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })

	rec = postForm(f.r, "/partials/orders/"+orderID.String()+"/pay", nil, "")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Paid") ||
		!strings.Contains(body, `data-receipt-paid="`+orderID.String()+`"`) {
		t.Fatalf("pay after earlier payment = %d %q", rec.Code, body)
	}
	if f.wallet.Invoices() != invoices {
		t.Fatal("a new wallet invoice was made after reconciliation found a payment")
	}
}

func TestOrderPayRefusesWhilePreviousInvoiceUnchecked(t *testing.T) {
	f := newBitcoinFixture(t)
	enableBitcoinForPayment(t, f)
	clock := &routerClock{t: time.Now().UTC()}
	f.h.Services.Payments.Now = clock.Now
	f.wallet.Set(func(w *fakes.Wallet) { w.Now = clock.Now; w.Settled = false })
	orderID := placeOrder(t, f.h, 10)
	rec := postForm(f.r, "/partials/orders/"+orderID.String()+"/pay", nil, "")
	first := paymentIDPattern.FindStringSubmatch(rec.Body.String())
	if rec.Code != http.StatusOK || len(first) != 2 {
		t.Fatalf("first pay = %d %q", rec.Code, rec.Body.String())
	}
	invoices := f.wallet.Invoices()
	clock.Advance(6 * time.Minute)
	f.wallet.Set(func(w *fakes.Wallet) { w.VerifyMode = "error" })

	rec = postForm(f.r, "/partials/orders/"+orderID.String()+"/pay", nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Not paid, pay at the till") {
		t.Fatalf("pay while previous unchecked = %d %q", rec.Code, rec.Body.String())
	}
	if f.wallet.Invoices() != invoices {
		t.Fatal("a new wallet invoice was made while the previous one was unchecked")
	}
	payments, err := f.h.Services.Payments.PaymentsForOrder(context.Background(), orderID)
	if err != nil || len(payments) != 1 {
		t.Fatalf("payments while previous unchecked = %+v, %v", payments, err)
	}

	f.wallet.Set(func(w *fakes.Wallet) { w.VerifyMode = "ok" })
	rec = postForm(f.r, "/partials/orders/"+orderID.String()+"/pay", nil, "")
	second := paymentIDPattern.FindStringSubmatch(rec.Body.String())
	if rec.Code != http.StatusOK || len(second) != 2 || second[1] == first[1] {
		t.Fatalf("pay after previous answered not paid = %d %q", rec.Code, rec.Body.String())
	}
	if _, err := uuid.Parse(second[1]); err != nil {
		t.Fatalf("new payment id: %v", err)
	}
	if f.wallet.Invoices() != invoices+1 {
		t.Fatalf("wallet invoices = %d, want %d", f.wallet.Invoices(), invoices+1)
	}
}
