package router

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/templates/pages"
)

func seedStatusPayment(t *testing.T, f *bitcoinFixture, orderID uuid.UUID, status string, createdAt, expiresAt time.Time) uuid.UUID {
	t.Helper()
	id := uuid.New()
	var paidAt *time.Time
	if status == "paid" {
		paidAt = &createdAt
	}
	_, err := f.pool.Exec(context.Background(), `
		INSERT INTO payments (id, order_id, address, payment_hash, invoice, verify_url,
			amount_sat, usd_per_btc, status, expires_at, created_at, paid_at)
		VALUES ($1, $2, 'shop@example.com', $3, 'lnbcfake', 'https://127.0.0.1/none',
			10000, 100000, $4, $5, $6, $7)`,
		id, orderID, id.String(), status, expiresAt, createdAt, paidAt)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func getPaymentStatus(f *bitcoinFixture, orderID, paymentID uuid.UUID, late bool) *httptest.ResponseRecorder {
	path := "/partials/orders/" + orderID.String() + "/payment?payment_id=" + paymentID.String()
	if late {
		path += "&late=1"
	}
	return doRequest(f.r, http.MethodGet, path, "")
}

func assertEndsWait(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusOK || rec.Header().Get("HX-Retarget") != "#bitcoin-pay" ||
		rec.Header().Get("HX-Reswap") != "innerHTML" {
		t.Fatalf("end response = %d retarget=%q reswap=%q", rec.Code,
			rec.Header().Get("HX-Retarget"), rec.Header().Get("HX-Reswap"))
	}
}

func assertKeepsWaiting(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusOK || rec.Header().Get("HX-Retarget") != "" ||
		rec.Header().Get("HX-Reswap") != "" {
		t.Fatalf("poll response = %d retarget=%q reswap=%q", rec.Code,
			rec.Header().Get("HX-Retarget"), rec.Header().Get("HX-Reswap"))
	}
}

func TestOrderPaymentEndsTheWait(t *testing.T) {
	f := newBitcoinFixture(t)
	seedOwner(t, f.h)
	orderID := placeOrder(t, f.h, 10)
	otherOrderID := placeOrder(t, f.h, 10)
	now := time.Now()

	paidID := seedStatusPayment(t, f, orderID, "paid", now, now.Add(10*time.Minute))
	rec := getPaymentStatus(f, orderID, paidID, false)
	assertEndsWait(t, rec)
	body := rec.Body.String()
	for _, want := range []string{
		"Paid", "data-receipt-paid=\"" + orderID.String() + "\"",
		`id="receipt-payment-status"`, `class="receipt-paid"`, `hx-swap-oob="true"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("paid status missing %q:\n%s", want, body)
		}
	}

	// Unknown and foreign payments answer "pay at the till".
	rec = getPaymentStatus(f, orderID, uuid.New(), false)
	assertEndsWait(t, rec)
	if !strings.Contains(rec.Body.String(), "Not paid, pay at the till") {
		t.Fatalf("missing payment status = %q", rec.Body.String())
	}
	otherID := seedStatusPayment(t, f, otherOrderID, "pending", now, now.Add(10*time.Minute))
	rec = getPaymentStatus(f, orderID, otherID, false)
	assertEndsWait(t, rec)
	if !strings.Contains(rec.Body.String(), "Not paid, pay at the till") {
		t.Fatalf("foreign payment status = %q", rec.Body.String())
	}
	rec = doRequest(f.r, http.MethodGet, "/partials/orders/bad/payment?payment_id=bad", "")
	assertEndsWait(t, rec)
	if !strings.Contains(rec.Body.String(), "Not paid, pay at the till") {
		t.Fatalf("bad id status = %q", rec.Body.String())
	}

	// A pending invoice past its expiry is replaced by the expired view,
	// which still offers the late wait while the payment is young.
	shortID := seedStatusPayment(t, f, orderID, "pending", now, now.Add(-time.Minute))
	rec = getPaymentStatus(f, orderID, shortID, false)
	assertEndsWait(t, rec)
	body = rec.Body.String()
	for _, want := range []string{
		"Get a new code", "If you already paid, wait here. This page will show it.", "late=1",
		`hx-sync="#bitcoin-pay:replace"`, `hx-disabled-elt="this"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expired status missing %q:\n%s", want, body)
		}
	}

	// An invoice marked expired ends the wait even while it is young.
	expiredID := seedStatusPayment(t, f, orderID, "expired", now, now.Add(10*time.Minute))
	rec = getPaymentStatus(f, orderID, expiredID, false)
	assertEndsWait(t, rec)
	if !strings.Contains(rec.Body.String(), "Get a new code") {
		t.Fatalf("marked expired status = %q", rec.Body.String())
	}
}

