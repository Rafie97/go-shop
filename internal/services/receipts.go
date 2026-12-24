package services

import (
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/models"
)

var ErrEmptyCart = errors.New("cart is empty")

// ReceiptsService prices guest checkouts into receipt snapshots. OrdersService
// stores them; the browser keeps its own copy in localStorage.
type ReceiptsService struct{}

func NewReceiptsService() *ReceiptsService {
	return &ReceiptsService{}
}

type ReceiptLine struct {
	ItemID          uuid.UUID `json:"item_id"`
	Name            string    `json:"name"`
	ImageLink       string    `json:"image_link"`
	Quantity        int       `json:"quantity"`
	PriceAtPurchase float64   `json:"price_at_purchase"`
}

// Receipt is the shopper's copy of an order. ID is the order ID. OrderNumber is
// 0 until OrdersService stores it (and on receipts from before orders existed).
type Receipt struct {
	ID          uuid.UUID     `json:"id"`
	OrderNumber int64         `json:"order_number,omitempty"`
	Amount      float64       `json:"amount"`
	Subtotal    float64       `json:"subtotal"`
	Tax         float64       `json:"tax"`
	ItemCount   int           `json:"item_count"`
	CreatedAt   time.Time     `json:"created_at"`
	Lines       []ReceiptLine `json:"lines,omitempty"`
}

// Checkout prices the browser-local cart at current catalog prices and returns
// the receipt snapshot. Unknown items and non-positive quantities are ignored.
// It returns ErrEmptyCart when no line matches a catalog item.
func (s *ReceiptsService) Checkout(items []models.Item, lines []CartLine) (*Receipt, error) {
	byID := make(map[uuid.UUID]models.Item, len(items))
	for _, item := range items {
		byID[item.ID] = item
	}

	receipt := &Receipt{
		ID:        uuid.New(),
		CreatedAt: time.Now().UTC(),
	}
	var subtotalCents int64
	for _, line := range lines {
		item, ok := byID[line.ItemID]
		if !ok || line.Quantity < 1 {
			continue
		}
		receipt.Lines = append(receipt.Lines, ReceiptLine{
			ItemID:          item.ID,
			Name:            item.Name,
			ImageLink:       item.ImageLink.String,
			Quantity:        line.Quantity,
			PriceAtPurchase: item.Price,
		})
		subtotalCents += priceCents(item.Price) * int64(line.Quantity)
		receipt.ItemCount += line.Quantity
	}
	if len(receipt.Lines) == 0 {
		return nil, ErrEmptyCart
	}

	totalCents := totalCentsWithTax(subtotalCents)
	receipt.Subtotal = float64(subtotalCents) / 100
	receipt.Amount = float64(totalCents) / 100
	receipt.Tax = float64(totalCents-subtotalCents) / 100
	return receipt, nil
}
