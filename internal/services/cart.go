package services

import (
	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/models"
)

const TaxRate = 0.0825 // 8.25%

// CartLine is one line of the browser-local cart.
type CartLine struct {
	ItemID   uuid.UUID `json:"item_id"`
	Quantity int       `json:"quantity"`
}

// CartService prices a guest cart. The cart itself lives in the browser's
// localStorage; this service only turns catalog items plus local quantities
// into the summary the cart templates render.
type CartService struct {
	taxRate float64
}

func NewCartService() *CartService {
	return &CartService{taxRate: TaxRate}
}

// Quote builds the cart summary for lines. Unknown items and non-positive
// quantities are ignored.
func (s *CartService) Quote(items []models.Item, lines []CartLine) *models.CartSummary {
	byID := make(map[uuid.UUID]models.Item, len(items))
	for _, item := range items {
		byID[item.ID] = item
	}

	summary := &models.CartSummary{Items: []models.CartItem{}}
	for _, line := range lines {
		item, ok := byID[line.ItemID]
		if !ok || line.Quantity < 1 {
			continue
		}
		cartItem := models.CartItem{
			ItemID:        item.ID,
			Quantity:      line.Quantity,
			ItemName:      item.Name,
			ItemPrice:     item.Price,
			ItemImageLink: item.ImageLink.String,
			ItemPromo:     item.Promo,
		}
		summary.Items = append(summary.Items, cartItem)
		summary.Subtotal += cartItem.ItemPrice * float64(cartItem.Quantity)
		summary.Count += cartItem.Quantity
	}

	summary.Tax = summary.Subtotal * s.taxRate
	summary.Total = summary.Subtotal + summary.Tax
	return summary
}
