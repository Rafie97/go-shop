package router

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/fakes"
)

func TestShopperPaysWithBitcoin(t *testing.T) {
	f := newBitcoinFixture(t)
	ctx := context.Background()
	ownerID := seedOwner(t, f.h)
	ownerToken := mustSession(t, f.h, ownerID)
	_, recovery := linkViaHTTP(t, f.r, ownerToken)
	orderID := placeOrder(t, f.h, 10)
	order, err := f.h.Services.Orders.Get(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	detail := receiptDetailForm(orderID, order.OrderNumber, order.Amount)

	// Before the address passed its test the shopper only sees "pay at the
	// till" and the pay route falls back the same way.
	rec := postForm(f.r, "/partials/receipts/detail", detail, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Not paid, pay at the till") ||
		strings.Contains(rec.Body.String(), "Pay with bitcoin") {
		t.Fatalf("receipt before bitcoin on = %d", rec.Code)
	}
	rec = postForm(f.r, "/partials/orders/"+orderID.String()+"/pay", nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Not paid, pay at the till") {
		t.Fatalf("pay before bitcoin on = %d", rec.Code)
	}

	enableBitcoin(t, f, ownerToken, recovery)
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = false })

	rec = postForm(f.r, "/partials/receipts/detail", detail, "")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Pay with bitcoin") ||
		!strings.Contains(body, "/partials/orders/"+orderID.String()+"/pay") {
		t.Fatalf("receipt with bitcoin on = %d", rec.Code)
	}

	rec = postForm(f.r, "/partials/orders/"+orderID.String()+"/pay", nil, "")
	body = rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Open in wallet") ||
		!strings.Contains(body, "Copy invoice") || !strings.Contains(body, `hx-trigger="every 3s"`) ||
		!strings.Contains(body, "sats") || !strings.Contains(body, "data-payment-countdown") {
		t.Fatalf("pay response = %d", rec.Code)
	}
	match := paymentIDPattern.FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatal("pay response has no payment id")
	}
	paymentID := match[1]

	// The same open order reuses its invoice while it is under 5 minutes old.
	rec = postForm(f.r, "/partials/orders/"+orderID.String()+"/pay", nil, "")
	if again := paymentIDPattern.FindStringSubmatch(rec.Body.String()); len(again) != 2 || again[1] != paymentID {
		t.Fatal("second pay request did not reuse the invoice")
	}

	statusURL := "/partials/orders/" + orderID.String() + "/payment?payment_id=" + paymentID
	rec = doRequest(f.r, http.MethodGet, statusURL, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Waiting for payment") ||
		!strings.Contains(rec.Body.String(), `hx-trigger="every 3s"`) {
		t.Fatalf("pending status = %d", rec.Code)
	}
	if rec := doRequest(f.r, http.MethodGet, "/partials/orders/"+uuid.NewString()+"/payment?payment_id="+paymentID, ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), "Not paid, pay at the till") {
		t.Fatalf("foreign order status = %d", rec.Code)
	}
	if rec := doRequest(f.r, http.MethodGet, "/partials/orders/"+orderID.String()+"/payment?payment_id=bad", ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), "Not paid, pay at the till") {
		t.Fatalf("bad payment id status = %d", rec.Code)
	}

	// The status route only reads the database: 50 requests make no wallet call.
	calls := f.wallet.Calls()
	for i := 0; i < 50; i++ {
		rec := doRequest(f.r, http.MethodGet, statusURL, "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Waiting for payment") {
			t.Fatalf("status request %d = %d", i, rec.Code)
		}
	}
	if f.wallet.Calls() != calls {
		t.Fatalf("payment status GET called the wallet %d times", f.wallet.Calls()-calls)
	}

	// The background poller records the payment; the next status read shows it.
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	if err := f.h.Services.Payments.CheckDue(ctx, false); err != nil {
		t.Fatal(err)
	}
	rec = doRequest(f.r, http.MethodGet, statusURL, "")
	body = rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Paid") || !strings.Contains(body, "data-receipt-paid") {
		t.Fatalf("paid status = %d", rec.Code)
	}
	paid, err := f.h.Services.Orders.Get(ctx, orderID)
	if err != nil || paid.PaidAt == nil || paid.Overpaid || paid.PaidSat != 10000 {
		// $10 at $100,000/BTC is 10,000 sats.
		t.Fatalf("order after payment = %+v, %v", paid, err)
	}

	rec = postForm(f.r, "/partials/receipts/detail", detail, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "receipt-paid") ||
		strings.Contains(rec.Body.String(), "Pay with bitcoin") {
		t.Fatalf("receipt after paid = %d", rec.Code)
	}

	// Staff see the Paid badge and the sat amount and are warned about refunds.
	rec = doRequest(f.r, http.MethodGet, "/admin/orders/"+orderID.String(), ownerToken)
	body = rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "PAID") || !strings.Contains(body, "10000 sats") ||
		!strings.Contains(body, "owed a refund") {
		t.Fatalf("staff order page = %d", rec.Code)
	}
	rec = doRequest(f.r, http.MethodGet, "/admin/orders", ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "PAID") {
		t.Fatalf("staff orders list = %d", rec.Code)
	}
}
