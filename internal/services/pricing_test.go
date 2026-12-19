package services

import (
	"errors"
	"math"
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
	if !almostEqual(summary.Tax, wantSubtotal*TaxRate) {
		t.Fatalf("Tax = %v, want %v", summary.Tax, wantSubtotal*TaxRate)
	}
	if !almostEqual(summary.Total, wantSubtotal+wantSubtotal*TaxRate) {
		t.Fatalf("Total = %v", summary.Total)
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
