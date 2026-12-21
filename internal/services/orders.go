package services

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Order states. An order is created open; staff close it once as done or
// cancelled.
const (
	OrderOpen      = "open"
	OrderDone      = "done"
	OrderCancelled = "cancelled"
)

// Caps on open orders. Only orders from the last OpenOrderWindow count, so
// orders staff forgot to close cannot block checkout forever.
const (
	MaxOpenOrdersPerGuest = 5
	MaxOpenOrders         = 500
	OpenOrderWindow       = 24 * time.Hour

	OrdersPageSize = 25
)

var (
	ErrTooManyGuestOrders = errors.New("too many open orders for this guest")
	ErrTooManyOrders      = errors.New("too many open orders")
	ErrOrderClosed        = errors.New("order is already closed")
)

// OrdersService stores guest orders. Names and prices are copied into the
// order, so later catalog changes never alter it.
type OrdersService struct {
	pool *pgxpool.Pool
}

func NewOrdersService(pool *pgxpool.Pool) *OrdersService {
	return &OrdersService{pool: pool}
}

// Order is a stored order as staff see it. Receipt.Lines is only filled by Get.
type Order struct {
	Receipt
	GuestID  string
	Status   string
	ClosedAt *time.Time
	PaidAt   *time.Time
	Overpaid bool
	PaidSat  int64
}

const orderColumns = `id, order_number, COALESCE(guest_id, ''), status, subtotal, tax, total, item_count, created_at, closed_at, paid_at, overpaid, paid_sat`

func scanOrder(row pgx.Row) (*Order, error) {
	var o Order
	if err := row.Scan(&o.ID, &o.OrderNumber, &o.GuestID, &o.Status, &o.Subtotal, &o.Tax, &o.Amount, &o.ItemCount, &o.CreatedAt, &o.ClosedAt, &o.PaidAt, &o.Overpaid, &o.PaidSat); err != nil {
		return nil, err
	}
	return &o, nil
}

// querier is satisfied by both the pool and a transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func loadOrder(ctx context.Context, q querier, where string, arg any) (*Order, error) {
	order, err := scanOrder(q.QueryRow(ctx, `SELECT `+orderColumns+` FROM orders WHERE `+where, arg))
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `
		SELECT item_id, name, image_link, quantity, unit_price
		FROM order_items WHERE order_id = $1 ORDER BY position
	`, order.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var line ReceiptLine
		if err := rows.Scan(&line.ItemID, &line.Name, &line.ImageLink, &line.Quantity, &line.PriceAtPurchase); err != nil {
			return nil, err
		}
		order.Lines = append(order.Lines, line)
	}
	return order, rows.Err()
}

// Get returns one order with its lines, or pgx.ErrNoRows.
func (s *OrdersService) Get(ctx context.Context, id uuid.UUID) (*Order, error) {
	return loadOrder(ctx, s.pool, `id = $1`, id)
}

// FindByCheckoutKey returns the receipt already stored for a checkout key, or
// pgx.ErrNoRows. The key is a random UUID made by the browser per checkout.
func (s *OrdersService) FindByCheckoutKey(ctx context.Context, key uuid.UUID) (*Receipt, error) {
	order, err := loadOrder(ctx, s.pool, `checkout_key = $1`, key)
	if err != nil {
		return nil, err
	}
	return &order.Receipt, nil
}

// Place stores receipt as an open order and returns it with its order number.
// A repeated checkout key returns the order already stored, so a double tap or
// a retry creates only one. guestID may be empty (no guest cookie); such
// requests are held back by the per-IP rate limit and the overall cap.
func (s *OrdersService) Place(ctx context.Context, guestID string, key uuid.UUID, receipt *Receipt) (*Receipt, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-orders'))`); err != nil {
		return nil, err
	}

	existing, err := loadOrder(ctx, tx, `checkout_key = $1`, key)
	if err == nil {
		return &existing.Receipt, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	var open, openForGuest int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*), COUNT(*) FILTER (WHERE guest_id = $1)
		FROM orders WHERE status = 'open' AND created_at > $2
	`, guestID, time.Now().Add(-OpenOrderWindow)).Scan(&open, &openForGuest); err != nil {
		return nil, err
	}
	if openForGuest >= MaxOpenOrdersPerGuest {
		return nil, ErrTooManyGuestOrders
	}
	if open >= MaxOpenOrders {
		return nil, ErrTooManyOrders
	}

	placed := *receipt
	if err := tx.QueryRow(ctx, `
		INSERT INTO orders (id, checkout_key, guest_id, subtotal, tax, total, item_count, created_at)
		VALUES ($1, $2, NULLIF($3, ''), $4, $5, $6, $7, $8)
		RETURNING order_number
	`, placed.ID, key, guestID, placed.Subtotal, placed.Tax, placed.Amount, placed.ItemCount, placed.CreatedAt).Scan(&placed.OrderNumber); err != nil {
		return nil, err
	}

	rows := make([][]any, len(placed.Lines))
	for i, line := range placed.Lines {
		rows[i] = []any{placed.ID, i, line.ItemID, line.Name, line.ImageLink, line.Quantity, line.PriceAtPurchase}
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"order_items"},
		[]string{"order_id", "position", "item_id", "name", "image_link", "quantity", "unit_price"},
		pgx.CopyFromRows(rows)); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &placed, nil
}

// ListPage returns one page of orders, newest first and without lines, plus
// the total number of orders.
func (s *OrdersService) ListPage(ctx context.Context, limit, offset int) ([]Order, int, error) {
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM orders`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+orderColumns+` FROM orders
		ORDER BY order_number DESC LIMIT $1 OFFSET $2
	`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var orders []Order
	for rows.Next() {
		order, err := scanOrder(rows)
		if err != nil {
			return nil, 0, err
		}
		orders = append(orders, *order)
	}
	return orders, total, rows.Err()
}

// Close marks an open order done or cancelled. It returns ErrOrderClosed when
// someone already closed it and pgx.ErrNoRows when it does not exist.
func (s *OrdersService) Close(ctx context.Context, id uuid.UUID, status string) error {
	if status != OrderDone && status != OrderCancelled {
		return errors.New("invalid order status")
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE orders SET status = $2, closed_at = NOW() WHERE id = $1 AND status = 'open'
	`, id, status)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT TRUE FROM orders WHERE id = $1`, id).Scan(&exists); err != nil {
		return err
	}
	return ErrOrderClosed
}
