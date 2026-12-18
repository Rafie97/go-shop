package services

import (
	"errors"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/models"
)

var ErrEmptyCart = errors.New("cart is empty")

// ReceiptsService builds receipt snapshots for guest checkouts. Nothing is
// stored server-side: the browser keeps the receipt in localStorage.
type ReceiptsService struct {
	taxRate float64
}

func NewReceiptsService() *ReceiptsService {
	return &ReceiptsService{taxRate: TaxRate}
}

type ReceiptLine struct {
	ItemID          uuid.UUID `json:"item_id"`
	Name            string    `json:"name"`
	ImageLink       string    `json:"image_link"`
	Quantity        int       `json:"quantity"`
	PriceAtPurchase float64   `json:"price_at_purchase"`
}

type Receipt struct {
	ID        uuid.UUID     `json:"id"`
	Amount    float64       `json:"amount"`
	Subtotal  float64       `json:"subtotal"`
	Tax       float64       `json:"tax"`
	ItemCount int           `json:"item_count"`
	CreatedAt time.Time     `json:"created_at"`
	Lines     []ReceiptLine `json:"lines,omitempty"`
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
		receipt.Subtotal += item.Price * float64(line.Quantity)
		receipt.ItemCount += line.Quantity
	}
	if len(receipt.Lines) == 0 {
		return nil, ErrEmptyCart
	}

	receipt.Amount = math.Round(receipt.Subtotal*(1+s.taxRate)*100) / 100
	receipt.Tax = receipt.Amount - receipt.Subtotal
	return receipt, nil
}
