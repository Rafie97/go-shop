package services

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
)

const reconcileTimeout = 4 * time.Second

// reconcilePrevious checks every unpaid invoice of an order before a new code
// is made. A paid invoice refuses the new code; a check that cannot finish in
// time also refuses it, so a shopper cannot pay twice while an earlier invoice
// is still unchecked.
func (s *PaymentsService) reconcilePrevious(ctx context.Context, orderID uuid.UUID) error {
	payments, err := s.PaymentsForOrder(ctx, orderID)
	if err != nil {
		return ErrPreviousInvoiceUnchecked
	}
	var ids []uuid.UUID
	for _, p := range payments {
		if p.Status == PaymentPaid {
			return ErrOrderNotPayable
		}
		ids = append(ids, p.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, reconcileTimeout)
	defer cancel()
	results := make([]*Payment, len(ids))
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id uuid.UUID) {
			defer wg.Done()
			results[i], errs[i] = s.CheckPayment(rctx, id)
		}(i, id)
	}
	wg.Wait()
	for i := range ids {
		if errs[i] == nil && results[i] != nil && results[i].Status == PaymentPaid {
			return ErrOrderNotPayable
		}
	}
	for _, err := range errs {
		if err != nil {
			return ErrPreviousInvoiceUnchecked
		}
	}
	return nil
}
