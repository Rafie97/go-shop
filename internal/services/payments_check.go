package services

import (
	"context"
	"encoding/hex"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	PollFastEvery  = 3 * time.Second
	PollSlowEvery  = time.Minute
	PollWarmEvery  = 10 * time.Minute
	PollColdEvery  = time.Hour
	PollFinalEvery = 6 * time.Hour
	PollWarmAge    = time.Hour
	PollMaxAge     = 24 * time.Hour
	PollGiveUpAge  = 30 * 24 * time.Hour
	PollFastAge    = InvoiceReuseWindow + 2*time.Minute

	fastCheckWorkers = 16
	slowCheckWorkers = 4
)

type paymentCheck struct {
	done           chan struct{}
	payment        *Payment
	err            error
	leaderCtxEnded bool
}

// CheckPayment asks the wallet about one payment that is not paid yet. It
// marks the payment and its order paid in one transaction, so repeated or
// simultaneous checks count a payment once. Simultaneous checks of the same
// payment in this process share one wallet call. A late proof from the wallet
// still counts from an expired invoice until the final check stops.
func (s *PaymentsService) CheckPayment(ctx context.Context, id uuid.UUID) (*Payment, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s.checkMu.Lock()
		if s.checks == nil {
			s.checks = make(map[uuid.UUID]*paymentCheck)
		}
		if c, ok := s.checks[id]; ok {
			s.checkMu.Unlock()
			select {
			case <-c.done:
				if !c.leaderCtxEnded {
					return c.payment, c.err
				}
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		c := &paymentCheck{done: make(chan struct{})}
		s.checks[id] = c
		s.checkMu.Unlock()

		payment, err := s.checkPaymentOnce(ctx, id)
		leaderCtxEnded := ctx.Err() != nil
		c.payment = payment
		c.err = err
		c.leaderCtxEnded = leaderCtxEnded
		s.checkMu.Lock()
		delete(s.checks, id)
		close(c.done)
		s.checkMu.Unlock()
		return payment, err
	}
}

func (s *PaymentsService) checkPaymentOnce(ctx context.Context, id uuid.UUID) (*Payment, error) {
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
		expired := !now.Before(payment.ExpiresAt)
		if expired && !now.Before(payment.CreatedAt.Add(PollMaxAge)) {
			if _, err := s.pool.Exec(ctx, `
				UPDATE payments
				SET status = CASE WHEN status = 'pending' THEN 'expired' ELSE status END,
				    final_checked_at = $2
				WHERE id = $1 AND status <> 'paid'`, id, now); err != nil {
				return nil, err
			}
			return s.GetPayment(ctx, id)
		}
		if expired && payment.Status == PaymentPending {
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

func (s *PaymentsService) dueIDs(ctx context.Context, old bool) ([]uuid.UUID, error) {
	now := s.now()
	var (
		rows pgx.Rows
		err  error
	)
	if old {
		rows, err = s.pool.Query(ctx, `
			SELECT id FROM payments
			WHERE status IN ('pending', 'expired')
			  AND created_at <= $1 AND created_at > $2
			  AND (
			       (created_at > $3 AND (checked_at IS NULL OR checked_at <= $4))
			       OR (created_at <= $3 AND created_at > $5
			           AND (checked_at IS NULL OR checked_at <= $6))
			       OR (created_at <= $5 AND final_checked_at IS NULL
			           AND (checked_at IS NULL
			                OR checked_at < created_at + ($8 * interval '1 microsecond')
			                OR checked_at <= $7))
			  )
			ORDER BY checked_at NULLS FIRST, created_at`,
			now.Add(-PollFastAge), now.Add(-PollGiveUpAge),
			now.Add(-PollWarmAge), now.Add(-PollWarmEvery),
			now.Add(-PollMaxAge), now.Add(-PollColdEvery),
			now.Add(-PollFinalEvery), PollMaxAge.Microseconds())
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT id FROM payments
			WHERE status IN ('pending', 'expired') AND created_at > $1
			ORDER BY checked_at NULLS FIRST, created_at`, now.Add(-PollFastAge))
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

// CheckDue checks the payments that are due on one lane and waits for them.
// old=false checks invoices under PollFastAge every few seconds. old=true
// checks older invoices: every 10 minutes to an hour, hourly to 24 hours, and
// then a final check at once followed by every 6 hours until 30 days old.
func (s *PaymentsService) CheckDue(ctx context.Context, old bool) error {
	ids, err := s.dueIDs(ctx, old)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	workers := fastCheckWorkers
	if old {
		workers = slowCheckWorkers
	}
	if workers > len(ids) {
		workers = len(ids)
	}
	jobs := make(chan int, len(ids))
	for i := range ids {
		jobs <- i
	}
	close(jobs)
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				if ctx.Err() != nil {
					continue
				}
				_, errs[i] = s.CheckPayment(ctx, ids[i])
			}
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *PaymentsService) isChecking(id uuid.UUID) bool {
	s.checkMu.Lock()
	defer s.checkMu.Unlock()
	_, ok := s.checks[id]
	return ok
}

// StartPoller runs the fast and slow lanes in their own goroutines, each with
// a pass at startup, and returns only after every check has ended.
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
	var lanes sync.WaitGroup
	lanes.Add(2)
	go func() {
		defer lanes.Done()
		s.fastLane(ctx, fast, logErr)
	}()
	go func() {
		defer lanes.Done()
		s.slowLane(ctx, slow, logErr)
	}()
	lanes.Wait()
}

func (s *PaymentsService) fastLane(ctx context.Context, every time.Duration, logErr func(error)) {
	slots := make(chan struct{}, fastCheckWorkers)
	var checks sync.WaitGroup
	dispatch := func() {
		ids, err := s.dueIDs(ctx, false)
		if err != nil {
			logErr(err)
			return
		}
		for _, id := range ids {
			if ctx.Err() != nil {
				return
			}
			if s.isChecking(id) {
				continue
			}
			select {
			case slots <- struct{}{}:
			default:
				// Every slot is busy; leave the rest for the next tick.
				return
			}
			checks.Add(1)
			go func(id uuid.UUID) {
				defer checks.Done()
				defer func() { <-slots }()
				if _, err := s.CheckPayment(ctx, id); err != nil {
					logErr(err)
				}
			}(id)
		}
	}
	dispatch()
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			checks.Wait()
			return
		case <-ticker.C:
			dispatch()
		}
	}
}

func (s *PaymentsService) slowLane(ctx context.Context, every time.Duration, logErr func(error)) {
	run := func() {
		logErr(s.CheckDue(ctx, true))
	}
	run()
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}
