package services

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/lightning"
	"github.com/rafa/go-shop/internal/price"
)

const (
	PaymentPending = "pending"
	PaymentPaid    = "paid"
	PaymentExpired = "expired"

	InvoiceReuseWindow    = 5 * time.Minute
	MaxInvoicesPerOrder   = 5
	MaxUnpaidInvoices     = 200
	MaxOrderAgeForInvoice = 24 * time.Hour

	OwnerTestAmountSat = 1000
)

var (
	ErrPaymentNotFound      = errors.New("payment not found")
	ErrOrderNotPayable      = errors.New("order cannot be paid")
	ErrInvoiceLimitPerOrder = errors.New("too many invoices for this order")
	ErrTooManyOpenInvoices  = errors.New("too many unpaid invoices")
)

// Payment is one Lightning invoice. OrderID is nil for the owner's test.
type Payment struct {
	ID          uuid.UUID  `json:"id"`
	OrderID     *uuid.UUID `json:"order_id,omitempty"`
	Address     string     `json:"address"`
	PaymentHash string     `json:"payment_hash"`
	Invoice     string     `json:"invoice"`
	VerifyURL   string     `json:"verify_url"`
	AmountSat   int64      `json:"amount_sat"`
	USDPerBTC   float64    `json:"usd_per_btc"`
	Status      string     `json:"status"`
	ExpiresAt   time.Time  `json:"expires_at"`
	PaidAt      *time.Time `json:"paid_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

// PaymentsService creates and checks invoice payments. Wallet and Prices can
// be replaced in tests; Now is the clock.
type PaymentsService struct {
	pool     *pgxpool.Pool
	Wallet   *lightning.Client
	Prices   *price.Service
	Now      func() time.Time
	PollFast time.Duration
	PollSlow time.Duration
}

func NewPaymentsService(pool *pgxpool.Pool, wallet *lightning.Client, prices *price.Service) *PaymentsService {
	return &PaymentsService{pool: pool, Wallet: wallet, Prices: prices, Now: time.Now}
}

func (s *PaymentsService) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

const paymentColumns = `id, order_id, address, payment_hash, invoice, verify_url, amount_sat,
	usd_per_btc, status, expires_at, paid_at, created_at`

func scanPayment(row pgx.Row) (*Payment, error) {
	var p Payment
	if err := row.Scan(&p.ID, &p.OrderID, &p.Address, &p.PaymentHash, &p.Invoice, &p.VerifyURL,
		&p.AmountSat, &p.USDPerBTC, &p.Status, &p.ExpiresAt, &p.PaidAt, &p.CreatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPaymentNotFound
		}
		return nil, err
	}
	return &p, nil
}

func payableOrder(o *Order, now time.Time) error {
	if o.PaidAt != nil || o.Status != OrderOpen {
		return ErrOrderNotPayable
	}
	if o.CreatedAt.Before(now.Add(-MaxOrderAgeForInvoice)) {
		return ErrOrderNotPayable
	}
	return nil
}

func (s *PaymentsService) reusablePayment(ctx context.Context, orderID uuid.UUID, now time.Time) (*Payment, error) {
	return scanPayment(s.pool.QueryRow(ctx,
		`SELECT `+paymentColumns+` FROM payments
		 WHERE order_id = $1 AND status = 'pending' AND created_at > $2 AND expires_at > $2
		 ORDER BY created_at DESC LIMIT 1`, orderID, now.Add(-InvoiceReuseWindow)))
}

func (s *PaymentsService) GetPayment(ctx context.Context, id uuid.UUID) (*Payment, error) {
	return scanPayment(s.pool.QueryRow(ctx, `SELECT `+paymentColumns+` FROM payments WHERE id = $1`, id))
}

// TestInvoices returns the owner's test invoices (no order) for an address,
// newest first.
func (s *PaymentsService) TestInvoices(ctx context.Context, address string) ([]Payment, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+paymentColumns+` FROM payments
		 WHERE order_id IS NULL AND address = $1 ORDER BY created_at DESC LIMIT 10`, address)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Payment
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// PaymentsForOrder returns every invoice made for an order, oldest first.
func (s *PaymentsService) PaymentsForOrder(ctx context.Context, orderID uuid.UUID) ([]Payment, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+paymentColumns+` FROM payments WHERE order_id = $1 ORDER BY created_at`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Payment
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}
