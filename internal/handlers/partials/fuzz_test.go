package partials

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzParseCartLines(f *testing.F) {
	f.Add(`[]`)
	f.Add(`[{"item_id":"11111111-1111-4111-8111-111111111111","quantity":499}]`)
	f.Add(`[{"item_id":"11111111-1111-4111-8111-111111111111","quantity":999},{"item_id":"11111111-1111-4111-8111-111111111111","quantity":999}]`)
	f.Add(`{"item_id":"x"}`)
	f.Fuzz(func(t *testing.T, raw string) {
		lines := parseCartLines(raw)
		if len(lines) > maxCartLines {
			t.Fatalf("lines = %d, want at most %d", len(lines), maxCartLines)
		}
		for _, line := range lines {
			if line.Quantity < 1 || line.Quantity > maxCartQuantity {
				t.Fatalf("quantity = %d, want 1..%d", line.Quantity, maxCartQuantity)
			}
		}
	})
}

func FuzzParseWishlistSummaries(f *testing.F) {
	f.Add(`[]`)
	f.Add(`[{"id":"11111111-1111-4111-8111-111111111111","name":"Groceries","items":[],"item_count":2}]`)
	f.Add(`[{"id":"bad","name":"x"}]`)
	f.Add(`[{"id":"11111111-1111-4111-8111-111111111111","name":"` + strings.Repeat("a", 100) + `"}]`)
	f.Fuzz(func(t *testing.T, raw string) {
		lists := parseWishlistSummaries(raw)
		if len(lists) > maxWishlists {
			t.Fatalf("lists = %d, want at most %d", len(lists), maxWishlists)
		}
		for _, list := range lists {
			if list.Name == "" || utf8.RuneCountInString(list.Name) > maxWishlistNameLen {
				t.Fatalf("bad wishlist name %q", list.Name)
			}
		}
	})
}

func FuzzParseReceipt(f *testing.F) {
	f.Add(`{"id":"11111111-1111-4111-8111-111111111111","created_at":"2026-01-01T00:00:00Z","lines":[]}`)
	f.Add(`{"id":"11111111-1111-4111-8111-111111111111","created_at":"2026-01-01T00:00:00Z","order_number":-5,"lines":[{"item_id":"11111111-1111-4111-8111-111111111111","quantity":2,"price_at_purchase":1.5}]}`)
	f.Add(`{bad`)
	f.Fuzz(func(t *testing.T, raw string) {
		var input receiptInput
		if err := json.Unmarshal([]byte(raw), &input); err != nil {
			return
		}
		receipt, ok := parseReceipt(input)
		if !ok {
			return
		}
		if receipt.OrderNumber < 0 {
			t.Fatalf("order number = %d, want 0 or more", receipt.OrderNumber)
		}
		if len(receipt.Lines) > maxReceiptLines {
			t.Fatalf("lines = %d, want at most %d", len(receipt.Lines), maxReceiptLines)
		}
		for _, line := range receipt.Lines {
			if line.Quantity < 1 {
				t.Fatalf("quantity = %d, want 1 or more", line.Quantity)
			}
		}
	})
}

func FuzzParseReviewFields(f *testing.F) {
	f.Add("5", "Mia", "Great apples")
	f.Add("0", strings.Repeat("a", 101), strings.Repeat("b", 2001))
	f.Add("abc", "Name", "")
	f.Fuzz(func(t *testing.T, rating, name, text string) {
		r, n, tx, msg := parseReviewFields(rating, name, text)
		if msg != "" {
			return
		}
		if r < 1 || r > 5 {
			t.Fatalf("rating = %d, want 1..5", r)
		}
		if utf8.RuneCountInString(tx) > 2000 {
			t.Fatalf("text length = %d, want at most 2000", utf8.RuneCountInString(tx))
		}
		if n == "" || utf8.RuneCountInString(n) > maxReviewNameLen {
			t.Fatalf("name = %q, want 1..%d characters", n, maxReviewNameLen)
		}
	})
}