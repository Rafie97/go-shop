package services

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrEmptyCart = errors.New("cart is empty")

type ReceiptsService struct {
	pool    *pgxpool.Pool
	taxRate float64
}

func NewReceiptsService(pool *pgxpool.Pool) *ReceiptsService {
	return &ReceiptsService{
		pool:    pool,
		taxRate: TaxRate,
	}
}

type ReceiptLine struct {
	ItemID          uuid.UUID
	Name            string
	ImageLink       string
	Quantity        int
	PriceAtPurchase float64
}

type Receipt struct {
	ID        uuid.UUID
	Amount    float64 // total paid, including tax
	Subtotal  float64 // sum of PriceAtPurchase * Quantity
	Tax       float64 // Amount - Subtotal
	ItemCount int
	CreatedAt time.Time
	Lines     []ReceiptLine // only filled by Get
}

// Checkout turns the user's cart into a receipt and empties the cart.
// Returns ErrEmptyCart if the cart has no items. The cart rows are locked,
// so a double-submitted checkout can't create two receipts.
func (s *ReceiptsService) Checkout(ctx context.Context, userID uuid.UUID) (*Receipt, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
		SELECT ci.item_id, ci.quantity, i.price, i.name, COALESCE(i.image_link, '')
		FROM cart_items ci
		JOIN items i ON i.id = ci.item_id
		WHERE ci.user_id = $1
		ORDER BY ci.created_at
		FOR UPDATE OF ci
	`, userID)
	if err != nil {
		return nil, err
	}

	var lines []ReceiptLine
	var subtotal float64
	var itemCount int
	for rows.Next() {
		var line ReceiptLine
		if err := rows.Scan(&line.ItemID, &line.Quantity, &line.PriceAtPurchase, &line.Name, &line.ImageLink); err != nil {
			rows.Close()
			return nil, err
		}
		lines = append(lines, line)
		subtotal += line.PriceAtPurchase * float64(line.Quantity)
		itemCount += line.Quantity
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(lines) == 0 {
		return nil, ErrEmptyCart
	}

	amount := math.Round(subtotal*(1+s.taxRate)*100) / 100

	var receipt Receipt
	receipt.Subtotal = subtotal
	receipt.ItemCount = itemCount
	receipt.Amount = amount
	receipt.Tax = amount - subtotal
	receipt.Lines = lines

	err = tx.QueryRow(ctx, `
		INSERT INTO receipts (user_id, amount)
		VALUES ($1, $2)
		RETURNING id, created_at
	`, userID, amount).Scan(&receipt.ID, &receipt.CreatedAt)
	if err != nil {
		return nil, err
	}

	for _, line := range lines {
		_, err = tx.Exec(ctx, `
			INSERT INTO receipt_items (receipt_id, item_id, quantity, price_at_purchase)
			VALUES ($1, $2, $3, $4)
		`, receipt.ID, line.ItemID, line.Quantity, line.PriceAtPurchase)
		if err != nil {
			return nil, err
		}
	}

	if _, err = tx.Exec(ctx, `DELETE FROM cart_items WHERE user_id = $1`, userID); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return &receipt, nil
}

func (s *ReceiptsService) ListForUser(ctx context.Context, userID uuid.UUID) ([]Receipt, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT r.id, r.amount, r.created_at,
		       COALESCE(SUM(ri.quantity), 0),
		       COALESCE(SUM(ri.price_at_purchase * ri.quantity), 0)
		FROM receipts r
		LEFT JOIN receipt_items ri ON ri.receipt_id = r.id
		WHERE r.user_id = $1
		GROUP BY r.id
		ORDER BY r.created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var receipts []Receipt
	for rows.Next() {
		var receipt Receipt
		if err := rows.Scan(&receipt.ID, &receipt.Amount, &receipt.CreatedAt, &receipt.ItemCount, &receipt.Subtotal); err != nil {
			return nil, err
		}
		receipt.Tax = receipt.Amount - receipt.Subtotal
		receipts = append(receipts, receipt)
	}
	return receipts, nil
}

func (s *ReceiptsService) Get(ctx context.Context, userID, receiptID uuid.UUID) (*Receipt, error) {
	var receipt Receipt
	err := s.pool.QueryRow(ctx, `
		SELECT id, amount, created_at
		FROM receipts
		WHERE id = $1 AND user_id = $2
	`, receiptID, userID).Scan(&receipt.ID, &receipt.Amount, &receipt.CreatedAt)
	if err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `
		SELECT ri.item_id, i.name, COALESCE(i.image_link, ''), ri.quantity, ri.price_at_purchase
		FROM receipt_items ri
		JOIN items i ON i.id = ri.item_id
		WHERE ri.receipt_id = $1
		ORDER BY ri.created_at
	`, receiptID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var line ReceiptLine
		if err := rows.Scan(&line.ItemID, &line.Name, &line.ImageLink, &line.Quantity, &line.PriceAtPurchase); err != nil {
			return nil, err
		}
		receipt.Lines = append(receipt.Lines, line)
		receipt.ItemCount += line.Quantity
		receipt.Subtotal += line.PriceAtPurchase * float64(line.Quantity)
	}
	receipt.Tax = receipt.Amount - receipt.Subtotal

	return &receipt, nil
}

// BuyAgain adds every line of the receipt to the user's cart.
func (s *ReceiptsService) BuyAgain(ctx context.Context, userID, receiptID uuid.UUID) error {
	var exists bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM receipts WHERE id = $1 AND user_id = $2)
	`, receiptID, userID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return pgx.ErrNoRows
	}

	_, err := s.pool.Exec(ctx, `
		INSERT INTO cart_items (user_id, item_id, quantity)
		SELECT $1, ri.item_id, ri.quantity
		FROM receipt_items ri
		JOIN items i ON i.id = ri.item_id
		WHERE ri.receipt_id = $2
		ON CONFLICT (user_id, item_id) DO UPDATE SET quantity = cart_items.quantity + EXCLUDED.quantity
	`, userID, receiptID)
	return err
}

// HasPurchased reports whether the user has a receipt containing itemID.
func (s *ReceiptsService) HasPurchased(ctx context.Context, userID, itemID uuid.UUID) (bool, error) {
	var purchased bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM receipt_items ri
			JOIN receipts r ON r.id = ri.receipt_id
			WHERE r.user_id = $1 AND ri.item_id = $2
		)
	`, userID, itemID).Scan(&purchased)
	return purchased, err
}
