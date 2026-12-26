package services

import (
	"context"
	"encoding/hex"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/rafa/go-shop/internal/price"
)

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

func sameAddressVersion(a, b *BitcoinSettings) bool {
	return a.Address == b.Address && sameTime(a.AddressAt, b.AddressAt)
}

// invoiceGate checks the current bitcoin settings and order inside one locked
// transaction. It returns a reusable pending invoice from the verified
// address, or nil when a new invoice may be made. The caller holds the
// transaction open to insert a payment or commits it to return a reused one.
func (s *PaymentsService) invoiceGate(ctx context.Context, tx pgx.Tx, orderID uuid.UUID, now time.Time) (*Order, *BitcoinSettings, *Payment, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-payments'))`); err != nil {
		return nil, nil, nil, err
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-bitcoin'))`); err != nil {
		return nil, nil, nil, err
	}
	settings, err := readBitcoinRows(ctx, tx)
	if err != nil {
		return nil, nil, nil, err
	}
	if !settings.Ready() {
		return nil, nil, nil, ErrBitcoinNotReady
	}
	order, err := loadOrder(ctx, tx, `id = $1`, orderID)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := payableOrder(order, now); err != nil {
		return nil, nil, nil, err
	}
	reused, err := scanPayment(tx.QueryRow(ctx,
		`SELECT `+paymentColumns+` FROM payments
		 WHERE order_id = $1 AND status = 'pending' AND address = $2
		   AND created_at >= $3 AND created_at > $4 AND expires_at > $5
		 ORDER BY created_at DESC LIMIT 1`,
		orderID, settings.Address, *settings.AddressAt, now.Add(-InvoiceReuseWindow), now))
	if err == nil {
		return order, settings, reused, nil
	}
	if !errors.Is(err, ErrPaymentNotFound) {
		return nil, nil, nil, err
	}
	var existingForOrder int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM payments WHERE order_id = $1`, orderID).Scan(&existingForOrder); err != nil {
		return nil, nil, nil, err
	}
	if existingForOrder >= MaxInvoicesPerOrder {
		return nil, nil, nil, ErrInvoiceLimitPerOrder
	}
	var unpaidNow int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM payments WHERE status = 'pending' AND created_at > $1`,
		now.Add(-InvoiceReuseWindow)).Scan(&unpaidNow); err != nil {
		return nil, nil, nil, err
	}
	if unpaidNow >= MaxUnpaidInvoices {
		return nil, nil, nil, ErrTooManyOpenInvoices
	}
	return order, settings, nil, nil
}

// CreateInvoice returns a pending invoice for an open order. It reuses the
// order's pending invoice from the same verified address while it is under 5
// minutes old and unexpired, allows at most 5 invoices per order, and at most
// 200 unpaid invoices under 5 minutes old in the whole shop. Wallet calls
// happen outside the locking transaction; the settings, order and limits are
// checked again before the payment is inserted.
func (s *PaymentsService) CreateInvoice(ctx context.Context, orderID uuid.UUID) (*Payment, error) {
	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	order, settings, reused, err := s.invoiceGate(ctx, tx, orderID, now)
	if err != nil {
		return nil, err
	}
	if reused != nil {
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
		return reused, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	if err := s.reconcilePrevious(ctx, orderID); err != nil {
		return nil, err
	}

	perBTC, err := s.Prices.USDPerBTC(ctx)
	if err != nil {
		return nil, err
	}
	amountSat, err := price.SatsForCents(int64(math.Round(order.Amount*100)), perBTC)
	if err != nil {
		return nil, err
	}
	if amountSat <= 0 {
		return nil, ErrOrderNotPayable
	}
	invoice, err := s.Wallet.RequestInvoice(ctx, settings.Address, amountSat)
	if err != nil {
		return nil, err
	}
	hashHex := hex.EncodeToString(invoice.Invoice.PaymentHash[:])

	tx2, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx2.Rollback(ctx)
	freshNow := s.now()
	order, settingsNow, reused, err := s.invoiceGate(ctx, tx2, orderID, freshNow)
	if err != nil {
		return nil, err
	}
	if !sameAddressVersion(settings, settingsNow) {
		return nil, ErrBitcoinNotReady
	}
	if reused != nil {
		if err := tx2.Commit(ctx); err != nil {
			return nil, err
		}
		return reused, nil
	}
	payment := &Payment{
		ID: uuid.New(), OrderID: &order.ID, Address: settingsNow.Address, PaymentHash: hashHex,
		Invoice: invoice.PR, VerifyURL: invoice.VerifyURL, AmountSat: amountSat,
		USDPerBTC: perBTC, Status: PaymentPending, ExpiresAt: invoice.Invoice.ExpiresAt(), CreatedAt: freshNow,
	}
	if _, err := tx2.Exec(ctx, `
		INSERT INTO payments (id, order_id, address, payment_hash, invoice, verify_url,
			amount_sat, usd_per_btc, status, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		payment.ID, payment.OrderID, payment.Address, payment.PaymentHash, payment.Invoice,
		payment.VerifyURL, payment.AmountSat, payment.USDPerBTC, payment.Status,
		payment.ExpiresAt, payment.CreatedAt); err != nil {
		return nil, err
	}
	if err := tx2.Commit(ctx); err != nil {
		return nil, err
	}
	return payment, nil
}

// CreateTestInvoice makes the owner's 1000-sat test payment (no order).
func (s *PaymentsService) CreateTestInvoice(ctx context.Context, actorID uuid.UUID) (*Payment, error) {
	settings, err := readBitcoinRows(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	if settings.Address == "" || settings.AddressAt == nil {
		return nil, ErrBitcoinAddress
	}
	invoice, err := s.Wallet.RequestInvoice(ctx, settings.Address, OwnerTestAmountSat)
	if err != nil {
		return nil, err
	}
	hashHex := hex.EncodeToString(invoice.Invoice.PaymentHash[:])

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-staff'))`); err != nil {
		return nil, err
	}
	if _, err := requireOwnerTx(ctx, tx, actorID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-payments'))`); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-bitcoin'))`); err != nil {
		return nil, err
	}
	current, err := readBitcoinRows(ctx, tx)
	if err != nil {
		return nil, err
	}
	if !sameAddressVersion(settings, current) {
		return nil, ErrBitcoinAddress
	}
	now := s.now()
	var unpaid int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM payments WHERE status = 'pending' AND created_at > $1`,
		now.Add(-InvoiceReuseWindow)).Scan(&unpaid); err != nil {
		return nil, err
	}
	if unpaid >= MaxUnpaidInvoices {
		return nil, ErrTooManyOpenInvoices
	}
	payment := &Payment{
		ID: uuid.New(), Address: current.Address, PaymentHash: hashHex, Invoice: invoice.PR,
		VerifyURL: invoice.VerifyURL, AmountSat: OwnerTestAmountSat,
		Status: PaymentPending, ExpiresAt: invoice.Invoice.ExpiresAt(), CreatedAt: now,
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO payments (id, address, payment_hash, invoice, verify_url,
			amount_sat, usd_per_btc, status, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, 0, $7, $8, $9)`,
		payment.ID, payment.Address, payment.PaymentHash, payment.Invoice, payment.VerifyURL,
		payment.AmountSat, payment.Status, payment.ExpiresAt, payment.CreatedAt); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return payment, nil
}