func TestOrderPaymentStillVisibleAndLateChecks(t *testing.T) {
	f := newBitcoinFixture(t)
	seedOwner(t, f.h)
	orderID := placeOrder(t, f.h, 10)
	now := time.Now()

	visibleID := seedStatusPayment(t, f, orderID, "pending", now, now.Add(10*time.Minute))
	rec := getPaymentStatus(f, orderID, visibleID, false)
	assertKeepsWaiting(t, rec)
	body := rec.Body.String()
	for _, want := range []string{"Waiting for payment", `hx-trigger="every 3s"`, `hx-sync="#bitcoin-pay:drop"`, "payment_id=" + visibleID.String()} {
		if !strings.Contains(body, want) {
			t.Fatalf("visible status missing %q:\n%s", want, body)
		}
	}

	// Hidden at five minutes, still younger than the late window.
	lateID := seedStatusPayment(t, f, orderID, "pending", now.Add(-6*time.Minute), now.Add(10*time.Minute))
	rec = getPaymentStatus(f, orderID, lateID, true)
	assertKeepsWaiting(t, rec)
	body = rec.Body.String()
	for _, want := range []string{
		"If you already paid, wait here. This page will show it.",
		`hx-trigger="every 3s"`, `hx-sync="#bitcoin-pay:drop"`, "late=1",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("late status missing %q:\n%s", want, body)
		}
	}

	// Past the late window the late poller clears itself and the button stays.
	oldID := seedStatusPayment(t, f, orderID, "pending", now.Add(-8*time.Minute), now.Add(10*time.Minute))
	rec = getPaymentStatus(f, orderID, oldID, false)
	assertEndsWait(t, rec)
	if body := rec.Body.String(); !strings.Contains(body, "Get a new code") ||
		strings.Contains(body, "If you already paid") {
		t.Fatalf("old expired status = %q", body)
	}
	rec = getPaymentStatus(f, orderID, oldID, true)
	assertKeepsWaiting(t, rec)
	if rec.Body.Len() != 0 {
		t.Fatalf("old late status body = %q, want empty", rec.Body.String())
	}
}

func TestReceiptPayButtonSyncsPaymentBox(t *testing.T) {
	receipt := &services.Receipt{ID: uuid.New(), OrderNumber: 1001, Amount: 10, Subtotal: 10}
	var buf bytes.Buffer
	if err := pages.ReceiptBody(receipt, false, true).Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	body := buf.String()
	for _, want := range []string{
		"Pay with bitcoin", `hx-sync="#bitcoin-pay:replace"`, `hx-disabled-elt="this"`,
		`id="receipt-payment-status"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("receipt body missing %q:\n%s", want, body)
		}
	}
}

func TestOrderPaymentKeepsPollingOnDatabaseError(t *testing.T) {
	f := newBitcoinFixture(t)
	seedOwner(t, f.h)
	orderID := placeOrder(t, f.h, 10)
	now := time.Now()
	paymentID := seedStatusPayment(t, f, orderID, "pending", now, now.Add(10*time.Minute))
	ctx := context.Background()
	if _, err := f.pool.Exec(ctx, `ALTER TABLE payments RENAME TO payments_off`); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := f.pool.Exec(context.Background(), `ALTER TABLE payments_off RENAME TO payments`); err != nil {
			t.Errorf("restoring payments table: %v", err)
		}
	}()

	rec := getPaymentStatus(f, orderID, paymentID, false)
	assertKeepsWaiting(t, rec)
	body := rec.Body.String()
	if !strings.Contains(body, "Waiting for payment") || !strings.Contains(body, "payment_id="+paymentID.String()) {
		t.Fatalf("database error status = %q", body)
	}
	rec = getPaymentStatus(f, orderID, paymentID, true)
	assertKeepsWaiting(t, rec)
	body = rec.Body.String()
	if !strings.Contains(body, "If you already paid, wait here. This page will show it.") ||
		!strings.Contains(body, "late=1") {
		t.Fatalf("late database error status = %q", body)
	}
}
