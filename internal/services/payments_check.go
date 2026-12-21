package services

import (
	"context"
	"encoding/hex"
	"errors"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// CheckPayment asks the wallet about one payment that is not paid yet. It
// marks the payment and its order paid in one transaction, so repeated or
// simultaneous checks count a payment once. A second paid invoice for the same
// order sets orders.overpaid. When an invoice expired unpaid the payment is
// marked expired, but the wallet keeps being asked until 24 hours after
// creation: a payment the wallet reports late still counts from an expired
// invoice.
func (s *PaymentsService) CheckPayment(ctx context.Context, id uuid.UUID) (*Payment, error) {
	payment, err := s.GetPayment(ctx, id)
	if err != nil {
		return nil, err
	}
	if payment.Status == PaymentPaid {
		return payment, nil
	}
	raw, err := hex.DecodeString(payment.PaymentHash)
	if err != nil || len(raw) != 32 {
		return nil, errors.New("stored payment hash is invalid")
	}
	var hash [32]byte
	copy(hash[:], raw)
	now := s.now()
	// Record the attempt before asking the wallet, so a wallet error still
	// counts as a check and the backoff schedule holds.
	if _, err := s.pool.Exec(ctx,
		`UPDATE payments SET checked_at = $2 WHERE id = $1 AND status <> 'paid'`, id, now); err != nil {
		return nil, err
	}
	paid, err := s.Wallet.CheckPayment(ctx, payment.VerifyURL, hash)
	if err != nil {
		return nil, err
	}
	if !paid {
		if !now.Before(payment.ExpiresAt) && payment.Status == PaymentPending {
			if _, err := s.pool.Exec(ctx,
				`UPDATE payments SET status = 'expired' WHERE id = $1 AND status = 'pending'`, id); err != nil {
				return nil, err
			}
			return s.GetPayment(ctx, id)
		}
		return payment, nil
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var status string
	err = tx.QueryRow(ctx, `SELECT status FROM payments WHERE id = $1 FOR UPDATE`, id).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrPaymentNotFound
	}
	if err != nil {
		return nil, err
	}
	if status == PaymentPaid {
		// Another check recorded it first.
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
		return s.GetPayment(ctx, id)
	}
	if _, err := tx.Exec(ctx,
		`UPDATE payments SET status = 'paid', paid_at = $2 WHERE id = $1`, id, now); err != nil {
		return nil, err
	}
	if payment.OrderID != nil {
		// The first paid invoice sets paid_at; a second distinct one marks
		// the order overpaid and keeps the first paid_at. paid_sat is the sum
		// of every paid invoice for the order.
		if _, err := tx.Exec(ctx, `
			UPDATE orders
			SET paid_at = COALESCE(paid_at, $2),
			    overpaid = CASE WHEN paid_at IS NULL THEN overpaid ELSE TRUE END,
			    paid_sat = paid_sat + $3
			WHERE id = $1`, *payment.OrderID, now, payment.AmountSat); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.GetPayment(ctx, id)
}

const (
	PollFastEvery = 3 * time.Second
	PollSlowEvery = time.Minute
	PollWarmEvery = 10 * time.Minute
	PollColdEvery = time.Hour
	PollWarmAge   = time.Hour
	PollMaxAge    = 24 * time.Hour
)

// CheckDue checks payments that are not paid yet, expired ones included, so a
// late proof from the wallet is never lost. old=false checks invoices under 5
// minutes old every few seconds. old=true checks the rest up to 24 hours old
// only when checked_at is old enough: every 10 minutes until the invoice is an
// hour old, then once an hour.
func (s *PaymentsService) CheckDue(ctx context.Context, old bool) error {
	now := s.now()
	var (
		rows pgx.Rows
		err  error
	)
	if old {
		rows, err = s.pool.Query(ctx, `
			SELECT id FROM payments
			WHERE status IN ('pending', 'expired') AND created_at <= $1 AND created_at > $2
			  AND (checked_at IS NULL
			       OR (created_at > $3 AND checked_at <= $4)
			       OR (created_at <= $3 AND checked_at <= $5))
			ORDER BY created_at`,
			now.Add(-InvoiceReuseWindow), now.Add(-PollMaxAge),
			now.Add(-PollWarmAge), now.Add(-PollWarmEvery), now.Add(-PollColdEvery))
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT id FROM payments
			WHERE status IN ('pending', 'expired') AND created_at > $1
			ORDER BY created_at`, now.Add(-InvoiceReuseWindow))
	}
	if err != nil {
		return err
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	var firstErr error
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		if _, err := s.CheckPayment(ctx, id); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// StartPoller checks pending payments until ctx is done: new invoices every
// few seconds for 5 minutes, older ones every 10 minutes until an hour old and
// once an hour after that, for 24 hours at most. The slow pass runs every
// minute and only asks the wallet about invoices that are due. It checks once
// at startup so payments made before a restart are still recorded.
func (s *PaymentsService) StartPoller(ctx context.Context) {
	fast, slow := s.PollFast, s.PollSlow
	if fast <= 0 {
		fast = PollFastEvery
	}
	if slow <= 0 {
		slow = PollSlowEvery
	}
	logErr := func(err error) {
		if err != nil && ctx.Err() == nil {
			log.Printf("payments: polling: %v", err)
		}
	}
	logErr(s.CheckDue(ctx, false))
	logErr(s.CheckDue(ctx, true))

	fastTick := time.NewTicker(fast)
	slowTick := time.NewTicker(slow)
	defer fastTick.Stop()
	defer slowTick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-fastTick.C:
			logErr(s.CheckDue(ctx, false))
		case <-slowTick.C:
			logErr(s.CheckDue(ctx, true))
		}
	}
}
