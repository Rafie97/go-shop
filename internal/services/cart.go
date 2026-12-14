package services

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/models"
)

const TaxRate = 0.0825 // 8.25%

type CartService struct {
	pool    *pgxpool.Pool
	taxRate float64
}

func NewCartService(pool *pgxpool.Pool) *CartService {
	return &CartService{
		pool:    pool,
		taxRate: TaxRate,
	}
}

func (s *CartService) GetCart(ctx context.Context, userID uuid.UUID) (*models.CartSummary, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT ci.id, ci.user_id, ci.item_id, ci.quantity, ci.created_at,
		       i.name, i.price, COALESCE(i.image_link, ''), i.promo
		FROM cart_items ci
		JOIN items i ON ci.item_id = i.id
		WHERE ci.user_id = $1
		ORDER BY ci.created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []models.CartItem
	var subtotal float64

	for rows.Next() {
		var item models.CartItem
		err := rows.Scan(
			&item.ID, &item.UserID, &item.ItemID, &item.Quantity, &item.CreatedAt,
			&item.ItemName, &item.ItemPrice, &item.ItemImageLink, &item.ItemPromo,
		)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
		subtotal += item.ItemPrice * float64(item.Quantity)
	}

	tax := subtotal * s.taxRate
	total := subtotal + tax

	var count int
	for _, item := range items {
		count += item.Quantity
	}

	return &models.CartSummary{
		Items:    items,
		Subtotal: subtotal,
		Tax:      tax,
		Total:    total,
		Count:    count,
	}, nil
}

func (s *CartService) AddToCart(ctx context.Context, userID, itemID uuid.UUID, quantity int) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO cart_items (user_id, item_id, quantity)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id, item_id)
		DO UPDATE SET quantity = cart_items.quantity + EXCLUDED.quantity
	`, userID, itemID, quantity)
	return err
}

func (s *CartService) UpdateQuantity(ctx context.Context, userID, itemID uuid.UUID, quantity int) error {
	if quantity <= 0 {
		return s.RemoveFromCart(ctx, userID, itemID)
	}

	_, err := s.pool.Exec(ctx, `
		UPDATE cart_items SET quantity = $3 WHERE user_id = $1 AND item_id = $2
	`, userID, itemID, quantity)
	return err
}

func (s *CartService) RemoveFromCart(ctx context.Context, userID, itemID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM cart_items WHERE user_id = $1 AND item_id = $2`, userID, itemID)
	return err
}

func (s *CartService) ClearCart(ctx context.Context, userID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM cart_items WHERE user_id = $1`, userID)
	return err
}

func (s *CartService) GetCartItem(ctx context.Context, userID, itemID uuid.UUID) (*models.CartItem, error) {
	var item models.CartItem
	err := s.pool.QueryRow(ctx, `
		SELECT ci.id, ci.user_id, ci.item_id, ci.quantity, ci.created_at,
		       i.name, i.price, COALESCE(i.image_link, ''), i.promo
		FROM cart_items ci
		JOIN items i ON ci.item_id = i.id
		WHERE ci.user_id = $1 AND ci.item_id = $2
	`, userID, itemID).Scan(
		&item.ID, &item.UserID, &item.ItemID, &item.Quantity, &item.CreatedAt,
		&item.ItemName, &item.ItemPrice, &item.ItemImageLink, &item.ItemPromo,
	)
	if err != nil {
		return nil, err
	}
	return &item, nil
}
