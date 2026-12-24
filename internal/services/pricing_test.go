package services

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/models"
)

func almostEqual(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

func TestCartQuote(t *testing.T) {
	beans := models.Item{ID: uuid.New(), Name: "Beans", Price: 1.50}
	steak := models.Item{ID: uuid.New(), Name: "Steak", Price: 9.99}
	unknown := uuid.New()

	summary := NewCartService().Quote([]models.Item{beans, steak}, []CartLine{
		{ItemID: beans.ID, Quantity: 2},
		{ItemID: steak.ID, Quantity: 1},
		{ItemID: unknown, Quantity: 3},
		{ItemID: beans.ID, Quantity: 0},
	})

	if summary.Count != 3 {
		t.Fatalf("Count = %d, want 3", summary.Count)
	}
	if len(summary.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(summary.Items))
	}
	wantSubtotal := 2*1.50 + 9.99
	if !almostEqual(summary.Subtotal, wantSubtotal) {
		t.Fatalf("Subtotal = %v, want %v", summary.Subtotal, wantSubtotal)
	}
	// 8.25% of 12.99 is 1.071675, rounded half up to 1.07; the total is 14.06.
	if !almostEqual(summary.Tax, 1.07) {
		t.Fatalf("Tax = %v, want 1.07", summary.Tax)
	}
	if !almostEqual(summary.Total, 14.06) {
		t.Fatalf("Total = %v, want 14.06", summary.Total)
	}
	if !almostEqual(summary.Subtotal+summary.Tax, summary.Total) {
		t.Fatalf("Subtotal + Tax = %v, Total = %v", summary.Subtotal+summary.Tax, summary.Total)
	}
}

func TestReceiptsCheckout(t *testing.T) {
	beans := models.Item{ID: uuid.New(), Name: "Beans", Price: 1.50}
	steak := models.Item{ID: uuid.New(), Name: "Steak", Price: 9.99}

	svc := NewReceiptsService()
	receipt, err := svc.Checkout([]models.Item{beans, steak}, []CartLine{
		{ItemID: beans.ID, Quantity: 2},
		{ItemID: steak.ID, Quantity: 1},
		{ItemID: uuid.New(), Quantity: 5},
	})
	if err != nil {
		t.Fatalf("Checkout error: %v", err)
	}

	subtotal := 2*1.50 + 9.99
	wantAmount := math.Round(subtotal*(1+TaxRate)*100) / 100
	if receipt.ItemCount != 3 || len(receipt.Lines) != 2 {
		t.Fatalf("receipt count=%d lines=%d", receipt.ItemCount, len(receipt.Lines))
	}
	if !almostEqual(receipt.Subtotal, subtotal) {
		t.Fatalf("Subtotal = %v, want %v", receipt.Subtotal, subtotal)
	}
	if !almostEqual(receipt.Amount, wantAmount) {
		t.Fatalf("Amount = %v, want %v", receipt.Amount, wantAmount)
	}
	if !almostEqual(receipt.Tax, wantAmount-subtotal) {
		t.Fatalf("Tax = %v, want %v", receipt.Tax, wantAmount-subtotal)
	}

	if _, err := svc.Checkout(nil, []CartLine{{ItemID: uuid.New(), Quantity: 1}}); !errors.Is(err, ErrEmptyCart) {
		t.Fatalf("unknown-only checkout err = %v, want ErrEmptyCart", err)
	}
	if _, err := svc.Checkout([]models.Item{beans}, []CartLine{{ItemID: beans.ID, Quantity: 0}}); !errors.Is(err, ErrEmptyCart) {
		t.Fatalf("zero-quantity checkout err = %v, want ErrEmptyCart", err)
	}
}

func TestSetupCodeVerify(t *testing.T) {
	svc := NewSetupService(nil)
	code := svc.Code()
	if len(code) != 16 {
		t.Fatalf("setup code length = %d, want 16", len(code))
	}
	if !svc.VerifyCode(code) {
		t.Fatal("exact code should verify")
	}
	if !svc.VerifyCode("  " + strings.ToUpper(code) + " ") {
		t.Fatal("code should be trimmed and case-insensitive")
	}
	for _, wrong := range []string{"", "0000", code + "x", strings.Repeat("0", 16)} {
		if svc.VerifyCode(wrong) {
			t.Fatalf("VerifyCode(%q) should fail", wrong)
		}
	}
}

func wholeCents(v float64) int64 {
	return int64(math.Round(v * 100))
}

// TestRandomCartsMatchWholeCentArithmetic checks thousands of random carts
// against a simple whole-cent calculation: no negative totals and no lost
// cents in the cart quote or the receipt.
func TestRandomCartsMatchWholeCentArithmetic(t *testing.T) {
	rng := rand.New(rand.NewSource(20261220))
	cart := NewCartService()
	receipts := NewReceiptsService()
	const carts = 5000

	for i := 0; i < carts; i++ {
		count := 1 + rng.Intn(8)
		items := make([]models.Item, 0, count)
		lines := make([]CartLine, 0, count)
		var wantSubtotalCents int64
		for j := 0; j < count; j++ {
			priceCents := int64(1 + rng.Intn(20000))
			qty := 1 + rng.Intn(20)
			item := models.Item{
				ID:    uuid.New(),
				Name:  fmt.Sprintf("item-%d-%d", i, j),
				Price: float64(priceCents) / 100,
			}
			items = append(items, item)
			lines = append(lines, CartLine{ItemID: item.ID, Quantity: qty})
			wantSubtotalCents += priceCents * int64(qty)
		}
		// 8.25% tax is 10825/10000, rounded to the nearest whole cent.
		wantAmountCents := (wantSubtotalCents*10825 + 5000) / 10000
		wantTaxCents := wantAmountCents - wantSubtotalCents

		quote := cart.Quote(items, lines)
		if quote.Subtotal < 0 || quote.Tax < 0 || quote.Total < 0 {
			t.Fatalf("cart %d: negative quote total: %+v", i, quote)
		}
		if got := wholeCents(quote.Subtotal); got != wantSubtotalCents {
			t.Fatalf("cart %d: quote subtotal = %d cents, want %d", i, got, wantSubtotalCents)
		}
		if quote.Total < quote.Subtotal {
			t.Fatalf("cart %d: total %v below subtotal %v", i, quote.Total, quote.Subtotal)
		}

		receipt, err := receipts.Checkout(items, lines)
		if err != nil {
			t.Fatalf("cart %d: checkout: %v", i, err)
		}
		if got := wholeCents(receipt.Subtotal); got != wantSubtotalCents {
			t.Fatalf("cart %d: receipt subtotal = %d cents, want %d", i, got, wantSubtotalCents)
		}
		if got := wholeCents(receipt.Amount); got != wantAmountCents {
			t.Fatalf("cart %d: receipt amount = %d cents, want %d (subtotal %d)", i, got, wantAmountCents, wantSubtotalCents)
		}
		if got := wholeCents(receipt.Tax); got != wantTaxCents {
			t.Fatalf("cart %d: receipt tax = %d cents, want %d", i, got, wantTaxCents)
		}
		if receipt.Amount < 0 || receipt.ItemCount <= 0 {
			t.Fatalf("cart %d: invalid receipt %+v", i, receipt)
		}
	}
}
