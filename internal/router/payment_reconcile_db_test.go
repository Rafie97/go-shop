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
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "We could not check your earlier payment. Ask staff before paying again.") {
		t.Fatalf("pay while previous unchecked = %d %q", rec.Code, body)
	}
	if !strings.Contains(body, "payment_id="+first[1]+"&amp;late=1") ||
		!strings.Contains(body, "If you already paid, wait here. This page will show it.") {
		t.Fatalf("unchecked answer missing late poller for last invoice: %q", body)
	}
	for _, want := range []string{
		`id="receipt-payment-status"`, `hx-swap-oob="true"`, `class="receipt-unpaid"`,
		"We could not check your earlier payment. Ask staff before paying again.",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("unchecked answer missing receipt status %q: %q", want, body)
		}
	}
	if strings.Contains(body, "qr-code") || strings.Contains(body, "Open in wallet") ||
		strings.Contains(body, "Not paid, pay at the till") {
		t.Fatalf("unchecked answer showed a replacement QR or pay-at-till status: %q", body)
	}
	if f.wallet.Invoices() != invoices {
		t.Fatal("a new wallet invoice was made while the previous one was unchecked")
	}
	payments, err := f.h.Services.Payments.PaymentsForOrder(context.Background(), orderID)
	if err != nil || len(payments) != 1 {
		t.Fatalf("payments while previous unchecked = %+v, %v", payments, err)
	}
	firstID, err := uuid.Parse(first[1])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(context.Background(),
		`UPDATE payments SET created_at = NOW() - interval '6 minutes' WHERE id = $1`, firstID); err != nil {
		t.Fatal(err)
	}
	rec = getPaymentStatus(f, orderID, firstID, true)
	assertKeepsWaiting(t, rec)
	if lateBody := rec.Body.String(); !strings.Contains(lateBody, "If you already paid, wait here. This page will show it.") ||
		!strings.Contains(lateBody, "payment_id="+first[1]+"&amp;late=1") {
		t.Fatalf("late poll after unchecked = %q", lateBody)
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

func TestOrderPayUncheckedMessagePaidTransitionAndOldInvoice(t *testing.T) {
	f := newBitcoinFixture(t)
	enableBitcoinForPayment(t, f)
	clock := &routerClock{t: time.Now().UTC()}
	f.h.Services.Payments.Now = clock.Now
	f.wallet.Set(func(w *fakes.Wallet) { w.Now = clock.Now; w.Settled = false })
	ctx := context.Background()
	orderID := placeOrder(t, f.h, 10)
	rec := postForm(f.r, "/partials/orders/"+orderID.String()+"/pay", nil, "")
	first := paymentIDPattern.FindStringSubmatch(rec.Body.String())
	if rec.Code != http.StatusOK || len(first) != 2 {
		t.Fatalf("first pay = %d %q", rec.Code, rec.Body.String())
	}
	clock.Advance(6 * time.Minute)
	f.wallet.Set(func(w *fakes.Wallet) { w.VerifyMode = "error" })
	rec = postForm(f.r, "/partials/orders/"+orderID.String()+"/pay", nil, "")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "We could not check your earlier payment. Ask staff before paying again.") ||
		!strings.Contains(body, "payment_id="+first[1]+"&amp;late=1") {
		t.Fatalf("unchecked answer = %d %q", rec.Code, body)
	}
	for _, want := range []string{
		`id="receipt-payment-status"`, `hx-swap-oob="true"`, `class="receipt-unpaid"`,
		"We could not check your earlier payment. Ask staff before paying again.",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("unchecked answer missing receipt status %q: %q", want, body)
		}
	}
	if strings.Contains(body, "qr-code") || strings.Contains(body, "Open in wallet") ||
		strings.Contains(body, "Not paid, pay at the till") {
		t.Fatalf("unchecked answer showed a replacement QR or pay-at-till status: %q", body)
	}
	paymentID, err := uuid.Parse(first[1])
	if err != nil {
		t.Fatal(err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.VerifyMode = "ok"; w.Settled = true })
	if _, err := f.h.Services.Payments.CheckPayment(ctx, paymentID); err != nil {
		t.Fatal(err)
	}
	rec = getPaymentStatus(f, orderID, paymentID, true)
	assertEndsWait(t, rec)
	if body := rec.Body.String(); !strings.Contains(body, "Paid") ||
		!strings.Contains(body, `data-receipt-paid="`+orderID.String()+`"`) ||
		!strings.Contains(body, `id="receipt-payment-status"`) ||
		!strings.Contains(body, `hx-swap-oob="true"`) ||
		!strings.Contains(body, `class="receipt-paid"`) {
		t.Fatalf("paid transition from unchecked poller = %q", body)
	}

	// An older last invoice still shows the message without a late poller.
	otherOrder := placeOrder(t, f.h, 10)
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = false })
	rec = postForm(f.r, "/partials/orders/"+otherOrder.String()+"/pay", nil, "")
	second := paymentIDPattern.FindStringSubmatch(rec.Body.String())
	if rec.Code != http.StatusOK || len(second) != 2 {
		t.Fatalf("second order pay = %d %q", rec.Code, rec.Body.String())
	}
	if _, err := f.pool.Exec(ctx, `UPDATE payments SET created_at = NOW() - interval '8 minutes' WHERE id = $1`, second[1]); err != nil {
		t.Fatal(err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.VerifyMode = "error" })
	invoices := f.wallet.Invoices()
	rec = postForm(f.r, "/partials/orders/"+otherOrder.String()+"/pay", nil, "")
	body = rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "We could not check your earlier payment. Ask staff before paying again.") {
		t.Fatalf("unchecked answer for old invoice = %d %q", rec.Code, body)
	}
	if strings.Contains(body, "late=1") || strings.Contains(body, "If you already paid, wait here.") {
		t.Fatalf("old invoice still offered late polling: %q", body)
	}
	for _, want := range []string{
		`id="receipt-payment-status"`, `hx-swap-oob="true"`,
		"We could not check your earlier payment. Ask staff before paying again.",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("old invoice unchecked answer missing receipt status %q: %q", want, body)
		}
	}
	if strings.Contains(body, "Not paid, pay at the till") {
		t.Fatalf("old invoice unchecked answer kept pay-at-till status: %q", body)
	}
	if f.wallet.Invoices() != invoices {
		t.Fatal("a new invoice was made while the old one was unchecked")
	}

	// A late poll of a still-visible invoice keeps the late flag for later.
	visibleID := seedStatusPayment(t, f, otherOrder, "pending", time.Now(), time.Now().Add(10*time.Minute))
	rec = getPaymentStatus(f, otherOrder, visibleID, true)
	body = rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Waiting for payment") ||
		!strings.Contains(body, "payment_id="+visibleID.String()+"&amp;late=1") {
		t.Fatalf("visible late poll = %d %q", rec.Code, body)
	}
}
