package services

import (
	"math"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/models"
)

// TaxRate is the sales tax as a fraction (8.25%).
const TaxRate = 0.0825

// TaxRateBasisPoints is TaxRate in hundredths of a percent. Whole-cent
// calculations use it so float error never loses a cent.
const TaxRateBasisPoints = 825

// totalCentsWithTax adds the sales tax to a whole-cent subtotal, rounding
// half up to the nearest cent.
func totalCentsWithTax(subtotalCents int64) int64 {
	return (subtotalCents*(10000+TaxRateBasisPoints) + 5000) / 10000
}

// priceCents turns a dollar price (stored with two decimals) into cents.
func priceCents(price float64) int64 {
	return int64(math.Round(price * 100))
}

// CartLine is one line of the browser-local cart.
type CartLine struct {
	ItemID   uuid.UUID `json:"item_id"`
	Quantity int       `json:"quantity"`
}

// CartService prices a guest cart. The cart itself lives in the browser's
// localStorage; this service only turns catalog items plus local quantities
// into the summary the cart templates render.
type CartService struct{}

func NewCartService() *CartService {
	return &CartService{}
}

// Quote builds the cart summary for lines. Unknown items and non-positive
// quantities are ignored. Totals are worked out in whole cents so the cart
// shows the same amount the receipt will charge.
func (s *CartService) Quote(items []models.Item, lines []CartLine) *models.CartSummary {
	byID := make(map[uuid.UUID]models.Item, len(items))
	for _, item := range items {
		byID[item.ID] = item
	}

	summary := &models.CartSummary{Items: []models.CartItem{}}
	var subtotalCents int64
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
		subtotalCents += priceCents(cartItem.ItemPrice) * int64(cartItem.Quantity)
		summary.Count += cartItem.Quantity
	}

	totalCents := totalCentsWithTax(subtotalCents)
	summary.Subtotal = float64(subtotalCents) / 100
	summary.Tax = float64(totalCents-subtotalCents) / 100
	summary.Total = float64(totalCents) / 100
	return summary
}
