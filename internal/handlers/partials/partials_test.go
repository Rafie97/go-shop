package partials

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestParseCartLinesNormalisesInput(t *testing.T) {
	id := uuid.New()
	payload := []map[string]any{
		{"item_id": id.String(), "quantity": 0},
		{"item_id": id.String(), "quantity": 700},
		{"item_id": id.String(), "quantity": 700},
		{"item_id": "not-a-uuid", "quantity": 2},
		{"item_id": uuid.New().String(), "quantity": -3},
	}
	raw, _ := json.Marshal(payload)

	lines := parseCartLines(string(raw))
	if len(lines) != 1 {
		t.Fatalf("lines = %d, want 1", len(lines))
	}
	if lines[0].ItemID != id {
		t.Fatalf("ItemID = %v, want %v", lines[0].ItemID, id)
	}
	if lines[0].Quantity != maxCartQuantity {
		t.Fatalf("Quantity = %d, want clamped %d", lines[0].Quantity, maxCartQuantity)
	}
}

func TestParseCartLinesClampsSingleQuantity(t *testing.T) {
	id := uuid.New()
	raw, _ := json.Marshal([]map[string]any{{"item_id": id.String(), "quantity": 50000}})
	lines := parseCartLines(string(raw))
	if len(lines) != 1 || lines[0].Quantity != maxCartQuantity {
		t.Fatalf("lines = %+v, want quantity %d", lines, maxCartQuantity)
	}
}

func TestParseCartLinesRejectsBadJsonAndTruncates(t *testing.T) {
	if lines := parseCartLines("{not json"); lines != nil {
		t.Fatalf("bad JSON should give nil, got %v", lines)
	}

	payload := make([]map[string]any, maxCartLines+25)
	for i := range payload {
		payload[i] = map[string]any{"item_id": uuid.New().String(), "quantity": 1}
	}
	raw, _ := json.Marshal(payload)
	if lines := parseCartLines(string(raw)); len(lines) != maxCartLines {
		t.Fatalf("lines = %d, want %d", len(lines), maxCartLines)
	}
}

func TestParseWishlistSummaries(t *testing.T) {
	raw, _ := json.Marshal([]map[string]any{
		{"id": uuid.New().String(), "name": "Groceries", "item_count": 2},
		{"id": "not-a-uuid", "name": "Bad id", "item_count": 1},
		{"id": uuid.New().String(), "name": "   ", "item_count": 1},
		{"id": uuid.New().String(), "name": strings.Repeat("x", maxWishlistNameLen+1), "item_count": 1},
		{"id": uuid.New().String(), "name": "Negative", "item_count": -4},
	})

	lists := parseWishlistSummaries(string(raw))
	if len(lists) != 2 {
		t.Fatalf("lists = %d, want 2", len(lists))
	}
	if lists[0].Name != "Groceries" || lists[0].ItemCount != 2 {
		t.Fatalf("first list = %+v", lists[0])
	}
	if lists[1].Name != "Negative" || lists[1].ItemCount != 0 {
		t.Fatalf("negative count should clamp to 0: %+v", lists[1])
	}
}

func TestParseReceiptValidation(t *testing.T) {
	itemID := uuid.New().String()
	valid := receiptInput{
		ID:        uuid.New().String(),
		Amount:    10,
		Subtotal:  9.24,
		Tax:       0.76,
		ItemCount: 1,
		CreatedAt: "2026-12-18T10:00:00Z",
		Lines: []receiptLineInput{
			{ItemID: itemID, Name: "Beans", Quantity: 1, PriceAtPurchase: 1.5},
			{ItemID: "bad", Name: "Dropped", Quantity: 1},
			{ItemID: itemID, Name: "Zero qty", Quantity: 0},
		},
	}
	receipt, ok := parseReceipt(valid)
	if !ok {
		t.Fatal("valid receipt should parse")
	}
	if len(receipt.Lines) != 1 || receipt.Lines[0].Name != "Beans" {
		t.Fatalf("lines = %+v, want only Beans", receipt.Lines)
	}

	badID := valid
	badID.ID = "nope"
	if _, ok := parseReceipt(badID); ok {
		t.Fatal("invalid receipt id should be rejected")
	}

	badTime := valid
	badTime.CreatedAt = "yesterday"
	if _, ok := parseReceipt(badTime); ok {
		t.Fatal("invalid created_at should be rejected")
	}
}
