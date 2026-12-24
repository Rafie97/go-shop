package services

import (
	"context"
	"encoding/hex"
	"errors"
	"math"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/price"
)

// CreateInvoice returns a pending invoice for an open order. It reuses the
// order's pending invoice while it is under 5 minutes old, allows at most 5
// invoices per order, and at most 200 unpaid invoices under 5 minutes old in
// the whole shop. Wallet calls happen outside the locking transaction; the
// limits are re-checked and the payment inserted under an advisory lock.
func (s *PaymentsService) CreateInvoice(ctx context.Context, orderID uuid.UUID, address string) (*Payment, error) {
	now := s.now()
	order, err := loadOrder(ctx, s.pool, `id = $1`, orderID)
	if err != nil {
		return nil, err
	}
	if err := payableOrder(order, now); err != nil {
		return nil, err
	}
	if existing, err := s.reusablePayment(ctx, orderID, now); err == nil {
		return existing, nil
	} else if !errors.Is(err, ErrPaymentNotFound) {
		return nil, err
	}
	var existingForOrder int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM payments WHERE order_id = $1`, orderID).Scan(&existingForOrder); err != nil {
		return nil, err
	}
	if existingForOrder >= MaxInvoicesPerOrder {
		return nil, ErrInvoiceLimitPerOrder
	}
	var unpaidNow int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM payments WHERE status = 'pending' AND created_at > $1`,
		now.Add(-InvoiceReuseWindow)).Scan(&unpaidNow); err != nil {
		return nil, err
	}
	if unpaidNow >= MaxUnpaidInvoices {
		return nil, ErrTooManyOpenInvoices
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
	invoice, err := s.Wallet.RequestInvoice(ctx, address, amountSat)
	if err != nil {
		return nil, err
	}
	hashHex := hex.EncodeToString(invoice.Invoice.PaymentHash[:])

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-payments'))`); err != nil {
		return nil, err
	}
	// Another request may have created one while we talked to the wallet.
	order, err = loadOrder(ctx, tx, `id = $1`, orderID)
	if err != nil {
		return nil, err
	}
	if err := payableOrder(order, now); err != nil {
		return nil, err
	}
	reused, err := scanPayment(tx.QueryRow(ctx,
		`SELECT `+paymentColumns+` FROM payments
		 WHERE order_id = $1 AND status = 'pending' AND created_at > $2 AND expires_at > $2
		 ORDER BY created_at DESC LIMIT 1`, orderID, now.Add(-InvoiceReuseWindow)))
	if err == nil {
		return reused, nil
	}
	if !errors.Is(err, ErrPaymentNotFound) {
		return nil, err
	}
	var forOrder int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM payments WHERE order_id = $1`, orderID).Scan(&forOrder); err != nil {
		return nil, err
	}
	if forOrder >= MaxInvoicesPerOrder {
		return nil, ErrInvoiceLimitPerOrder
	}
	var unpaid int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM payments WHERE status = 'pending' AND created_at > $1`,
		now.Add(-InvoiceReuseWindow)).Scan(&unpaid); err != nil {
		return nil, err
	}
	if unpaid >= MaxUnpaidInvoices {
		return nil, ErrTooManyOpenInvoices
	}

	payment := &Payment{
		ID: uuid.New(), OrderID: &orderID, Address: address, PaymentHash: hashHex,
		Invoice: invoice.PR, VerifyURL: invoice.VerifyURL, AmountSat: amountSat,
		USDPerBTC: perBTC, Status: PaymentPending, ExpiresAt: invoice.Invoice.ExpiresAt(), CreatedAt: now,
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO payments (id, order_id, address, payment_hash, invoice, verify_url,
			amount_sat, usd_per_btc, status, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		payment.ID, payment.OrderID, payment.Address, payment.PaymentHash, payment.Invoice,
		payment.VerifyURL, payment.AmountSat, payment.USDPerBTC, payment.Status,
		payment.ExpiresAt, payment.CreatedAt); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return payment, nil
}

// CreateTestInvoice makes the owner's 1000-sat test payment (no order).
func (s *PaymentsService) CreateTestInvoice(ctx context.Context, address string) (*Payment, error) {
	now := s.now()
	var unpaid int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM payments WHERE status = 'pending' AND created_at > $1`,
		now.Add(-InvoiceReuseWindow)).Scan(&unpaid); err != nil {
		return nil, err
	}
	if unpaid >= MaxUnpaidInvoices {
		return nil, ErrTooManyOpenInvoices
	}
	invoice, err := s.Wallet.RequestInvoice(ctx, address, OwnerTestAmountSat)
	if err != nil {
		return nil, err
	}
	hashHex := hex.EncodeToString(invoice.Invoice.PaymentHash[:])

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-payments'))`); err != nil {
		return nil, err
	}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM payments WHERE status = 'pending' AND created_at > $1`,
		now.Add(-InvoiceReuseWindow)).Scan(&unpaid); err != nil {
		return nil, err
	}
	if unpaid >= MaxUnpaidInvoices {
		return nil, ErrTooManyOpenInvoices
	}
	payment := &Payment{
		ID: uuid.New(), Address: address, PaymentHash: hashHex, Invoice: invoice.PR,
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
