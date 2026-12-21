package router

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/rafa/go-shop/internal/fakes"
)

// enableBitcoin runs the owner's address + test flow up to "bitcoin is on".
func enableBitcoin(t *testing.T, f *bitcoinFixture, ownerToken string, recovery []string) string {
	t.Helper()
	address := f.wallet.Address("shop")
	rec := postValues(f.r, "/admin/bitcoin/address", confirmed(map[string]string{"address": address}, "password123", recovery[0]), ownerToken)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("save address = %d", rec.Code)
	}
	rec = postValues(f.r, "/admin/bitcoin/test", confirmed(nil, "password123", recovery[1]), ownerToken)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("start test = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	ctx := context.Background()
	payments, err := f.h.Services.Payments.TestInvoices(ctx, address)
	if err != nil || len(payments) == 0 || payments[0].AmountSat != 1000 || payments[0].OrderID != nil {
		t.Fatalf("test invoices = %+v, %v", payments, err)
	}
	page := doRequest(f.r, http.MethodGet, "/admin/bitcoin", ownerToken)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "data:image/png;base64,") ||
		!strings.Contains(page.Body.String(), "The test payment arrived") {
		t.Fatalf("bitcoin page with test invoice = %d", page.Code)
	}
	rec = postValues(f.r, "/admin/bitcoin/test-paid", confirmed(map[string]string{"payment_id": payments[0].ID.String()}, "password123", recovery[2]), ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "has not confirmed the test payment") {
		t.Fatalf("confirm before paid = %d", rec.Code)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	rec = postValues(f.r, "/admin/bitcoin/test-paid", confirmed(map[string]string{"payment_id": payments[0].ID.String()}, "password123", recovery[3]), ownerToken)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/bitcoin?msg=tested" {
		t.Fatalf("confirm test = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if !f.h.Services.Bitcoin.Ready(ctx) {
		t.Fatal("bitcoin not ready after the test was confirmed")
	}
	return address
}
